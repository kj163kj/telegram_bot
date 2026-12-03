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

// The Bot holds its single-instance lock on the lock session for its whole
// run. Losing that session (a MySQL restart) must stop the Bot with an error
// so Docker restarts it; before, every update failed until a manual restart.
func TestMySQLBotExitsWhenLockSessionIsLost(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	previous := lockHealthInterval
	lockHealthInterval = 20 * time.Millisecond
	t.Cleanup(func() { lockHealthInterval = previous })
	fakeTelegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
	}))
	defer fakeTelegram.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cfg := config.Load()
	cfg.WebhookSecret = "0123456789abcdef0123456789abcdef"
	cfg.TelegramAPIBaseURL = fakeTelegram.URL
	cfg.BotListenAddr = "127.0.0.1:0"
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "lock-exit-token", "site_url": "https://example.test"}); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(cfg, db, data)
	done := make(chan error, 1)
	go func() { done <- runtime.Run(ctx) }()

	var holder int64
	deadline := time.Now().Add(10 * time.Second)
	for holder == 0 && time.Now().Before(deadline) {
		_ = db.QueryRowContext(ctx, "SELECT COALESCE(IS_USED_LOCK('nmverify_single_bot_instance'),0)").Scan(&holder)
		time.Sleep(20 * time.Millisecond)
	}
	if holder == 0 {
		t.Fatal("the Bot never took its single-instance lock")
	}
	if _, err := db.ExecContext(ctx, "KILL ?", holder); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "lock session") {
			t.Fatalf("Run returned %v, want a lock session error", err)
		}
	case <-time.After(40 * time.Second):
		t.Fatal("the Bot kept running after its lock session was lost")
	}
}
