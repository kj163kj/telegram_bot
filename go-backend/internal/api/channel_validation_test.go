package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"telegram-verify/go-backend/internal/telegram"
	"testing"
	"time"
)

type channelTestToken struct{}

func (channelTestToken) BotToken(context.Context) (string, error) { return "fixture", nil }
func TestChannelValidationRequiresAdmin(t *testing.T) {
	for _, status := range []string{"member", "administrator"} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			result := map[string]any{"type": "channel"}
			if strings.HasSuffix(r.URL.Path, "getMe") {
				result = map[string]any{"id": 1}
			}
			if strings.HasSuffix(r.URL.Path, "getChatMember") {
				result = map[string]any{"status": status}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
		}))
		server := &Server{telegram: telegram.NewClient(upstream.URL, channelTestToken{}, time.Second)}
		err := server.validateChannel(context.Background(), map[string]string{"require_channel_join": "1", "required_channel_chat_id": "-100123"})
		upstream.Close()
		if (err == nil) != (status == "administrator") {
			t.Fatalf("status=%s err=%v", status, err)
		}
	}
}
