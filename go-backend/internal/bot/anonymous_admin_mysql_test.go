package bot

import (
	"context"
	"fmt"
	"testing"
)

// Telegram names GroupAnonymousBot as the sender of an anonymous
// administrator's messages, and a member lookup says that account is not in
// the group. Such messages are handled as any administrator's: the AI review
// skips them or, with 跳过管理员发言 off, leaves them to a person; keyword rules
// never delete or punish them.
func TestMySQLAnonymousAdminIsTreatedAsAnAdministrator(t *testing.T) {
	f := newEdgeFixture(t, -1001009750001)
	t.Cleanup(func() {
		_, _ = f.db.ExecContext(context.Background(), "DELETE FROM keyword_rules WHERE chat_id=?", f.chatID)
	})
	id := int64(200)
	send := func(from *User, sender *Chat, text string) {
		t.Helper()
		id++
		f.set("left", false)
		f.exec("DELETE FROM admin_logs WHERE chat_id=?", f.chatID)
		f.runtime.invalidateCaches(f.chatID)
		message := f.message(id, text)
		message.From, message.SenderChat = from, sender
		f.handle(Update{Message: message})
		f.process()
	}
	anonymous := &User{ID: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"}
	group := &Chat{ID: f.chatID, Type: "supergroup", Title: "Edges"}
	reviewed := func() int {
		return f.count("SELECT COUNT(*) FROM admin_logs WHERE chat_id=? AND event_type='ai_review_completed'", f.chatID)
	}
	untouched := func(when string) {
		t.Helper()
		if f.calls("deleteMessage") != 0 || f.calls("restrictChatMember") != 0 || f.calls("banChatMember") != 0 {
			t.Fatalf("%s: deletes=%d restricts=%d bans=%d, want none", when, f.calls("deleteMessage"), f.calls("restrictChatMember"), f.calls("banChatMember"))
		}
	}

	for _, includeBots := range []int{0, 1} {
		f.exec("UPDATE spam_filter_settings SET skip_admins=1,include_bots=? WHERE chat_id=?", includeBots, f.chatID)
		send(anonymous, group, "new offer, buy now")
		untouched("administrators skipped")
		if reviewed() != 0 {
			t.Fatalf("include_bots=%d: an anonymous administrator reached the AI review", includeBots)
		}

		f.exec("UPDATE spam_filter_settings SET skip_admins=0 WHERE chat_id=?", f.chatID)
		send(anonymous, group, "another offer, buy now")
		untouched("administrators reviewed")
		if n := f.count("SELECT COUNT(*) FROM moderation_reviews WHERE chat_id=? AND message_id=? AND JSON_UNQUOTE(JSON_EXTRACT(result_json,'$.review_reason'))=?", f.chatID, id, reviewSenderAdmin); n != 1 {
			t.Fatalf("include_bots=%d: %d tickets for an anonymous administrator, want 1", includeBots, n)
		}
	}

	// Another bot, or a message sent as a channel, is reviewed only with
	// 识别机器人发言 on.
	f.exec("UPDATE spam_filter_settings SET skip_admins=1,include_bots=0 WHERE chat_id=?", f.chatID)
	send(&User{ID: f.member, IsBot: true, Username: "other_bot"}, nil, "first bot offer, buy now")
	send(&User{ID: 136817688, IsBot: true, Username: "Channel_Bot"}, &Chat{ID: f.chatID - 1, Type: "channel"}, "channel offer, buy now")
	if reviewed() != 0 {
		t.Fatal("a bot or channel was reviewed with 识别机器人发言 off")
	}
	f.exec("UPDATE spam_filter_settings SET skip_admins=1,include_bots=1 WHERE chat_id=?", f.chatID)
	send(&User{ID: f.member, IsBot: true, Username: "other_bot"}, nil, "bot offer, buy now")
	if reviewed() != 1 || f.calls("deleteMessage") != 1 {
		t.Fatalf("another bot: reviews=%d deletes=%d, want 1 and 1", reviewed(), f.calls("deleteMessage"))
	}

	f.exec("UPDATE spam_filter_settings SET enabled=0 WHERE chat_id=?", f.chatID)
	for _, ignoreAdmins := range []int{0, 1} {
		f.exec("DELETE FROM keyword_rules WHERE chat_id=?", f.chatID)
		f.exec("INSERT INTO keyword_rules (chat_id,pattern,action,delete_message,ignore_admins,active) VALUES (?,'badword','perm_mute',1,?,1)", f.chatID, ignoreAdmins)
		send(anonymous, group, "badword")
		untouched("keyword rule")
	}

	// Any administrator, and only an administrator, may close the reply to a
	// command sent anonymously. Otherwise only its sender may.
	for _, test := range []struct {
		name          string
		sender, press int64
		want          int
	}{
		{"anonymous command, member", groupAnonymousBotID, f.member, 0},
		{"anonymous command, administrator", groupAnonymousBotID, f.admin, 1},
		{"member's command, the member", f.member, f.member, 1},
		{"member's command, an administrator", f.member, f.admin, 0},
	} {
		f.set("member", false)
		f.handle(Update{CallbackQuery: &CallbackQuery{ID: "close", From: User{ID: test.press}, Data: fmt.Sprintf("command_close:%d", test.sender),
			Message: &Message{MessageID: 7000, Chat: *group}}})
		if got := f.calls("deleteMessage"); got != test.want {
			t.Fatalf("%s: deletes=%d, want %d", test.name, got, test.want)
		}
	}

	// A command or a ticket naming that account is refused as well.
	if f.runtime.mayPunish(f.ctx, f.chatID, groupAnonymousBotID) || f.runtime.targetStanding(f.ctx, f.chatID, groupAnonymousBotID) != standingAdmin {
		t.Fatal("the anonymous administrators' account may be punished")
	}
}
