package bot

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telegram-verify/go-backend/internal/config"
)

func TestWebhookAuthenticationBeforeParsingOrQueue(t *testing.T) {
	const secret = "0123456789abcdef0123456789abcdef"
	runtime := &Runtime{cfg: config.Config{WebhookPath: "/webhook/telegram", WebhookSecret: secret}}
	for _, test := range []struct {
		name   string
		values []string
		body   string
		status int
	}{
		{"missing", nil, `{"update_id":123}`, http.StatusUnauthorized},
		{"incorrect", []string{"wrong"}, `{"update_id":123}`, http.StatusUnauthorized},
		{"malformed unauthenticated", nil, "broken", http.StatusUnauthorized},
		{"duplicate header", []string{secret, secret}, `{"update_id":123}`, http.StatusUnauthorized},
		{"authenticated malformed", []string{secret}, "broken", http.StatusBadRequest},
		{"authenticated invalid update", []string{secret}, `{"update_id":0}`, http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/webhook/telegram", strings.NewReader(test.body))
			for _, value := range test.values {
				request.Header.Add("X-Telegram-Bot-Api-Secret-Token", value)
			}
			response := httptest.NewRecorder()
			runtime.handler().ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status=%d want %d", response.Code, test.status)
			}
		})
	}
	runtime.cfg.WebhookSecret = ""
	request := httptest.NewRequest(http.MethodPost, "/webhook/telegram", strings.NewReader(`{"update_id":123}`))
	response := httptest.NewRecorder()
	runtime.handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatal("missing server secret must fail closed")
	}
}
