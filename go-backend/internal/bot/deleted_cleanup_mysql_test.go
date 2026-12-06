package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/mtproto"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

func TestMySQLDeletedCleanupRemovesThroughTheBot(t *testing.T) {
	ctx, db, cfg := crBotDB(t)
	const chatID = int64(-1000009705001)
	const (
		removedUser = int64(970501)
		memberUser  = int64(970502)
		limited     = int64(970503)
		noRights    = int64(970504)
		unknownUser = int64(970505)
		outage      = int64(970506)
	)
	var mu sync.Mutex
	var calls []string
	payloads := map[string]map[string]any{}
	limitedOnce := true
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		userID := telegram.Int64(payload["user_id"])
		mu.Lock()
		defer mu.Unlock()
		key := fmt.Sprintf("%s:%d", method, userID)
		calls = append(calls, key)
		payloads[key] = payload
		switch {
		case userID == limited && limitedOnce:
			limitedOnce = false
			fmt.Fprint(w, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 1","parameters":{"retry_after":1}}`)
		case userID == noRights:
			fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: not enough rights to restrict/unrestrict chat member"}`)
		case userID == unknownUser:
			fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: PARTICIPANT_ID_INVALID"}`)
		case userID == outage:
			fmt.Fprint(w, `{"ok":false,"error_code":502,"description":"Bad Gateway"}`)
		default:
			fmt.Fprint(w, `{"ok":true,"result":true}`)
		}
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "deleted-cleanup-fixture"}); err != nil {
		t.Fatal(err)
	}
	r := NewRuntime(cfg, db, data)
	remover := deletedCleanupRemover{r}
	callsSince := func(from int) []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), calls[from:]...)
	}

	// A removed user: one unban, only if still banned.
	if err := remover.Unban(ctx, chatID, removedUser); err != nil {
		t.Fatal(err)
	}
	if got := callsSince(0); len(got) != 1 || got[0] != fmt.Sprintf("unbanChatMember:%d", removedUser) {
		t.Fatalf("unban calls %v", got)
	}
	if payloads[fmt.Sprintf("unbanChatMember:%d", removedUser)]["only_if_banned"] != true {
		t.Fatal("unban must not touch a user who is not banned")
	}

	// A member: banned for good, then unbanned, so nothing is left behind.
	if err := remover.Kick(ctx, chatID, memberUser); err != nil {
		t.Fatal(err)
	}
	got := callsSince(1)
	if len(got) != 2 || got[0] != fmt.Sprintf("banChatMember:%d", memberUser) || got[1] != fmt.Sprintf("unbanChatMember:%d", memberUser) {
		t.Fatalf("kick calls %v", got)
	}
	if _, ok := payloads[fmt.Sprintf("banChatMember:%d", memberUser)]["until_date"]; ok {
		t.Fatal("the kick ban needs no deadline: it is lifted at once")
	}

	// A short rate limit is waited out.
	started := time.Now()
	if err := remover.Unban(ctx, chatID, limited); err != nil {
		t.Fatal(err)
	}
	if time.Since(started) < time.Second {
		t.Fatal("retry_after was not obeyed")
	}

	var group mtproto.StopGroupError
	if err := remover.Kick(ctx, chatID, noRights); !errors.As(err, &group) {
		t.Fatalf("missing ban rights should stop the group: %v", err)
	}
	err := remover.Unban(ctx, chatID, unknownUser)
	var run mtproto.StopRunError
	if err == nil || errors.As(err, &group) || errors.As(err, &run) {
		t.Fatalf("an ID Telegram does not resolve concerns that user only: %v", err)
	}
	if err := remover.Unban(ctx, chatID, outage); !errors.As(err, &run) {
		t.Fatalf("Telegram unavailable should stop the run: %v", err)
	}
	if err := remover.Unban(context.Background(), chatID, removedUser); err != nil {
		t.Fatal(err)
	}
}
