package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/reviewcase"
)

// deliverNotices sends the chat's waiting notices, however many other tests
// left in the outbox before them.
func deliverNotices(t *testing.T, r *Runtime, f func(string, ...any) int, chatID int64) {
	t.Helper()
	for i := 0; i < 40 && f("SELECT COUNT(*) FROM notification_outbox WHERE chat_id=? AND status='pending'", chatID) > 0; i++ {
		if err := r.processNotifications(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// Deciding a ticket updates every notice sent for it, once, and an outcome
// is shown only when it happened. A message that somebody else removed
// first does not stop the penalty.
func TestMySQLDecidedTicketUpdatesEveryNotice(t *testing.T) {
	f := newEdgeFixture(t, -1001009753001)
	f.exec("INSERT INTO group_bot_admins (chat_id,user_id,label,active,source,notify_enabled) VALUES (?,?,'Other',1,'manual',1)", f.chatID, f.otherAdmin)
	run := time.Now().UnixNano()
	messageID := run % 1_000_000_000
	ticket := func(source string) int64 {
		t.Helper()
		messageID++
		key := fmt.Sprintf("sync:%d:%d", run, messageID)
		f.exec("INSERT INTO message_versions (chat_id,message_id,update_id,event_key) VALUES (?,?,1,'v1')", f.chatID, messageID)
		f.exec("INSERT INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json,evidence_version,source) VALUES (?,?,?,?,'ad','{\"status\":\"violation\",\"type_key\":\"ad\",\"confidence\":0.6}','v1',?)", key, f.chatID, f.member, messageID, source)
		rows, err := f.runtime.queryMaps(f.ctx, "SELECT * FROM moderation_reviews WHERE event_key=?", key)
		if err != nil || len(rows) != 1 {
			t.Fatalf("ticket: %v", err)
		}
		id := int64(intValue(rows[0]["id"], 0))
		if source == "report" {
			_, err = f.runtime.notifyReport(f.ctx, reportState{CaseID: id, ChatID: f.chatID, MessageID: messageID, TargetID: f.member, ReporterID: 1, Reason: "ad"}, "both")
		} else {
			err = f.runtime.queueReviewNotice(f.ctx, func(ctx context.Context, query string, args ...any) error {
				_, err := f.db.ExecContext(ctx, query, args...)
				return err
			}, rows[0], key+":notice")
		}
		if err != nil {
			t.Fatal(err)
		}
		deliverNotices(t, f.runtime, f.count, f.chatID)
		f.set("member", false)
		return id
	}
	press := func(id int64, choice string) {
		t.Helper()
		f.handle(Update{CallbackQuery: &CallbackQuery{ID: "press", From: User{ID: f.admin, FirstName: "Presser"}, Data: fmt.Sprintf("rv:%d:%s", id, choice),
			Message: &Message{MessageID: 7000, Chat: Chat{ID: f.admin, Type: "private"}}}})
	}
	work := func() {
		t.Helper()
		if err := f.runtime.processReviewDecisions(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	edits := func(chats ...int64) string {
		t.Helper()
		f.mu.Lock()
		defer f.mu.Unlock()
		var found []string
		for _, call := range f.sent {
			if strings.HasPrefix(call, "editMessageText ") {
				found = append(found, call)
			}
		}
		all := strings.Join(found, "\n")
		if len(found) != len(chats) || strings.Contains(all, "reply_markup") {
			t.Fatalf("%d edits, want %d without buttons:\n%s", len(found), len(chats), all)
		}
		for _, chat := range chats {
			if !strings.Contains(all, fmt.Sprintf(`"chat_id":%d`, chat)) {
				t.Fatalf("notice in chat %d not updated:\n%s", chat, all)
			}
		}
		return all
	}

	// The message is already gone: the mute still applies.
	id := ticket("ai")
	f.set("member", true)
	press(id, reviewChoiceSuggested)
	edits() // nothing is claimed before it happened
	work()
	if f.calls("restrictChatMember") != 1 || f.count("SELECT COUNT(*) FROM moderation_reviews WHERE id=? AND status='resolved' AND decision_status='done'", id) != 1 {
		t.Fatalf("message gone: restricts=%d, ticket not resolved", f.calls("restrictChatMember"))
	}
	if text := edits(f.admin, f.otherAdmin); !strings.Contains(text, "已处理") || !strings.Contains(text, "Presser：删除消息并永久禁言") || strings.Contains(text, "未能执行") {
		t.Fatalf("handled notices:\n%s", text)
	}
	work()
	f.runtime.noticesSynced = nil // a restarted bot
	work()
	edits(f.admin, f.otherAdmin)

	// The message was edited after the ticket: nothing is done, and the
	// notices say so.
	id = ticket("ai")
	f.exec("UPDATE message_versions SET event_key='v2' WHERE chat_id=? AND message_id=?", f.chatID, messageID)
	press(id, reviewChoiceSuggested)
	work()
	if text := edits(f.admin, f.otherAdmin); f.calls("restrictChatMember") != 0 || !strings.Contains(text, "未能执行") || !strings.Contains(text, "编辑过") || strings.Contains(text, "已处理") {
		t.Fatalf("failed decision: restricts=%d\n%s", f.calls("restrictChatMember"), text)
	}

	// 判为正常 needs no worker.
	id = ticket("ai")
	press(id, reviewChoiceClean)
	if text := edits(f.admin, f.otherAdmin); !strings.Contains(text, "Presser：判为正常") {
		t.Fatalf("clean ticket:\n%s", text)
	}

	// A report closed on the admin site updates the copy in the group too.
	id = ticket("report")
	if err := reviewcase.Submit(f.ctx, f.db, id, reviewcase.Actor{Kind: "backend", ID: 1}, reviewcase.Decision{Status: "rejected", Action: "none", Resolution: "误报 <b>"}); err != nil {
		t.Fatal(err)
	}
	work()
	if text := edits(f.admin, f.otherAdmin, f.chatID); !strings.Contains(text, `不处罚（误报 \u0026lt;b\u0026gt;）`) {
		t.Fatalf("report closed on the admin site:\n%s", text)
	}
}
