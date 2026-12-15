package discussion

import (
	"strings"
	"testing"
)

func TestDiscussionKeyboard(t *testing.T) {
	s := Settings{Columns: 2, ButtonsEnabled: true, Buttons: []Button{
		{"  官网  ", " https://example.com/ "}, {"群组", "tg://resolve?domain=example"}, {"文档", "http://example.com/docs"},
	}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	rows := s.Keyboard()
	if len(rows) != 2 || len(rows[0]) != 2 || len(rows[1]) != 1 || rows[0][0] != (Button{"官网", "https://example.com/"}) || rows[1][0].Text != "文档" {
		t.Fatalf("bad rows %+v", rows)
	}
	for _, invalid := range []Settings{
		{Columns: 0}, {Columns: 5}, {Columns: 2, ButtonsEnabled: true}, {Columns: 1, Buttons: make([]Button, 9)},
	} {
		if invalid.Validate() == nil {
			t.Errorf("accepted %+v", invalid)
		}
	}
	for _, b := range []Button{
		{"   ", "https://t.me"}, {"a\nb", "https://t.me"}, {strings.Repeat("字", 65), "https://t.me"},
		{"x", "javascript:alert(1)"}, {"x", "https:///aaa"}, {"x", "https://x a.com"}, {"x", "https://a@t.me"},
	} {
		s.Buttons = []Button{b}
		if s.Validate() == nil {
			t.Errorf("accepted %+v", b)
		}
	}
}
