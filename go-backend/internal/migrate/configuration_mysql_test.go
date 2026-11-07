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

func migrationTestConnection(t *testing.T) (context.Context, *sql.Conn) {
	t.Helper()
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	cfg := config.Load()
	if os.Getenv("MYSQL_DATABASE") == "" || !(strings.HasPrefix(cfg.MySQLDatabase, "review_") || cfg.MySQLDatabase == "nmverify_integration") {
		t.Fatal("migration tests require an explicitly named isolated review_ database or nmverify_integration")
	}
	cfg.MySQLMaxOpenConns, cfg.MySQLMaxIdleConns = 1, 1
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	for _, statement := range []string{
		"CREATE TEMPORARY TABLE schema_migrations (version BIGINT PRIMARY KEY,name VARCHAR(255) NOT NULL,applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)",
		"CREATE TEMPORARY TABLE settings (`key` VARCHAR(128) PRIMARY KEY,value TEXT NOT NULL) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci",
		"CREATE TEMPORARY TABLE group_settings (chat_id BIGINT NOT NULL,`key` VARCHAR(128) NOT NULL,value TEXT NOT NULL,PRIMARY KEY(chat_id,`key`)) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci",
	} {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, conn
}

func temporaryMigration(t *testing.T, version int64) migration {
	t.Helper()
	items, err := load()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.version == version {
			// Use the embedded DDL/DML on connection-local fixtures, including
			// any tables created by the migration itself.
			item.sql = strings.ReplaceAll(item.sql, "CREATE TABLE", "CREATE TEMPORARY TABLE")
			return item
		}
	}
	t.Fatalf("migration %d not found", version)
	return migration{}
}

func TestMySQLConfigurationMigrationPreservesByteDifferences(t *testing.T) {
	ctx, conn := migrationTestConnection(t)
	fixtures := []struct {
		key      string
		global   string
		group    string
		orphan   bool
		override bool
	}{
		{"case", "Welcome", "welcome", false, true},
		{"accent", "cafe", "café", false, true},
		{"trailing_space", "welcome", "welcome ", false, true},
		{"unicode_form", "é", "e\u0301", false, true},
		{"identical", "欢迎", "欢迎", false, false},
		{"different", "first", "second", false, true},
		{"missing_default", "", "custom", true, true},
	}
	for _, fixture := range fixtures {
		if !fixture.orphan {
			if _, err := conn.ExecContext(ctx, "INSERT INTO settings (`key`,value) VALUES (?,?)", fixture.key, fixture.global); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := conn.ExecContext(ctx, "INSERT INTO group_settings (chat_id,`key`,value) VALUES (-1,?,?)", fixture.key, fixture.group); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyPending(ctx, conn, []migration{temporaryMigration(t, 18)}); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range fixtures {
		var override bool
		var effective string
		err := conn.QueryRowContext(ctx, "SELECT g.is_override,IF(g.is_override=1,g.value,COALESCE(s.value,g.value)) FROM group_settings g LEFT JOIN settings s ON s.`key`=g.`key` WHERE g.chat_id=-1 AND g.`key`=?", fixture.key).Scan(&override, &effective)
		if err != nil || override != fixture.override || effective != fixture.group {
			t.Errorf("%s: override=%v want=%v effective value preserved=%v err=%v", fixture.key, override, fixture.override, effective == fixture.group, err)
		}
	}
}

func TestMySQLAppliedConfigurationMigrationIsNotReinterpreted(t *testing.T) {
	ctx, conn := migrationTestConnection(t)
	for _, statement := range []string{
		"ALTER TABLE group_settings ADD COLUMN is_override TINYINT NOT NULL DEFAULT 0",
		"INSERT INTO schema_migrations (version,name) VALUES (18,'018_configuration_versions.sql')",
		"INSERT INTO settings (`key`,value) VALUES ('case','Welcome'),('changed_default','new default')",
		"INSERT INTO group_settings (chat_id,`key`,value,is_override) VALUES (-1,'case','welcome',0),(-1,'changed_default','previous default',0)",
	} {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyPending(ctx, conn, []migration{temporaryMigration(t, 18)}); err != nil {
		t.Fatal(err)
	}
	var overrides, versions int
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM group_settings WHERE is_override<>0").Scan(&overrides); err != nil || overrides != 0 {
		t.Fatalf("already-applied migration reclassified historical values: count=%d err=%v", overrides, err)
	}
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations WHERE version=18").Scan(&versions); err != nil || versions != 1 {
		t.Fatalf("migration record changed: count=%d err=%v", versions, err)
	}
}
