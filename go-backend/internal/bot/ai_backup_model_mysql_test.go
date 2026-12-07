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

// A failing primary switches checks to the backup until the probe finds the
// primary working; with both down checks are skipped until either comes
// back, the primary being preferred; every switch is announced once; and a
// backup is never used once the primary is switched off.
func TestMySQLBackupModelServesWhilePrimaryIsDown(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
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
	failing := map[string]bool{"primary-fixture": true}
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
			fail := failing[body.Model]
			mu.Unlock()
			if fail {
				http.Error(w, `{"error":{"message":"`+body.Model+` relay overloaded"}}`, http.StatusServiceUnavailable)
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
	setFailing := func(model string, fail bool) {
		mu.Lock()
		failing[model] = fail
		mu.Unlock()
	}
	called := func() (int, int) {
		mu.Lock()
		defer mu.Unlock()
		return calls["primary-fixture"], calls["backup-fixture"]
	}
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
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_health WHERE model_id IN (SELECT id FROM ai_models WHERE model IN ('primary-fixture','backup-fixture'))")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_usage WHERE model_id IN (SELECT id FROM ai_models WHERE model IN ('primary-fixture','backup-fixture'))")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_models WHERE model IN ('primary-fixture','backup-fixture')")
	}
	cleanup()
	t.Cleanup(cleanup)
	resetAIService(t, db)
	// Other tests may leave models behind; only this test's pair is active.
	exec("UPDATE ai_models SET active=0, backup=0")
	exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Backup',1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
	exec("INSERT INTO spam_filter_settings (chat_id,enabled,use_context) VALUES (?,1,0)", chatID)
	exec("INSERT INTO spam_filter_rules (chat_id,type_key,label,prompt,action) VALUES (?,'ad','ad','ad','temp_mute')", chatID)
	exec("INSERT INTO group_bot_admins (chat_id,user_id,label,active,source,notify_enabled) VALUES (?,?,'Admin',1,'manual',1)", chatID, adminID)
	exec("INSERT INTO ai_models (name,model,api_format,base_url,active,backup,stream_enabled,daily_call_limit) VALUES ('主模型','primary-fixture','openai_chat_completions',?,1,0,0,100)", upstream.URL)
	exec("INSERT INTO ai_models (name,model,api_format,base_url,active,backup,stream_enabled,daily_call_limit) VALUES ('备用模型','backup-fixture','openai_chat_completions',?,0,1,0,100)", upstream.URL)
	nextID := int64(0)
	send := func() {
		t.Helper()
		nextID++
		message := &Message{MessageID: nextID, From: &User{ID: memberID, FirstName: "Member"}, Chat: Chat{ID: chatID, Type: "supergroup", Title: "Backup"}, Text: "hello everyone"}
		if err := runtime.handle(ctx, Update{ID: time.Now().UnixNano(), Message: message}); err != nil {
			t.Fatal(err)
		}
		if err := runtime.processNextContentJobForChat(ctx, chatID); err != nil {
			t.Fatal(err)
		}
	}
	probe := func() {
		t.Helper()
		if err := runtime.probeAIModels(ctx); err != nil {
			t.Fatal(err)
		}
	}
	expectCalls := func(step string, primary, backup int) {
		t.Helper()
		if p, b := called(); p != primary || b != backup {
			t.Fatalf("%s: primary calls=%d backup calls=%d, want %d and %d", step, p, b, primary, backup)
		}
	}
	expectNotices := func(step string, total int, contains ...string) {
		t.Helper()
		notices := aiNotices(t, db)
		if len(notices) != total {
			t.Fatalf("%s: %d notices %q, want %d", step, len(notices), notices, total)
		}
		for _, text := range contains {
			if !strings.Contains(notices[total-1], text) {
				t.Fatalf("%s: last notice %q does not contain %q", step, notices[total-1], text)
			}
		}
	}

	// Case 2: the primary fails, the backup answers the same check.
	send()
	expectCalls("primary failure", 1, 1)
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
	expectNotices("switch to backup", 1, "主模型不可用，已切换到备用模型", "primary-fixture relay overloaded")
	// The down primary is not called by checks, only by the probe.
	send()
	expectCalls("backup in use", 1, 2)
	probe()
	expectCalls("failing probe", 2, 2)
	expectNotices("failing probe", 1)
	setFailing("primary-fixture", false)
	probe()
	expectNotices("primary back", 2, "已切回主模型")
	send()
	expectCalls("primary in use", 4, 2)

	// Case 3: both fail in one check, announced once; later checks skip.
	setFailing("primary-fixture", true)
	setFailing("backup-fixture", true)
	send()
	expectCalls("both fail", 5, 3)
	expectNotices("both down", 3, "AI 不可用", "primary-fixture relay overloaded", "backup-fixture relay overloaded")
	send()
	expectCalls("both down", 5, 3)
	if n := count("SELECT failed_checks FROM ai_review_outages WHERE open_chat_id=?", chatID); n != 2 {
		t.Fatalf("outage counted %d checks, want 2", n)
	}
	// The backup comes back first: it serves and the primary is still probed.
	setFailing("backup-fixture", false)
	probe()
	expectCalls("backup recovers", 6, 4)
	expectNotices("backup recovers", 4, "AI 已恢复", "（备用模型）", "<b>2</b> 次检查未经 AI 审核", "主模型 主模型 仍不可用")
	if n := count("SELECT COUNT(*) FROM ai_review_outages WHERE open_chat_id=?", chatID); n != 0 {
		t.Fatal("recovery did not close the outage")
	}
	send()
	expectCalls("backup serves", 6, 5)
	setFailing("primary-fixture", false)
	probe()
	expectCalls("primary probed", 7, 5)
	expectNotices("primary back again", 5, "已切回主模型")

	// Both down again; this time the primary comes back first, and the
	// backup is still probed until it works.
	setFailing("primary-fixture", true)
	setFailing("backup-fixture", true)
	send()
	expectNotices("both down again", 6, "AI 不可用")
	setFailing("primary-fixture", false)
	probe()
	expectNotices("primary recovers first", 7, "AI 已恢复", "（主模型）", "备用模型 备用模型 仍不可用")
	p, b := called()
	probe()
	expectCalls("backup still probed", p, b+1)
	expectNotices("backup still down", 7)
	setFailing("backup-fixture", false)
	probe()
	expectCalls("backup probed", p, b+2)
	expectNotices("backup recovers", 8, "备用模型已恢复")
	probe()
	expectCalls("nothing down", p, b+2)
	expectNotices("nothing to announce", 8)

	// Both down at once and both back in the same probe: the primary serves.
	setFailing("primary-fixture", true)
	setFailing("backup-fixture", true)
	send()
	expectNotices("both down a third time", 9, "AI 不可用")
	setFailing("primary-fixture", false)
	setFailing("backup-fixture", false)
	probe()
	expectNotices("both back", 10, "AI 已恢复", "（主模型）")
	p, b = called()
	send()
	expectCalls("primary preferred", p+1, b)

	// A backup is never used without a primary, and that is not announced.
	exec("UPDATE ai_models SET active=0 WHERE model='primary-fixture'")
	send()
	expectCalls("no primary", p+1, b)
	probe()
	expectNotices("AI switched off", 10)
}
