package bot

import (
	"context"
	"encoding/json"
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
	"telegram-verify/go-backend/internal/reviewcase"
	"telegram-verify/go-backend/internal/store"
)

// Identical long messages reuse one AI verdict; short ones do not; rejecting
// an AI review drops the stored verdict; and a reused verdict never closes an
// open AI outage.
func TestMySQLAIVerdictReuse(t *testing.T) {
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
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "ai-reuse"}); err != nil {
		t.Fatal(err)
	}
	const chatID, memberID, adminID = int64(-974301), int64(974302), int64(974399)
	resetModerationFixture(t, db, chatID)
	var mu sync.Mutex
	calls := 0
	reply := `{"status":"clean"}`
	failing := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		if method == "completions" {
			mu.Lock()
			calls++
			content, fail := reply, failing
			mu.Unlock()
			if fail {
				http.Error(w, `{"error":{"message":"relay down"}}`, http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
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
	set := func(content string, fail bool) {
		mu.Lock()
		reply, failing = content, fail
		mu.Unlock()
	}
	called := func() int {
		mu.Lock()
		defer mu.Unlock()
		return calls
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
		for _, table := range []string{"spam_filter_settings", "spam_filter_rules", "moderation_reviews", "content_jobs", "ai_review_outages", "group_bot_admins", "notification_outbox", "admin_logs", "ai_verdict_cache"} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE chat_id=?", chatID)
		}
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_breakers WHERE model_id IN (SELECT id FROM ai_models WHERE model='reuse-fixture')")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_usage WHERE model_id IN (SELECT id FROM ai_models WHERE model='reuse-fixture')")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_models WHERE model='reuse-fixture'")
	}
	cleanup()
	t.Cleanup(cleanup)
	exec("UPDATE ai_models SET active=0, backup=0")
	exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Reuse',1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
	exec("INSERT INTO spam_filter_settings (chat_id,enabled,use_context) VALUES (?,1,0)", chatID)
	exec("INSERT INTO spam_filter_rules (chat_id,type_key,label,prompt,action) VALUES (?,'ad','ad','ad','temp_mute')", chatID)
	exec("INSERT INTO group_bot_admins (chat_id,user_id,label,active,source,notify_enabled) VALUES (?,?,'Admin',1,'manual',1)", chatID, adminID)
	exec("INSERT INTO ai_models (name,model,api_format,base_url,active,stream_enabled,daily_call_limit) VALUES ('复用模型','reuse-fixture','openai_chat_completions',?,1,0,1000)", upstream.URL)
	nextID := int64(0)
	send := func(text string) {
		t.Helper()
		nextID++
		message := &Message{MessageID: nextID, From: &User{ID: memberID, FirstName: "Member"}, Chat: Chat{ID: chatID, Type: "supergroup", Title: "Reuse"}, Text: text}
		if err := runtime.handle(ctx, Update{ID: time.Now().UnixNano(), Message: message}); err != nil {
			t.Fatal(err)
		}
		if err := runtime.processNextContentJobForChat(ctx, chatID); err != nil {
			t.Fatal(err)
		}
	}
	const advert = "阿里云 腾讯云 AWS 国际站账户代开 代充 折扣稳定 企业认证 可开国内节点"

	send(advert)
	send("  " + strings.ToUpper(advert) + "  ")
	if n := called(); n != 1 {
		t.Fatalf("identical long messages made %d AI calls, want 1", n)
	}
	if n := count("SELECT COUNT(*) FROM admin_logs WHERE chat_id=? AND category='ai_review' AND JSON_EXTRACT(details_json,'$.details.verdict_reused')=true", chatID); n != 1 {
		t.Fatalf("reused verdict logged %d times, want 1", n)
	}

	before := called()
	send("好的，收到")
	send("好的，收到")
	if n := called() - before; n != 2 {
		t.Fatalf("short messages made %d AI calls, want 2 (no reuse)", n)
	}

	// An uncertain verdict creates a review; rejecting it drops the verdict.
	const doubtful = "有没有人需要代充值服务的，私聊我了解一下具体的价格"
	set(`{"status":"uncertain","type_key":"ad","confidence":0.6}`, false)
	send(doubtful)
	var reviewID int64
	if err := db.QueryRowContext(ctx, "SELECT id FROM moderation_reviews WHERE chat_id=? ORDER BY id DESC LIMIT 1", chatID).Scan(&reviewID); err != nil {
		t.Fatalf("uncertain verdict created no review: %v", err)
	}
	if n := count("SELECT COUNT(*) FROM ai_verdict_cache WHERE chat_id=?", chatID); n != 2 {
		t.Fatalf("stored verdicts=%d, want 2 (advert and doubtful)", n)
	}
	if err := reviewcase.Submit(ctx, db, reviewID, reviewcase.Actor{Kind: "telegram", ID: adminID}, reviewcase.Decision{Status: "rejected", Resolution: "正常", Action: "none"}); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT COUNT(*) FROM ai_verdict_cache WHERE chat_id=?", chatID); n != 1 {
		t.Fatalf("rejecting the review left %d stored verdicts, want 1", n)
	}
	before = called()
	set(`{"status":"clean"}`, false)
	send(doubtful)
	if called() != before+1 {
		t.Fatal("a rejected verdict was reused")
	}

	// During an outage a reused verdict must not mark the AI as recovered.
	set(`{"status":"clean"}`, true)
	send("这是一条全新的消息内容，用来触发 AI 故障记录的测试")
	if n := count("SELECT COUNT(*) FROM ai_review_outages WHERE open_chat_id=?", chatID); n != 1 {
		t.Fatalf("AI failure opened %d outages, want 1", n)
	}
	send(advert)
	if n := count("SELECT COUNT(*) FROM ai_review_outages WHERE open_chat_id=?", chatID); n != 1 {
		t.Fatal("a reused verdict closed the open AI outage")
	}
}
