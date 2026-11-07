package bot

import (
	"testing"
	"time"

	"telegram-verify/go-backend/internal/store"
)

func TestCR013MySQLFailedContentRetainsCurrentVersionUntilPurge(t *testing.T) {
	ctx, db, cfg := crBotDB(t)
	runtime := NewRuntime(cfg, db, store.New(db, time.Millisecond))
	base := time.Now().UnixMicro()
	for index, test := range []struct {
		name      string
		state     string
		ageDays   int
		edited    bool
		retained  bool
		completed string
	}{
		{"retry failed after three days", "failed", 3, false, true, "done"},
		{"latest edit remains authoritative", "failed", 3, true, true, "superseded"},
		{"review keeps evidence", "needs_review", 3, false, true, ""},
		{"expired failed task releases evidence", "failed", 8, false, false, ""},
		{"completed task releases evidence", "done", 3, false, false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			chatID := -base - int64(index)
			t.Cleanup(func() {
				for _, table := range []string{"content_jobs", "message_versions", "moderation_message_log", "groups"} {
					crBotExec(t, db, "DELETE FROM `"+table+"` WHERE chat_id=?", chatID)
				}
			})
			crBotExec(t, db, "INSERT INTO `groups` (chat_id,enabled) VALUES (?,1)", chatID)
			// Empty content still records the message after the version guard.
			// That insert proves retry reached processing without calling Telegram.
			message := &Message{MessageID: 1, Chat: Chat{ID: chatID, Type: "supergroup"}, From: &User{ID: 42}}
			key := messageEventKey(message)
			current := key
			if test.edited {
				edited := *message
				edited.Text = "new clean edit"
				current = messageEventKey(&edited)
			}
			crBotExec(t, db, "INSERT INTO message_versions (chat_id,message_id,update_id,event_key,updated_at) VALUES (?,1,2,?,UTC_TIMESTAMP()-INTERVAL ? DAY)", chatID, current, test.ageDays)
			crBotExec(t, db, "INSERT INTO content_jobs (event_key,chat_id,message_id,payload_json,status,created_at,updated_at) VALUES (?,?,1,?,?,UTC_TIMESTAMP()-INTERVAL ? DAY,UTC_TIMESTAMP()-INTERVAL ? DAY)", key, chatID, mustJSON(message), test.state, test.ageDays, test.ageDays)
			if err := runtime.retentionMaintenance(ctx); err != nil {
				t.Fatal(err)
			}
			var versions int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM message_versions WHERE chat_id=?", chatID).Scan(&versions); err != nil || (versions == 1) != test.retained {
				t.Fatalf("retained versions=%d want retained=%v err=%v", versions, test.retained, err)
			}
			if test.completed == "" {
				return
			}
			crBotExec(t, db, "UPDATE content_jobs SET status='pending',attempts=0,available_at=UTC_TIMESTAMP() WHERE event_key=?", key)
			if err := runtime.processNextContentJobForChat(ctx, chatID); err != nil {
				t.Fatal(err)
			}
			var state string
			if err := db.QueryRowContext(ctx, "SELECT status FROM content_jobs WHERE event_key=?", key).Scan(&state); err != nil || state != test.completed {
				t.Fatalf("retry state=%s want %s err=%v", state, test.completed, err)
			}
			var logged int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM moderation_message_log WHERE chat_id=?", chatID).Scan(&logged); err != nil || logged != boolInt(!test.edited) {
				t.Fatalf("message processing evidence=%d edited=%v err=%v", logged, test.edited, err)
			}
			var saved string
			if err := db.QueryRowContext(ctx, "SELECT event_key FROM message_versions WHERE chat_id=?", chatID).Scan(&saved); err != nil || saved != current {
				t.Fatalf("retry replaced authoritative edit: %q %v", saved, err)
			}
		})
	}
}
