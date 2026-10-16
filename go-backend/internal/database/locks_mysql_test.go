package database

import (
	"context"
	"os"
	"sync"
	"telegram-verify/go-backend/internal/config"
	"testing"
	"time"
)

func TestMySQLLockContentionDoesNotConsumeQueryPool(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := config.Load()
	cfg.MySQLMaxOpenConns = 2
	cfg.MySQLMaxIdleConns = 2
	db, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	release, err := db.AcquireLock(ctx, "audit_pool_test", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if done, err := db.AcquireLock(ctx, "audit_pool_test", 100*time.Millisecond); err == nil {
				done()
				t.Error("local lock entered twice")
			}
		}()
	}
	second, err := db.AcquireLock(ctx, "audit_pool_nested", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer second()
	var one int
	if err := db.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("query starved: %v", err)
	}
	wg.Wait()
	if db.Stats().InUse != 1 {
		t.Fatalf("locks consumed %d connections", db.Stats().InUse)
	}
}
