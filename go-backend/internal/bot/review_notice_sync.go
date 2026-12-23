package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/reviewcase"
	"telegram-verify/go-backend/internal/telegram"
)

// A ticket's notice goes to every notified administrator and, for a report,
// to the group as well. Once the ticket is decided, in Telegram or on the
// admin site, all of them show the outcome and lose their buttons, so an
// old notice is never taken for open work. A decision that could not be
// carried out says so instead of 已处理.

// noticeSyncWindow is how long after its last change a ticket's notices are
// brought up to date. It only has to outlast a restart of the bot.
const noticeSyncWindow = 10 * time.Minute

func (r *Runtime) syncReviewNotices(ctx context.Context) error {
	rows, err := r.queryMaps(ctx, "SELECT * FROM moderation_reviews WHERE (status IN ('resolved','rejected') OR decision_status IN ('failed','needs_review')) AND updated_at>=UTC_TIMESTAMP()-INTERVAL ? SECOND ORDER BY id LIMIT 200", int(noticeSyncWindow.Seconds()))
	if err != nil {
		return err
	}
	r.noticeSyncMu.Lock()
	defer r.noticeSyncMu.Unlock()
	current := make(map[string]bool, len(rows))
	for _, row := range rows {
		state := fmt.Sprintf("notice-state:%d:%d:%s:%s", telegram.Int64(row["id"]), intValue(row["decision_generation"], 0), stringValue(row["status"]), stringValue(row["decision_status"]))
		if !r.noticesSynced[state] {
			if err := r.showReviewOutcome(ctx, state, row); err != nil {
				slog.Warn("ticket notices not updated yet", "review", row["id"], "error", err)
				continue
			}
		}
		current[state] = true
	}
	r.noticesSynced = current
	return nil
}

// showReviewOutcome edits the delivered notices of one decided ticket. The
// state names the edits in the action ledger, so none is sent twice.
func (r *Runtime) showReviewOutcome(ctx context.Context, state string, row map[string]any) error {
	id := telegram.Int64(row["id"])
	prefix := fmt.Sprintf("review-notice:%d:", id)
	switch stringValue(row["source"]) {
	case "ai":
		prefix = stringValue(row["event_key"]) + ":notice:"
	case "report":
		prefix = fmt.Sprintf("report-notice:%d:", id)
	}
	notices, err := r.queryMaps(ctx, "SELECT payload_json,result_json FROM action_ledger WHERE event_key LIKE ? AND method='sendMessage' AND status='succeeded'", "notice:"+prefix+"%")
	if err != nil {
		return err
	}
	outcome := reviewOutcome(row)
	ctx = actions.WithEvent(ctx, r.db, state)
	for _, notice := range notices {
		var sent struct {
			ChatID int64  `json:"chat_id"`
			Text   string `json:"text"`
		}
		var message struct {
			ID int64 `json:"message_id"`
		}
		if json.Unmarshal([]byte(stringValue(notice["payload_json"])), &sent) != nil || json.Unmarshal([]byte(stringValue(notice["result_json"])), &message) != nil || message.ID == 0 {
			continue
		}
		// Without reply_markup the edit also removes the buttons.
		err := r.call(ctx, "editMessageText", map[string]any{"chat_id": sent.ChatID, "message_id": message.ID, "text": sent.Text + "\n\n" + outcome, "parse_mode": "HTML", "disable_web_page_preview": true})
		var apiErr *telegram.APIError
		if errors.As(err, &apiErr) && retryable(err) {
			return err
		}
		// Any other failure is final: the administrator removed the notice.
	}
	return nil
}

var reviewActionLabels = map[string]string{
	"delete": "删除消息", "delete_kick": "删除并踢出", "warn": "警告", "temp_mute": "临时禁言", "perm_mute": "永久禁言", "kick": "踢出",
	"ban": "封禁", "ban_delete_all": "删除全部消息并封禁", "unmute": "解除禁言", "unban": "解除封禁", "unwarn": "撤销警告", "none": "不处罚",
}

// reviewOutcome is the line that ends the notices of a decided ticket.
func reviewOutcome(row map[string]any) string {
	var decision reviewcase.Decision
	_ = json.Unmarshal([]byte(stringValue(row["decision_json"])), &decision)
	// A decision made with a notice's button already names the
	// administrator and the action.
	detail := strings.TrimSpace(stringValue(row["resolution"]))
	if label := reviewActionLabels[decision.Action]; label != "" && !strings.HasPrefix(detail, "Telegram 管理员 ") {
		detail = strings.TrimSuffix(label+"（"+detail+"）", "（）")
	}
	detail = html.EscapeString(truncate(detail, 500))
	if status := stringValue(row["status"]); status == "resolved" || status == "rejected" {
		return "✅ <b>已处理</b>：" + detail
	}
	return "⚠️ <b>未能执行</b>：" + detail + "\n原因：" + html.EscapeString(reviewFailure(stringValue(row["decision_status"]), stringValue(row["decision_error"]))) + "\n请在后台「复核申诉」中处理。"
}

// reviewFailure says in the administrator's words why a decision failed.
func reviewFailure(status, reason string) string {
	switch {
	case status == "needs_review":
		return "Telegram 没有返回结果，无法确认是否已执行"
	case strings.Contains(reason, errStaleMessage.Error()):
		return "原消息在建立工单后被编辑过"
	case strings.Contains(reason, "message can't be deleted"):
		return "Telegram 不允许删除这条消息，通常是因为超过 48 小时"
	}
	return truncate(strings.TrimPrefix(reason, errReviewBlocked.Error()+": "), 300)
}
