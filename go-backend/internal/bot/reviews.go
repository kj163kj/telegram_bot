package bot

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"

	"telegram-verify/go-backend/internal/actions"
)

func (r *Runtime) createAIReview(ctx context.Context, message *Message, text string, result map[string]any) error {
	key := fmt.Sprintf("ai:%d:%d:%x", message.Chat.ID, message.MessageID, sha256.Sum256([]byte(text)))
	admins, err := r.reportAdmins(ctx, message.Chat.ID)
	if err != nil {
		return err
	}
	err = r.db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json,evidence_version) VALUES (?,?,?,?,?,?,?)", key, message.Chat.ID, message.From.ID, message.MessageID, truncate(text, 16000), mustJSON(result), messageEventKey(message)); err != nil {
			return err
		}
		for _, admin := range admins {
			payload := map[string]any{"chat_id": admin.ID, "text": fmt.Sprintf("AI 审核待复核\n群组：%d\n消息：%d\n用户：%d\n%s", message.Chat.ID, message.MessageID, message.From.ID, truncate(text, 2000))}
			if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO notification_outbox (event_key,chat_id,payload_json) VALUES (?,?,?)", fmt.Sprintf("%s:notice:%d", key, admin.ID), message.Chat.ID, mustJSON(payload)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return r.logAI(ctx, message, text, map[string]any{"status": "review", "model_result": result, "confidence": result["confidence"], "type_key": result["type_key"], "message_deleted": false})
}

// Destructive actions always require a fresh, unambiguous member lookup.
func (r *Runtime) mayPunish(ctx context.Context, chatID, userID int64) bool {
	member, err := r.tg.GetChatMember(ctx, chatID, userID)
	return r.punishableMember(ctx, chatID, userID, member, err)
}

// punishableMember applies the destructive-action rule to a member lookup the
// caller has just made.
func (r *Runtime) punishableMember(ctx context.Context, chatID, userID int64, member map[string]any, err error) bool {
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
