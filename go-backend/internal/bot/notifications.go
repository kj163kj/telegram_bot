package bot

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/telegram"
)

func (r *Runtime) processNotifications(ctx context.Context) error {
	ctx, cancelBatch := context.WithTimeout(ctx, 30*time.Second)
	defer cancelBatch()
	items, err := r.queryMaps(ctx, "SELECT event_key FROM notification_outbox WHERE status='pending' AND (retry_at IS NULL OR retry_at<=UTC_TIMESTAMP()) ORDER BY created_at LIMIT 25")
	if err != nil {
		return err
	}
	for _, item := range items {
		if ctx.Err() != nil {
			break
		}
		itemCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		err := r.deliverNotification(itemCtx, stringValue(item["event_key"]))
		cancel()
		if err != nil {
			slog.Warn("notification delivery failed", "event_key", item["event_key"], "error", err)
		}
	}
	return nil
}

// noticeLifetime is how long a notice stays while the global self delete
// (自删功能) is off. Notices to administrators have no limit (nil): they are
// there to be read and acted on. A schedule's announcement in the group and
// a ticket's result for its reporter go after 30 seconds.
func noticeLifetime(key string) *time.Duration {
	if !strings.HasPrefix(key, "schedule:") && !strings.HasPrefix(key, "review:") {
		return nil
	}
	lifetime := 30 * time.Second
	return &lifetime
}

func (r *Runtime) deliverNotification(ctx context.Context, key string) error {
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("notice", key), 0)
	if errors.Is(err, database.ErrLockUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	var raw []byte
	var state string
	if err := r.db.QueryRowContext(ctx, "SELECT payload_json,status FROM notification_outbox WHERE event_key=?", key).Scan(&raw, &state); err != nil {
		return err
	}
	if state != "pending" {
		return nil
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		_, saveErr := r.db.ExecContext(ctx, "UPDATE notification_outbox SET status='failed',last_error=?,attempts=attempts+1 WHERE event_key=?", "invalid notification payload: "+err.Error(), key)
		return saveErr
	}
	var message map[string]any
	err = r.tg.Call(actions.WithEvent(ctx, r.db, "notice:"+key), "sendMessage", payload, &message)
	if err != nil {
		status := "pending"
		delay := 30
		var apiErr *telegram.APIError
		if errors.Is(err, actions.ErrUnknown) {
			status = "needs_review"
		}
		if errors.As(err, &apiErr) {
			if apiErr.RetryAfter > 0 {
				delay = int(apiErr.RetryAfter.Seconds()) + 1
			} else if apiErr.ErrorCode >= 400 && apiErr.ErrorCode < 500 {
				status = "failed"
			}
		}
		_, saveErr := r.db.ExecContext(ctx, "UPDATE notification_outbox SET status=?,last_error=?,attempts=attempts+1,retry_at=UTC_TIMESTAMP()+INTERVAL ? SECOND WHERE event_key=?", status, err.Error(), delay, key)
		return saveErr
	}
	if err := r.enqueueBotMessage(ctx, telegram.Int64(payload["chat_id"]), telegram.Int64(message["message_id"]), noticeLifetime(key)); err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, "UPDATE notification_outbox SET status='done',last_error=NULL,retry_at=NULL WHERE event_key=?", key)
	return err
}
