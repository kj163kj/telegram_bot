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
	fakeTelegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		result := any(true)
		switch {
		case strings.HasSuffix(request.URL.Path, "/getChatMember"):
			result = map[string]any{"status": "administrator", "user": map[string]any{"id": 910001}}
		case strings.HasSuffix(request.URL.Path, "/sendMessage"):
			result = map[string]any{"message_id": 700001, "chat": map[string]any{"id": -910001}, "text": "ok"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer fakeTelegram.Close()
	ctx := context.Background()
	cfg := config.Load()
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
	chatID := int64(-910001)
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
