package bot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/mtproto"
	"telegram-verify/go-backend/internal/telegram"
)

// /dban deletes more than the replied message when given a count or "all":
//
//	/dban [reason]        the replied message only
//	/dban N [reason]      the target's latest N messages in the group
//	/dban all [reason]    all the target's messages in the group
//
// The Telegram user account (系统配置 → 清理账号) finds the messages; the bot
// deletes them through the Bot API. This needs the account logged in and in
// the group. The lookup and deletion run as a background job, so a large
// history does not hold the group's member lock.

// historyFinder looks a member's messages up; the Telegram user account in
// production, a fake in tests.
type historyFinder interface {
	Active(ctx context.Context) (bool, error)
	UserMessages(ctx context.Context, chatID, userID, messageID int64, limit int) ([]int64, error)
}

const (
	// dbanHistoryAttempts bounds retries while the account is busy or
	// Telegram is unavailable; then only the replied message is deleted.
	dbanHistoryAttempts = 10
	dbanHistoryRetry    = 30 * time.Second
	// deleteBatch is the most message IDs deleteMessages takes at once.
	deleteBatch = 100
)

// deletePause spaces the bot's deleteMessages calls.
var deletePause = 300 * time.Millisecond

// dbanScope reads /dban's optional first argument: a count of the target's
// latest messages, or all. The rest stays the reason. A first word that is
// neither keeps the whole text as the reason, as before.
func dbanScope(reason string) (count int, all bool, rest, problem string) {
	fields := strings.Fields(reason)
	if len(fields) == 0 {
		return 0, false, reason, ""
	}
	rest = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(reason), fields[0]))
	if strings.EqualFold(fields[0], "all") {
		return 0, true, rest, ""
	}
	n, err := strconv.Atoi(fields[0])
	if err != nil {
		return 0, false, reason, ""
	}
	if n < 1 || n > mtproto.MaxHistory {
		return 0, false, "", fmt.Sprintf("删除条数需为 1 至 %d，或使用 /dban all", mtproto.MaxHistory)
	}
	return n, false, rest, ""
}

func dbanHistoryWanted(pending pendingCommand) bool {
	return pending.DeleteAll || pending.DeleteCount > 0
}

// queueDBanHistory records the history deletion of a /dban with a count or
// all, and reports the line for the command reply. It queues nothing when
// the account cannot help; the caller then deletes the replied message only.
func (r *Runtime) queueDBanHistory(ctx context.Context, message *Message, pending pendingCommand) (bool, string, error) {
	if r.history == nil {
		return false, "清理账号未配置，未删除历史消息", nil
	}
	active, err := r.history.Active(ctx)
	if err != nil {
		return false, "", err
	}
	if !active {
		return false, "清理账号未登录，未删除历史消息", nil
	}
	requested := pending.DeleteCount
	if pending.DeleteAll {
		requested = 0
	}
	key := fmt.Sprintf("%d:%d:%d", pending.ChatID, pending.ReplyMessageID, message.MessageID)
	if _, err := r.db.ExecContext(ctx, `INSERT IGNORE INTO dban_history_jobs (event_key,chat_id,user_id,reply_message_id,requested,target_name) VALUES (?,?,?,?,?,?)`,
		key, pending.ChatID, pending.TargetID, pending.ReplyMessageID, requested, truncate(pending.TargetName, 1000)); err != nil {
		return false, "", err
	}
	if pending.DeleteAll {
		return true, "正在删除该用户在本群的全部消息…", nil
	}
	return true, fmt.Sprintf("正在删除该用户最近 %d 条消息…", requested), nil
}

type dbanHistoryJob struct {
	id, chatID, userID, replyMessageID int64
	requested, attempts                int
	targetName                         string
}

// processDBanHistory runs the history deletions that are due, one at a time.
func (r *Runtime) processDBanHistory(ctx context.Context) error {
	if r.history == nil {
		return nil
	}
	for i := 0; i < 3; i++ {
		job, err := r.claimDBanHistory(ctx)
		if err != nil || job == nil {
			return err
		}
		if err := r.runDBanHistory(ctx, job); err != nil {
			return err
		}
	}
	return nil
}

