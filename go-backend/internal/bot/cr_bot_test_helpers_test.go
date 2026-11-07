package bot

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
)

func crBotDB(t *testing.T) (context.Context, *database.DB, config.Config) {
	t.Helper()
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires explicitly enabled isolated MySQL")
	}
	name := os.Getenv("MYSQL_DATABASE")
	if name != "nmverify_integration" && !strings.HasPrefix(name, "review_") && !strings.HasPrefix(name, "test_") {
		t.Fatal("CR regression tests require an explicit review_ or test_ MYSQL_DATABASE or nmverify_integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	return ctx, db, cfg
}

func crBotExec(t *testing.T, db *database.DB, query string, args ...any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		t.Fatal(err)
	}
}
