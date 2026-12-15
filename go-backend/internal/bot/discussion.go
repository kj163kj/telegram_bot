package bot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"telegram-verify/go-backend/internal/discussion"
	"telegram-verify/go-backend/internal/telegram"
)

// Never edit an existing keyboard. Service messages, albums and edits are
// excluded so an edit cannot trigger another edit or touch an older post.
func canAddPostButtons(m *Message) bool {
	if m.Chat.Type != "channel" || m.Chat.ID >= 0 || m.MessageID <= 0 || m.Date <= 0 || m.EditDate != 0 || m.MediaGroupID != "" || rawPresent(m.ReplyMarkup) {
		return false
	}
	return m.Content() != "" || messageWeightType(m) != "text" || rawPresent(m.Poll) ||
		rawPresent(m.Location) || rawPresent(m.Venue) || rawPresent(m.Contact)
}

// Both timestamps have second precision. Skip the whole save second rather
// than risk applying new settings to an older post delivered late.
const postedAfterSave = "TIMESTAMPDIFF(SECOND,'1970-01-01',d.updated_at) < ?"

func (r *Runtime) handleChannelPost(ctx context.Context, m *Message) error {
	if !canAddPostButtons(m) {
		return nil
	}
	// Avoid a getChat for every post in channels with no automation.
	var configured bool
	if err := r.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM discussion_settings d WHERE channel_id=? AND enabled=1 AND buttons_enabled=1 AND "+postedAfterSave+")", m.Chat.ID, m.Date).Scan(&configured); err != nil || !configured {
		return err
	}
	channel, err := r.tg.GetChat(ctx, m.Chat.ID)
	if err != nil {
		return err
	}
	groupID := telegram.Int64(channel["linked_chat_id"])
	if channel["type"] != "channel" || groupID >= 0 {
		return nil
	}
	ctx, release, err := r.lockGroupOperation(ctx, groupID)
	if err != nil {
		return err
	}
	defer release()

	// Match the live pair and ignore updates queued before these settings.
	var settings discussion.Settings
	var buttons []byte
	err = r.db.QueryRowContext(ctx, "SELECT d.button_columns,d.buttons FROM discussion_settings d JOIN `groups` g ON g.chat_id=d.chat_id "+
		"WHERE d.chat_id=? AND d.channel_id=? AND g.enabled=1 AND d.enabled=1 AND d.buttons_enabled=1 AND "+postedAfterSave,
		groupID, m.Chat.ID, m.Date).Scan(&settings.Columns, &buttons)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	settings.ButtonsEnabled = true
	if err := json.Unmarshal(buttons, &settings.Buttons); err != nil {
		return err
	}
	if err := settings.Validate(); err != nil {
		return err
	}
	return r.call(ctx, "editMessageReplyMarkup", map[string]any{
		"chat_id": m.Chat.ID, "message_id": m.MessageID,
		"reply_markup": map[string]any{"inline_keyboard": settings.Keyboard()},
	})
}

func (r *Runtime) handleDiscussionForward(ctx context.Context, m *Message) error {
	if m.EditDate != 0 || m.MessageID <= 0 || m.Date <= 0 || m.SenderChat == nil || m.SenderChat.Type != "channel" || m.SenderChat.ID >= 0 {
		return nil
	}
	// A delayed automatic forward may be newer than its channel original.
	published := m.Date
	if rawPresent(m.ForwardOrigin) {
		var origin struct {
			Date int64 `json:"date"`
		}
		if err := json.Unmarshal(m.ForwardOrigin, &origin); err != nil || origin.Date <= 0 {
			return nil
		}
		published = min(published, origin.Date)
	}
	// Telegram pins the automatic forward itself. Only undo this specific
	// pin when opted out, leaving other pins and the discussion root intact.
	var unpin bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM discussion_settings d JOIN `groups` g ON g.chat_id=d.chat_id "+
		"WHERE d.chat_id=? AND d.channel_id=? AND g.enabled=1 AND d.enabled=1 AND d.auto_pin=0 AND "+postedAfterSave+")",
		m.Chat.ID, m.SenderChat.ID, published).Scan(&unpin)
	if err != nil || !unpin {
		return err
	}
	group, err := r.tg.GetChat(ctx, m.Chat.ID)
	if err != nil || telegram.Int64(group["linked_chat_id"]) != m.SenderChat.ID {
		return err
	}
	return r.call(ctx, "unpinChatMessage", map[string]any{"chat_id": m.Chat.ID, "message_id": m.MessageID})
}
