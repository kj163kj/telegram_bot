package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"testing"
	"time"
)

func TestMySQLWarningFrozenDecisionAndRevocation(t *testing.T) {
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
	const chatID, userID = int64(-980101), int64(980102)
	resetModerationFixture(t, db, chatID)
	var bans atomic.Int64
	var reject atomic.Bool
	reject.Store(true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		result := any(true)
		if strings.HasSuffix(req.URL.Path, "getChatMember") {
			result = map[string]any{"status": "member"}
		}
		if strings.HasSuffix(req.URL.Path, "banChatMember") {
			if reject.Load() {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 429, "description": "retry"})
				return
			}
			bans.Add(1)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "warning-fixture"}); err != nil {
		t.Fatal(err)
	}
	r := NewRuntime(cfg, db, data)
	if _, err := db.ExecContext(ctx, "INSERT INTO moderation_command_settings (chat_id,warn_threshold,warn_action) VALUES (?,1,'ban') ON DUPLICATE KEY UPDATE warn_threshold=1,warn_action='ban'", chatID); err != nil {
		t.Fatal(err)
	}
	event := actions.WithEvent(ctx, db, "warning-test-frozen")
	if _, err := r.addWarning(event, chatID, userID, "fixture"); err == nil {
		t.Fatal("expected temporary failure")
	}
	if _, err := db.ExecContext(ctx, "UPDATE moderation_command_settings SET warn_action='none',warn_threshold=10 WHERE chat_id=?", chatID); err != nil {
		t.Fatal(err)
	}
	reject.Store(false)
	if _, err := r.addWarning(event, chatID, userID, "fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.addWarning(event, chatID, userID, "fixture"); err != nil {
		t.Fatal(err)
	}
	if bans.Load() != 1 {
		t.Fatalf("frozen decision executed %d times", bans.Load())
	}
	_, _ = db.ExecContext(ctx, "UPDATE moderation_command_settings SET warn_action='ban',warn_threshold=1 WHERE chat_id=?", chatID)
	reject.Store(true)
	event = actions.WithEvent(ctx, db, "warning-test-revoked")
	if _, err := r.addWarning(event, chatID, userID, "fixture"); err == nil {
		t.Fatal("expected failure")
	}
	if _, err := r.removeWarning(actions.WithEvent(ctx, db, "warning-test-revoke"), chatID, userID); err != nil {
		t.Fatal(err)
	}
	reject.Store(false)
	if _, err := r.addWarning(event, chatID, userID, "fixture"); err != nil {
		t.Fatal(err)
	}
	if bans.Load() != 1 {
		t.Fatal("revoked warning caused punishment")
	}
}
