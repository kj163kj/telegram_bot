package api

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

// When the MySQL session holding named locks is lost, the API stops with an
// error (so Docker restarts it) instead of failing every locked request.
func TestMySQLAPIExitsWhenLockSessionIsLost(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	previous := lockHealthInterval
	lockHealthInterval = 20 * time.Millisecond
	t.Cleanup(func() { lockHealthInterval = previous })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg := config.Load()
	cfg.APIListenAddr = "127.0.0.1:0"
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	server := New(cfg, store.New(db, time.Second))
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx) }()

	name := database.ScopedLockName("apiexit", time.Now().String())
	release, err := db.AcquireLock(ctx, name, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var holder int64
	if err := db.QueryRowContext(ctx, "SELECT IS_USED_LOCK(?)", name).Scan(&holder); err != nil || holder == 0 {
		t.Fatalf("lock holder=%d err=%v", holder, err)
	}
	if _, err := db.ExecContext(ctx, "KILL ?", holder); err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "lock session lost") {
			t.Fatalf("Run returned %v, want a lock session error", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the API kept running after its lock session was lost")
	}
}
