package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/telegram"
)

func TestBotUsernameIsCachedUntilTelegramIsReconfigured(t *testing.T) {
	var calls atomic.Int32
	var fail atomic.Bool
	username := atomic.Value{}
	username.Store("first_bot")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if fail.Load() {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 500, "description": "unavailable"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"id": 1, "is_bot": true, "username": username.Load()}})
	}))
	defer server.Close()
	runtime := &Runtime{tg: telegram.NewClient(server.URL, botTestToken("test-token"), time.Second)}
	ctx := context.Background()

	fail.Store(true)
	if _, err := runtime.botUsername(ctx); err == nil {
		t.Fatal("getMe failure must be reported")
	}
	fail.Store(false)
	for i := 0; i < 3; i++ {
		if !runtime.recognizesCommand(ctx, "/ban@First_Bot spam") {
			t.Fatal("command addressed to this Bot was not recognized")
		}
	}
	if runtime.recognizesCommand(ctx, "/ban@other_bot spam") {
		t.Fatal("command addressed to another Bot was recognized")
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("getMe calls=%d, want one failed and one cached lookup", got)
	}

	username.Store("second_bot")
	runtime.forgetBotIdentity()
	if name, err := runtime.botUsername(ctx); err != nil || name != "second_bot" {
		t.Fatalf("username after reconfiguration=%q err=%v", name, err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("getMe calls=%d after reconfiguration, want 3", got)
	}
}