// claimDBanHistory takes the next due job, or one a stopped process left
// running.
func (r *Runtime) claimDBanHistory(ctx context.Context) (*dbanHistoryJob, error) {
	var job dbanHistoryJob
	err := r.db.InTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT id,chat_id,user_id,reply_message_id,requested,attempts,target_name FROM dban_history_jobs
WHERE (status='pending' AND next_attempt_at<=UTC_TIMESTAMP()) OR (status='running' AND updated_at<UTC_TIMESTAMP()-INTERVAL 30 MINUTE)
ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&job.id, &job.chatID, &job.userID, &job.replyMessageID, &job.requested, &job.attempts, &job.targetName)
		if err != nil {
			return err
		}
		job.attempts++
		_, err = tx.ExecContext(ctx, "UPDATE dban_history_jobs SET status='running',attempts=? WHERE id=?", job.attempts, job.id)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func (r *Runtime) runDBanHistory(ctx context.Context, job *dbanHistoryJob) error {
	ids, err := r.history.UserMessages(ctx, job.chatID, job.userID, job.replyMessageID, job.requested)
	var unavailable mtproto.ErrHistoryUnavailable
	switch {
	case errors.As(err, &unavailable):
		return r.finishDBanHistory(ctx, job, nil, unavailable.Reason+"，只删除了被回复的消息")
	case err != nil && job.attempts < dbanHistoryAttempts:
		slog.Warn("dban history lookup pending retry", "job", job.id, "chat_id", job.chatID, "error", err)
		_, saveErr := r.db.ExecContext(ctx, "UPDATE dban_history_jobs SET status='pending',note=?,next_attempt_at=UTC_TIMESTAMP()+INTERVAL ? SECOND WHERE id=?", truncate(err.Error(), 2000), int(dbanHistoryRetry.Seconds()), job.id)
		return saveErr
	case err != nil:
		return r.finishDBanHistory(ctx, job, nil, "暂时无法读取历史消息，只删除了被回复的消息")
	}
	return r.finishDBanHistory(ctx, job, ids, "")
}

// finishDBanHistory has the bot delete the messages found (the replied one
// always among them), records the job and tells the group.
func (r *Runtime) finishDBanHistory(ctx context.Context, job *dbanHistoryJob, ids []int64, note string) error {
	found := len(ids)
	ids = withMessage(ids, job.replyMessageID)
	deleted, deleteErr := r.deleteMessageBatches(ctx, job.chatID, ids)
	status := "done"
	if deleteErr != nil {
		status = "failed"
		note = strings.TrimPrefix(note+"；删除中断："+deleteErr.Error(), "；")
	}
	if _, err := r.db.ExecContext(ctx, "UPDATE dban_history_jobs SET status=?,found=?,deleted=?,note=? WHERE id=?", status, found, deleted, nullString(truncate(note, 2000)), job.id); err != nil {
		return err
	}
	text := fmt.Sprintf("🧹 <b>已删除消息</b>\n用户：%s\nID: %s\n已删除：<b>%d</b> 条", job.targetName, idHTML(job.userID), deleted)
	if job.requested == 0 && found >= mtproto.MaxHistory {
		text += fmt.Sprintf("\n已达单次上限 %d 条，可再次执行 /dban all 继续删除", mtproto.MaxHistory)
	}
	if note != "" {
		text += "\n" + html.EscapeString(note)
	}
	_, _ = r.send(ctx, job.chatID, text, map[string]any{"parse_mode": "HTML"})
	return nil
}

// deleteMessageBatches deletes messages through the Bot API, 100 at a time.
// Telegram skips messages that are already gone.
func (r *Runtime) deleteMessageBatches(ctx context.Context, chatID int64, ids []int64) (int, error) {
	deleted := 0
	for start := 0; start < len(ids); start += deleteBatch {
		end := start + deleteBatch
		if end > len(ids) {
			end = len(ids)
		}
		if start > 0 {
			if err := sleepContext(ctx, deletePause); err != nil {
				return deleted, err
			}
		}
		err := r.tg.DeleteMessages(ctx, chatID, ids[start:end])
		var apiErr *telegram.APIError
		if errors.As(err, &apiErr) && apiErr.RetryAfter > 0 && apiErr.RetryAfter <= longestRetryAfter {
			if err := sleepContext(ctx, apiErr.RetryAfter+time.Second); err != nil {
				return deleted, err
			}
			err = r.tg.DeleteMessages(ctx, chatID, ids[start:end])
		}
		if err != nil {
			return deleted, err
		}
		deleted += end - start
	}
	return deleted, nil
}

// withMessage puts the replied message first unless the lookup found it.
func withMessage(ids []int64, messageID int64) []int64 {
	for _, id := range ids {
		if id == messageID {
			return ids
		}
	}
	return append([]int64{messageID}, ids...)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
