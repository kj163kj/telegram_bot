package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// A check that gets no AI verdict lets the message through without review.
// That is recorded as an "AI 不可用" outage per group rather than as a manual
// review, so admins never mistake an unavailable service for an AI judgement.
// One outage stays open per group, counting the skipped checks, until a model
// is in use again (syncAIServing closes them). The super admins are told of
// the outage itself once, by syncAIServing, not once per group.

// noteAIUnavailable counts a check that got no verdict. A call that failed is
// also logged with its error; a check skipped because no model is usable is
// only counted.
func (r *Runtime) noteAIUnavailable(ctx context.Context, message *Message, text string, cause error) {
	if message == nil || message.Chat.ID == 0 || cause == nil {
		return
	}
	if !errors.Is(cause, errAIUnavailable) {
		_ = r.logAI(ctx, message, text, map[string]any{"status": "error", "ai_unavailable": true, "error": cause.Error()})
	}
	chatID := message.Chat.ID
	if _, err := r.db.ExecContext(ctx, `INSERT INTO ai_review_outages (chat_id,open_chat_id,last_error) VALUES (?,?,?)
ON DUPLICATE KEY UPDATE failed_checks=failed_checks+1,last_failed_at=UTC_TIMESTAMP(),last_error=VALUES(last_error)`, chatID, chatID, truncate(cause.Error(), 1000)); err != nil {
		slog.Warn("record AI outage", "chat_id", chatID, "error", err)
	}
}

func outageDuration(value time.Duration) string {
	if value < time.Minute {
		return "不到 1 分钟"
	}
	if value < time.Hour {
		return fmt.Sprintf("%d 分钟", int(value.Minutes()))
	}
	return fmt.Sprintf("%d 小时 %d 分钟", int(value.Hours()), int(value.Minutes())%60)
}
