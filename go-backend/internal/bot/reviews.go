package bot

import (
	"context"
	"crypto/sha256"
	"fmt"

	"telegram-verify/go-backend/internal/actions"
)

func (r *Runtime) createAIReview(ctx context.Context, message *Message, text string, result map[string]any) error {
	key := fmt.Sprintf("ai:%d:%d:%x", message.Chat.ID, message.MessageID, sha256.Sum256([]byte(text)))
	inserted, err := r.db.ExecContext(ctx, `INSERT IGNORE INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json) VALUES (?,?,?,?,?,?)`, key, message.Chat.ID, message.From.ID, message.MessageID, truncate(text, 16000), mustJSON(result))
	if err != nil {
		return err
	}
	_ = r.logAI(ctx, message, text, map[string]any{"status": "review", "model_result": result, "message_deleted": false})
	changed, _ := inserted.RowsAffected()
	if changed == 0 {
		return nil
	}
	rows, err := r.db.QueryContext(ctx, "SELECT user_id FROM group_bot_admins WHERE chat_id=? AND active=1 AND notify_enabled=1", message.Chat.ID)
	if err != nil {
		return err
	}
	var recipients []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		recipients = append(recipients, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range recipients {
		_, _ = r.send(ctx, id, fmt.Sprintf("AI 审核待复核\n群组：%d\n消息：%d\n用户：%d\n%s", message.Chat.ID, message.MessageID, message.From.ID, truncate(text, 2000)), nil)
	}
	return nil
}

// Destructive actions always require a fresh, unambiguous member lookup.
func (r *Runtime) mayPunish(ctx context.Context, chatID, userID int64) bool {
	member, err := r.tg.GetChatMember(ctx, chatID, userID)
	if err != nil {
		return false
	}
	switch stringValue(member["status"]) {
	case "member", "restricted", "left":
		return true
	case "kicked":
		var count int
		err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM action_ledger WHERE event_key=? AND method='banChatMember' AND status IN ('succeeded','unknown','running') AND JSON_UNQUOTE(JSON_EXTRACT(payload_json,'$.chat_id'))=? AND JSON_UNQUOTE(JSON_EXTRACT(payload_json,'$.user_id'))=?`, actions.Event(ctx), fmt.Sprint(chatID), fmt.Sprint(userID)).Scan(&count)
		return err == nil && count > 0
	default:
		return false
	}
}
