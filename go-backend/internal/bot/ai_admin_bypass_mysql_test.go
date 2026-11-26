package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

func TestSkipAdminsInAIReviewDefaultsToSkipping(t *testing.T) {
	for _, test := range []struct {
		settings map[string]string
		want     bool
	}{
		{map[string]string{}, true},
		{map[string]string{"skip_admins": ""}, true},
		{map[string]string{"skip_admins": "1"}, true},
		{map[string]string{"skip_admins": "0"}, false},
	} {
		if got := skipAdminsInAIReview(test.settings); got != test.want {
			t.Fatalf("skipAdminsInAIReview(%v)=%v, want %v", test.settings, got, test.want)
		}
	}
}

// Admin messages bypass AI review by default. With the bypass turned off they
// are reviewed, and a violation goes to manual review without any punishment.
func TestMySQLAIReviewAdminBypassSetting(t *testing.T) {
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
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "ai-admin-bypass"}); err != nil {
		t.Fatal(err)
	}
	const chatID, adminID = int64(-974001), int64(974002)
	resetModerationFixture(t, db, chatID)
	var aiCalls atomic.Int64
	var mu sync.Mutex
	var mutations []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		result := any(true)
		switch method {
		case "completions":
			aiCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"status":"violation","type_key":"ad","confidence":0.99}`}}}})
			return
		case "getChatMember":
			result = map[string]any{"status": "administrator", "user": map[string]any{"id": adminID}}
		case "deleteMessage", "restrictChatMember", "banChatMember", "unbanChatMember":
			mu.Lock()
			mutations = append(mutations, method)
			mu.Unlock()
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
		for _, table := range []string{"spam_filter_settings", "spam_filter_rules", "moderation_reviews", "content_jobs", "admin_logs"} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE chat_id=?", chatID)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	exec("INSERT INTO `groups` (chat_id,enabled) VALUES (?,1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
	exec("INSERT INTO spam_filter_settings (chat_id,enabled,use_context) VALUES (?,1,0)", chatID)
	exec("INSERT INTO spam_filter_rules (chat_id,type_key,label,prompt,action) VALUES (?,'ad','ad','ad','temp_mute')", chatID)
	inserted, err := db.ExecContext(ctx, "INSERT INTO ai_models (name,model,api_format,base_url,active,stream_enabled,daily_call_limit) VALUES ('admin-bypass','fixture','openai_chat_completions',?,1,0,10)", upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	modelID, _ := inserted.LastInsertId()
	t.Cleanup(func() { _, _ = db.ExecContext(context.Background(), "DELETE FROM ai_models WHERE id=?", modelID) })

	var skip int
	if err := db.QueryRowContext(ctx, "SELECT skip_admins FROM spam_filter_settings WHERE chat_id=?", chatID).Scan(&skip); err != nil || skip != 1 {
		t.Fatalf("new groups must skip admins by default: skip_admins=%d err=%v", skip, err)
	}
	send := func(messageID int64) {
		t.Helper()
		message := &Message{MessageID: messageID, From: &User{ID: adminID, FirstName: "Admin"}, Chat: Chat{ID: chatID, Type: "supergroup"}, Text: "buy followers now"}
		if err := runtime.handle(ctx, Update{ID: time.Now().UnixNano(), Message: message}); err != nil {
			t.Fatal(err)
		}
		if err := runtime.processNextContentJobForChat(ctx, chatID); err != nil {
			t.Fatal(err)
		}
	}
	reviews := func(messageID int64) int {
		t.Helper()
		var count int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM moderation_reviews WHERE chat_id=? AND message_id=?", chatID, messageID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}

	send(1)
	if got := aiCalls.Load(); got != 0 {
		t.Fatalf("admin message reached AI review with the default bypass: calls=%d", got)
	}
	if reviews(1) != 0 {
		t.Fatal("skipped admin message created a review")
	}

	exec("UPDATE spam_filter_settings SET skip_admins=0 WHERE chat_id=?", chatID)
	runtime.invalidateCaches(chatID)
	send(2)
	if got := aiCalls.Load(); got != 1 {
		t.Fatalf("admin message was not reviewed with the bypass off: calls=%d", got)
	}
	if reviews(2) != 1 {
		t.Fatal("admin violation did not go to manual review")
	}
	var reason string
	if err := db.QueryRowContext(ctx, "SELECT JSON_UNQUOTE(JSON_EXTRACT(result_json,'$.review_reason')) FROM moderation_reviews WHERE chat_id=? AND message_id=2", chatID).Scan(&reason); err != nil || reason != reviewProtectedSender {
		t.Fatalf("admin review reason=%q err=%v, want %s", reason, err, reviewProtectedSender)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(mutations) != 0 {
		t.Fatalf("admin was punished automatically: %v", mutations)
	}
}
