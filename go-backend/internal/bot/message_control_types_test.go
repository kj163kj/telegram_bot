package bot

import "testing"

// 通过机器人发送的消息 is a member's message sent through an inline bot, not a
// message whose sender Telegram names as a bot: a channel's message and
// another bot's own message are left to their own settings.
func TestSentViaBotType(t *testing.T) {
	chat := Chat{ID: -1001000000001, Type: "supergroup"}
	channel := &Chat{ID: -1001000000002, Type: "channel"}
	member, bot := &User{ID: 1}, &User{ID: 2, IsBot: true, Username: "speed_bot"}
	for _, test := range []struct {
		name    string
		message Message
		want    string
	}{
		{"member through an inline bot", Message{From: member, ViaBot: bot, Text: "result"}, "bot"},
		{"channel identity", Message{From: &User{ID: 136817688, IsBot: true}, SenderChat: channel, Text: "hi"}, ""},
		{"another bot's own message", Message{From: bot, Text: "100 Mbps", EditDate: 1}, ""},
		{"ordinary message", Message{From: member, Text: "hi"}, ""},
	} {
		test.message.Chat = chat
		if got := matchingControlledType(&test.message, map[string]any{}, map[string]bool{"bot": true}); got != test.want {
			t.Errorf("%s: type %q, want %q", test.name, got, test.want)
		}
	}
}
