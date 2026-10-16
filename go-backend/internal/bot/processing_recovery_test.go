package bot

import "testing"

func TestSafetyRulesCannotDowngradePunishment(t *testing.T) {
	for _, tc := range []struct {
		current, next, want               string
		minutes, nextMinutes, wantMinutes int
	}{
		{"temp_mute", "observe", "temp_mute", 10, 1, 10},
		{"warn", "temp_mute", "temp_mute", 10, 20, 20},
		{"temp_mute", "temp_mute", "temp_mute", 30, 10, 30},
	} {
		got, minutes := mergeSafetyAction(tc.current, tc.minutes, tc.next, tc.nextMinutes)
		if got != tc.want || minutes != tc.wantMinutes {
			t.Fatalf("got %s %d, want %s %d", got, minutes, tc.want, tc.wantMinutes)
		}
	}
}

func TestHiddenLinksHaveDistinctFingerprints(t *testing.T) {
	a := &Message{Text: "点击这里", Entities: []Entity{{Type: "text_link", URL: "https://example.com/a"}}}
	b := &Message{Text: "点击这里", Entities: []Entity{{Type: "text_link", URL: "https://example.com/b"}}}
	if contentFingerprint(a) == contentFingerprint(b) {
		t.Fatal("different hidden URLs collapsed")
	}
	if contentFingerprint(a) != contentFingerprint(a) {
		t.Fatal("fingerprint unstable")
	}
}

func TestContextSeparatesTopicsAndReplacesEdits(t *testing.T) {
	r := &Runtime{}
	chat := int64(-989801)
	defer r.forgetContext(chat, 1)
	defer r.forgetContext(chat, 2)
	a := &Message{Chat: Chat{ID: chat}, MessageThreadID: 10, MessageID: 1, From: &User{ID: 1}, Text: "original"}
	r.rememberContext(a)
	b := *a
	b.MessageThreadID = 20
	b.MessageID = 2
	b.Text = "other topic"
	r.rememberContext(&b)
	a.Text = "edited"
	r.rememberContext(a)
	contexts.mu.Lock()
	if len(contexts.values[[2]int64{chat, 10}]) != 1 || contexts.values[[2]int64{chat, 10}][0]["text"] != "edited" || len(contexts.values[[2]int64{chat, 20}]) != 1 {
		t.Error("context mixed topics or retained stale edit")
	}
	contexts.mu.Unlock()
	r.forgetContext(chat, 1)
	contexts.mu.Lock()
	defer contexts.mu.Unlock()
	if len(contexts.values[[2]int64{chat, 10}]) != 0 {
		t.Error("deleted evidence remained in context")
	}
}
