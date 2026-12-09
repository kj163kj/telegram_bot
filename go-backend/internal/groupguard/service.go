package groupguard

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/configuration"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/telegram"
)

var ErrPolicy = errors.New("current policy prohibits approval")

// ErrNotFound means there is no such group to leave.
var ErrNotFound = errors.New("group not found")

type Request struct {
	ChatID, InviterID                                                       int64
	Title, Username, InviterUsername, InviterName, EventKey, Status, Source string
}

// Register atomically advances the request generation only for a new join event.
func Register(ctx context.Context, db *database.DB, request Request) (int64, string, error) {
	release, err := db.AcquireLock(ctx, database.ScopedLockName("guard", fmt.Sprint(request.ChatID)), 5*time.Second)
	if err != nil {
		return 0, "", err
	}
	defer release()
	var version int64
	var status string
	err = db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT IGNORE INTO group_join_requests (chat_id) VALUES (?)`, request.ChatID); err != nil {
			return err
		}
		var previous string
		if err := tx.QueryRowContext(ctx, "SELECT request_version,status,COALESCE(request_event_key,'') FROM group_join_requests WHERE chat_id=? FOR UPDATE", request.ChatID).Scan(&version, &status, &previous); err != nil {
			return err
		}
		if previous == request.EventKey {
			return nil
		}
		version++
		status = request.Status
		leave := "none"
		if status == "denied" {
			leave = "pending"
		}
		if _, err := tx.ExecContext(ctx, `UPDATE group_join_requests SET request_version=?,request_event_key=?,group_title=?,group_username=?,inviter_user_id=?,inviter_username=?,inviter_display_name=?,status=?,decision_source=?,decided_by_admin_id=NULL,decided_at=CASE WHEN ?='pending' THEN NULL ELSE UTC_TIMESTAMP() END,leave_status=?,leave_error=NULL,leave_attempts=0,leave_retry_at=NULL WHERE chat_id=?`, version, request.EventKey, request.Title, request.Username, request.InviterID, request.InviterUsername, request.InviterName, status, request.Source, status, leave, request.ChatID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,username,enabled) VALUES (?,?,?,?) ON DUPLICATE KEY UPDATE title=VALUES(title),username=VALUES(username),enabled=VALUES(enabled),last_seen_at=UTC_TIMESTAMP()", request.ChatID, request.Title, request.Username, status == "approved")
		return err
	})
	return version, status, err
}

func Decide(ctx context.Context, db *database.DB, chatID, version, adminID int64, approve bool, source string) error {
	return db.InTx(ctx, func(tx *sql.Tx) error {
		var mode string
		if err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE `key`='group_guard_mode' FOR UPDATE").Scan(&mode); err != nil {
			return err
		}
		if approve && mode == "deny_all" {
			return ErrPolicy
		}
		var current int64
		var status string
		if err := tx.QueryRowContext(ctx, "SELECT request_version,status FROM group_join_requests WHERE chat_id=? FOR UPDATE", chatID).Scan(&current, &status); err != nil {
			return err
		}
		if version != current || status != "pending" {
			return configuration.ErrConflict
		}
		next, leave := "denied", "pending"
		if approve {
			next, leave = "approved", "none"
		}
		if _, err := tx.ExecContext(ctx, "UPDATE group_join_requests SET status=?,decision_source=?,decided_by_admin_id=?,decided_at=UTC_TIMESTAMP(),leave_status=?,leave_retry_at=NULL,leave_error=NULL WHERE chat_id=?", next, source, adminID, leave, chatID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE `groups` SET enabled=? WHERE chat_id=?", approve, chatID)
		return err
	})
}

func SetMode(ctx context.Context, db *database.DB, mode string, expected *int64) error {
	if mode != "allow_all" && mode != "deny_all" && mode != "super_admin_only" {
		return fmt.Errorf("invalid guard mode")
	}
	_, err := configuration.Write(ctx, db, "settings", false, expected, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE settings SET value=? WHERE `key`='group_guard_mode'", mode); err != nil {
			return err
		}
		if mode == "super_admin_only" {
			return nil
		}
		next, leave := "approved", "none"
		if mode == "deny_all" {
			next, leave = "denied", "pending"
		}
		if _, err := tx.ExecContext(ctx, "UPDATE `groups` g JOIN group_join_requests r ON r.chat_id=g.chat_id SET g.enabled=? WHERE r.status='pending'", mode == "allow_all"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE group_join_requests SET status=?,decision_source=?,decided_at=UTC_TIMESTAMP(),leave_status=?,leave_retry_at=NULL WHERE status='pending'", next, mode, leave)
		return err
	})
	return err
}

// Leave makes the bot leave an approved group on an administrator's request.
// The group's approval is withdrawn and its features stop at once; the bot's
// leave task (RecoverLeave) then leaves the chat, retrying until Telegram
// confirms. Adding the bot back needs approval again, as for a new group. A
// new request generation keeps the leave apart from any earlier one.
func Leave(ctx context.Context, db *database.DB, chatID, adminID int64) error {
	release, err := db.AcquireLock(ctx, database.ScopedLockName("guard", fmt.Sprint(chatID)), 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	return db.InTx(ctx, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM `groups` WHERE chat_id=? FOR UPDATE", chatID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 || chatID == 0 {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `INSERT IGNORE INTO group_join_requests (chat_id) VALUES (?)`, chatID); err != nil {
			return err
		}
		var status, leave string
		if err := tx.QueryRowContext(ctx, "SELECT status,leave_status FROM group_join_requests WHERE chat_id=? FOR UPDATE", chatID).Scan(&status, &leave); err != nil {
			return err
		}
		if status == "denied" && (leave == "pending" || leave == "done") {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE group_join_requests SET request_version=request_version+1,request_event_key=NULL,status='denied',decision_source='admin_leave',decided_by_admin_id=?,decided_at=UTC_TIMESTAMP(),leave_status='pending',leave_error=NULL,leave_attempts=0,leave_retry_at=NULL WHERE chat_id=?", adminID, chatID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE `groups` SET enabled=0 WHERE chat_id=?", chatID)
		return err
	})
}

// RecoverLeave checks membership before retrying a possibly completed external call.
func RecoverLeave(ctx context.Context, db *database.DB, tg *telegram.Client, chatID int64) error {
	release, err := db.AcquireLock(ctx, database.ScopedLockName("guard", fmt.Sprint(chatID)), 0)
	if errors.Is(err, database.ErrLockUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	var status, leave string
	var version int64
	if err := db.QueryRowContext(ctx, "SELECT status,leave_status,request_version FROM group_join_requests WHERE chat_id=?", chatID).Scan(&status, &leave, &version); err != nil {
		return err
	}
	if status != "denied" || leave != "pending" {
		return nil
	}
	me, err := tg.GetMe(ctx)
	if err == nil {
		member, lookupErr := tg.GetChatMember(ctx, chatID, telegram.Int64(me["id"]))
		err = lookupErr
		if err == nil {
			if member["status"] == "left" || member["status"] == "kicked" {
				_, err = db.ExecContext(ctx, "UPDATE group_join_requests SET leave_status='done',leave_error=NULL,leave_retry_at=NULL WHERE chat_id=? AND request_version=?", chatID, version)
				return err
			}
			err = tg.Call(actions.WithEvent(ctx, db, fmt.Sprintf("guard-leave:%d:%d", chatID, version)), "leaveChat", map[string]any{"chat_id": chatID}, nil)
		}
	}
	state := "done"
	var reason any
	var retry any
	if err != nil {
		state = "pending"
		reason = err.Error()
		delay := 30 * time.Second
		var apiErr *telegram.APIError
		if errors.Is(err, actions.ErrUnknown) {
			state = "needs_review"
		}
		if errors.As(err, &apiErr) {
			if apiErr.RetryAfter > 0 {
				delay = apiErr.RetryAfter + time.Second
			} else if apiErr.ErrorCode >= 400 && apiErr.ErrorCode < 500 {
				state = "failed"
			}
		}
		retry = time.Now().UTC().Add(delay)
	}
	_, saveErr := db.ExecContext(ctx, "UPDATE group_join_requests SET leave_status=?,leave_error=?,leave_retry_at=?,leave_attempts=leave_attempts+1 WHERE chat_id=? AND request_version=?", state, reason, retry, chatID, version)
	return saveErr
}
