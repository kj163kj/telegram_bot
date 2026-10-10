package bot

import (
	"context"
	"errors"
	"os"
	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"testing"
	"time"
)

func TestMySQLGroupMigrationRetainsPolicyAndGrants(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	r := NewRuntime(cfg, db, data)
	const oldID, newID = int64(-987101), int64(-100987101)
	for _, id := range []int64{oldID, newID} {
		for _, table := range []string{"group_settings", "keyword_rules", "group_bot_admins", "moderation_warnings", "admin_group_permissions", "questions", "member_restriction_snapshots", "verification_cooldowns", "keyword_cooldowns", "group_protection", "member_observation", "spam_filter_settings", "spam_filter_rules", "moderation_command_settings", "message_control_settings", "scheduled_restriction_tasks", "warning_events", "warning_revocations", "moderation_penalties", "moderation_reviews"} {
			if _, err := db.ExecContext(ctx, "DELETE FROM "+table+" WHERE chat_id=?", id); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, _ = db.ExecContext(ctx, "DELETE FROM group_migrations WHERE old_chat_id=?", oldID)
	if _, err := db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Old group',1) ON DUPLICATE KEY UPDATE enabled=1", oldID); err != nil {
		t.Fatal(err)
	}
	if err := data.UpdateGroupSettings(ctx, oldID, map[string]string{"notice_content": "migrated notice"}); err != nil {
		t.Fatal(err)
	}
	if err := data.SeedGroupSettings(ctx, newID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO group_bot_admins (chat_id,user_id,label,active,backend_authorized) VALUES (?,998701,'disabled',0,0)", oldID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO keyword_rules (chat_id,pattern,action,active) VALUES (?,'spam','warn',1)", oldID); err != nil {
		t.Fatal(err)
	}
	const userID = int64(998702)
	for _, query := range []string{
		"INSERT INTO moderation_warnings (chat_id,user_id,warn_count,last_reason) VALUES (?,998702,1,'before migration')",
		"INSERT INTO warning_events (event_key,chat_id,user_id,reason,warning_count,status) VALUES ('migration:warning',?,998702,'before migration',1,'done')",
		"INSERT INTO moderation_penalties (event_key,chat_id,user_id,action,reason) VALUES ('migration:warning',?,998702,'warn','before migration')",
		"INSERT INTO keyword_cooldowns (chat_id,user_id,rule_kind,rule_id,available_at,last_event_key) VALUES (?,998702,'reply',1,UTC_TIMESTAMP()+INTERVAL 1 HOUR,'migration:reply')",
	} {
		if _, err := db.ExecContext(ctx, query, oldID); err != nil {
			t.Fatal(err)
		}
	}
	_, memberRelease, err := r.lockMemberOperation(ctx, oldID, userID)
	if err != nil {
		t.Fatal(err)
	}
	migrated := make(chan error, 1)
	go func() { migrated <- r.migrateGroup(ctx, oldID, newID) }()
	select {
	case err := <-migrated:
		memberRelease()
		t.Fatalf("migration passed an active member operation: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	memberRelease()
	if err := <-migrated; err != nil {
		t.Fatal(err)
	}
	if err := r.migrateGroup(ctx, oldID, newID); err != nil {
		t.Fatal(err)
	}
	settings, err := data.GroupSettings(ctx, newID)
	if err != nil || settings["notice_content"] != "migrated notice" {
		t.Fatalf("settings=%v err=%v", settings, err)
	}
	var active, authorized int
	if err := db.QueryRowContext(ctx, "SELECT active,backend_authorized FROM group_bot_admins WHERE chat_id=? AND user_id=998701", newID).Scan(&active, &authorized); err != nil || active != 0 || authorized != 0 {
		t.Fatalf("grant changed: %d %d %v", active, authorized, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM keyword_rules WHERE chat_id=?", newID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("rules=%d err=%v", count, err)
	}
	if enabled, err := data.GroupEnabled(ctx, oldID); err != nil || enabled {
		t.Fatalf("old group enabled=%v err=%v", enabled, err)
	}
	if enabled, err := data.GroupEnabled(ctx, newID); err != nil || !enabled {
		t.Fatalf("new group enabled=%v err=%v", enabled, err)
	}
	var origin int64
	if err := db.QueryRowContext(ctx, "SELECT origin_chat_id FROM moderation_penalties WHERE chat_id=? AND user_id=?", newID, userID).Scan(&origin); err != nil || origin != oldID {
		t.Fatalf("penalty provenance=%d err=%v", origin, err)
	}
	remaining, err := r.removeSpecificWarning(actions.WithEvent(ctx, db, "migration:unwarn"), newID, userID, "migration:warning")
	if err != nil || remaining == nil || *remaining != 0 {
		t.Fatalf("warning continuity=%v err=%v", remaining, err)
	}
	if _, err := r.applyContentAction(ctx, oldID, userID, "ban", 0, "stale worker"); !errors.Is(err, errStaleMessage) {
		t.Fatalf("old worker must stop before Telegram: %v", err)
	}
}
