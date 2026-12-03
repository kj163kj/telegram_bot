package database

import (
	"context"
	"os"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
)

// Losing the MySQL session that holds named locks (a MySQL restart, a killed
// connection) is reported to the watcher, which services use to exit, even
// while no lock operation runs on it.
func TestMySQLLostLockSessionIsReported(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := Open(ctx, config.Load())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	watch := db.WatchLockHealth(ctx, 20*time.Millisecond)
	name := ScopedLockName("lockwatch", time.Now().String())
	release, err := db.AcquireLock(ctx, name, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var holder int64
	if err := db.QueryRowContext(ctx, "SELECT IS_USED_LOCK(?)", name).Scan(&holder); err != nil || holder == 0 {
		t.Fatalf("lock holder=%d err=%v", holder, err)
	}
	select {
	case err := <-watch:
		t.Fatalf("healthy session reported as failed: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := db.ExecContext(ctx, "KILL ?", holder); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-watch:
		if err == nil || db.LockHealth() == nil {
			t.Fatalf("watch err=%v health=%v", err, db.LockHealth())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a lost lock session was not reported")
	}
	release()
	if _, err := db.AcquireLock(ctx, name, 0); err == nil {
		t.Fatal("locks must fail closed after the session was lost")
	}
}
