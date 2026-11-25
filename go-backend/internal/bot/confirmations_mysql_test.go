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
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

func TestMySQLConfirmationSurvivesEditFailureAndRestart(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	const chatID, adminID, targetID = int64(-970091), int64(970092), int64(970093)
	var mu sync.Mutex
	edits := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(req.Body).Decode(&payload)
		result := any(true)
		switch {
		case strings.HasSuffix(req.URL.Path, "getChatMember"):
			status := "member"
			if int64(payload["user_id"].(float64)) == adminID {
				status = "administrator"
			}
			result = map[string]any{"status": status}
		case strings.HasSuffix(req.URL.Path, "editMessageText"):
			mu.Lock()
			edits++
			first := edits == 1
			mu.Unlock()
			if first {
				fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"temporary edit failure"}`)
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	ctx := context.Background()
	cfg := config.Load()
	cfg.TelegramAPIBaseURL = upstream.URL
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	resetModerationFixture(t, db, chatID)
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "confirmation-fixture"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,enabled) VALUES (?,1) ON DUPLICATE KEY UPDATE enabled=1", chatID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO moderation_command_settings (chat_id,warn_enabled,warn_threshold) VALUES (?,1,3) ON DUPLICATE KEY UPDATE warn_enabled=1,warn_threshold=3", chatID); err != nil {
		t.Fatal(err)
	}
	token := fmt.Sprintf("fixture-%d", time.Now().UnixNano())
	pending := pendingCommand{Command: "warn", ChatID: chatID, TargetID: targetID, TargetName: "Target", CreatedAt: time.Now()}
	if _, err := db.ExecContext(ctx, "INSERT INTO command_confirmations (token,event_key,payload_json,message_id,expires_at) VALUES (?,?,?,99,UTC_TIMESTAMP()+INTERVAL 5 MINUTE)", token, token, mustJSON(pending)); err != nil {
		t.Fatal(err)
	}
	callback := &CallbackQuery{ID: "first", From: User{ID: adminID}, Message: &Message{MessageID: 99, Chat: Chat{ID: chatID}}, Data: "mc:" + token + ":confirm"}
	runtime := NewRuntime(cfg, db, data)
	if err := runtime.handleCommandConfirm(ctx, callback); err == nil {
		t.Fatal("expected edit failure")
	}
	restarted := NewRuntime(cfg, db, store.New(db, time.Second))
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			copy := *callback
			copy.ID = fmt.Sprint(i)
			if err := restarted.handleCommandConfirm(ctx, &copy); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	var count int
	if err := db.QueryRowContext(ctx, "SELECT warn_count FROM moderation_warnings WHERE chat_id=? AND user_id=?", chatID, targetID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	var trusted int64
	if err := db.QueryRowContext(ctx, "SELECT target_user_id FROM bot_result_messages WHERE chat_id=? AND message_id=99", chatID).Scan(&trusted); err != nil || trusted != targetID {
		t.Fatalf("trusted=%d err=%v", trusted, err)
	}
}

func TestMySQLDBanConfirmationPreservesReplyAcrossRestart(t *testing.T) {
	ctx, db, cfg := crBotDB(t)
	const chatID, adminID, targetID = int64(-970111), int64(970112), int64(970113)
	const replyID, commandID, confirmID, legacyConfirmID = int64(41), int64(42), int64(43), int64(44)
	type telegramCall struct {
		Method         string
		ChatID         int64 `json:"chat_id"`
		UserID         int64 `json:"user_id"`
		MessageID      int64 `json:"message_id"`
		RevokeMessages *bool `json:"revoke_messages"`
	}
	var mu sync.Mutex
	var mutations []telegramCall
	var banned, deleteThrottled bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		call := telegramCall{Method: req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]}
		if err := json.NewDecoder(req.Body).Decode(&call); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		result := any(true)
		switch call.Method {
		case "getChatMember":
			status := "member"
			if call.UserID == adminID {
				status = "administrator"
			} else if call.UserID == targetID && banned {
				status = "kicked"
			}
			result = map[string]any{"status": status}
		case "sendMessage":
			result = map[string]any{"message_id": confirmID}
		case "banChatMember", "restrictChatMember", "deleteMessage", "deleteMessages":
			mutations = append(mutations, call)
			if call.Method == "banChatMember" {
				banned = true
			}
			if call.Method == "deleteMessage" && !deleteThrottled {
				deleteThrottled = true
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":1}}`))
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "dban-confirmation-fixture"}); err != nil {
		t.Fatal(err)
	}
	resetModerationFixture(t, db, chatID)
	crBotExec(t, db, "DELETE FROM command_confirmations WHERE event_key LIKE ?", fmt.Sprintf("message:%d:%%", chatID))
	crBotExec(t, db, "INSERT INTO `groups` (chat_id,enabled) VALUES (?,1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
	crBotExec(t, db, "INSERT INTO moderation_command_settings (chat_id,dban_enabled,dban_allowed_roles,dban_delete_mode) VALUES (?,1,'admin','all') ON DUPLICATE KEY UPDATE dban_enabled=1,dban_allowed_roles='admin',dban_delete_mode='all'", chatID)
	crBotExec(t, db, `INSERT INTO message_control_settings
		(chat_id,auto_delete_types_json,channel_whitelist_json,rate_weights_json,long_text_reply,rate_limit_reply,command_delete_mode)
		VALUES (?,'{}','[]','{}','','','all') ON DUPLICATE KEY UPDATE command_delete_mode='all'`, chatID)
	crBotExec(t, db, "INSERT IGNORE INTO moderation_message_log (chat_id,user_id,message_id) VALUES (?,?,?)", chatID, targetID, replyID-1)
	chat := Chat{ID: chatID, Type: "supergroup"}
	message := &Message{
		MessageID: commandID, Chat: chat, SenderChat: &chat, Date: time.Now().Unix(), Text: "/dban spam",
		From:           &User{ID: 1087968824, IsBot: true},
		ReplyToMessage: &Message{MessageID: replyID, Chat: chat, From: &User{ID: targetID, FirstName: "Target"}},
	}
	runtime := NewRuntime(cfg, db, data)
	if err := runtime.handle(ctx, Update{ID: time.Now().UnixNano(), Message: message}); err != nil {
		t.Fatal(err)
	}
	var token string
	var raw []byte
	var storedConfirmationID int64
	if err := db.QueryRowContext(ctx, "SELECT token,payload_json,message_id FROM command_confirmations WHERE event_key=?", messageEventKey(message)).Scan(&token, &raw, &storedConfirmationID); err != nil {
		t.Fatal(err)
	}
	var stored pendingCommand
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.ReplyMessageID != replyID || stored.TargetID != targetID || storedConfirmationID != confirmID {
		t.Fatalf("stored target=%d reply=%d confirmation=%d", stored.TargetID, stored.ReplyMessageID, storedConfirmationID)
	}
	mu.Lock()
	beforeConfirm := len(mutations)
	mu.Unlock()
	if beforeConfirm != 0 {
		t.Fatalf("got %d mutations before confirmation", beforeConfirm)
	}

	restarted := NewRuntime(cfg, db, store.New(db, time.Second))
	confirm := func(token string, messageID int64) error {
		callback := &CallbackQuery{ID: token, From: User{ID: adminID}, Message: &Message{MessageID: messageID, Chat: chat}, Data: "mc:" + token + ":confirm"}
		return restarted.handle(ctx, Update{ID: time.Now().UnixNano(), CallbackQuery: callback})
	}
	if err := confirm(token, confirmID); err == nil || !retryable(err) || retryAfter(err) != time.Second {
		t.Fatalf("expected retryable deletion after rate limit: %v", err)
	}
	restarted = NewRuntime(cfg, db, store.New(db, time.Second))
	if err := confirm(token, confirmID); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRowContext(ctx, "SELECT status FROM command_confirmations WHERE token=?", token).Scan(&status); err != nil || status != "done" {
		t.Fatalf("confirmation status=%q err=%v", status, err)
	}
	if err := confirm(token, confirmID); err != nil {
		t.Fatal(err)
	}

	legacyToken := fmt.Sprintf("dban-legacy-%d", time.Now().UnixNano())
	legacy := mustJSON(map[string]any{"Command": "dban", "ChatID": chatID, "TargetID": targetID + 1, "TargetName": "Target"})
	crBotExec(t, db, "INSERT INTO command_confirmations (token,event_key,payload_json,message_id,expires_at) VALUES (?,?,?,?,UTC_TIMESTAMP()+INTERVAL 5 MINUTE)", legacyToken, legacyToken, legacy, legacyConfirmID)
	if err := confirm(legacyToken, legacyConfirmID); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(mutations) != 3 {
		t.Fatalf("expected one ban and two attempts to delete the reply, got %+v", mutations)
	}
	ban := mutations[0]
	if ban.Method != "banChatMember" || ban.ChatID != chatID || ban.UserID != targetID || ban.RevokeMessages == nil || *ban.RevokeMessages {
		t.Fatalf("unexpected ban: %+v", ban)
	}
	for _, deletion := range mutations[1:] {
		if deletion.Method != "deleteMessage" || deletion.ChatID != chatID || deletion.MessageID != replyID {
			t.Fatalf("unexpected deletion: %+v", deletion)
		}
	}
}

