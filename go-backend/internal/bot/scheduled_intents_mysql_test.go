package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

func TestMySQLScheduledCrashReconciliation(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	const chatID = int64(-960099)
	before, after := fullPermissions(true), fullPermissions(true)
	after["can_send_messages"] = false
	current := after
	mutations := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "getChat") {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"permissions": current}})
			return
		}
		mutations++
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	runtime := NewRuntime(cfg, db, store.New(db, time.Second))
	id := fmt.Sprintf("recovery-%d", time.Now().UnixNano())
	key := "schedule:" + id + ":notice"
	intent := scheduledIntent{ID: id, Before: before, After: after, Baseline: before, Signature: "1:version", Notices: []scheduledNotice{{Key: key, Text: "started"}}}
	if _, err := db.ExecContext(ctx, "INSERT INTO scheduled_restriction_states (chat_id,active_signature,intent_json) VALUES (?,'',?) ON DUPLICATE KEY UPDATE active_signature='',intent_json=VALUES(intent_json)", chatID, mustJSON(intent)); err != nil {
		t.Fatal(err)
	}
	if err := runtime.recoverScheduledIntent(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	if err := runtime.recoverScheduledIntent(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	var signature string
	var count int
	if err := db.QueryRowContext(ctx, "SELECT active_signature FROM scheduled_restriction_states WHERE chat_id=?", chatID).Scan(&signature); err != nil || signature != intent.Signature {
		t.Fatalf("signature=%s %v", signature, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM notification_outbox WHERE event_key=?", key).Scan(&count); err != nil || count != 1 || mutations != 0 {
		t.Fatalf("notices=%d mutations=%d err=%v", count, mutations, err)
	}
	current = fullPermissions(true)
	current["can_send_photos"] = false
	if _, err := db.ExecContext(ctx, "UPDATE scheduled_restriction_states SET intent_json=? WHERE chat_id=?", mustJSON(intent), chatID); err != nil {
		t.Fatal(err)
	}
	if err := runtime.recoverScheduledIntent(ctx, chatID); err == nil {
		t.Fatal("conflicting permissions were overwritten")
	}
	if mutations != 0 {
		t.Fatal("conflict performed mutation")
	}
}
