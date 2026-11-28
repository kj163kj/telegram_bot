package bot

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/telegram"
)

func (r *Runtime) recordPenalty(ctx context.Context, chatID, userID int64, action, reason string) error {
	if action == "" || action == "none" || actions.Event(ctx) == "" {
		return nil
	}
	_, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO moderation_penalties (event_key,chat_id,user_id,action,reason) VALUES (?,?,?,?,?)", actions.Event(ctx), chatID, userID, action, truncate(reason, 4000))
	return err
}

func (r *Runtime) handleAppealMessage(ctx context.Context, message *Message) (bool, error) {
	fields := strings.Fields(message.Content())
	if len(fields) == 0 {
		return false, nil
	}
	command := strings.ToLower(strings.Split(fields[0], "@")[0])
	if command == "/start" && len(fields) == 1 || command == "/penalties" {
		rows, err := r.queryMaps(ctx, "SELECT id,chat_id,action,reason,reversed_at FROM moderation_penalties WHERE user_id=? AND created_at>=UTC_TIMESTAMP()-INTERVAL 90 DAY ORDER BY id DESC LIMIT 20", message.From.ID)
		if err != nil {
			return true, err
		}
		text := "最近处罚记录"
		if len(rows) == 0 {
			text += "\n暂无记录"
		}
		for _, row := range rows {
			state := ""
			if row["reversed_at"] != nil {
				state = "（已撤销）"
			}
			text += fmt.Sprintf("\n#%d 群 %d · %s%s\n%s", telegram.Int64(row["id"]), telegram.Int64(row["chat_id"]), stringValue(row["action"]), state, truncate(stringValue(row["reason"]), 80))
		}
		text += "\n\n申诉：/appeal 处罚编号 申诉理由\n删除的消息无法恢复"
		_, err = r.send(ctx, message.Chat.ID, text, nil)
		return true, err
	}
	if command != "/appeal" {
		return false, nil
	}
	if len(fields) < 3 {
		_, err := r.send(ctx, message.Chat.ID, "📝 <b>申诉格式</b>\n<code>/appeal 处罚编号 申诉理由</code>", map[string]any{"parse_mode": "HTML"})
		return true, err
	}
	id, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return true, err
	}
	rows, err := r.queryMaps(ctx, "SELECT * FROM moderation_penalties WHERE id=? AND user_id=? AND reversed_at IS NULL AND created_at>=UTC_TIMESTAMP()-INTERVAL 90 DAY", id, message.From.ID)
	if err != nil {
		return true, err
	}
	if len(rows) != 1 {
		_, err := r.send(ctx, message.Chat.ID, "⚠️ <b>找不到这条处罚</b>\n它可能不存在、已撤销，或不属于当前账号。", map[string]any{"parse_mode": "HTML"})
		return true, err
	}
	penalty := rows[0]
	var reviewID int64
	reason := truncate(strings.Join(fields[2:], " "), 4000)
	key := fmt.Sprintf("appeal:%d", id)
	err = r.db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json,source) VALUES (?,?,?,0,?,?,'appeal')", key, penalty["chat_id"], message.From.ID, "处罚原因："+stringValue(penalty["reason"])+"\n申诉："+reason, mustJSON(map[string]any{"penalty_id": id, "action": penalty["action"]})); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT id FROM moderation_reviews WHERE event_key=?", key).Scan(&reviewID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT IGNORE INTO review_reporters (review_id,user_id,reason) VALUES (?,?,?)", reviewID, message.From.ID, reason)
		return err
	})
	if err != nil {
		return true, err
	}
	if err := r.notifyReviewAdmins(ctx, reviewID); err != nil {
		return true, err
	}
	_, err = r.send(ctx, message.Chat.ID, fmt.Sprintf("📨 <b>申诉已登记</b>\n工单编号：<b>#%d</b>\n管理员处理后会通知你结果。", reviewID), map[string]any{"parse_mode": "HTML"})
	return true, err
}

func (r *Runtime) notifyReviewAdmins(ctx context.Context, id int64) error {
	rows, err := r.queryMaps(ctx, "SELECT * FROM moderation_reviews WHERE id=?", id)
	if err != nil || len(rows) != 1 {
		return err
	}
	return r.queueReviewNotice(ctx, func(ctx context.Context, query string, args ...any) error {
		_, err := r.db.ExecContext(ctx, query, args...)
		return err
	}, rows[0], fmt.Sprintf("review-notice:%d", id))
}
