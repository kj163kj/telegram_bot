package bot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"telegram-verify/go-backend/internal/database"
)

var errMigrationConflict = errors.New("group migration requires manual review")

func (r *Runtime) migrateGroup(ctx context.Context, oldID, newID int64) error {
	if oldID >= 0 || newID >= 0 || oldID == newID {
		return fmt.Errorf("invalid Telegram group migration")
	}
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("migration", fmt.Sprint(oldID)), 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	// Use the same barrier as member actions, verification and scheduled permissions.
	first, second := oldID, newID
	if first > second {
		first, second = second, first
	}
	ctx, firstRelease, err := r.lockGroupOperation(ctx, first)
	if err != nil {
		return err
	}
	defer firstRelease()
	ctx, secondRelease, err := r.lockGroupOperation(ctx, second)
	if err != nil {
		return err
	}
	defer secondRelease()
	if _, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO group_migrations (old_chat_id,new_chat_id) VALUES (?,?)", oldID, newID); err != nil {
		return err
	}
	err = r.db.InTx(ctx, func(tx *sql.Tx) error {
		var status string
		var savedID int64
		if err := tx.QueryRowContext(ctx, "SELECT new_chat_id,status FROM group_migrations WHERE old_chat_id=? FOR UPDATE", oldID).Scan(&savedID, &status); err != nil {
			return err
		}
		if savedID != newID {
			return errMigrationConflict
		}
		if status == "done" {
			return nil
		}
		if status == "needs_review" {
			return errMigrationConflict
		}
		var pending int
		if err := tx.QueryRowContext(ctx, `SELECT
 (SELECT COUNT(*) FROM scheduled_restriction_states WHERE chat_id=? AND (NULLIF(active_signature,'') IS NOT NULL OR intent_json IS NOT NULL))+
 (SELECT COUNT(*) FROM verification_completions c JOIN quiz_tokens q ON q.token=c.token WHERE q.chat_id=? AND c.status NOT IN ('done','superseded'))+
 (SELECT COUNT(*) FROM warning_events WHERE chat_id=? AND status='pending' AND decision_json IS NOT NULL)+
 (SELECT COUNT(*) FROM moderation_reviews WHERE chat_id=? AND decision_status IN ('pending','needs_review'))+
 (SELECT COUNT(*) FROM action_ledger WHERE status IN ('running','unknown') AND JSON_UNQUOTE(JSON_EXTRACT(payload_json,'$.chat_id'))=?)`, oldID, oldID, oldID, oldID, fmt.Sprint(oldID)).Scan(&pending); err != nil {
			return err
		}
		if pending > 0 {
			return fmt.Errorf("%w: 旧群仍有权限恢复或验证决定待处理", errMigrationConflict)
		}
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM group_settings WHERE chat_id=? AND is_override=1", newID).Scan(&pending); err != nil {
			return err
		}
		if pending > 0 {
			return fmt.Errorf("%w: 新群已有独立配置", errMigrationConflict)
		}
		var enabled int
		if err := tx.QueryRowContext(ctx, "SELECT enabled FROM `groups` WHERE chat_id=? FOR UPDATE", oldID).Scan(&enabled); err != nil {
			return err
		}
		for _, table := range []string{"questions", "keyword_rules", "keyword_replies", "spam_filter_settings", "spam_filter_rules", "group_bot_admins", "moderation_command_settings", "message_control_settings", "scheduled_restriction_tasks", "moderation_warnings", "member_restriction_snapshots", "verification_cooldowns", "keyword_cooldowns", "member_observation", "warning_events", "warning_revocations", "moderation_penalties", "moderation_reviews"} {
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE chat_id=?", newID).Scan(&pending); err != nil {
				return err
			}
			if pending > 0 {
				return fmt.Errorf("%w: 新群的 %s 已有记录", errMigrationConflict, table)
			}
			assignment := "chat_id=?"
			if table == "warning_events" || table == "warning_revocations" || table == "moderation_penalties" || table == "moderation_reviews" {
				assignment = "origin_chat_id=COALESCE(origin_chat_id,chat_id),chat_id=?"
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET "+assignment+" WHERE chat_id=?", newID, oldID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE IGNORE deleted_cleanup_runs SET chat_id=? WHERE chat_id=?", newID, oldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM deleted_cleanup_runs WHERE chat_id=?", oldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE deleted_account_cleanups SET chat_id=? WHERE chat_id=?", newID, oldID); err != nil {
			return err
		}
		// Old message IDs cannot authorize deletion in the upgraded group.
		if _, err := tx.ExecContext(ctx, "UPDATE moderation_reviews SET decision_status='failed',decision_error='群升级后需重新取得消息证据，旧工单不能直接处罚' WHERE chat_id=? AND origin_chat_id IS NOT NULL AND source<>'appeal' AND message_id>0 AND status IN ('pending','in_progress')", newID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM group_settings WHERE chat_id=?", newID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE group_settings SET chat_id=? WHERE chat_id=?", newID, oldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO admin_group_permissions (admin_id,chat_id) SELECT admin_id,? FROM admin_group_permissions WHERE chat_id=?", newID, oldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM admin_group_permissions WHERE chat_id=?", oldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE quiz_tokens SET used=1,status='superseded' WHERE chat_id=? AND used=0", oldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM verification_current WHERE chat_id=?", oldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) SELECT ?,title,? FROM `groups` WHERE chat_id=? ON DUPLICATE KEY UPDATE enabled=VALUES(enabled)", newID, enabled, oldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE `groups` SET enabled=0 WHERE chat_id=?", oldID); err != nil {
			return err
		}
		for _, id := range []int64{oldID, newID} {
			if _, err := tx.ExecContext(ctx, "INSERT INTO configuration_versions (resource,version) VALUES (?,1) ON DUPLICATE KEY UPDATE version=version+1", fmt.Sprintf("group:%d", id)); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "UPDATE group_migrations SET status='done',last_error=NULL WHERE old_chat_id=?", oldID)
		return err
	})
	r.store.InvalidateGroup(oldID)
	r.store.InvalidateGroup(newID)
	r.keywordRuleCache.Delete(oldID)
	r.keywordRuleCache.Delete(newID)
	r.keywordReplyCache.Delete(oldID)
	r.keywordReplyCache.Delete(newID)
	r.moderationCache.Delete(oldID)
	r.moderationCache.Delete(newID)
	if errors.Is(err, errMigrationConflict) {
		if _, saveErr := r.db.ExecContext(ctx, "UPDATE `groups` SET enabled=0 WHERE chat_id IN (?,?)", oldID, newID); saveErr != nil {
			return saveErr
		}
		if _, saveErr := r.db.ExecContext(ctx, "UPDATE group_migrations SET status='needs_review',last_error=? WHERE old_chat_id=?", err.Error(), oldID); saveErr != nil {
			return saveErr
		}
		return r.createSafetyReview(ctx, fmt.Sprintf("migration:%d", oldID), oldID, 0, 0, "migration", fmt.Sprintf("群升级 %d → %d 已暂停自动处理：%v", oldID, newID, err), "")
	}
	return err
}
