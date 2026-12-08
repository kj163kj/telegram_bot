package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestUnsafeRestrictionDeadlinesNeverReachTelegram(t *testing.T) {
	for _, method := range []string{"restrictChatMember", "banChatMember"} {
		for _, remaining := range []time.Duration{-time.Minute, 15 * time.Second, 35 * time.Second, 367 * 24 * time.Hour} {
			t.Run(method+"/"+remaining.String(), func(t *testing.T) {
				calls := 0
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls++
					_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
				}))
				defer upstream.Close()
				client := NewClient(upstream.URL, staticToken("fixture"), 20*time.Second)
				err := client.Call(context.Background(), method, map[string]any{
					"chat_id": -1, "user_id": 2, "until_date": time.Now().Add(remaining).Unix(),
				}, nil)
				if !errors.Is(err, ErrUnsafeDeadline) || client.IsRetryable(err) || calls != 0 {
					t.Fatalf("deadline=%v err=%v calls=%d", remaining, err, calls)
				}
			})
		}
	}
}

func TestObservedMemberOnlyConfirmsCompleteRestoration(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"member"}}`))
	}))
	defer upstream.Close()
	client := NewClient(upstream.URL, staticToken("fixture"), time.Second)
	all := map[string]any{}
	for _, field := range []string{
		"can_send_messages", "can_send_audios", "can_send_documents", "can_send_photos",
		"can_send_videos", "can_send_video_notes", "can_send_voice_notes", "can_send_polls",
		"can_send_other_messages", "can_add_web_page_previews", "can_change_info",
		"can_invite_users", "can_pin_messages", "can_manage_topics",
	} {
		all[field] = true
	}
	for _, tc := range []struct {
		name        string
		permissions map[string]any
		until       int64
		want        bool
	}{
		{"full restoration", all, 0, true},
		{"partial restoration", map[string]any{"can_send_messages": true}, 0, false},
		{"mute", map[string]any{"can_send_messages": false}, 0, false},
		{"temporary intent", all, time.Now().Add(time.Hour).Unix(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{"chat_id": -1, "user_id": 2, "permissions": tc.permissions, "until_date": tc.until})
			if err != nil {
				t.Fatal(err)
			}
			confirmed, err := client.reconcileMutation(context.Background(), "restrictChatMember", json.RawMessage(raw))
			if err != nil || confirmed != tc.want {
				t.Fatalf("confirmed=%v want=%v err=%v", confirmed, tc.want, err)
			}
		})
	}
}

// A ban as short as ShortestRestriction passes the deadline check, so a
// cooldown of a single minute can be applied as it is.
func TestShortestRestrictionPassesTheDeadlineCheck(t *testing.T) {
	for _, timeout := range []time.Duration{time.Second, 20 * time.Second} {
		client := NewClient("http://127.0.0.1", nil, timeout)
		shortest := client.ShortestRestriction()
		if shortest > time.Minute && timeout <= 20*time.Second {
			t.Fatalf("timeout %s: shortest restriction %s exceeds a one-minute cooldown", timeout, shortest)
		}
		now := time.Now()
		raw, _ := json.Marshal(map[string]any{"until_date": now.Add(shortest).Unix()})
		if err := validateRestrictionDeadline("banChatMember", raw, now.Add(2*time.Second), timeout); err != nil {
			t.Fatalf("timeout %s: a ban of %s was refused: %v", timeout, shortest, err)
		}
	}
}
