package verification

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

func TestMySQLCompletionResumesFrozenSteps(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, config.Load())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	const chatID, userID = int64(-960091), int64(960092)
	token := fmt.Sprintf("completion-%d", time.Now().UnixNano())
	data := store.New(db, time.Second)
	if _, err := db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Completion',1) ON DUPLICATE KEY UPDATE enabled=1", chatID); err != nil {
		t.Fatal(err)
	}
	if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"quiz_count": "10", "required_correct_count": "9", "require_channel_join": "0", "verification_failure_group_message": "frozen group", "verification_failure_private_message": "frozen private"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO quiz_tokens (token,chat_id,user_id,tg_user_chat_id,group_message_id,private_message_id,expires_at) VALUES (?,?,?,?,31,32,UTC_TIMESTAMP()+INTERVAL 5 MINUTE)", token, chatID, userID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO verification_current (chat_id,user_id,token) VALUES (?,?,?) ON DUPLICATE KEY UPDATE token=VALUES(token)", chatID, userID, token); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	declines, bans, groups, privates := 0, 0, 0, 0
	var sentTexts []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var payload map[string]any
		json.NewDecoder(r.Body).Decode(&payload)
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		result := any(true)
		switch method {
		case "declineChatJoinRequest":
			declines++
		case "banChatMember":
			bans++
		case "getChatMember":
			result = map[string]any{"status": "left"}
		case "sendMessage":
			sentTexts = append(sentTexts, payload["text"].(string))
			if telegram.Int64(payload["chat_id"]) == chatID {
				groups++
			} else {
				privates++
				if privates == 1 {
					fmt.Fprint(w, `{"ok":false,"error_code":500,"description":"temporary failure"}`)
					return
				}
			}
			result = map[string]any{"message_id": 101}
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	tg := telegram.NewClient(upstream.URL, data, time.Second)
	release, err := Lock(ctx, db, chatID, userID)
	if err != nil {
		t.Fatal(err)
	}
	err = Decide(WithCompletion(ctx, "failure", 600), db, tg, token, "decline")
	release()
	if err != nil {
		t.Fatal(err)
	}
	var status string
	var before, after time.Time
	if err := db.QueryRowContext(ctx, "SELECT status FROM verification_completions WHERE token=?", token).Scan(&status); err != nil || status != "pending" {
		t.Fatalf("completion=%s err=%v", status, err)
	}
	var cleanup int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bot_message_delete_queue WHERE (chat_id=? AND message_id=31 OR chat_id=? AND message_id=32) AND delete_at<=UTC_TIMESTAMP()", chatID, userID).Scan(&cleanup); err != nil || cleanup != 2 {
		t.Fatalf("failed result notification blocked verification message cleanup: %d %v", cleanup, err)
	}
	// Simulate upgrading a legacy record whose cleanup drained while its result
	// notification remained failed. Backfill must not recreate deleted messages.
	if _, err := db.ExecContext(ctx, "DELETE FROM bot_message_delete_queue WHERE chat_id=? AND message_id=31 OR chat_id=? AND message_id=32", chatID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE quiz_tokens SET messages_cleanup_queued=0 WHERE token=?", token); err != nil {
		t.Fatal(err)
	}
	if err := QueueMessageCleanup(ctx, db, token); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bot_message_delete_queue WHERE chat_id=? AND message_id=31 OR chat_id=? AND message_id=32", chatID, userID).Scan(&cleanup); err != nil || cleanup != 0 {
		t.Fatalf("legacy cleanup recreated deleted messages: %d %v", cleanup, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT until_at FROM verification_cooldowns WHERE chat_id=? AND user_id=?", chatID, userID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"verification_failure_group_message": "changed group", "verification_failure_private_message": "changed private"}); err != nil {
		t.Fatal(err)
	}
	release, err = LockToken(ctx, db, token)
	if err != nil {
		t.Fatal(err)
	}
	err = Complete(ctx, db, tg, token)
	release()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT until_at FROM verification_cooldowns WHERE chat_id=? AND user_id=?", chatID, userID).Scan(&after); err != nil || !before.Equal(after) {
		t.Fatalf("cooldown extended: %v %v %v", before, after, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT status FROM verification_completions WHERE token=?", token).Scan(&status); err != nil || status != "done" {
		t.Fatalf("completion=%s err=%v", status, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if declines != 1 || bans != 1 || groups != 1 || privates != 2 {
		t.Fatalf("repeated actions: decline=%d ban=%d group=%d private=%d", declines, bans, groups, privates)
	}
	for _, text := range sentTexts {
		if !strings.HasPrefix(text, "frozen") {
			t.Fatalf("retry changed notification: %s", text)
		}
	}
}
