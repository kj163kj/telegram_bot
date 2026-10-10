package bot

import (
	"testing"
	"unicode/utf8"
)

func TestTruncateKeepsCompleteUnicodeEvidence(t *testing.T) {
	text := "举报消息"
	if got := truncate(text, 3); got != "举报消" || !utf8.ValidString(got) {
		t.Fatalf("invalid evidence truncation: %q", got)
	}
	if got := truncate(text, 10); got != text {
		t.Fatalf("short evidence changed: %q", got)
	}
}
