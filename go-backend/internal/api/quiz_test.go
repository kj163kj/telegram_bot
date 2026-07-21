package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/telegram"
)

type quizTestToken string

func (token quizTestToken) BotToken(context.Context) (string, error) { return string(token), nil }

func TestResolveJoinUsesOfficialMethodWithLegacyQueryID(t *testing.T) {
	var method string
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		method = request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer server.Close()

	serverAPI := &Server{telegram: telegram.NewClient(server.URL, quizTestToken("test-token"), time.Second)}
	token := &quizToken{ChatID: -1001, UserID: 42, JoinRequestQueryID: "legacy-query-id"}
	if err := serverAPI.resolveJoin(context.Background(), token, "decline"); err != nil {
		t.Fatal(err)
	}
	if method != "declineChatJoinRequest" {
		t.Fatalf("method=%q, want declineChatJoinRequest", method)
	}
	if int64(payload["chat_id"].(float64)) != -1001 || int64(payload["user_id"].(float64)) != 42 {
		t.Fatalf("unexpected join request payload: %#v", payload)
	}
}

func TestVerificationTemplateValuesLinkUserAndEscapeGroup(t *testing.T) {
	values := map[string]string{
		"username":   htmlMention(42, "linked_user", "Admin"),
		"user_id":    htmlID(42),
		"group_name": htmlEscape("A&B <group>"),
	}
	text := renderTemplate("{username}\nID: {user_id}\n群组：{group_name}", values)
	if !strings.Contains(text, `href="tg://user?id=42"`) || !strings.Contains(text, "A&amp;B &lt;group&gt;") {
		t.Fatalf("verification template was not rendered as safe HTML: %s", text)
	}
}
