package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
)

func TestMySQLQueueFairnessAndGroupOrder(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := database.Open(ctx, config.Load())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	base := time.Now().UnixMilli()
	slowStarted, fastDone, slowRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var slowActive atomic.Bool
	var overlap atomic.Bool
	handler := HandlerFunc(func(ctx context.Context, u Update) error {
		switch u.ID {
		case base:
			slowActive.Store(true)
			close(slowStarted)
			select {
			case <-slowRelease:
			case <-ctx.Done():
				return ctx.Err()
			}
			slowActive.Store(false)
		case base + 1:
			if slowActive.Load() {
				overlap.Store(true)
			}
		case base + 2:
			close(fastDone)
		}
		return nil
	})
	queue := NewQueue(db.DB, nil, handler, QueueConfig{ShardCount: 2, PollInterval: 20 * time.Millisecond, HandlerTimeout: 15 * time.Second, ShutdownTimeout: time.Second})
	for i := int64(0); i < 3; i++ {
		group := int64(-950001)
		if i == 2 {
			group = -950002
		}
		raw, _ := json.Marshal(Update{ID: base + i, Message: &Message{Chat: Chat{ID: group}}})
		if err := queue.Enqueue(ctx, base+i, raw); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	go func() { queue.Run(ctx); close(done) }()
	wait := func(channel <-chan struct{}, label string) {
		t.Helper()
		select {
		case <-channel:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s did not run", label)
		}
	}
	wait(slowStarted, "slow group")
	wait(fastDone, "other group while slow group blocked")
	close(slowRelease)
	deadline := time.Now().Add(10 * time.Second)
	for {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM telegram_update_queue WHERE update_id BETWEEN ? AND ? AND status='done'", base, base+2).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queue did not finish")
		}
		time.Sleep(25 * time.Millisecond)
	}
	cancel()
	wait(done, "shutdown")
	if overlap.Load() {
		t.Fatal("same group handled concurrently")
	}
	if _, err := db.ExecContext(context.Background(), "DELETE FROM telegram_update_queue WHERE update_id BETWEEN ? AND ?", base, base+2); err != nil {
		t.Fatal(fmt.Errorf("fixture cleanup: %w", err))
	}
}

func TestMySQLQueueDispatchesWithoutPollDelay(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := database.Open(ctx, config.Load())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	base := time.Now().UnixMilli()
	group := -base
	t.Cleanup(func() {
		for _, table := range []string{"telegram_update_queue", "telegram_queue_group_order"} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE group_id=?", group)
		}
	})
	handled := make(chan int64, 2)
	queue := NewQueue(db.DB, nil, HandlerFunc(func(_ context.Context, update Update) error {
		if update.Message != nil && update.Message.Chat.ID == group {
			handled <- update.ID
		}
		return nil
	}), QueueConfig{ShardCount: 2, PollInterval: time.Hour, HandlerTimeout: 15 * time.Second, ShutdownTimeout: time.Second})
	done := make(chan struct{})
	go func() { queue.Run(ctx); close(done) }()
	// The poll ticker never fires during this test: the first update must be
	// claimed on enqueue and the second, same-group update when the first ends.
	for i := int64(0); i < 2; i++ {
		raw, _ := json.Marshal(Update{ID: base + i, Message: &Message{Chat: Chat{ID: group}}})
		if err := queue.Enqueue(ctx, base+i, raw); err != nil {
			t.Fatal(err)
		}
	}
	for i := int64(0); i < 2; i++ {
		select {
		case id := <-handled:
			if id != base+i {
				t.Fatalf("handled %d, want %d", id, base+i)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("update %d waited for the poll interval", base+i)
		}
	}
	cancel()
	<-done
}
