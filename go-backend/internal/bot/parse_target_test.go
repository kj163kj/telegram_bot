package bot

import "testing"

// A command that replies to an anonymous administrator is told that the
// target is protected, as for a named one, not asked for a target or an ID.
func TestReplyToAnonymousAdministratorIsProtected(t *testing.T) {
	group := Chat{ID: -1001000000001, Type: "supergroup"}
	reply := &Message{MessageID: 5, Chat: group, SenderChat: &group, From: &User{ID: groupAnonymousBotID, IsBot: true}}
	for command, text := range map[string]string{"ban": "/ban spam", "kick": "/kick", "warn": "/warn", "mute": "/mute 10m spam", "dban": "/dban spam", "unmute": "/unmute"} {
		if id, _, _, _, problem := parseTarget(&Message{MessageID: 6, Chat: group, Text: text, ReplyToMessage: reply}, command); id != 0 || problem != protectedTargetReply {
			t.Errorf("%s: target %d, reply %q", text, id, problem)
		}
	}
	if id, _, reason, _, problem := parseTarget(&Message{MessageID: 6, Chat: group, Text: "/ban 42 spam", ReplyToMessage: reply}, "ban"); id != 42 || reason != "spam" || problem != "" {
		t.Errorf("explicit ID: target %d, reason %q, reply %q", id, reason, problem)
	}
	if _, _, _, _, problem := parseTarget(&Message{MessageID: 6, Chat: group, Text: "/ban spam"}, "ban"); problem != "用户 ID 格式不正确" {
		t.Errorf("no reply: %q", problem)
	}
}
