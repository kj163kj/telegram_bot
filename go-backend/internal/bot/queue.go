package bot

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"hash/fnv"
	"log/slog"
	"math/rand"
	"strconv"
	"strings"
	"sync"
	"time"

	mysql "github.com/go-sql-driver/mysql"

	"telegram-verify/go-backend/internal/telegram"
)

type QueueConfig struct {
	ShardCount      int
	ShardQueueSize  int
	PollBatchSize   int
	MaxAttempts     int
	Retention       time.Duration
	PollInterval    time.Duration
	HandlerTimeout  time.Duration
	ShutdownTimeout time.Duration
}

type Queue struct {
	db      *sql.DB
	tg      *telegram.Client
	handler Handler
	shards  []chan queuedUpdate
	cfg     QueueConfig
	claimMu sync.Mutex
	randMu  sync.Mutex
	rand    *rand.Rand
}

type queuedUpdate struct {
	ID       int64
	UpdateID int64
	Shard    int
	Payload  []byte
}

type Handler interface {
	Handle(context.Context, Update) error
}

type HandlerFunc func(context.Context, Update) error

func (f HandlerFunc) Handle(ctx context.Context, update Update) error { return f(ctx, update) }

func NewQueue(db *sql.DB, tg *telegram.Client, handler Handler, cfg QueueConfig) *Queue {
	if cfg.ShardCount < 1 {
		cfg.ShardCount = 32
	}
	if cfg.ShardQueueSize < 1 {
		cfg.ShardQueueSize = 256
	}
	if cfg.PollBatchSize < 1 {
		cfg.PollBatchSize = 128
	}
	if cfg.MaxAttempts < 1 {
		cfg.MaxAttempts = 8
	}
	if cfg.Retention <= 0 {
		cfg.Retention = 24 * time.Hour
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 100 * time.Millisecond
	}
	if cfg.HandlerTimeout <= 0 {
		cfg.HandlerTimeout = 45 * time.Second
	}
	if cfg.ShutdownTimeout <= 0 {
		cfg.ShutdownTimeout = 25 * time.Second
	}
	shards := make([]chan queuedUpdate, cfg.ShardCount)
	for i := range shards {
		shards[i] = make(chan queuedUpdate, cfg.ShardQueueSize)
	}
	return &Queue{db: db, tg: tg, handler: handler, shards: shards, cfg: cfg, rand: rand.New(rand.NewSource(time.Now().UnixNano()))}
}

func (q *Queue) Enqueue(ctx context.Context, updateID int64, payload []byte) error {
	if updateID <= 0 {
		return errors.New("invalid update id")
	}
	shard := shardForUpdate(payload, len(q.shards))
	const maxAttempts = 4
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		_, err := q.db.ExecContext(ctx, `
INSERT IGNORE INTO telegram_update_queue (update_id, shard_id, payload, status, available_at)
VALUES (?, ?, ?, 'pending', UTC_TIMESTAMP())`, updateID, shard, payload)
		if err == nil {
			return nil
		}
		if !queueInsertRetryable(err) || attempt == maxAttempts {
			return err
		}
		delay := time.Duration(attempt) * 2 * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return errors.New("queue insert retry exhausted")
}

func queueInsertRetryable(err error) bool {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1205 || mysqlErr.Number == 1213
	}
	return errors.Is(err, driver.ErrBadConn)
}

func (q *Queue) Run(ctx context.Context) {
	workerCtx, cancelWorkers := context.WithCancel(context.Background())
	defer cancelWorkers()
	var workers sync.WaitGroup
	for i, jobs := range q.shards {
		workers.Add(1)
		go func(shard int, queue <-chan queuedUpdate) {
			defer workers.Done()
			q.runShard(workerCtx, shard, queue)
		}(i, jobs)
	}
	pollTicker := time.NewTicker(q.cfg.PollInterval)
	cleanupTicker := time.NewTicker(10 * time.Minute)
	defer pollTicker.Stop()
	defer cleanupTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			for _, jobs := range q.shards {
				close(jobs)
			}
			done := make(chan struct{})
			go func() {
				workers.Wait()
				close(done)
			}()
			timer := time.NewTimer(q.cfg.ShutdownTimeout)
			defer timer.Stop()
			select {
			case <-done:
			case <-timer.C:
				cancelWorkers()
				<-done
			}
			return
		case <-pollTicker.C:
			q.dispatch(ctx)
		case <-cleanupTicker.C:
			q.cleanup(ctx)
		}
	}
}

