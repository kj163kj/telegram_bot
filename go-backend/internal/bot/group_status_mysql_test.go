package bot

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

func TestMySQLDisabledGroupsDoNotBlockRecoveryBatches(t *testing.T) {
	ctx, db, cfg := crBotDB(t)
	pausedID := -time.Now().UnixMilli()
	activeID := pausedID - 1
	t.Cleanup(func() {
		crBotExec(t, db, "DELETE FROM moderation_command_settings WHERE chat_id IN (?,?)", pausedID, activeID)
		crBotExec(t, db, "DELETE FROM warning_events WHERE chat_id IN (?,?)", pausedID, activeID)
		crBotExec(t, db, "DELETE FROM quiz_tokens WHERE chat_id IN (?,?)", pausedID, activeID)
		crBotExec(t, db, "DELETE FROM `groups` WHERE chat_id IN (?,?)", pausedID, activeID)
	})
	crBotExec(t, db, "INSERT INTO `groups` (chat_id,enabled) VALUES (?,0),(?,1)", pausedID, activeID)
	const batchSize = 100
	for userID := 1; userID <= batchSize; userID++ {
		key := fmt.Sprintf("backlog:%d:%d", pausedID, userID)
		crBotExec(t, db, "INSERT INTO quiz_tokens (token,chat_id,user_id,expires_at,messages_cleanup_queued) VALUES (?,?,?,UTC_TIMESTAMP()-INTERVAL 2 MINUTE,1)", key, pausedID, userID)
		crBotExec(t, db, "INSERT INTO warning_events (event_key,chat_id,user_id,reason,warning_count,decision_json) VALUES (?,?,?,'fixture',1,'{}')", key, pausedID, userID)
	}
	activeKey := fmt.Sprintf("backlog:%d:active", activeID)
	crBotExec(t, db, "INSERT INTO quiz_tokens (token,chat_id,user_id,expires_at,messages_cleanup_queued) VALUES (?,?,1,UTC_TIMESTAMP()-INTERVAL 1 MINUTE,1)", activeKey, activeID)
	crBotExec(t, db, "INSERT INTO warning_events (event_key,chat_id,user_id,reason,warning_count,decision_json) VALUES (?,?,1,'fixture',1,'{}')", activeKey, activeID)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ok":true,"result":{"status":"member"}}`)
	}))
	defer upstream.Close()
	runtime := NewRuntime(cfg, db, store.New(db, time.Second))
	runtime.tg = telegram.NewClient(upstream.URL, botTestToken("recovery-batches"), cfg.HTTPTimeout)
	if err := runtime.processExpiredTokens(ctx); err != nil {
		t.Fatal(err)
	}
	if err := runtime.recoverWarnings(ctx); err != nil {
		t.Fatal(err)
	}
	assertCount := func(query string, chatID int64, want int) {
		t.Helper()
		var count int
		if err := db.QueryRowContext(ctx, query, chatID).Scan(&count); err != nil || count != want {
			t.Fatalf("chat %d count=%d, want %d, error=%v, query=%s", chatID, count, want, err, query)
		}
	}
	assertCount("SELECT COUNT(*) FROM quiz_tokens WHERE chat_id=? AND status='already_member' AND used=1", activeID, 1)
	assertCount("SELECT COUNT(*) FROM warning_events WHERE chat_id=? AND status='done'", activeID, 1)
	assertCount("SELECT COUNT(*) FROM quiz_tokens WHERE chat_id=? AND used=0", pausedID, batchSize)
	assertCount("SELECT COUNT(*) FROM warning_events WHERE chat_id=? AND status='pending'", pausedID, batchSize)
}
