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
		if got := matchingControlledType(&test.message, map[string]any{}, map[string]bool{"bot": false}); got != "" {
			t.Errorf("%s: matched %q while the type is off", test.name, got)
		}
	}
}

// 纯自定义表情消息 matches only a message that is nothing but custom emoji.
func TestOnlyCustomEmojiType(t *testing.T) {
	// 🐬 is two UTF-16 units and one custom emoji.
	emoji := func(offset, length int) Entity {
		return Entity{Type: "custom_emoji", Offset: offset, Length: length}
	}
	for _, test := range []struct {
		name    string
		message Message
		want    bool
	}{
		{"one", Message{Text: "🐬", Entities: []Entity{emoji(0, 2)}}, true},
		{"several", Message{Text: "🐬🐬🐬", Entities: []Entity{emoji(0, 2), emoji(2, 2), emoji(4, 2)}}, true},
		{"spaces and line breaks between", Message{Text: " 🐬 🐬\n🐬 ", Entities: []Entity{emoji(1, 2), emoji(4, 2), emoji(7, 2)}}, true},
		{"invisible characters between", Message{Text: "🐬\u200b🐬", Entities: []Entity{emoji(0, 2), emoji(3, 2)}}, true},
		{"blank Braille and Hangul filler between", Message{Text: "🐬\u2800\u3164🐬", Entities: []Entity{emoji(0, 2), emoji(4, 2)}}, true},
		{"a variation selector left outside", Message{Text: "🐬\ufe0f", Entities: []Entity{emoji(0, 2)}}, true},
		{"a full stop between", Message{Text: "🐬.🐬", Entities: []Entity{emoji(0, 2), emoji(3, 2)}}, false},
		{"also bold", Message{Text: "🐬", Entities: []Entity{{Type: "bold", Offset: 0, Length: 2}, emoji(0, 2)}}, true},
		{"several units", Message{Text: "❤️‍🔥", Entities: []Entity{emoji(0, 5)}}, true},
		{"words before", Message{Text: "你好🐬", Entities: []Entity{emoji(2, 2)}}, false},
		{"words after", Message{Text: "🐬测速", Entities: []Entity{emoji(0, 2)}}, false},
		{"one letter among many", Message{Text: "🐬🐬a🐬", Entities: []Entity{emoji(0, 2), emoji(2, 2), emoji(5, 2)}}, false},
		{"an ordinary emoji beside it", Message{Text: "🐬😀", Entities: []Entity{emoji(0, 2)}}, false},
		{"ordinary emoji only", Message{Text: "😀😀"}, false},
		{"caption under a photo", Message{Photo: []byte(`[{}]`), Caption: "🐬", CaptionEntities: []Entity{emoji(0, 2)}}, false},
		{"positions outside the text", Message{Text: "hi", Entities: []Entity{emoji(-3, 2), emoji(5, 9)}}, false},
		{"no text", Message{Entities: []Entity{emoji(0, 2)}}, false},
	} {
		got := matchingControlledType(&test.message, map[string]any{}, map[string]bool{"custom_emoji": true}) == "custom_emoji"
		if got != test.want {
			t.Errorf("%s: matched=%v, want %v", test.name, got, test.want)
		}
		if got := matchingControlledType(&test.message, map[string]any{}, map[string]bool{"custom_emoji": false}); got != "" {
			t.Errorf("%s: matched %q while the type is off", test.name, got)
		}
	}
}
