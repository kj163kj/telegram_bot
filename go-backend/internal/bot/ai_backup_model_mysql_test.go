package bot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

// When the primary model fails, the backup answers and no outage is recorded;
// without a backup the failure is an outage as before; and a backup is never
// used once the primary is switched off.
func TestMySQLBackupModelAnswersWhenPrimaryFails(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "ai-backup"}); err != nil {
		t.Fatal(err)
	}
	const chatID, memberID, adminID = int64(-974201), int64(974202), int64(974299)
	resetModerationFixture(t, db, chatID)
	var mu sync.Mutex
	calls := map[string]int{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		if method == "completions" {
			raw, _ := io.ReadAll(req.Body)
			var body struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			calls[body.Model]++
			mu.Unlock()
			if body.Model == "primary-fixture" {
				http.Error(w, `{"error":{"message":"primary relay overloaded"}}`, http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"status":"clean"}`}}}})
			return
		}
		result := any(true)
		if method == "getChatMember" {
			result = map[string]any{"status": "member", "user": map[string]any{"id": memberID}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	runtime := NewRuntime(cfg, db, data)
	runtime.aiHTTP = upstream.Client()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	cleanup := func() {
		for _, table := range []string{"spam_filter_settings", "spam_filter_rules", "moderation_reviews", "content_jobs", "ai_review_outages", "group_bot_admins", "notification_outbox", "admin_logs"} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE chat_id=?", chatID)
		}
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_breakers WHERE model_id IN (SELECT id FROM ai_models WHERE model IN ('primary-fixture','backup-fixture'))")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_usage WHERE model_id IN (SELECT id FROM ai_models WHERE model IN ('primary-fixture','backup-fixture'))")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_models WHERE model IN ('primary-fixture','backup-fixture')")
	}
	cleanup()
	t.Cleanup(cleanup)
	// Other tests may leave models behind; only this test's pair is active.
	exec("UPDATE ai_models SET active=0, backup=0")
	exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Backup',1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
	exec("INSERT INTO spam_filter_settings (chat_id,enabled,use_context) VALUES (?,1,0)", chatID)
	exec("INSERT INTO spam_filter_rules (chat_id,type_key,label,prompt,action) VALUES (?,'ad','ad','ad','temp_mute')", chatID)
	exec("INSERT INTO group_bot_admins (chat_id,user_id,label,active,source,notify_enabled) VALUES (?,?,'Admin',1,'manual',1)", chatID, adminID)
	exec("INSERT INTO ai_models (name,model,api_format,base_url,active,backup,stream_enabled,daily_call_limit) VALUES ('主模型','primary-fixture','openai_chat_completions',?,1,0,0,100)", upstream.URL)
	exec("INSERT INTO ai_models (name,model,api_format,base_url,active,backup,stream_enabled,daily_call_limit) VALUES ('备用模型','backup-fixture','openai_chat_completions',?,0,1,0,100)", upstream.URL)
	send := func(messageID int64) {
		t.Helper()
		message := &Message{MessageID: messageID, From: &User{ID: memberID, FirstName: "Member"}, Chat: Chat{ID: chatID, Type: "supergroup", Title: "Backup"}, Text: "hello everyone"}
		if err := runtime.handle(ctx, Update{ID: time.Now().UnixNano(), Message: message}); err != nil {
			t.Fatal(err)
		}
		if err := runtime.processNextContentJobForChat(ctx, chatID); err != nil {
			t.Fatal(err)
		}
	}

	send(1)
	if n := count("SELECT COUNT(*) FROM ai_review_outages WHERE chat_id=?", chatID); n != 0 {
		t.Fatalf("backup answered but %d outages were recorded", n)
	}
	var details string
	if err := db.QueryRowContext(ctx, "SELECT details_json FROM admin_logs WHERE chat_id=? AND category='ai_review' ORDER BY id DESC LIMIT 1", chatID).Scan(&details); err != nil {
		t.Fatalf("no AI review log: %v", err)
	}
	if !strings.Contains(details, "备用模型") || !strings.Contains(details, `"model_fallback":true`) {
		t.Fatalf("log does not name the backup model: %s", details)
	}
	if calls["primary-fixture"] != 1 || calls["backup-fixture"] != 1 {
		t.Fatalf("calls=%v, want the primary tried once and the backup once", calls)
	}

	// Without a backup, the primary failure is an outage again.
	exec("UPDATE ai_models SET backup=0 WHERE model='backup-fixture'")
	send(2)
	if n := count("SELECT COUNT(*) FROM ai_review_outages WHERE open_chat_id=?", chatID); n != 1 {
		t.Fatalf("primary failure without backup recorded %d open outages, want 1", n)
	}

	// A backup is never used without a primary.
	exec("UPDATE ai_models SET backup=1 WHERE model='backup-fixture'")
	exec("UPDATE ai_models SET active=0 WHERE model='primary-fixture'")
	before := calls["backup-fixture"]
	send(3)
	if calls["backup-fixture"] != before {
		t.Fatalf("backup model was called with no primary model active")
	}
}
