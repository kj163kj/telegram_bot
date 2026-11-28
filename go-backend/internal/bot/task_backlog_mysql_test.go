package bot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

// An unknown ban whose member is banned is confirmed without being sent
// again; unresolved deletions and failed scheduled deletions older than 48
// hours are archived; recent ones are left alone.
func TestMySQLTaskBacklogMaintenance(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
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
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "task-backlog"}); err != nil {
		t.Fatal(err)
	}
	const chatID, userID = int64(-1001009745001), int64(974502)
	var banCalls atomic.Int32
	var banned atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		switch method {
		case "banChatMember":
			banCalls.Add(1)
			http.Error(w, "bad gateway", http.StatusBadGateway)
		case "getChatMember":
			status := "member"
			if banned.Load() {
				status = "kicked"
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"` + status + `","until_date":0,"user":{"id":974502}}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	runtime := NewRuntime(cfg, db, data)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	cleanup := func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM action_ledger WHERE event_key LIKE 'backlog-test:%'")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM bot_message_delete_queue WHERE chat_id=?", chatID)
	}
	cleanup()
	t.Cleanup(cleanup)

	// A ban whose response was lost becomes unknown.
	err = runtime.tg.Call(actions.WithEvent(ctx, db, "backlog-test:ban"), "banChatMember", map[string]any{"chat_id": chatID, "user_id": userID, "until_date": 0, "revoke_messages": false}, nil)
	if err == nil {
		t.Fatal("ban through a failing relay did not fail")
	}
	var status string
	if err := db.QueryRowContext(ctx, "SELECT status FROM action_ledger WHERE event_key='backlog-test:ban'").Scan(&status); err != nil || status != "unknown" {
		t.Fatalf("ban status=%q err=%v, want unknown", status, err)
	}
	exec("UPDATE action_ledger SET updated_at=UTC_TIMESTAMP()-INTERVAL 1 HOUR WHERE event_key='backlog-test:ban'")
	exec("INSERT INTO action_ledger (event_key,step_key,method,payload_json,status,updated_at) VALUES ('backlog-test:old-delete','s','deleteMessage','{}','unknown',UTC_TIMESTAMP()-INTERVAL 49 HOUR)")
	exec("INSERT INTO action_ledger (event_key,step_key,method,payload_json,status,updated_at) VALUES ('backlog-test:new-delete','s','deleteMessage','{}','unknown',UTC_TIMESTAMP()-INTERVAL 1 HOUR)")
	exec("INSERT INTO bot_message_delete_queue (chat_id,message_id,delete_at,status,created_at) VALUES (?,1,UTC_TIMESTAMP()-INTERVAL 49 HOUR,'failed',UTC_TIMESTAMP()-INTERVAL 49 HOUR)", chatID)
	exec("INSERT INTO bot_message_delete_queue (chat_id,message_id,delete_at,status,created_at) VALUES (?,2,UTC_TIMESTAMP()-INTERVAL 1 HOUR,'failed',UTC_TIMESTAMP()-INTERVAL 1 HOUR)", chatID)

	// Not banned yet: the action stays unknown and nothing is sent again.
	if err := runtime.taskBacklogMaintenance(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT status FROM action_ledger WHERE event_key='backlog-test:ban'").Scan(&status); err != nil || status != "unknown" {
		t.Fatalf("unconfirmed ban status=%q, want unknown", status)
	}
	banned.Store(true)
	if err := runtime.taskBacklogMaintenance(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT status FROM action_ledger WHERE event_key='backlog-test:ban'").Scan(&status); err != nil || status != "succeeded" {
		t.Fatalf("confirmed ban status=%q err=%v, want succeeded", status, err)
	}
	if n := banCalls.Load(); n != 1 {
		t.Fatalf("banChatMember sent %d times, want only the original call", n)
	}
	archived := func(query string, args ...any) bool {
		t.Helper()
		var at *time.Time
		if err := db.QueryRowContext(ctx, query, args...).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at != nil
	}
	if !archived("SELECT archived_at FROM action_ledger WHERE event_key='backlog-test:old-delete'") {
		t.Fatal("a 49-hour-old unknown deletion was not archived")
	}
	if archived("SELECT archived_at FROM action_ledger WHERE event_key='backlog-test:new-delete'") {
		t.Fatal("a recent unknown deletion was archived")
	}
	if !archived("SELECT archived_at FROM bot_message_delete_queue WHERE chat_id=? AND message_id=1", chatID) {
		t.Fatal("a 49-hour-old failed deletion was not archived")
	}
	if archived("SELECT archived_at FROM bot_message_delete_queue WHERE chat_id=? AND message_id=2", chatID) {
		t.Fatal("a recent failed deletion was archived")
	}
}
