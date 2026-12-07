package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

const aiNoticeAdminID = int64(974999)

// resetAIService starts a test from "primary in use, nothing announced" and
// links a super admin to receive the announcements.
func resetAIService(t *testing.T, db *database.DB) {
	t.Helper()
	ctx := context.Background()
	for _, query := range []string{
		"INSERT IGNORE INTO ai_service_state (id) VALUES (1)",
		"UPDATE ai_service_state SET serving='primary',primary_id=NULL,backup_id=NULL,backup_down=0,outage_started_at=NULL WHERE id=1",
		"DELETE FROM notification_outbox WHERE event_key LIKE 'ai-service:%'",
		"UPDATE ai_review_outages SET open_chat_id=NULL,resolved_at=UTC_TIMESTAMP() WHERE open_chat_id IS NOT NULL",
	} {
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO admins (username,password_hash,role,active,telegram_user_id) VALUES ('ai-health-fixture','test','super_admin',1,?) ON DUPLICATE KEY UPDATE active=1,role='super_admin',telegram_user_id=VALUES(telegram_user_id)", aiNoticeAdminID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM admins WHERE username='ai-health-fixture'")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM notification_outbox WHERE event_key LIKE 'ai-service:%'")
	})
}

// aiNotices returns the announcements to the fixture super admin, oldest first.
func aiNotices(t *testing.T, db *database.DB) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "SELECT JSON_UNQUOTE(JSON_EXTRACT(payload_json,'$.text')) FROM notification_outbox WHERE event_key LIKE 'ai-service:%' AND event_key LIKE ? ORDER BY CAST(SUBSTRING_INDEX(SUBSTRING_INDEX(event_key,':',2),':',-1) AS UNSIGNED)", "%:"+strconv.FormatInt(aiNoticeAdminID, 10))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var texts []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			t.Fatal(err)
		}
		texts = append(texts, text)
	}
	return texts
}

// Without a backup, a failing primary makes AI unavailable: the super admins
// are told once, later checks are skipped without calling the model and are
// counted per group, and the probe brings the model back and announces it.
func TestMySQLAIOutageSkipsChecksUntilTheProbeSucceeds(t *testing.T) {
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
	var calls atomic.Int32
	failing.Store(true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		if method == "completions" {
			calls.Add(1)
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
		for _, table := range []string{"spam_filter_settings", "spam_filter_rules", "moderation_reviews", "content_jobs", "ai_review_outages", "group_bot_admins", "notification_outbox", "admin_logs"} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE chat_id=?", chatID)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	resetAIService(t, db)
	exec("UPDATE ai_models SET active=0, backup=0")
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
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_health WHERE model_id=?", modelID)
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
	if calls.Load() != 1 {
		t.Fatalf("first check made %d AI calls, want 1", calls.Load())
	}
	if n := count("SELECT COUNT(*) FROM ai_model_health WHERE model_id=? AND down_since IS NOT NULL", modelID); n != 1 {
		t.Fatal("a failed call did not mark the model down")
	}
	// While no model is usable, checks are skipped without calling the AI.
	send(2)
	if calls.Load() != 1 {
		t.Fatalf("a check called the down model: %d AI calls, want 1", calls.Load())
	}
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
	if n := count("SELECT COUNT(*) FROM admin_logs WHERE chat_id=? AND category='ai_review' AND JSON_EXTRACT(details_json,'$.details.ai_unavailable')=true", chatID); n != 1 {
		t.Fatalf("logged %d unavailable checks, want only the failed call", n)
	}
	notices := aiNotices(t, db)
	if len(notices) != 1 || !strings.Contains(notices[0], "AI 不可用") || !strings.Contains(notices[0], "备用模型：未设置") || !strings.Contains(notices[0], "no available channel") {
		t.Fatalf("notices=%q, want one AI 不可用 notice", notices)
	}

	// A failing probe changes nothing and announces nothing.
	if err := runtime.probeAIModels(ctx); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || len(aiNotices(t, db)) != 1 {
		t.Fatalf("failing probe: calls=%d notices=%d, want 2 and 1", calls.Load(), len(aiNotices(t, db)))
	}
	if n := count("SELECT COUNT(*) FROM ai_review_outages WHERE open_chat_id=?", chatID); n != 1 {
		t.Fatal("a failing probe closed the outage")
	}

	failing.Store(false)
	if err := runtime.probeAIModels(ctx); err != nil {
		t.Fatal(err)
	}
	notices = aiNotices(t, db)
	if len(notices) != 2 || !strings.Contains(notices[1], "AI 已恢复") || !strings.Contains(notices[1], "<b>2</b> 次检查未经 AI 审核") {
		t.Fatalf("notices=%q, want a recovery notice counting 2 skipped checks", notices)
	}
	if n := count("SELECT COUNT(*) FROM ai_review_outages WHERE chat_id=? AND open_chat_id IS NULL AND resolved_at IS NOT NULL", chatID); n != 1 {
		t.Fatal("recovery did not close the outage")
	}
	before := calls.Load()
	send(3)
	if calls.Load() != before+1 {
		t.Fatal("the recovered model was not called")
	}
	if n := count("SELECT COUNT(*) FROM moderation_reviews WHERE chat_id=?", chatID); n != 0 {
		t.Fatalf("clean result created %d reviews", n)
	}
	// Nothing is down: the probe calls nothing.
	before = calls.Load()
	if err := runtime.probeAIModels(ctx); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != before || len(aiNotices(t, db)) != 2 {
		t.Fatal("the probe called a working model or announced again")
	}
}
