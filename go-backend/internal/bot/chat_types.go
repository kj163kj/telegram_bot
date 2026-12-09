package bot

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"telegram-verify/go-backend/internal/telegram"
)

// chatTypeBatch bounds the getChat calls of one round.
const chatTypeBatch = 20

// chatTypeUnavailable marks a stored chat Telegram no longer shows the bot,
// so it is not asked about again.
const chatTypeUnavailable = "unavailable"

// resolveChatTypes fills in the type of stored chats saved before the type
// was kept, and removes those that are channels: the bot manages groups only,
// and older versions saved a channel when it received one of its join
// requests.
func (r *Runtime) resolveChatTypes(ctx context.Context) error {
	rows, err := r.db.QueryContext(ctx, "SELECT chat_id FROM `groups` WHERE chat_type IS NULL AND chat_id<>0 ORDER BY chat_id LIMIT ?", chatTypeBatch)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, chatID := range ids {
		var chat struct {
			Type string `json:"type"`
		}
		err := r.tg.Call(ctx, "getChat", map[string]any{"chat_id": chatID}, &chat)
		var apiErr *telegram.APIError
		switch {
		case err == nil && chat.Type == "channel":
			if err := r.forgetChannel(ctx, chatID); err != nil {
				return err
			}
			slog.Info("removed a stored channel", "chat_id", chatID)
			continue
		case err == nil && chat.Type != "":
		case errors.As(err, &apiErr) && apiErr.ErrorCode >= 400 && apiErr.ErrorCode < 500 && apiErr.ErrorCode != 429:
			chat.Type = chatTypeUnavailable
		case err != nil:
			return err
		default:
			continue
		}
		if _, err := r.db.ExecContext(ctx, "UPDATE `groups` SET chat_type=? WHERE chat_id=? AND chat_type IS NULL", chat.Type, chatID); err != nil {
			return err
		}
	}
	return nil
}

// forgetChannel removes a channel and the settings stored for it. Logs and
// other history keep their rows.
func (r *Runtime) forgetChannel(ctx context.Context, chatID int64) error {
	err := r.db.InTx(ctx, func(tx *sql.Tx) error {
		for _, query := range []string{
			"DELETE FROM group_settings WHERE chat_id=?",
			"DELETE FROM group_join_requests WHERE chat_id=?",
			"DELETE FROM group_bot_admins WHERE chat_id=?",
			"DELETE FROM `groups` WHERE chat_id=?",
		} {
			if _, err := tx.ExecContext(ctx, query, chatID); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		r.store.InvalidateGroup(chatID)
	}
	return err
}
