package database

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/config"
)

func bootstrapTestDB(t *testing.T) (*DB, context.Context) {
	t.Helper()
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	cfg := config.Load()
	if os.Getenv("MYSQL_DATABASE") == "" || !(strings.HasPrefix(cfg.MySQLDatabase, "review_") || cfg.MySQLDatabase == "nmverify_integration") {
		t.Fatal("bootstrap tests require an explicitly named isolated review_ database or nmverify_integration")
	}
	cfg.MySQLMaxOpenConns, cfg.MySQLMaxIdleConns = 1, 1
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	db, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// All application table names are shadowed on the sole connection.
	// Closing it discards the fixtures without touching persistent rows.
	for _, statement := range []string{
		"CREATE TEMPORARY TABLE settings (`key` VARCHAR(128) PRIMARY KEY,value TEXT NOT NULL) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci",
		"CREATE TEMPORARY TABLE `groups` (chat_id BIGINT PRIMARY KEY,title TEXT,enabled TINYINT)",
		"CREATE TEMPORARY TABLE group_settings (chat_id BIGINT,`key` VARCHAR(128),value TEXT NOT NULL,PRIMARY KEY(chat_id,`key`))",
		"CREATE TEMPORARY TABLE admins (id BIGINT PRIMARY KEY AUTO_INCREMENT,username VARCHAR(255) UNIQUE NOT NULL,password_hash TEXT NOT NULL,role VARCHAR(32),display_name VARCHAR(255),active TINYINT,first_login_completed TINYINT) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci",
		"CREATE TEMPORARY TABLE admin_logs (id BIGINT PRIMARY KEY AUTO_INCREMENT,category VARCHAR(32),event_type VARCHAR(64),action VARCHAR(64),result VARCHAR(64),details_json TEXT)",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	return db, ctx
}

func TestMySQLControlledLegacyAdminRecovery(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	const password = "replacement-test-password-9876"
	legacyHash, err := auth.HashPassword("123456")
	if err != nil {
		t.Fatal(err)
	}
	strongHash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name             string
		legacy           bool
		legacyActive     int
		otherUsername    string
		otherActive      int
		optIn            string
		password         string
		wantErr          bool
		wantRecovery     bool
		auditUnavailable bool
	}{
		{name: "empty database"},
		{name: "legacy requires explicit opt in", legacy: true, legacyActive: 1, wantErr: true},
		{name: "replace sole active legacy", legacy: true, legacyActive: 1, optIn: "1", wantRecovery: true},
		{name: "recover previously disabled legacy", legacy: true, optIn: "1", wantRecovery: true},
		{name: "preserve existing active administrator", legacy: true, legacyActive: 1, otherUsername: "replacement", otherActive: 1},
		{name: "reject recovery with usable administrator", legacy: true, legacyActive: 1, otherUsername: "owner", otherActive: 1, optIn: "1", wantErr: true},
		{name: "do not reactivate existing replacement", legacy: true, legacyActive: 1, otherUsername: "replacement", optIn: "1", wantErr: true},
		{name: "reject case equivalent replacement name", legacy: true, legacyActive: 1, otherUsername: "Replacement", optIn: "1", wantErr: true},
		{name: "do not unlock ordinary disabled administrator", otherUsername: "replacement"},
		{name: "recovery cannot unlock ordinary disabled administrator", otherUsername: "admin", optIn: "1", wantErr: true},
		{name: "reject weak replacement password", legacy: true, legacyActive: 1, optIn: "1", password: "short", wantErr: true},
		{name: "rollback if audit cannot be recorded", legacy: true, legacyActive: 1, optIn: "1", auditUnavailable: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NMVERIFY_RECOVER_LEGACY_ADMIN", tc.optIn)
			db, ctx := bootstrapTestDB(t)
			insert := func(username, hash string, active int) {
				t.Helper()
				_, err := db.ExecContext(ctx, "INSERT INTO admins (username,password_hash,role,active,first_login_completed) VALUES (?,?,'super_admin',?,1)", username, hash, active)
				if err != nil {
					t.Fatal(err)
				}
			}
			before := 0
			if tc.legacy {
				insert("admin", legacyHash, tc.legacyActive)
				before++
			}
			if tc.otherUsername != "" {
				insert(tc.otherUsername, strongHash, tc.otherActive)
				before++
			}
			if tc.auditUnavailable {
				if _, err := db.ExecContext(ctx, "ALTER TABLE admin_logs DROP COLUMN details_json"); err != nil {
					t.Fatal(err)
				}
			}
			cfg := config.Config{InitialAdminUsername: "replacement", InitialAdminPassword: password}
			if tc.password != "" {
				cfg.InitialAdminPassword = tc.password
			}
			err := Bootstrap(ctx, db, cfg)
			if (err != nil) != tc.wantErr {
				t.Fatalf("bootstrap error=%v, want error=%v", err, tc.wantErr)
			}
			var total int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admins").Scan(&total); err != nil {
				t.Fatal(err)
			}
			wantTotal := before
			if !tc.wantErr && (before == 0 || tc.wantRecovery) {
				wantTotal++
			}
			if total != wantTotal {
				t.Fatalf("administrator count=%d, want %d", total, wantTotal)
			}
			if tc.legacy {
				var active int
				var hash string
				if err := db.QueryRowContext(ctx, "SELECT active,password_hash FROM admins WHERE username='admin'").Scan(&active, &hash); err != nil {
					t.Fatal(err)
				}
				wantActive := 0
				if tc.wantErr {
					wantActive = tc.legacyActive
				}
				if active != wantActive || hash != legacyHash {
					t.Fatal("legacy account was changed outside the committed recovery")
				}
			}
			if tc.otherUsername != "" {
				var active int
				var hash string
				if err := db.QueryRowContext(ctx, "SELECT active,password_hash FROM admins WHERE username=?", tc.otherUsername).Scan(&active, &hash); err != nil {
					t.Fatal(err)
				}
				if active != tc.otherActive || hash != strongHash {
					t.Fatal("bootstrap overwrote or unlocked an existing account")
				}
			}
			if tc.wantRecovery {
				var active, audits int
				var hash, marker string
				if err := db.QueryRowContext(ctx, "SELECT active,password_hash FROM admins WHERE username='replacement'").Scan(&active, &hash); err != nil {
					t.Fatal(err)
				}
				if active != 1 || !auth.VerifyPassword(password, hash) {
					t.Fatal("replacement credentials were not created")
				}
				if err := db.QueryRowContext(ctx, "SELECT value FROM settings WHERE `key`='legacy_admin_recovery_completed'").Scan(&marker); err != nil || marker != "1" {
					t.Fatalf("recovery marker=%q err=%v", marker, err)
				}
				if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_logs WHERE event_type='legacy_admin_recovery'").Scan(&audits); err != nil || audits != 1 {
					t.Fatalf("recovery audits=%d err=%v", audits, err)
				}
				// A lingering opt-in and changed environment password must not
				// replace credentials or undo a subsequent authorization change.
				cfg.InitialAdminPassword = "changed-environment-password-9876"
				if err := Bootstrap(ctx, db, cfg); err != nil {
					t.Fatal(err)
				}
				var unchanged string
				if err := db.QueryRowContext(ctx, "SELECT password_hash FROM admins WHERE username='replacement'").Scan(&unchanged); err != nil || unchanged != hash {
					t.Fatal("restart replaced the existing password")
				}
				for _, statement := range []string{
					"UPDATE admins SET active=0 WHERE username='replacement'",
					"DELETE FROM admins WHERE username='replacement'",
					"DELETE FROM admins",
				} {
					if _, err := db.ExecContext(ctx, statement); err != nil {
						t.Fatal(err)
					}
					if err := Bootstrap(ctx, db, cfg); err == nil {
						t.Fatal("consumed recovery authorization was reused")
					}
					var active int
					if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admins WHERE active=1").Scan(&active); err != nil || active != 0 {
						t.Fatal("restart silently restored administrator access")
					}
				}
				t.Setenv("NMVERIFY_RECOVER_LEGACY_ADMIN", "")
				if err := Bootstrap(ctx, db, cfg); err == nil {
					t.Fatal("emptying the admin table reused consumed bootstrap credentials")
				}
				if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_logs WHERE event_type='legacy_admin_recovery'").Scan(&audits); err != nil || audits != 1 {
					t.Fatal("restart repeated the recovery audit")
				}
			}
		})
	}
}
