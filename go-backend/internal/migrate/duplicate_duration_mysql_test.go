package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	mysql "github.com/go-sql-driver/mysql"
	"telegram-verify/go-backend/internal/config"
)

func TestMySQLDuplicateDurationPreservesOverrides(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	cfg := config.Load()
	dsn := mysql.NewConfig()
	dsn.User, dsn.Passwd, dsn.Net = cfg.MySQLUser, cfg.MySQLPassword, "tcp"
	dsn.Addr = fmt.Sprintf("%s:%d", cfg.MySQLHost, cfg.MySQLPort)
	server, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	name := fmt.Sprintf("nmverify_duration_test_%d", time.Now().UnixNano())
	if _, err := server.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := server.Exec("DROP DATABASE " + name); err != nil {
			t.Error(err)
		}
	}()
	dsn.DBName = name
	db, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Exec("CREATE TABLE schema_migrations (version BIGINT PRIMARY KEY,name VARCHAR(255))"); err != nil {
		t.Fatal(err)
	}
	items, err := load()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.version < 34 {
			if err := apply(ctx, db, item); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, statement := range []string{
		"UPDATE settings SET value='23' WHERE `key`='observation_mute_minutes'",
		"INSERT INTO group_settings (chat_id,`key`,value,is_override) VALUES (-1,'observation_mute_minutes','7',1),(-2,'observation_mute_minutes','88',0)",
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := Run(ctx, db); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		chatID   int64
		value    string
		override int
	}{{-1, "7", 1}, {-2, "23", 0}} {
		var value string
		var override int
		err := db.QueryRow("SELECT IF(g.is_override=1,g.value,s.value),g.is_override FROM group_settings g JOIN settings s ON s.`key`=g.`key` WHERE g.chat_id=? AND g.`key`='duplicate_ad_mute_minutes'", fixture.chatID).Scan(&value, &override)
		if err != nil || value != fixture.value || override != fixture.override {
			t.Fatalf("chat=%d value=%s override=%d err=%v", fixture.chatID, value, override, err)
		}
	}
	if _, err := db.Exec("UPDATE group_settings SET value='11' WHERE chat_id=-1 AND `key`='duplicate_ad_mute_minutes'"); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, db); err != nil {
		t.Fatal(err)
	}
	var value string
	if err := db.QueryRow("SELECT value FROM group_settings WHERE chat_id=-1 AND `key`='duplicate_ad_mute_minutes'").Scan(&value); err != nil || value != "11" {
		t.Fatalf("migration reapplied: value=%s err=%v", value, err)
	}
}
