package telegramproxy

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, raw := range []string{"http://proxy.example", "socks5://proxy.example:1080", "http://user:pass%40word@[::1]:3128"} {
		if u, err := Parse(raw); err != nil || u == nil {
			t.Errorf("Parse(%q) failed", raw)
		}
	}
	if u, err := Parse(" "); u != nil || err != nil {
		t.Fatalf("blank proxy must allow direct connections")
	}
	for _, raw := range []string{
		"proxy.example:1080",
		"https://proxy.example",
		"socks5h://proxy.example",
		"http://",
		"socks5://:1080",
		"http://proxy.example:0",
		"http://proxy.example:65536",
		"http://proxy.example:",
		"http://::1:3128",
		"http://user:secret@proxy.example/path",
		"socks5://user:secret@proxy.example?query",
		"socks5://user:secret@proxy.example#",
		"socks5://:secret@proxy.example",
	} {
		if u, err := Parse(raw); err == nil || u != nil || strings.Contains(err.Error(), "secret") {
			t.Error("invalid proxy URL accepted or included in the error")
		}
	}
}
