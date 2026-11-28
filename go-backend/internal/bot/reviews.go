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
	err := r.db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json,evidence_version) VALUES (?,?,?,?,?,?,?)", key, message.Chat.ID, message.From.ID, message.MessageID, truncate(text, 16000), mustJSON(result), messageEventKey(message)); err != nil {
			return err
		}
		rows, err := queryTxMaps(ctx, tx, "SELECT * FROM moderation_reviews WHERE event_key=?", key)
		if err != nil || len(rows) != 1 {
			return err
		}
		body := fmt.Sprintf("原因：%s\nAI 结论：%s\n用户：%d\n\n%s", reviewReasonLabel(stringValue(result["review_reason"])), aiVerdictLabel(result), message.From.ID, text)
		return r.queueReviewNotice(ctx, txExec(tx), rows[0], key+":notice", "AI 审核待复核", body)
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

// Why an AI result needs a person. Stored as result_json.review_reason so the
// review queue can tell an AI judgement apart from a protected sender.
const (
	reviewUncertain       = "uncertain"
	reviewLowConfidence   = "low_confidence"
	reviewUnknownType     = "unknown_type"
	reviewInvalidResult   = "invalid_result"
	reviewPolicyChanged   = "policy_changed"
	reviewProtectedSender = "protected_sender"
)

func reviewReasonLabel(reason string) string {
	switch reason {
	case reviewUncertain:
		return "AI 无法确定是否违规"
	case reviewLowConfidence:
		return "AI 判定违规但置信度低于 90%"
	case reviewUnknownType:
		return "AI 返回了未配置的违规类型"
	case reviewInvalidResult:
		return "AI 返回的结果格式无效"
	case reviewPolicyChanged:
		return "审核期间规则已变化"
	case reviewProtectedSender:
		return "AI 判定违规，但发送者是管理员或权限无法确认，未自动处罚"
	default:
		return "需要人工确认"
	}
}

// Names of the built-in AI risk types (go-backend/internal/api admin_management.go).
var builtInTypeLabels = map[string]string{"aff": "AFF", "ad": "广告", "csam": "儿童色情", "fraud": "诈骗", "money_laundering": "洗钱", "lottery": "博彩", "gambling": "赌博"}

func aiVerdictLabel(result map[string]any) string {
	status := map[string]string{"violation": "违规", "uncertain": "不确定", "clean": "正常"}[stringValue(result["status"])]
	if match, ok := result["match"].(bool); ok {
		status = map[bool]string{true: "命中规则", false: "未命中规则"}[match]
	}
	label := firstNonEmpty(status, "未知")
	if typeKey := stringValue(result["type_key"]); typeKey != "" {
		label += " · " + firstNonEmpty(stringValue(result["type_label"]), builtInTypeLabels[typeKey], typeKey)
	}
	if confidence, ok := result["confidence"].(float64); ok {
		label += fmt.Sprintf(" · 置信度 %.0f%%", confidence*100)
	}
	return label
}
