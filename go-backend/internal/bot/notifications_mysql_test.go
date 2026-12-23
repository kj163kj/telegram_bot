package bot

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/store"
)

// Notices to administrators stay until they are read: only the global self
// delete (自删功能) removes them. A schedule's announcement in the group and a
// ticket's result for its reporter still go after 30 seconds.
func TestMySQLAdminNoticesAreNotDeletedAfterThirtySeconds(t *testing.T) {
	ctx, db, cfg := crBotDB(t)
	const chatID, adminID = int64(-1001009751001), int64(975101)
	run := fmt.Sprint(time.Now().UnixNano())
	messageID := time.Now().UnixNano() % 1_000_000_000
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		result := any(true)
		if strings.HasSuffix(req.URL.Path, "/sendMessage") {
			messageID++
			result = map[string]any{"message_id": messageID}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	data := store.New(db, time.Millisecond)
	t.Cleanup(func() {
		crBotExec(t, db, "DELETE FROM bot_message_delete_queue WHERE chat_id IN (?,?)", chatID, adminID)
		crBotExec(t, db, "DELETE FROM notification_outbox WHERE event_key LIKE ?", "%"+run+"%")
		crBotExec(t, db, "UPDATE settings SET value='0' WHERE `key`='self_delete_enabled'")
	})
	crBotExec(t, db, "UPDATE notification_outbox SET status='failed' WHERE status='pending'")

	const kept = -1
	for _, test := range []struct {
		name, key string
		target    int64
		selfOff   int // seconds until deletion with 自删功能 off
	}{
		{"new group approval", "guard-notice:" + run + ":1:9", adminID, kept},
		{"report, private", "report-notice:" + run + ":9", adminID, kept},
		{"report, @admins in the group", "report-notice:" + run + ":group", chatID, kept},
		{"AI ticket", "ai:" + run + ":5:hash:notice:9", adminID, kept},
		{"appeal or safety ticket", "review-notice:" + run + ":9", adminID, kept},
		{"AI service alert", "ai-service:" + run + ":9", adminID, kept},
		{"ticket result for its reporter", "review:" + run + ":reporter:9", adminID, 30},
		{"schedule announcement in the group", "schedule:" + run + ":1:trigger_message", chatID, 30},
	} {
		for _, selfDelete := range []string{"0", "1"} {
			t.Run(test.name+", self delete "+selfDelete, func(t *testing.T) {
				if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "admin-notices", "self_delete_enabled": selfDelete, "self_delete_minutes": "7"}); err != nil {
					t.Fatal(err)
				}
				crBotExec(t, db, "DELETE FROM bot_message_delete_queue WHERE chat_id IN (?,?)", chatID, adminID)
				key := test.key + ":" + selfDelete
				crBotExec(t, db, "INSERT INTO notification_outbox (event_key,chat_id,payload_json) VALUES (?,?,?)", key, chatID, mustJSON(map[string]any{"chat_id": test.target, "text": "notice"}))
				if err := NewRuntime(cfg, db, data).processNotifications(ctx); err != nil {
					t.Fatal(err)
				}
				var status string
				if err := db.QueryRowContext(ctx, "SELECT status FROM notification_outbox WHERE event_key=?", key).Scan(&status); err != nil || status != "done" {
					t.Fatalf("notice status=%q err=%v", status, err)
				}
				want := test.selfOff
				if selfDelete == "1" {
					want = 7 * 60
				}
				got := kept
				err := db.QueryRowContext(ctx, "SELECT TIMESTAMPDIFF(SECOND,UTC_TIMESTAMP(),delete_at) FROM bot_message_delete_queue WHERE chat_id=? AND status='pending'", test.target).Scan(&got)
				if err != nil && err != sql.ErrNoRows {
					t.Fatal(err)
				}
				if want == kept && got != kept || want != kept && (got < want-5 || got > want+1) {
					t.Fatalf("deletion in %d s, want %d (-1 is never)", got, want)
				}
			})
		}
	}
}
