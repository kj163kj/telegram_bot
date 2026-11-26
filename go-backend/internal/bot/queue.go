package bot

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"math/rand"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	mysql "github.com/go-sql-driver/mysql"

	"telegram-verify/go-backend/internal/actions"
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
	busy    []bool
	owner   string
	// wake carries coalesced dispatch requests from Enqueue and finished
	// shards, so ready work does not wait for the next poll tick.
	wake chan struct{}
}

type queuedUpdate struct {
	ID        int64
	UpdateID  int64
	GroupID   int64
	CreatedAt time.Time
	Shard     int
	Payload   []byte
	Attempts  int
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
		shards[i] = make(chan queuedUpdate, 1)
	}
	owner, err := newToken()
	if err != nil {
		panic(err)
	}
	return &Queue{db: db, tg: tg, handler: handler, shards: shards, cfg: cfg, rand: rand.New(rand.NewSource(time.Now().UnixNano())), owner: owner, busy: make([]bool, cfg.ShardCount), wake: make(chan struct{}, 1)}
}

func (q *Queue) Enqueue(ctx context.Context, updateID int64, payload []byte) error {
	if updateID <= 0 {
		return errors.New("invalid update id")
	}
	shard := shardForUpdate(payload, len(q.shards))
	var update Update
	if err := json.Unmarshal(payload, &update); err != nil {
		return err
	}
	groupID := update.ChatID()
	if groupID == 0 {
		groupID = update.SubjectID()
	}
	if groupID == 0 {
		groupID = updateID
	}
	const maxAttempts = 4
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		tx, err := q.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
INSERT IGNORE INTO telegram_update_queue (update_id, shard_id, group_id,payload, status, available_at)
VALUES (?, ?, ?,?, 'pending', UTC_TIMESTAMP())`, updateID, shard, groupID, payload)
		if err == nil {
			message := update.Message
			if update.EditedMessage != nil {
				message = update.EditedMessage
			}
			err = saveMessageVersion(ctx, tx, updateID, message)
		}
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
		if err == nil {
			q.notify()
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
	q.notify()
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
		case <-q.wake:
			q.claimReady(ctx)
		case <-cleanupTicker.C:
			q.cleanup(ctx)
		}
	}
}

// notify requests an immediate claim. Requests coalesce; the poll ticker still
// covers delayed retries, expired leases and rows written by other processes.
func (q *Queue) notify() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// dispatch recovers expired leases and claims ready updates. It runs on the
// poll interval, which bounds how often lease recovery touches the queue.
func (q *Queue) dispatch(ctx context.Context) {
	q.claimMu.Lock()
	defer q.claimMu.Unlock()
	_, _ = q.db.ExecContext(ctx, "UPDATE telegram_update_queue SET status='pending',lease_owner=NULL,lease_until=NULL WHERE status='processing' AND (lease_until IS NULL OR lease_until<UTC_TIMESTAMP())")
	q.claimLocked(ctx)
}

// claimReady claims ready updates as soon as one is enqueued or a shard frees.
func (q *Queue) claimReady(ctx context.Context) {
	q.claimMu.Lock()
	defer q.claimMu.Unlock()
	q.claimLocked(ctx)
}

func (q *Queue) claimLocked(ctx context.Context) {
	var available []int
	for i, busy := range q.busy {
		if !busy {
			available = append(available, i)
		}
	}
	if len(available) == 0 {
		return
	}
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		slog.Error("begin Telegram queue transaction", "error", err)
		return
	}
	rows, err := tx.QueryContext(ctx, `
SELECT q.id, q.update_id, q.group_id, q.created_at, q.shard_id, q.payload,q.attempts
FROM telegram_update_queue q
WHERE q.status = 'pending' AND q.available_at <= UTC_TIMESTAMP()
AND NOT EXISTS (SELECT 1 FROM telegram_update_queue active WHERE active.group_id=q.group_id AND active.status='processing')
AND NOT EXISTS (SELECT 1 FROM telegram_update_queue earlier WHERE earlier.group_id=q.group_id AND earlier.status IN ('pending','processing') AND earlier.update_id<q.update_id)
ORDER BY q.available_at,q.update_id
LIMIT ? FOR UPDATE SKIP LOCKED`, minInt(len(available), q.cfg.PollBatchSize))
	if err != nil {
		_ = tx.Rollback()
		return
	}
	items := make([]queuedUpdate, 0, q.cfg.PollBatchSize)
	ids := make([]int64, 0, q.cfg.PollBatchSize)
	for rows.Next() {
		var item queuedUpdate
		if err := rows.Scan(&item.ID, &item.UpdateID, &item.GroupID, &item.CreatedAt, &item.Shard, &item.Payload, &item.Attempts); err != nil {
			_ = rows.Close()
			_ = tx.Rollback()
			return
		}
		items = append(items, item)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		_ = tx.Rollback()
		return
	}
	claimed := items[:0]
	for _, item := range items {
		allowed, err := q.claimGroupOrder(ctx, tx, item)
		if err != nil {
			_ = tx.Rollback()
			slog.Error("claim Telegram group order", "update_id", item.UpdateID, "error", err)
			return
		}
		if allowed {
			claimed = append(claimed, item)
			ids = append(ids, item.ID)
		}
	}
	items = claimed
	if len(ids) > 0 {
		arguments := make([]any, 0, len(ids)+2)
		arguments = append(arguments, q.owner, int64((q.cfg.HandlerTimeout + 30*time.Second).Seconds()))
		for index, id := range ids {
			_ = index
			arguments = append(arguments, id)
		}
		placeholders := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
		if _, err := tx.ExecContext(ctx, "UPDATE telegram_update_queue SET status = 'processing', lease_owner=?,lease_until=UTC_TIMESTAMP()+INTERVAL ? SECOND,attempts=attempts+1,updated_at = UTC_TIMESTAMP() WHERE id IN ("+placeholders+")", arguments...); err != nil {
			_ = tx.Rollback()
			return
		}
	}
	if err := tx.Commit(); err != nil {
		return
	}
	for i, item := range items {
		item.Shard = available[i]
		q.busy[item.Shard] = true
		select {
		case q.shards[item.Shard] <- item:
		case <-ctx.Done():
			return
		}
	}
}

// Advance before calling the handler: even a failed attempt may have performed
// an external action. Retrying that same update is safe; running an older update
// after a newer one started could undo a newer moderation intent.
func (q *Queue) claimGroupOrder(ctx context.Context, tx *sql.Tx, item queuedUpdate) (bool, error) {
	if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO telegram_queue_group_order (group_id) VALUES (?)", item.GroupID); err != nil {
		return false, err
	}
	var latest int64
	var receivedAt, epochStartedAt sql.NullTime
	if err := tx.QueryRowContext(ctx, "SELECT last_update_id,last_received_at,epoch_started_at FROM telegram_queue_group_order WHERE group_id=? FOR UPDATE", item.GroupID).Scan(&latest, &receivedAt, &epochStartedAt); err != nil {
		return false, err
	}
	// This current read, under the group row lock, also protects concurrent
	// dispatchers. The candidate query alone cannot reserve a group.
	var activeID int64
	err := tx.QueryRowContext(ctx, "SELECT id FROM telegram_update_queue WHERE group_id=? AND status='processing' LIMIT 1 FOR UPDATE", item.GroupID).Scan(&activeID)
	if err == nil {
		return false, nil
	}
	if err != sql.ErrNoRows {
		return false, err
	}
	late, newEpoch := lateQueueUpdate(item, latest, receivedAt, epochStartedAt)
	if late {
		reason := fmt.Sprintf("late update %d: group already started update %d; manual review required, automatic replay refused", item.UpdateID, latest)
		_, err := tx.ExecContext(ctx, "UPDATE telegram_update_queue SET status='failed',last_error=?,processed_at=UTC_TIMESTAMP(),lease_owner=NULL,lease_until=NULL WHERE id=?", reason, item.ID)
		return false, err
	}
	if item.UpdateID == latest && !newEpoch {
		return true, nil
	}
	var epoch any
	if epochStartedAt.Valid {
		epoch = epochStartedAt.Time
	}
	if newEpoch {
		epoch = item.CreatedAt
	}
	_, err = tx.ExecContext(ctx, "UPDATE telegram_queue_group_order SET last_update_id=?,last_received_at=?,epoch_started_at=? WHERE group_id=?", item.UpdateID, item.CreatedAt, epoch, item.GroupID)
	return err == nil, err
}

func lateQueueUpdate(item queuedUpdate, latest int64, receivedAt, epochStartedAt sql.NullTime) (late, newEpoch bool) {
	if epochStartedAt.Valid && item.CreatedAt.Before(epochStartedAt.Time) {
		return true, false
	}
	// Telegram can restart update IDs after a week without updates. Use the
	// original enqueue time, never retry time, so an old failed command cannot
	// become eligible merely by waiting. A random restart can be higher or equal
	// too: record its boundary before comparing IDs, and include exactly a week.
	if receivedAt.Valid && !item.CreatedAt.Before(receivedAt.Time.Add(7*24*time.Hour)) {
		return false, true
	}
	if item.UpdateID >= latest {
		return false, false
	}
	return true, false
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
	// The outcome is persisted before the shard is released, so the group's next
	// update is already eligible when this wake-up claims it.
	defer func() { q.claimMu.Lock(); q.busy[shard] = false; q.claimMu.Unlock(); q.notify() }()
	var update Update
	if err := json.Unmarshal(item.Payload, &update); err != nil {
		q.fail(item, 1, err, false)
		return
	}
	for attempt := item.Attempts + 1; attempt <= q.cfg.MaxAttempts; attempt++ {
		ctx, cancel := context.WithTimeout(parent, q.cfg.HandlerTimeout)
		err := safeHandle(q.handler, ctx, update)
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
		q.reschedule(item, attempt, err, delay)
		return
	}
	q.fail(item, item.Attempts, errors.New("retry limit reached"), false)
}

func safeHandle(handler Handler, ctx context.Context, update Update) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("Telegram handler panic", "update_id", update.ID, "stack", string(debug.Stack()))
			err = fmt.Errorf("handler panic: %v", recovered)
		}
	}()
	return handler.Handle(ctx, update)
}

func (q *Queue) reschedule(item queuedUpdate, attempt int, cause error, delay time.Duration) {
	_, err := q.db.Exec(`UPDATE telegram_update_queue SET status='pending',attempts=?,last_error=?,available_at=UTC_TIMESTAMP()+INTERVAL ? SECOND,lease_owner=NULL,lease_until=NULL WHERE id=? AND lease_owner=?`, attempt, truncate(cause.Error(), 2000), int64(delay.Seconds())+1, item.ID, q.owner)
	if err != nil {
		slog.Error("persist Telegram retry", "update_id", item.UpdateID, "error", err)
	}
}

func (q *Queue) complete(item queuedUpdate) {
	_, err := q.db.Exec(`UPDATE telegram_update_queue SET status = 'done',lease_owner=NULL,lease_until=NULL, processed_at = UTC_TIMESTAMP(), updated_at = UTC_TIMESTAMP() WHERE id = ? AND lease_owner=?`, item.ID, q.owner)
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
WHERE id = ? AND lease_owner=?`, status, attempts, truncate(err.Error(), 2000), status, item.ID, q.owner)
	if updateErr != nil {
		slog.Error("mark Telegram update failed", "update_id", item.UpdateID, "error", updateErr)
	}
	if status == "failed" {
		slog.Error("Telegram update moved to failed queue", "update_id", item.UpdateID, "error", err)
	}
}

func (q *Queue) cleanup(ctx context.Context) {
	_, err := q.db.ExecContext(ctx, `DELETE FROM telegram_update_queue WHERE (status='done' AND processed_at < UTC_TIMESTAMP() - INTERVAL ? SECOND) OR (status='failed' AND processed_at<UTC_TIMESTAMP()-INTERVAL 7 DAY) LIMIT 1000`, int64(q.cfg.Retention.Seconds()))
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
	if errors.Is(err, actions.ErrUnknown) || errors.Is(err, telegram.ErrUnsafeDeadline) {
		return false
	}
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
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return strings.TrimSpace(string(runes[:limit]))
}
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
