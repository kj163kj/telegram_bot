package bot

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"telegram-verify/go-backend/internal/actions"
)

type updateKey struct{}
type messageGuardKey struct{}
type messageGuard struct {
	ChatID, MessageID int64
	EventKey          string
}

var errStaleMessage = errors.New("message version superseded")

func messageEventKey(message *Message) string {
	raw, _ := json.Marshal(message)
	if message.LeftChatMember == nil && len(message.NewChatMembers) == 0 {
		raw, _ = json.Marshal([]any{message.Content(), message.Entities, message.CaptionEntities, message.Photo, message.Video, message.Document, message.Sticker})
	}
	return fmt.Sprintf("message:%d:%d:%x", message.Chat.ID, message.MessageID, sha256.Sum256(raw))
}

type sqlExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func saveMessageVersion(ctx context.Context, db sqlExecutor, updateID int64, message *Message) error {
	if message == nil || message.Chat.Type == "private" || message.LeftChatMember != nil || len(message.NewChatMembers) > 0 {
		return nil
	}
	_, err := db.ExecContext(ctx, `INSERT INTO message_versions (chat_id,message_id,update_id,event_key) VALUES (?,?,?,?)
        ON DUPLICATE KEY UPDATE event_key=IF(update_id<=VALUES(update_id),VALUES(event_key),event_key),update_id=GREATEST(update_id,VALUES(update_id))`, message.Chat.ID, message.MessageID, updateID, messageEventKey(message))
	return err
}

func (r *Runtime) checkMessageCurrent(ctx context.Context) error {
	guard, ok := ctx.Value(messageGuardKey{}).(messageGuard)
	if !ok {
		return nil
	}
	var current string
	if err := r.db.QueryRowContext(ctx, "SELECT event_key FROM message_versions WHERE chat_id=? AND message_id=?", guard.ChatID, guard.MessageID).Scan(&current); err != nil {
		return err
	}
	if current != guard.EventKey {
		return errStaleMessage
	}
	return nil
}

// supersedePoll is how often a running AI call checks whether its message
// has been edited meanwhile.
var supersedePoll = 300 * time.Millisecond

// cancelWhenSuperseded returns a context cancelled with errStaleMessage as
// soon as a newer version of the message being processed is stored, so an AI
// call on an edited message stops instead of holding up the edited version.
// Only the AI call uses it: actions are never cut off halfway.
func (r *Runtime) cancelWhenSuperseded(ctx context.Context) (context.Context, func()) {
	watched, cancel := context.WithCancelCause(ctx)
	if _, ok := ctx.Value(messageGuardKey{}).(messageGuard); !ok {
		return watched, func() { cancel(nil) }
	}
	stopped := make(chan struct{})
	go func() {
		ticker := time.NewTicker(supersedePoll)
		defer ticker.Stop()
		for {
			select {
			case <-stopped:
				return
			case <-watched.Done():
				return
			case <-ticker.C:
				if errors.Is(r.checkMessageCurrent(watched), errStaleMessage) {
					cancel(errStaleMessage)
					return
				}
			}
		}
	}()
	return watched, func() {
		close(stopped)
		cancel(nil)
	}
}

func (r *Runtime) handleContent(ctx context.Context, message *Message) error {
	if message == nil || message.From == nil || message.Content() == "" {
		return nil
	}
	settings, err := r.spamSettings(ctx, message.Chat.ID)
	if err != nil {
		return err
	}
	needsAI := truthy(settings["enabled"])
	if !needsAI {
		var count int
		if err := r.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM keyword_rules WHERE chat_id=? AND active=1 AND ai_enabled=1)+(SELECT COUNT(*) FROM keyword_replies WHERE chat_id=? AND active=1 AND ai_enabled=1)`, message.Chat.ID, message.Chat.ID).Scan(&count); err != nil {
			return err
		}
		needsAI = count > 0
	}
	if !needsAI {
		return r.processContent(ctx, message)
	}
	if err := r.recordGroupMessage(ctx, message); err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, "INSERT IGNORE INTO content_jobs (event_key,chat_id,message_id,payload_json) VALUES (?,?,?,?)", actions.Event(ctx), message.Chat.ID, message.MessageID, mustJSON(message))
	return err
}

func (r *Runtime) contentWorker(ctx context.Context, index int) {
	r.runInterval(ctx, 100*time.Millisecond, fmt.Sprintf("content_worker_%d", index), func(ctx context.Context) error { return r.processNextContentJob(ctx) })
}

func (r *Runtime) processNextContentJob(ctx context.Context) error {
	return r.processNextContentJobForChat(ctx, 0)
}

func (r *Runtime) processNextContentJobForChat(ctx context.Context, chatID int64) error {
	var id int64
	var attempts int
	var key string
	var raw []byte
	err := r.db.InTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT j.id,j.event_key,j.payload_json,j.attempts FROM content_jobs j
            WHERE j.status IN ('pending','processing') AND j.available_at<=UTC_TIMESTAMP()
            AND (?=0 OR j.chat_id=?)
            AND (j.lease_until IS NULL OR j.lease_until<UTC_TIMESTAMP())
            AND NOT EXISTS (SELECT 1 FROM content_jobs p WHERE p.chat_id=j.chat_id AND p.id<j.id AND p.status IN ('pending','processing'))
            ORDER BY j.available_at,j.id LIMIT 1 FOR UPDATE SKIP LOCKED`, chatID, chatID).Scan(&id, &key, &raw, &attempts); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE content_jobs SET status='processing',lease_owner=?,lease_until=UTC_TIMESTAMP()+INTERVAL 90 SECOND WHERE id=?", r.queue.owner, id)
		return err
	})
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	message := &Message{}
	err = json.Unmarshal(raw, message)
	taskCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	taskCtx = actions.WithEvent(taskCtx, r.db, key)
	taskCtx = context.WithValue(taskCtx, messageGuardKey{}, messageGuard{message.Chat.ID, message.MessageID, key})
	if err == nil {
		err = r.runContentJob(taskCtx, message)
	}
	state := "done"
	var reason any
	delay := time.Duration(0)
	if errors.Is(err, errStaleMessage) {
		state = "superseded"
	} else if err != nil {
		attempts++
		reason = err.Error()
		state = "pending"
		if !retryable(err) || attempts >= 8 {
			state = "failed"
		}
		delay = r.queue.backoff(attempts, retryAfter(err))
	}
	finishCtx, finishCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer finishCancel()
	_, err = r.db.ExecContext(finishCtx, "UPDATE content_jobs SET status=?,attempts=?,last_error=?,available_at=UTC_TIMESTAMP()+INTERVAL ? SECOND,lease_owner=NULL,lease_until=NULL WHERE id=? AND lease_owner=?", state, attempts, reason, int64(delay.Seconds())+1, id, r.queue.owner)
	return err
}

func (r *Runtime) runContentJob(ctx context.Context, message *Message) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("content worker panic", "stack", string(debug.Stack()))
			err = fmt.Errorf("content panic: %v", recovered)
		}
	}()
	if err := r.checkMessageCurrent(ctx); err != nil {
		return err
	}
	enabled, err := r.groupEnabled(ctx, message.Chat.ID)
	if err != nil {
		return err
	}
	if !enabled {
		return errStaleMessage
	}
	return r.processContent(ctx, message)
}
