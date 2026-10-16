package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
	"telegram-verify/go-backend/internal/verification"
)

func TestMySQLVerificationMessagesDeduplicateAndRecoverCleanup(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	const chatID, userID, privateID = int64(-989101), int64(989102), int64(989103)
	// The suite runs once normally and again with race enabled against the same
	// database. An intentionally failed decision must not leak an overdue token
	// into another test's global expiry scan.
	defer func() {
		for _, query := range []string{
			"DELETE FROM verification_completions WHERE token IN (SELECT token FROM quiz_tokens WHERE chat_id=?)",
			"DELETE FROM verification_current WHERE chat_id=?",
			"DELETE FROM quiz_tokens WHERE chat_id=?",
			"DELETE FROM verification_cooldowns WHERE chat_id=?",
		} {
			if _, err := db.ExecContext(ctx, query, chatID); err != nil {
				t.Errorf("clean verification fixture: %v", err)
			}
		}
		if _, err := db.ExecContext(ctx, "DELETE FROM bot_message_delete_queue WHERE chat_id IN (?,?,?)", chatID, userID, privateID); err != nil {
			t.Errorf("clean message fixture: %v", err)
		}
	}()
	for _, query := range []string{
		"DELETE FROM verification_completions WHERE token IN (SELECT token FROM quiz_tokens WHERE chat_id=?)",
		"DELETE FROM verification_current WHERE chat_id=?",
		"DELETE FROM quiz_tokens WHERE chat_id=?",
		"DELETE FROM verification_cooldowns WHERE chat_id=?",
	} {
		if _, err := db.ExecContext(ctx, query, chatID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM bot_message_delete_queue WHERE chat_id IN (?,?,?)", chatID, userID, privateID); err != nil {
		t.Fatal(err)
	}
	var sends, deletes atomic.Int64
	var decisionFails, alreadyMember atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(req.Body).Decode(&payload)
		result := any(true)
		switch req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:] {
		case "getMe":
			result = map[string]any{"username": "fixture_bot"}
		case "getChatMember":
			status := "left"
			if alreadyMember.Load() {
				status = "member"
			}
			result = map[string]any{"status": status}
		case "sendMessage":
			result = map[string]any{"message_id": sends.Add(1)}
		case "deleteMessage":
			if target := telegram.Int64(payload["chat_id"]); target == chatID || target == userID || target == privateID {
				deletes.Add(1)
			}
		case "declineChatJoinRequest":
			if decisionFails.Load() {
				fmt.Fprint(w, `{"ok":false,"error_code":500,"description":"temporary decision failure"}`)
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "verification-message-fixture", "site_url": "https://example.test", "self_delete_enabled": "0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Verification messages',1) ON DUPLICATE KEY UPDATE enabled=1", chatID); err != nil {
		t.Fatal(err)
	}
	if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"verification_mode": "full_quiz", "require_channel_join": "0", "raid_alert_enabled": "0", "quiz_expires_minutes": "15", "cooldown_minutes": "10", "verification_success_group_enabled": "0", "verification_success_private_enabled": "0", "verification_timeout_group_enabled": "0", "verification_timeout_private_enabled": "0"}); err != nil {
		t.Fatal(err)
	}
	r := NewRuntime(cfg, db, data)
	event := &ChatJoinRequest{Chat: Chat{ID: chatID, Title: "Verification messages", Type: "supergroup"}, From: User{ID: userID, FirstName: "Fixture"}, UserChatID: privateID, Date: time.Now().Unix()}
	join := func(key string) error { return r.handleJoinRequest(actions.WithEvent(ctx, db, key), event) }
	prefix := fmt.Sprintf("message-lifecycle:%d:", time.Now().UnixNano())
	if err := join(prefix + "initial"); err != nil {
		t.Fatal(err)
	}
	var token string
	var deadline time.Time
	if err := db.QueryRowContext(ctx, "SELECT token,expires_at FROM quiz_tokens WHERE chat_id=? AND used=0", chatID).Scan(&token, &deadline); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE quiz_tokens SET question_snapshot='[{\"id\":1}]',required_correct_snapshot=1 WHERE token=?", token); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := join(fmt.Sprintf("%srepeat:%d", prefix, i)); err != nil {
				t.Errorf("repeat: %v", err)
			}
		}(i)
	}
	wg.Wait()
	var count int
	var stillToken, snapshot string
	var stillDeadline time.Time
	if err := db.QueryRowContext(ctx, "SELECT token,expires_at,question_snapshot FROM quiz_tokens WHERE chat_id=? AND used=0", chatID).Scan(&stillToken, &stillDeadline, &snapshot); err != nil || token != stillToken || !deadline.Equal(stillDeadline) || !strings.Contains(snapshot, "id") || sends.Load() != 2 {
		t.Fatalf("repeat changed challenge or resent notices: token=%s deadline=%v snapshot=%s sends=%d err=%v", stillToken, stillDeadline, snapshot, sends.Load(), err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM quiz_tokens WHERE chat_id=?", chatID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate tokens=%d err=%v", count, err)
	}
	if err := r.processMessageDeletes(ctx); err != nil || deletes.Load() != 0 {
		t.Fatalf("active verification removed early: deletes=%d err=%v", deletes.Load(), err)
	}

	// Opening private verification again replaces the old message, including
	// the correct old target when Telegram's temporary user_chat_id changes.
	if err := r.sendVerificationStart(actions.WithEvent(ctx, db, prefix+"start"), &Message{Chat: Chat{ID: userID, Type: "private"}, From: &event.From}, token); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bot_message_delete_queue WHERE chat_id=? AND message_id=1 AND delete_at<=UTC_TIMESTAMP()", privateID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("old private target not queued: %d %v", count, err)
	}
	release, err := verification.LockToken(ctx, db, token)
	if err != nil {
		t.Fatal(err)
	}
	err = verification.Decide(ctx, db, r.tg, token, "approve")
	release()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.processMessageDeletes(ctx); err != nil || deletes.Load() != 3 {
		t.Fatalf("successful verification left messages: deletes=%d err=%v", deletes.Load(), err)
	}
	if err := verification.QueueMessageCleanup(ctx, db, token); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bot_message_delete_queue WHERE chat_id IN (?,?,?)", chatID, userID, privateID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("completed cleanup was recreated: %d %v", count, err)
	}
	alreadyMember.Store(true)
	if err := join(prefix + "after-approval"); err != nil || sends.Load() != 3 {
		t.Fatalf("late duplicate resent an approved member's notice: sends=%d err=%v", sends.Load(), err)
	}
	alreadyMember.Store(false)

	// Expiry cleanup must work while Telegram refuses the decision, and for
	// historical superseded tokens that never had a completion record.
	if err := join(prefix + "renew"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE quiz_tokens SET expires_at=UTC_TIMESTAMP()-INTERVAL 1 MINUTE WHERE chat_id=? AND used=0", chatID); err != nil {
		t.Fatal(err)
	}
	legacy := prefix + "legacy"
	if _, err := db.ExecContext(ctx, "INSERT INTO quiz_tokens (token,chat_id,user_id,group_message_id,used,status,expires_at) VALUES (?,?,?,99,1,'superseded',UTC_TIMESTAMP()-INTERVAL 1 MINUTE)", legacy, chatID, userID); err != nil {
		t.Fatal(err)
	}
	decisionFails.Store(true)
	if err := r.processExpiredTokens(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.processMessageDeletes(ctx); err != nil || deletes.Load() != 6 {
		t.Fatalf("expiry/legacy cleanup blocked by decision failure: deletes=%d err=%v", deletes.Load(), err)
	}
	// Manual approval outside this application must also remove its notice.
	alreadyMember.Store(true)
	manual := prefix + "manual"
	if _, err := db.ExecContext(ctx, "INSERT INTO quiz_tokens (token,chat_id,user_id,group_message_id,expires_at) VALUES (?,?,?,98,UTC_TIMESTAMP()-INTERVAL 1 MINUTE)", manual, chatID, userID+10); err != nil {
		t.Fatal(err)
	}
	if err := r.processExpiredTokens(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.processMessageDeletes(ctx); err != nil || deletes.Load() != 7 {
		t.Fatalf("manual approval cleanup: deletes=%d err=%v", deletes.Load(), err)
	}
	var status string
	if err := db.QueryRowContext(ctx, "SELECT status FROM quiz_tokens WHERE token=?", manual).Scan(&status); err != nil || status != "already_member" {
		t.Fatalf("manual approval status=%s err=%v", status, err)
	}
}
