package bot

import (
	"context"
	"encoding/json"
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

func TestMySQLModerationCommand(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("set NMVERIFY_RUN_MYSQL_TESTS=1 with an isolated MySQL database")
	}
	var registeredSecret string
	var registeredConnections float64
	fakeTelegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if strings.HasSuffix(request.URL.Path, "/setWebhook") {
			var payload map[string]any
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			registeredSecret, _ = payload["secret_token"].(string)
			registeredConnections, _ = payload["max_connections"].(float64)
		}
		result := any(true)
		switch {
		case strings.HasSuffix(request.URL.Path, "/getChatMember"):
			var p map[string]any
			_ = json.NewDecoder(request.Body).Decode(&p)
			status := "member"
			if int64(p["user_id"].(float64)) == 910001 {
				status = "administrator"
			}
			result = map[string]any{"status": status, "user": map[string]any{"id": p["user_id"]}}
		case strings.HasSuffix(request.URL.Path, "/sendMessage"):
			result = map[string]any{"message_id": 700001, "chat": map[string]any{"id": -910001}, "text": "ok"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer fakeTelegram.Close()
	ctx := context.Background()
	cfg := config.Load()
	cfg.WebhookSecret = "0123456789abcdef0123456789abcdef"
	cfg.TelegramAPIBaseURL = fakeTelegram.URL
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	if err := database.Bootstrap(ctx, db, cfg); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "test-token", "site_url": "https://example.test"}); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(cfg, db, data)
	if err := runtime.configureTelegram(ctx); err != nil {
		t.Fatal(err)
	}
	if registeredSecret != cfg.WebhookSecret {
		t.Fatal("setWebhook did not register the authentication secret")
	}
	if registeredConnections != 1 {
		t.Fatalf("setWebhook max_connections=%v, want 1 so updates arrive in order", registeredConnections)
	}
	const updateID = 919999
	_, _ = db.ExecContext(ctx, "DELETE FROM telegram_update_queue WHERE update_id=?", updateID)
	for _, signed := range []bool{false, true} {
		request := httptest.NewRequest(http.MethodPost, cfg.WebhookPath, strings.NewReader(`{"update_id":919999}`))
		if signed {
			request.Header.Set("X-Telegram-Bot-Api-Secret-Token", cfg.WebhookSecret)
		}
		response := httptest.NewRecorder()
		runtime.handler().ServeHTTP(response, request)
		want := http.StatusUnauthorized
		if signed {
			want = http.StatusOK
		}
		if response.Code != want {
			t.Fatalf("signed=%v webhook status=%d want=%d", signed, response.Code, want)
		}
		var queued int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM telegram_update_queue WHERE update_id=?", updateID).Scan(&queued); err != nil || (signed && queued != 1) || (!signed && queued != 0) {
			t.Fatalf("signed=%v queued=%d err=%v", signed, queued, err)
		}
	}
	_, _ = db.ExecContext(ctx, "DELETE FROM telegram_update_queue WHERE update_id=?", updateID)
	chatID := int64(-910001)
	resetModerationFixture(t, db, chatID)
	_, _ = db.ExecContext(ctx, "DELETE FROM moderation_warnings WHERE chat_id=?", chatID)
	message := &Message{MessageID: 100, Chat: Chat{ID: chatID, Type: "supergroup", Title: "Integration"}, From: &User{ID: 910001, FirstName: "Admin"}, Text: "/warn spam", ReplyToMessage: &Message{MessageID: 99, Chat: Chat{ID: chatID, Type: "supergroup"}, From: &User{ID: 910002, FirstName: "Target"}, Text: "spam"}}
	if err := runtime.handle(ctx, Update{ID: 910001, Message: message}); err != nil {
		t.Fatal(err)
	}
	var count int
	var reason string
	if err := db.QueryRowContext(ctx, "SELECT warn_count,last_reason FROM moderation_warnings WHERE chat_id=? AND user_id=?", chatID, int64(910002)).Scan(&count, &reason); err != nil {
		t.Fatal(err)
	}
	if count != 1 || reason != "spam" {
		t.Fatalf("warning count=%d reason=%q", count, reason)
	}
}
