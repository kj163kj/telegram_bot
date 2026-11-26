package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

// A failing AI service is recorded as one "AI 不可用" outage per group, with a
// single notice, instead of manual reviews that look like AI judgements.
func TestMySQLAIOutageIsRecordedInsteadOfReviews(t *testing.T) {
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
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "ai-outage"}); err != nil {
		t.Fatal(err)
	}
	const chatID, memberID, adminID = int64(-974101), int64(974102), int64(974199)
	resetModerationFixture(t, db, chatID)
	var failing atomic.Bool
	failing.Store(true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		if method == "completions" {
			if failing.Load() {
				http.Error(w, `{"error":{"message":"no available channel for model fixture"}}`, http.StatusServiceUnavailable)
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
	cleanup := func() {
		for _, table := range []string{"spam_filter_settings", "spam_filter_rules", "moderation_reviews", "content_jobs", "ai_review_outages", "group_bot_admins", "notification_outbox"} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE chat_id=?", chatID)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Outage',1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
	exec("INSERT INTO spam_filter_settings (chat_id,enabled,use_context) VALUES (?,1,0)", chatID)
	exec("INSERT INTO spam_filter_rules (chat_id,type_key,label,prompt,action) VALUES (?,'ad','ad','ad','temp_mute')", chatID)
	exec("INSERT INTO group_bot_admins (chat_id,user_id,label,active,source,notify_enabled) VALUES (?,?,'Admin',1,'manual',1)", chatID, adminID)
	inserted, err := db.ExecContext(ctx, "INSERT INTO ai_models (name,model,api_format,base_url,active,stream_enabled,daily_call_limit) VALUES ('outage','fixture','openai_chat_completions',?,1,0,10)", upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	modelID, _ := inserted.LastInsertId()
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_models WHERE id=?", modelID)
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_breakers WHERE model_id=?", modelID)
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_usage WHERE model_id=?", modelID)
	})
	send := func(messageID int64) {
		t.Helper()
		message := &Message{MessageID: messageID, From: &User{ID: memberID, FirstName: "Member"}, Chat: Chat{ID: chatID, Type: "supergroup", Title: "Outage"}, Text: "hello everyone"}
		if err := runtime.handle(ctx, Update{ID: time.Now().UnixNano(), Message: message}); err != nil {
			t.Fatal(err)
		}
		if err := runtime.processNextContentJobForChat(ctx, chatID); err != nil {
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

	send(1)
	send(2)
	if n := count("SELECT COUNT(*) FROM moderation_reviews WHERE chat_id=?", chatID); n != 0 {
		t.Fatalf("AI failures created %d manual reviews", n)
	}
	var failed int
	var lastError string
	if err := db.QueryRowContext(ctx, "SELECT failed_checks,last_error FROM ai_review_outages WHERE open_chat_id=?", chatID).Scan(&failed, &lastError); err != nil {
		t.Fatalf("no open AI outage: %v", err)
	}
	if failed != 2 || !strings.Contains(lastError, "no available channel") {
		t.Fatalf("outage failed_checks=%d last_error=%q", failed, lastError)
	}
	if n := count("SELECT COUNT(*) FROM notification_outbox WHERE chat_id=? AND event_key LIKE 'ai-outage:%:open:%'", chatID); n != 1 {
		t.Fatalf("opening notices=%d, want exactly one", n)
	}

	failing.Store(false)
	send(3)
	if n := count("SELECT COUNT(*) FROM ai_review_outages WHERE chat_id=? AND open_chat_id IS NULL AND resolved_at IS NOT NULL", chatID); n != 1 {
		t.Fatal("successful AI call did not close the outage")
	}
	if n := count("SELECT COUNT(*) FROM notification_outbox WHERE chat_id=? AND event_key LIKE 'ai-outage:%:resolved:%'", chatID); n != 1 {
		t.Fatalf("recovery notices=%d, want one", n)
	}
	if n := count("SELECT COUNT(*) FROM moderation_reviews WHERE chat_id=?", chatID); n != 0 {
		t.Fatalf("clean result created %d reviews", n)
	}
}
