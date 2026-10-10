package bot

import (
	"context"
	"database/sql"
	"fmt"
	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/database"
	"time"
)

func (r *Runtime) claimReplyCooldown(ctx context.Context, m *Message, id int64, seconds int) (bool, func(), error) {
	noop := func() {}
	if seconds <= 0 {
		return true, noop, nil
	}
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("reply", fmt.Sprintf("%d:%d:%d", m.Chat.ID, m.From.ID, id)), 5*time.Second)
	if err != nil {
		return false, noop, err
	}
	var at time.Time
	var event string
	err = r.db.QueryRowContext(ctx, "SELECT available_at,last_event_key FROM keyword_cooldowns WHERE chat_id=? AND user_id=? AND rule_kind='reply' AND rule_id=?", m.Chat.ID, m.From.ID, id).Scan(&at, &event)
	if err != nil && err != sql.ErrNoRows {
		release()
		return false, noop, err
	}
	if err == nil && at.After(time.Now()) && event != actions.Event(ctx) {
		release()
		return false, noop, nil
	}
	_, err = r.db.ExecContext(ctx, "INSERT INTO keyword_cooldowns (chat_id,user_id,rule_kind,rule_id,available_at,last_event_key) VALUES (?,?, 'reply',?,UTC_TIMESTAMP()+INTERVAL ? SECOND,?) ON DUPLICATE KEY UPDATE available_at=IF(last_event_key=VALUES(last_event_key),available_at,VALUES(available_at)),last_event_key=VALUES(last_event_key)", m.Chat.ID, m.From.ID, id, seconds, actions.Event(ctx))
	if err != nil {
		release()
		return false, noop, err
	}
	return true, release, nil
}
