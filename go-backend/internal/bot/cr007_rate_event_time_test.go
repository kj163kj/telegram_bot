package bot

import (
	"testing"
	"time"
)

func TestCR007RateMessageFreshness(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name   string
		age    time.Duration
		window time.Duration
		fresh  bool
	}{
		{"live message", 5 * time.Second, time.Minute, true},
		{"outside short window", 11 * time.Second, 10 * time.Second, false},
		{"window boundary", time.Minute, time.Minute, false},
		{"long configured window cannot punish backlog", 2 * time.Minute, time.Hour, false},
		{"future timestamp cannot poison history", -time.Minute, time.Minute, false},
		{"small clock skew", -2 * time.Second, time.Minute, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			message := &Message{Date: now.Add(-test.age).Unix()}
			at, fresh := rateMessageTime(message, now, test.window)
			if fresh != test.fresh {
				t.Fatalf("fresh=%v want %v", fresh, test.fresh)
			}
			if fresh && at.After(now) {
				t.Fatal("accepted future timestamp was not bounded")
			}
			if fresh && test.age > 0 && !at.Equal(time.Unix(message.Date, 0)) {
				t.Fatal("event time was replaced with processing time")
			}
		})
	}
}
