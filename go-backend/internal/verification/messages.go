package verification

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"telegram-verify/go-backend/internal/database"
)

// RecordMessage persists both the Telegram result and its expiry cleanup in one
// transaction. Replacements are deleted even when the private chat target changes.
// Callers hold the member lock; late results for a finished request are removed.
func RecordMessage(ctx context.Context, db *database.DB, token, scope string, chatID, messageID int64) error {
	if messageID <= 0 || chatID == 0 || (scope != "group" && scope != "private") {
		return fmt.Errorf("invalid verification message")
	}
	return db.InTx(ctx, func(tx *sql.Tx) error {
		var groupID, privateID, oldGroup, oldPrivate int64
		var expires time.Time
		var ended bool
		err := tx.QueryRowContext(ctx, `SELECT chat_id,COALESCE(NULLIF(tg_user_chat_id,0),user_id),COALESCE(group_message_id,0),COALESCE(private_message_id,0),expires_at,(used=1 OR expires_at<=UTC_TIMESTAMP()) FROM quiz_tokens WHERE token=? FOR UPDATE`, token).Scan(&groupID, &privateID, &oldGroup, &oldPrivate, &expires, &ended)
		if err != nil {
			return err
		}
		oldChat, oldMessage := groupID, oldGroup
		query := "UPDATE quiz_tokens SET group_message_id=?,messages_cleanup_queued=0 WHERE token=?"
		args := []any{messageID, token}
		if scope == "private" {
			oldChat, oldMessage = privateID, oldPrivate
			query = "UPDATE quiz_tokens SET private_message_id=?,tg_user_chat_id=?,messages_cleanup_queued=0 WHERE token=?"
			args = []any{messageID, chatID, token}
		} else if chatID != groupID {
			return fmt.Errorf("verification group does not match")
		}
		if oldMessage > 0 && (oldChat != chatID || oldMessage != messageID) {
			if err := queueMessageDelete(ctx, tx, oldChat, oldMessage, time.Time{}); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
		if ended {
			expires = time.Time{}
		}
		return queueMessageDelete(ctx, tx, chatID, messageID, expires)
	})
}

// QueueMessageCleanup is independent of approval, penalties and result notices.
// The marker and queue rows commit together, so periodic recovery cannot lose a
// cleanup or recreate a successfully deleted message on every task tick.
func QueueMessageCleanup(ctx context.Context, db *database.DB, token string) error {
	return db.InTx(ctx, func(tx *sql.Tx) error {
		var chatID, privateID, groupMessage, privateMessage int64
		var ended, queued bool
		err := tx.QueryRowContext(ctx, `SELECT chat_id,COALESCE(NULLIF(tg_user_chat_id,0),user_id),COALESCE(group_message_id,0),COALESCE(private_message_id,0),(used=1 OR expires_at<=UTC_TIMESTAMP()),messages_cleanup_queued FROM quiz_tokens WHERE token=? FOR UPDATE`, token).Scan(&chatID, &privateID, &groupMessage, &privateMessage, &ended, &queued)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if !ended || queued {
			return nil
		}
		// Before lifecycle tracking existed, completion already persisted cleanup
		// before sending result notices. A recorded notice attempt proves that
		// cleanup was queued, even if a later private notice failed permanently.
		// Keep any existing delete task, but do not recreate a task already drained.
		var previouslyQueued bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM verification_completions c WHERE c.token=? AND (c.status='done' OR EXISTS (SELECT 1 FROM action_ledger a WHERE a.event_key=CONCAT('verify:',c.token,':completion') AND a.method='sendMessage')))`, token).Scan(&previouslyQueued); err != nil {
			return err
		}
		targets := [][2]int64{{chatID, groupMessage}, {privateID, privateMessage}}
		if previouslyQueued {
			targets = nil
		}
		for _, target := range targets {
			if target[1] > 0 {
				if err := queueMessageDelete(ctx, tx, target[0], target[1], time.Time{}); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE quiz_tokens SET messages_cleanup_queued=1 WHERE token=?", token)
		return err
	})
}

func queueMessageDelete(ctx context.Context, tx *sql.Tx, chatID, messageID int64, at time.Time) error {
	// Use the database clock for immediate cleanup; DATETIME rounding and clock
	// differences must not push a due-now message into the future.
	var deadline any
	if !at.IsZero() {
		deadline = at
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO bot_message_delete_queue (chat_id,message_id,delete_at) VALUES (?,?,COALESCE(?,UTC_TIMESTAMP())) ON DUPLICATE KEY UPDATE delete_at=LEAST(delete_at,VALUES(delete_at))`, chatID, messageID, deadline)
	return err
}
