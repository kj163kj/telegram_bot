package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type staticToken string

func (s staticToken) BotToken(context.Context) (string, error) { return string(s), nil }

func TestCallParsesRetryAfter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":3}}`))
	}))
	defer server.Close()
	client := NewClient(server.URL, staticToken("token"), time.Second)
	err := client.Call(context.Background(), "sendMessage", map[string]any{}, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected APIError, got %v", err)
	}
	if apiErr.ErrorCode != 429 || apiErr.RetryAfter != 3*time.Second || !client.IsRetryable(err) {
		t.Fatalf("unexpected retry classification: %#v", apiErr)
	}
	metrics := client.Metrics()
	if metrics["calls_total"] != 1 || metrics["failures_total"] != 1 || metrics["rate_limited_total"] != 1 || metrics["latency_nanoseconds_total"] == 0 {
		t.Fatalf("incorrect Telegram metrics: %+v", metrics)
	}
}

func TestPermanentTelegramErrorIsNotRetryable(t *testing.T) {
	client := NewClient("http://example.invalid", staticToken("token"), time.Second)
	err := &APIError{StatusCode: http.StatusBadRequest, ErrorCode: 400, Description: "message not found"}
	if client.IsRetryable(err) {
		t.Fatal("Telegram 400 must not be retried")
	}
}

func TestBanChatMemberUntilSendsTemporaryBan(t *testing.T) {
	var method string
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, staticToken("token"), time.Second)
	until := time.Date(2026, 7, 20, 16, 30, 0, 0, time.UTC)
	if err := client.BanChatMemberUntil(context.Background(), -1001, 42, &until, false); err != nil {
		t.Fatal(err)
	}
	if method != "banChatMember" {
		t.Fatalf("method=%q, want banChatMember", method)
	}
	if int64(payload["chat_id"].(float64)) != -1001 || int64(payload["user_id"].(float64)) != 42 {
		t.Fatalf("unexpected target payload: %#v", payload)
	}
	if int64(payload["until_date"].(float64)) != until.Unix() || payload["revoke_messages"] != false {
		t.Fatalf("unexpected temporary ban payload: %#v", payload)
	}
}
