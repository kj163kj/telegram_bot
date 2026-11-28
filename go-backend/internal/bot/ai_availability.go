package bot

import (
	"context"
	"database/sql"
	"fmt"
	"html"
	"log/slog"
	"strconv"
	"time"
)

// A failed AI call lets the message through without review. That is recorded
// as an "AI 不可用" outage per group rather than as a manual review, so admins
// never mistake an unavailable service for an AI judgement. One outage stays
// open per group until an AI call there succeeds again.

// aiOutageQuietWindow suppresses a new opening notice while the previous
// outage of the same group, already announced, ended only recently.
const aiOutageQuietWindow = 30 * time.Minute

func (r *Runtime) noteAIUnavailable(ctx context.Context, chatID int64, cause error) {
	if chatID == 0 || cause == nil {
		return
	}
	detail := truncate(cause.Error(), 1000)
	result, err := r.db.ExecContext(ctx, `INSERT INTO ai_review_outages (chat_id,open_chat_id,last_error) VALUES (?,?,?)
ON DUPLICATE KEY UPDATE failed_checks=failed_checks+1,last_failed_at=UTC_TIMESTAMP(),last_error=VALUES(last_error)`, chatID, chatID, detail)
	if err != nil {
		slog.Warn("record AI outage", "chat_id", chatID, "error", err)
		return
	}
	// MySQL reports one affected row for a new outage and two for an update.
	if affected, _ := result.RowsAffected(); affected != 1 {
		return
	}
	id, err := result.LastInsertId()
	if err != nil || id == 0 {
		return
	}
	var recent int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ai_review_outages WHERE chat_id=? AND id<>? AND notified=1 AND resolved_at>=UTC_TIMESTAMP()-INTERVAL ? SECOND", chatID, id, int64(aiOutageQuietWindow.Seconds())).Scan(&recent); err != nil || recent > 0 {
		return
	}
	text := fmt.Sprintf("⚠️ <b>AI 不可用</b>\n群：<b>%s</b>\n原因：<code>%s</code>\n<blockquote>恢复之前，这个群的消息不经过 AI 审核，直接放行。这不是 AI 的判定结果，无需逐条复核。AI 恢复后会再通知。</blockquote>", r.outageChatLabel(ctx, chatID), html.EscapeString(truncate(detail, 300)))
	if err := r.notifyAIOutage(ctx, id, chatID, "open", text); err != nil {
		slog.Warn("notify AI outage", "chat_id", chatID, "error", err)
		return
	}
	if _, err := r.db.ExecContext(ctx, "UPDATE ai_review_outages SET notified=1 WHERE id=?", id); err != nil {
		slog.Warn("mark AI outage notified", "chat_id", chatID, "error", err)
	}
}

func (r *Runtime) noteAIAvailable(ctx context.Context, chatID int64) {
	if chatID == 0 {
		return
	}
	var id int64
	if err := r.db.QueryRowContext(ctx, "SELECT id FROM ai_review_outages WHERE open_chat_id=?", chatID).Scan(&id); err != nil {
		if err != sql.ErrNoRows {
			slog.Warn("load AI outage", "chat_id", chatID, "error", err)
		}
		return
	}
	var checks int
	var started time.Time
	var notified bool
	err := r.db.InTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT failed_checks,started_at,notified FROM ai_review_outages WHERE id=? AND open_chat_id=? FOR UPDATE", id, chatID).Scan(&checks, &started, &notified); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE ai_review_outages SET open_chat_id=NULL,resolved_at=UTC_TIMESTAMP() WHERE id=?", id)
		return err
	})
	if err != nil {
		if err != sql.ErrNoRows {
			slog.Warn("close AI outage", "chat_id", chatID, "error", err)
		}
		return
	}
	if !notified {
		return
	}
	text := fmt.Sprintf("✅ <b>AI 已恢复</b>\n群：<b>%s</b>\n不可用约 <b>%s</b>，期间共 <b>%d</b> 次检查未经 AI 审核。", r.outageChatLabel(ctx, chatID), outageDuration(time.Since(started.UTC())), checks)
	if err := r.notifyAIOutage(ctx, id, chatID, "resolved", text); err != nil {
		slog.Warn("notify AI recovery", "chat_id", chatID, "error", err)
	}
}

func (r *Runtime) notifyAIOutage(ctx context.Context, id, chatID int64, kind, text string) error {
	admins, err := r.reportAdmins(ctx, chatID)
	if err != nil {
		return err
	}
	for _, admin := range admins {
		payload := map[string]any{"chat_id": admin.ID, "text": text, "parse_mode": "HTML"}
		if _, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO notification_outbox (event_key,chat_id,payload_json) VALUES (?,?,?)", fmt.Sprintf("ai-outage:%d:%s:%d", id, kind, admin.ID), chatID, mustJSON(payload)); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) outageChatLabel(ctx context.Context, chatID int64) string {
	return html.EscapeString(firstNonEmpty(r.chatTitle(ctx, chatID), strconv.FormatInt(chatID, 10)))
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
