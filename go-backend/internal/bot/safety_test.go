package bot

import "testing"

func TestMuteRequiresExplicitSafeDuration(t *testing.T) {
	for _, argument := range []string{"", "1s", "59s", "31d", "999999999999999999999d", "reason"} {
		m := &Message{Text: "/mute 123 " + argument}
		if _, _, _, _, err := parseTarget(m, "mute"); err == "" {
			t.Fatalf("accepted unsafe mute: %q", argument)
		}
	}
	for _, argument := range []string{"60s", "30d", "permanent"} {
		if _, _, _, _, err := parseTarget(&Message{Text: "/mute 123 " + argument}, "mute"); err != "" {
			t.Fatalf("rejected %s: %s", argument, err)
		}
	}
}

func TestBotReplyCannotSpoofTarget(t *testing.T) {
	m := &Message{Text: "/ban", ReplyToMessage: &Message{From: &User{ID: 999, IsBot: true}, Text: "ID: 123"}}
	if _, _, _, _, err := parseTarget(m, "ban"); err == "" {
		t.Fatal("trusted arbitrary bot ID text")
	}
}