func TestMySQLLeaveUpdatesDeduplicateAndDisabledGroupsDoNothing(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	const chatID, userID = int64(-970101), int64(970102)
	var mu sync.Mutex
	sends, bans := 0, 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		result := any(true)
		mu.Lock()
		switch {
		case strings.HasSuffix(req.URL.Path, "getChatMember"):
			result = map[string]any{"status": "left"}
		case strings.HasSuffix(req.URL.Path, "sendMessage"):
			sends++
			result = map[string]any{"message_id": 444}
		case strings.HasSuffix(req.URL.Path, "banChatMember"):
			bans++
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	ctx := context.Background()
	cfg := config.Load()
	cfg.TelegramAPIBaseURL = upstream.URL
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "leave-fixture"}); err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,enabled) VALUES (?,1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
	if err != nil {
		t.Fatal(err)
	}
	if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"leave_notice_enabled": "true", "leave_notice_template": "left", "leave_ban_enabled": "true", "leave_ban_duration_minutes": "60"}); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(cfg, db, data)
	chat := Chat{ID: chatID, Type: "supergroup"}
	user := User{ID: userID}
	date := time.Now().UnixNano()
	if err := runtime.processLeave(ctx, chat, user, date); err != nil {
		t.Fatal(err)
	}
	if err := runtime.handleChatMember(ctx, &ChatMemberEvent{Chat: chat, From: user, Date: date, OldChatMember: ChatMember{User: user, Status: "member"}, NewChatMember: ChatMember{User: user, Status: "left"}}); err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, "UPDATE `groups` SET enabled=0 WHERE chat_id=?", chatID)
	if err != nil {
		t.Fatal(err)
	}
	runtime.store.InvalidateGroup(chatID)
	if err := runtime.processLeave(ctx, chat, user, date+1); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sends != 1 || bans != 1 {
		t.Fatalf("sends=%d bans=%d", sends, bans)
	}
}
