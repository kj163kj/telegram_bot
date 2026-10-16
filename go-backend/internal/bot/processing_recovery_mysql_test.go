package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"testing"
	"time"
)

func TestMySQLRateReplayAndVersionedDeletion(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	var restrictions, deletes atomic.Int64
	var failDelete atomic.Bool
	failDelete.Store(true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		result := any(true)
		switch r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:] {
		case "getChat":
			result = map[string]any{"permissions": fullPermissions(true)}
		case "getChatMember":
			result = map[string]any{"status": "member"}
		case "restrictChatMember":
			if restrictions.Add(1) == 1 {
				fmt.Fprint(w, `{"ok":false,"error_code":429,"description":"rate limited","parameters":{"retry_after":1}}`)
				return
			}
		case "deleteMessage":
			if payload["chat_id"] == float64(-989701) {
				deletes.Add(1)
			}
			if failDelete.Load() {
				fmt.Fprint(w, `{"ok":false,"error_code":429,"description":"rate limited","parameters":{"retry_after":1}}`)
				return
			}
		case "sendMessage":
			result = map[string]any{"message_id": 989777}
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	cfg := config.Load()
	cfg.TelegramAPIBaseURL = upstream.URL
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Millisecond)
	if err = data.UpdateSettings(ctx, map[string]string{"bot_token": "rate-replay-fixture"}); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(cfg, db, data)
	const chatID = int64(-989701)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	cleanup := func() {
		for _, table := range []string{"rate_limit_decisions", "bot_message_delete_queue", "message_versions", "notification_outbox"} {
			_, _ = db.ExecContext(ctx, "DELETE FROM "+table+" WHERE chat_id=?", chatID)
		}
		_, _ = db.ExecContext(ctx, "DELETE FROM action_ledger WHERE event_key LIKE ?", "message:-989701:%")
	}
	cleanup()
	defer cleanup()
	exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Rate recovery',1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
	settings := map[string]any{"rate_limit_window_seconds": 60, "rate_limit_max_weight": 1, "rate_limit_restrict_seconds": 60, "rate_limit_media_group_as_one": true}
	message := &Message{Chat: Chat{ID: chatID, Type: "supergroup"}, From: &User{ID: 989702}, MessageID: 1, Text: "first"}
	if hit, err := runtime.applyRateLimit(ctx, message, settings); hit || err != nil {
		t.Fatalf("first: %v %v", hit, err)
	}
	if hit, err := runtime.applyRateLimit(ctx, message, settings); hit || err != nil {
		t.Fatalf("duplicate counted: %v %v", hit, err)
	}
	message.MessageID = 2
	message.MediaGroupID = "album"
	message.Text = "threshold"
	exec("INSERT INTO message_versions (chat_id,message_id,update_id,event_key) VALUES (?,2,2,?)", chatID, messageEventKey(message))
	guarded := context.WithValue(ctx, messageGuardKey{}, messageGuard{chatID, 2, messageEventKey(message)})
	if hit, err := runtime.applyRateLimit(guarded, message, settings); !hit || err == nil {
		t.Fatalf("expected first restriction failure: %v %v", hit, err)
	}
	if hit, err := runtime.applyRateLimit(guarded, message, settings); !hit || err != nil {
		t.Fatalf("retry lost punishment: %v %v", hit, err)
	}
	if hit, err := runtime.applyRateLimit(guarded, message, settings); !hit || err != nil {
		t.Fatalf("completed retry: %v %v", hit, err)
	}
	if restrictions.Load() != 2 {
		t.Fatalf("restrictions=%d, want one failure and one success", restrictions.Load())
	}
	var queued int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bot_message_delete_queue WHERE chat_id=? AND message_id=2", chatID).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("failed deletion lost: %d %v", queued, err)
	}
	// Old evidence must never delete a later edit, even when the queue retries.
	exec("UPDATE message_versions SET event_key='new-clean-edit' WHERE chat_id=? AND message_id=2", chatID)
	failDelete.Store(false)
	before := deletes.Load()
	if err := runtime.processMessageDeletes(ctx); err != nil {
		t.Fatal(err)
	}
	if deletes.Load() != before {
		t.Fatal("deletion worker deleted a superseding edit")
	}
	// Moderation cleanup cannot be blocked by a persisted bad notification.
	exec("INSERT INTO notification_outbox (event_key,chat_id,payload_json) VALUES (?,?,'[]')", fmt.Sprintf("bad-notice-%d", time.Now().UnixNano()), chatID)
	if err := runtime.processNotifications(ctx); err != nil {
		t.Fatal(err)
	}
}
