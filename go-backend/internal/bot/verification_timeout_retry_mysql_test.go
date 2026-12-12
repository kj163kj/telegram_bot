package bot

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

// A timeout whose member lookup Telegram refuses waits 30 seconds before
// the next try, as a refused decision does, instead of retrying on every
// 5-second pass. The local Bot API server refuses the lookup of a deleted
// account with PARTICIPANT_ID_INVALID.
func TestMySQLRefusedTimeoutLookupWaitsBeforeRetrying(t *testing.T) {
	ctx, db, cfg := crBotDB(t)
	chatID := -time.Now().UnixMilli()
	token := fmt.Sprintf("lookup-retry:%d", chatID)
	t.Cleanup(func() {
		crBotExec(t, db, "DELETE FROM quiz_tokens WHERE chat_id=?", chatID)
		crBotExec(t, db, "DELETE FROM `groups` WHERE chat_id=?", chatID)
	})
	crBotExec(t, db, "INSERT INTO `groups` (chat_id,enabled) VALUES (?,1)", chatID)
	crBotExec(t, db, "INSERT INTO quiz_tokens (token,chat_id,user_id,expires_at,messages_cleanup_queued) VALUES (?,?,1,UTC_TIMESTAMP()-INTERVAL 1 MINUTE,1)", token, chatID)

	var lookups atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		// Other tests may leave expired tokens behind: count this chat only.
		if strings.HasSuffix(r.URL.Path, "/getChatMember") && strings.Contains(string(body), fmt.Sprint(chatID)) {
			lookups.Add(1)
		}
		fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: PARTICIPANT_ID_INVALID"}`)
	}))
	defer upstream.Close()
	runtime := NewRuntime(cfg, db, store.New(db, time.Second))
	runtime.tg = telegram.NewClient(upstream.URL, botTestToken("lookup-retry"), cfg.HTTPTimeout)

	if err := runtime.processExpiredTokens(ctx); err != nil {
		t.Fatal(err)
	}
	if lookups.Load() != 1 {
		t.Fatalf("lookups after the first pass: %d", lookups.Load())
	}
	var used, wait int
	var lastError string
	if err := db.QueryRowContext(ctx, "SELECT used,TIMESTAMPDIFF(SECOND,UTC_TIMESTAMP(),retry_at),COALESCE(last_error,'') FROM quiz_tokens WHERE token=?", token).Scan(&used, &wait, &lastError); err != nil {
		t.Fatal(err)
	}
	if used != 0 || wait < 25 || wait > 30 || !strings.Contains(lastError, "PARTICIPANT_ID_INVALID") {
		t.Fatalf("after a refused lookup: used=%d retry in %ds error=%q", used, wait, lastError)
	}
	// The next pass, 5 seconds later in production, leaves it alone.
	if err := runtime.processExpiredTokens(ctx); err != nil {
		t.Fatal(err)
	}
	if lookups.Load() != 1 {
		t.Fatalf("retried before its delay: %d lookups", lookups.Load())
	}
}