func (q *Queue) dispatch(ctx context.Context) {
	q.claimMu.Lock()
	defer q.claimMu.Unlock()
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		slog.Error("begin Telegram queue transaction", "error", err)
		return
	}
	rows, err := tx.QueryContext(ctx, `
SELECT id, update_id, shard_id, payload
FROM telegram_update_queue
WHERE status = 'pending' AND available_at <= UTC_TIMESTAMP()
ORDER BY update_id
LIMIT ? FOR UPDATE SKIP LOCKED`, q.cfg.PollBatchSize)
	if err != nil {
		_ = tx.Rollback()
		return
	}
	items := make([]queuedUpdate, 0, q.cfg.PollBatchSize)
	ids := make([]int64, 0, q.cfg.PollBatchSize)
	for rows.Next() {
		var item queuedUpdate
		if err := rows.Scan(&item.ID, &item.UpdateID, &item.Shard, &item.Payload); err != nil {
			continue
		}
		items = append(items, item)
		ids = append(ids, item.ID)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		_ = tx.Rollback()
		return
	}
	if len(ids) > 0 {
		arguments := make([]any, len(ids))
		for index, id := range ids {
			arguments[index] = id
		}
		placeholders := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
		if _, err := tx.ExecContext(ctx, "UPDATE telegram_update_queue SET status = 'processing', updated_at = UTC_TIMESTAMP() WHERE id IN ("+placeholders+")", arguments...); err != nil {
			_ = tx.Rollback()
			return
		}
	}
	if err := tx.Commit(); err != nil {
		return
	}
	for _, item := range items {
		if item.Shard < 0 || item.Shard >= len(q.shards) {
			item.Shard = 0
		}
		select {
		case q.shards[item.Shard] <- item:
		case <-ctx.Done():
			return
		}
	}
}

func (q *Queue) runShard(ctx context.Context, shard int, jobs <-chan queuedUpdate) {
	for {
		select {
		case <-ctx.Done():
			return
		case item, ok := <-jobs:
			if !ok {
				return
			}
			q.process(ctx, shard, item)
		}
	}
}

func (q *Queue) process(parent context.Context, shard int, item queuedUpdate) {
	var update Update
	if err := json.Unmarshal(item.Payload, &update); err != nil {
		q.fail(item, 1, err, false)
		return
	}
	for attempt := 1; attempt <= q.cfg.MaxAttempts; attempt++ {
		ctx, cancel := context.WithTimeout(parent, q.cfg.HandlerTimeout)
		err := q.handler.Handle(ctx, update)
		cancel()
		if err == nil {
			q.complete(item)
			return
		}
		retry := retryable(err)
		if !retry || attempt == q.cfg.MaxAttempts {
			q.fail(item, attempt, err, retry)
			return
		}
		delay := q.backoff(attempt, retryAfter(err))
		slog.Warn("Telegram update retry", "update_id", item.UpdateID, "shard", shard, "attempt", attempt, "delay", delay, "error", err)
		select {
		case <-parent.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (q *Queue) complete(item queuedUpdate) {
	_, err := q.db.Exec(`UPDATE telegram_update_queue SET status = 'done', processed_at = UTC_TIMESTAMP(), updated_at = UTC_TIMESTAMP() WHERE id = ?`, item.ID)
	if err != nil {
		slog.Error("mark Telegram update done", "update_id", item.UpdateID, "error", err)
	}
}

func (q *Queue) fail(item queuedUpdate, attempts int, err error, retryableError bool) {
	status := "failed"
	if retryableError && attempts < q.cfg.MaxAttempts {
		status = "pending"
	}
	_, updateErr := q.db.Exec(`
UPDATE telegram_update_queue
SET status = ?, attempts = ?, last_error = ?, available_at = UTC_TIMESTAMP(), processed_at = CASE WHEN ? = 'failed' THEN UTC_TIMESTAMP() ELSE processed_at END, updated_at = UTC_TIMESTAMP()
WHERE id = ?`, status, attempts, truncate(err.Error(), 2000), status, item.ID)
	if updateErr != nil {
		slog.Error("mark Telegram update failed", "update_id", item.UpdateID, "error", updateErr)
	}
	if status == "failed" {
		slog.Error("Telegram update moved to failed queue", "update_id", item.UpdateID, "error", err)
	}
}

func (q *Queue) cleanup(ctx context.Context) {
	_, err := q.db.ExecContext(ctx, `DELETE FROM telegram_update_queue WHERE status IN ('done','failed') AND processed_at < UTC_TIMESTAMP() - INTERVAL ? SECOND`, int64(q.cfg.Retention.Seconds()))
	if err != nil {
		slog.Warn("Telegram queue cleanup failed", "error", err)
	}
}

func (q *Queue) backoff(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		return retryAfter
	}
	seconds := 1 << minInt(attempt-1, 5)
	q.randMu.Lock()
	jitter := time.Duration(q.rand.Intn(250)) * time.Millisecond
	q.randMu.Unlock()
	return time.Duration(seconds)*time.Second + jitter
}

func shardForUpdate(payload []byte, count int) int {
	var update Update
	if json.Unmarshal(payload, &update) == nil {
		if chatID := update.ChatID(); chatID != 0 {
			return hashShard(strconv.FormatInt(chatID, 10), count)
		}
		if subjectID := update.SubjectID(); subjectID != 0 {
			return hashShard(strconv.FormatInt(subjectID, 10), count)
		}
		return hashShard(strconv.FormatInt(update.ID, 10), count)
	}
	return hashShard(string(payload), count)
}

func hashShard(value string, count int) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(value))
	if count <= 0 {
		return 0
	}
	return int(h.Sum32() % uint32(count))
}

func retryable(err error) bool {
	var apiErr *telegram.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode == 429 || apiErr.StatusCode >= 500 || apiErr.ErrorCode >= 500
	}
	return true
}

func retryAfter(err error) time.Duration {
	var apiErr *telegram.APIError
	if errors.As(err, &apiErr) {
		return apiErr.RetryAfter
	}
	return 0
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return strings.TrimSpace(value[:limit])
}
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
