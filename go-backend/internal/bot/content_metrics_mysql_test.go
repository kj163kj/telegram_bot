package bot

import (
	"context"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

// The metrics show how long content jobs wait behind earlier jobs of their
// group, the cost of running each group's AI checks in order.
func TestMySQLContentQueueMetrics(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	chat := -int64(1_009_700_000_000) - time.Now().UnixNano()%1_000_000
	t.Cleanup(func() { db.ExecContext(context.Background(), "DELETE FROM content_jobs WHERE chat_id=?", chat) })
	for i := 0; i < 3; i++ {
		if _, err := db.ExecContext(ctx, "INSERT INTO content_jobs (event_key,chat_id,message_id,payload_json,status,created_at) VALUES (?,?,?,'{}','pending',UTC_TIMESTAMP()-INTERVAL 600 SECOND)", "metrics-"+strconv.FormatInt(chat, 10)+"-"+strconv.Itoa(i), chat, i+1); err != nil {
			t.Fatal(err)
		}
	}
	runtime := NewRuntime(cfg, db, store.New(db, time.Second))
	out := httptest.NewRecorder()
	runtime.businessMetrics(out, httptest.NewRequest("GET", "/metrics", nil))
	body := out.Body.String()
	value := func(name string) int64 {
		match := regexp.MustCompile(`(?m)^nmverify_` + name + ` (\d+)$`).FindStringSubmatch(body)
		if match == nil {
			t.Fatalf("metric %s missing:\n%s", name, body)
		}
		n, _ := strconv.ParseInt(match[1], 10, 64)
		return n
	}
	if wait := value("content_oldest_wait_seconds"); wait < 600 {
		t.Fatalf("oldest wait=%d, want at least 600", wait)
	}
	if backlog := value("content_max_group_backlog"); backlog < 3 {
		t.Fatalf("group backlog=%d, want at least 3", backlog)
	}
	value("content_max_latency_seconds_1h")
}
