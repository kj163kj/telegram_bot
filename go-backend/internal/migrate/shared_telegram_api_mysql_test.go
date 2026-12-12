package migrate

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
)

// Migration 055 gives the cleanup account and the local Bot API server one
// Telegram app. It joins settings to itself, which a temporary table cannot
// do, so it runs here on the real tables of the isolated database, with the
// rows it touches saved and restored.
func TestMySQLSharedTelegramAppMigration(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	cfg := config.Load()
	if os.Getenv("MYSQL_DATABASE") == "" || !(strings.HasPrefix(cfg.MySQLDatabase, "review_") || cfg.MySQLDatabase == "nmverify_integration") {
		t.Fatal("migration tests require an explicitly named isolated review_ database or nmverify_integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	keys := []string{"local_bot_api_id", "local_bot_api_hash", "telegram_api_id", "telegram_api_hash"}
	saved := map[string]string{}
	for _, key := range keys {
		var value string
		if err := db.QueryRowContext(ctx, "SELECT value FROM settings WHERE `key`=?", key).Scan(&value); err == nil {
			saved[key] = value
		}
	}
	var accountID sql.NullInt64
	_ = db.QueryRowContext(ctx, "SELECT api_id FROM mtproto_account WHERE id=1").Scan(&accountID)
	t.Cleanup(func() {
		background := context.Background()
		for _, key := range keys {
			if value, ok := saved[key]; ok {
				db.ExecContext(background, "INSERT INTO settings (`key`,value) VALUES (?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)", key, value)
			} else {
				db.ExecContext(background, "DELETE FROM settings WHERE `key`=?", key)
			}
		}
		db.ExecContext(background, "DELETE FROM mtproto_account WHERE id=1")
		if accountID.Valid {
			db.ExecContext(background, "INSERT INTO mtproto_account (id,api_id) VALUES (1,?)", accountID.Int64)
		}
	})
	statements := splitStatements(embeddedMigrationSQL(t, 55))
	run := func(localID, localHash string, account int64) (string, string) {
		t.Helper()
		exec("DELETE FROM settings WHERE `key` IN ('local_bot_api_id','local_bot_api_hash','telegram_api_id','telegram_api_hash')")
		exec("INSERT INTO settings (`key`,value) VALUES ('local_bot_api_id',?),('local_bot_api_hash',?)", localID, localHash)
		exec("DELETE FROM mtproto_account WHERE id=1")
		if account > 0 {
			exec("INSERT INTO mtproto_account (id,api_id,api_hash) VALUES (1,?,'sealed')", account)
		}
		for _, statement := range statements {
			exec(statement)
		}
		var id, hash string
		if err := db.QueryRowContext(ctx, "SELECT (SELECT value FROM settings WHERE `key`='telegram_api_id'),(SELECT value FROM settings WHERE `key`='telegram_api_hash')").Scan(&id, &hash); err != nil {
			t.Fatal(err)
		}
		return id, hash
	}
	const hash = "0123456789abcdef0123456789abcdef"
	// The local Bot API pair wins.
	if id, got := run(" 12345 ", hash, 777); id != "12345" || got != hash {
		t.Fatalf("local pair: %q %q", id, got)
	}
	// Half a local pair is not copied; the cleanup account gives its api_id.
	if id, got := run("12345", "", 777); id != "777" || got != "" {
		t.Fatalf("cleanup account id: %q %q", id, got)
	}
	// Nothing configured anywhere: empty values.
	if id, got := run("", "", 0); id != "" || got != "" {
		t.Fatalf("nothing configured: %q %q", id, got)
	}
	// The old rows stay for the previous bot until the new one deletes them.
	var old int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM settings WHERE `key` IN ('local_bot_api_id','local_bot_api_hash')").Scan(&old); err != nil || old != 2 {
		t.Fatalf("old rows: %d %v", old, err)
	}
	// Run again on values already there: nothing is overwritten.
	exec("UPDATE settings SET value='999' WHERE `key`='telegram_api_id'")
	exec("UPDATE settings SET value='12345' WHERE `key`='local_bot_api_id'")
	exec("UPDATE settings SET value=? WHERE `key`='local_bot_api_hash'", hash)
	for _, statement := range statements {
		exec(statement)
	}
	var id string
	if err := db.QueryRowContext(ctx, "SELECT value FROM settings WHERE `key`='telegram_api_id'").Scan(&id); err != nil || id != "999" {
		t.Fatalf("rerun overwrote the api_id: %q %v", id, err)
	}
}

func embeddedMigrationSQL(t *testing.T, version int64) string {
	t.Helper()
	items, err := load()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.version == version {
			return item.sql
		}
	}
	t.Fatalf("migration %d not found", version)
	return ""
}
