package bot

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"testing"
	"time"
)

func TestMySQLRetentionKeepsUnfinishedWork(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(cfg, db, store.New(db, time.Second))
	key := fmt.Sprintf("retention:%d", time.Now().UnixNano())
	for _, state := range []string{"pending", "done"} {
		if _, err := db.ExecContext(ctx, "INSERT INTO content_jobs (event_key,chat_id,message_id,payload_json,status,created_at,updated_at) VALUES (?,-970701,1,'{}',?,UTC_TIMESTAMP()-INTERVAL 10 DAY,UTC_TIMESTAMP()-INTERVAL 10 DAY)", key+state, state); err != nil {
			t.Fatal(err)
		}
	}
	const chatID = int64(-970702)
	defer db.ExecContext(ctx, "DELETE FROM moderation_reviews WHERE event_key=?", key)
	defer db.ExecContext(ctx, "DELETE FROM message_versions WHERE chat_id=?", chatID)
	defer db.ExecContext(ctx, "DELETE FROM action_ledger WHERE event_key=?", key+"pending")
	for _, setup := range []struct {
		query string
		args  []any
	}{
		{"INSERT INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json) VALUES (?,?,1,1,'pending evidence','{}')", []any{key, chatID}},
		{"INSERT INTO message_versions (chat_id,message_id,update_id,event_key,updated_at) VALUES (?,1,1,?,UTC_TIMESTAMP()-INTERVAL 10 DAY)", []any{chatID, key}},
		{"INSERT INTO action_ledger (event_key,step_key,method,status,updated_at) VALUES (?,'retention-step','sendMessage','succeeded',UTC_TIMESTAMP()-INTERVAL 100 DAY)", []any{key + "pending"}},
	} {
		if _, err := db.ExecContext(ctx, setup.query, setup.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := runtime.retentionMaintenance(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM content_jobs WHERE event_key IN (?,?)", key+"pending", key+"done").Scan(&count); err != nil || count != 1 {
		t.Fatalf("remaining=%d err=%v", count, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM message_versions WHERE chat_id=?)+(SELECT COUNT(*) FROM action_ledger WHERE event_key=?)", chatID, key+"pending").Scan(&count); err != nil || count != 2 {
		t.Fatalf("unfinished evidence or completed recovery step was removed: %d %v", count, err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM task_heartbeats WHERE task_name IN ('message_delete','verification_expiry','scheduled_restrictions','content_worker','webhook')"); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	runtime.businessHealth(response, httptest.NewRequest("GET", "/health/ready", nil))
	if response.Code != 503 {
		t.Fatalf("missing workers reported ready: %d", response.Code)
	}
	if err := runTaskSafely(ctx, func(context.Context) error { panic("fixture") }); err == nil {
		t.Fatal("panic escaped task recovery")
	}
}
