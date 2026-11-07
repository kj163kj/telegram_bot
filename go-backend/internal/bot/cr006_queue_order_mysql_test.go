package bot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCR006MySQLLateUpdateCannotOverlapOrUndoNewerIntent(t *testing.T) {
	ctx, db, _ := crBotDB(t)
	base := time.Now().UnixMicro()
	group, otherGroup := -base, -base-1
	t.Cleanup(func() {
		for _, table := range []string{"telegram_update_queue", "telegram_queue_group_order"} {
			crBotExec(t, db, "DELETE FROM "+table+" WHERE group_id IN (?,?)", group, otherGroup)
		}
		crBotExec(t, db, "DELETE FROM message_versions WHERE chat_id IN (?,?)", group, otherGroup)
	})
	var handled []int64
	handler := HandlerFunc(func(_ context.Context, update Update) error {
		handled = append(handled, update.ID)
		return nil
	})
	newQueue := func() *Queue {
		return NewQueue(db.DB, nil, handler, QueueConfig{ShardCount: 2, PollBatchSize: 1})
	}
	queue := newQueue()
	enqueue := func(id, chatID int64, text string) {
		t.Helper()
		raw, err := json.Marshal(Update{ID: id, Message: &Message{MessageID: id, Chat: Chat{ID: chatID, Type: "supergroup"}, Text: text}})
		if err != nil {
			t.Fatal(err)
		}
		if err := queue.Enqueue(ctx, id, raw); err != nil {
			t.Fatal(err)
		}
		// Other package fixtures may have pending jobs. Give these jobs priority
		// without deleting unrelated fixtures from the isolated test database.
		crBotExec(t, db, "UPDATE telegram_update_queue SET available_at='1970-01-01' WHERE update_id=?", id)
	}
	take := func(want int64) queuedUpdate {
		t.Helper()
		for _, jobs := range queue.shards {
			select {
			case item := <-jobs:
				if item.UpdateID != want {
					t.Fatalf("dispatched %d, want %d", item.UpdateID, want)
				}
				return item
			default:
			}
		}
		t.Fatalf("update %d was not dispatched", want)
		return queuedUpdate{}
	}
	assertStatus := func(id int64, want string) {
		t.Helper()
		var state string
		if err := db.QueryRowContext(ctx, "SELECT status FROM telegram_update_queue WHERE update_id=?", id).Scan(&state); err != nil || state != want {
			t.Fatalf("update %d status=%s, want %s: %v", id, state, want, err)
		}
	}

	enqueue(base+2, group, "/unban 42")
	queue.dispatch(ctx)
	newer := take(base + 2)
	enqueue(base+1, group, "/ban 42")
	enqueue(base+3, otherGroup, "other group remains live")
	queue.dispatch(ctx)
	other := take(base + 3)
	assertStatus(base+1, "pending")
	var active int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM telegram_update_queue WHERE group_id=? AND status='processing'", group).Scan(&active); err != nil || active != 1 {
		t.Fatalf("same-group processing=%d: %v", active, err)
	}
	queue.process(ctx, newer.Shard, newer)
	queue.process(ctx, other.Shard, other)
	queue.dispatch(ctx)
	assertStatus(base+1, "failed")
	var reason string
	if err := db.QueryRowContext(ctx, "SELECT last_error FROM telegram_update_queue WHERE update_id=?", base+1).Scan(&reason); err != nil || !strings.Contains(reason, "manual review required") {
		t.Fatalf("late update lacks an actionable reason: %q %v", reason, err)
	}
	if len(handled) != 2 || handled[0] != base+2 {
		t.Fatalf("late management command executed: %v", handled)
	}

	// The order barrier must survive restart, queue retention, and the generic
	// failed-task endpoint resetting the old task's status and attempt count.
	crBotExec(t, db, "UPDATE telegram_update_queue SET processed_at=UTC_TIMESTAMP()-INTERVAL 2 DAY WHERE update_id=?", base+2)
	queue.cleanup(ctx)
	queue = newQueue()
	crBotExec(t, db, "UPDATE telegram_update_queue SET status='pending',attempts=0 WHERE update_id=?", base+1)
	queue.dispatch(ctx)
	assertStatus(base+1, "failed")
	if len(handled) != 2 {
		t.Fatalf("retry after retention executed an old intent: %v", handled)
	}
	enqueue(base+20, group, "/unban 42")
	queue.dispatch(ctx)
	next := take(base + 20)
	queue.process(ctx, next.Shard, next)
	assertStatus(base+20, "done")
}

func TestCR006MySQLSameUpdateRetryRemainsAllowed(t *testing.T) {
	ctx, db, _ := crBotDB(t)
	id := time.Now().UnixMicro()
	group := -id
	t.Cleanup(func() {
		crBotExec(t, db, "DELETE FROM telegram_update_queue WHERE group_id=?", group)
		crBotExec(t, db, "DELETE FROM telegram_queue_group_order WHERE group_id=?", group)
	})
	calls := 0
	queue := NewQueue(db.DB, nil, HandlerFunc(func(context.Context, Update) error {
		calls++
		if calls == 1 {
			return errors.New("transient failure before completion")
		}
		return nil
	}), QueueConfig{ShardCount: 1, PollBatchSize: 1})
	raw, _ := json.Marshal(Update{ID: id, ChatJoinRequest: &ChatJoinRequest{Chat: Chat{ID: group}}})
	if err := queue.Enqueue(ctx, id, raw); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		crBotExec(t, db, "UPDATE telegram_update_queue SET available_at='1970-01-01' WHERE update_id=?", id)
		queue.dispatch(ctx)
		select {
		case item := <-queue.shards[0]:
			if item.UpdateID != id {
				t.Fatalf("unexpected fixture dispatched: %d", item.UpdateID)
			}
			queue.process(ctx, 0, item)
		default:
			t.Fatal("retry was not dispatched")
		}
	}
	var status string
	if err := db.QueryRowContext(ctx, "SELECT status FROM telegram_update_queue WHERE update_id=?", id).Scan(&status); err != nil || status != "done" || calls != 2 {
		t.Fatalf("status=%s calls=%d err=%v", status, calls, err)
	}
}
