package bot

import (
	"context"
	"encoding/json"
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

func TestMySQLModerationMatrixAndVerificationExpiry(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("set NMVERIFY_RUN_MYSQL_TESTS=1 with an isolated MySQL database")
	}
	const (
		chatID   = int64(-930001)
		adminID  = int64(930101)
		targetID = int64(930102)
		memberID = int64(930103)
	)
	var calls struct {
		sync.Mutex
		methods  []string
		payloads []map[string]any
	}
	fakeTelegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		method := request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		calls.Lock()
		calls.methods = append(calls.methods, method)
		calls.payloads = append(calls.payloads, payload)
		calls.Unlock()
		result := any(true)
		switch method {
		case "getChat":
			result = map[string]any{"id": chatID, "permissions": fullPermissions(true)}
		case "getChatMember":
			status := "member"
			if int64(payload["user_id"].(float64)) == memberID {
				status = "left"
			}
			if int64(payload["user_id"].(float64)) == adminID {
				status = "administrator"
			}
			result = map[string]any{"status": status, "user": map[string]any{"id": payload["user_id"], "first_name": "Fixture"}}
		case "getMe":
			result = map[string]any{"id": 930999, "is_bot": true, "username": "nmverify_fixture_bot"}
		case "sendMessage":
			result = map[string]any{"message_id": time.Now().UnixNano() % 1000000000, "chat": map[string]any{"id": chatID}, "text": "ok"}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer fakeTelegram.Close()

	ctx := context.Background()
	cfg := config.Load()
	cfg.TelegramAPIBaseURL = fakeTelegram.URL
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	resetModerationFixture(t, db, chatID)
	if err := database.Bootstrap(ctx, db, cfg); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "moderation-matrix-token", "site_url": "https://example.test"}); err != nil {
		t.Fatal(err)
	}
	_, _ = db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,?,1) ON DUPLICATE KEY UPDATE title=VALUES(title),enabled=1", chatID, "Moderation Integration")
	if err := data.SeedGroupSettings(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	_, _ = db.ExecContext(ctx, "DELETE FROM group_bot_admins WHERE chat_id=?", chatID)
	_, _ = db.ExecContext(ctx, "INSERT INTO group_bot_admins (chat_id,user_id,label,active,source) VALUES (?,?,?,1,'manual')", chatID, adminID, "Fixture Admin")
	_, _ = db.ExecContext(ctx, "INSERT IGNORE INTO moderation_command_settings (chat_id) VALUES (?)", chatID)
	_, _ = db.ExecContext(ctx, "UPDATE moderation_command_settings SET report_notify_mode='group_mention',dban_delete_mode='count',dban_delete_count=3 WHERE chat_id=?", chatID)
	_, _ = db.ExecContext(ctx, "DELETE FROM moderation_warnings WHERE chat_id=? AND user_id=?", chatID, targetID)
	_, _ = db.ExecContext(ctx, "DELETE FROM moderation_message_log WHERE chat_id=? AND user_id=?", chatID, targetID)
	for id := int64(7001); id <= 7003; id++ {
		_, _ = db.ExecContext(ctx, "INSERT INTO moderation_message_log (chat_id,user_id,message_id) VALUES (?,?,?)", chatID, targetID, id)
	}

	runtime := NewRuntime(cfg, db, data)
	_, err = db.ExecContext(ctx, `INSERT INTO message_control_settings (chat_id,auto_delete_enabled,auto_delete_types_json,auto_delete_long_text_length,channel_whitelist_json,command_delete_mode,rate_limit_enabled,rate_limit_notify,rate_limit_media_group_as_one,rate_limit_window_seconds,rate_limit_max_weight,rate_limit_restrict_seconds,rate_weights_json,long_text_action,long_text_action_duration_seconds,long_text_reply,rate_limit_reply) VALUES (?,0,?,1000,'[]','off',1,1,0,60,1,60,?, 'none',60,?,?) ON DUPLICATE KEY UPDATE auto_delete_enabled=VALUES(auto_delete_enabled),auto_delete_types_json=VALUES(auto_delete_types_json),auto_delete_long_text_length=VALUES(auto_delete_long_text_length),channel_whitelist_json=VALUES(channel_whitelist_json),command_delete_mode=VALUES(command_delete_mode),rate_limit_enabled=VALUES(rate_limit_enabled),rate_limit_notify=VALUES(rate_limit_notify),rate_limit_media_group_as_one=VALUES(rate_limit_media_group_as_one),rate_limit_window_seconds=VALUES(rate_limit_window_seconds),rate_limit_max_weight=VALUES(rate_limit_max_weight),rate_limit_restrict_seconds=VALUES(rate_limit_restrict_seconds),rate_weights_json=VALUES(rate_weights_json),long_text_action=VALUES(long_text_action),long_text_action_duration_seconds=VALUES(long_text_action_duration_seconds),long_text_reply=VALUES(long_text_reply),rate_limit_reply=VALUES(rate_limit_reply)`, chatID, `{"long_text":false}`, `{"text":1,"media":1,"file":1,"voice":1,"sticker":1}`, "long {user_id}", "rate {user_id} {duration}")
	if err != nil {
		t.Fatal(err)
	}
	member := &User{ID: memberID, FirstName: "Rate", Username: "rate_member"}
	for index, text := range []string{"first", "second"} {
		messageID := int64(8101 + index)
		if err := runtime.handle(ctx, Update{ID: messageID, Message: &Message{MessageID: messageID, Chat: Chat{ID: chatID, Type: "supergroup", Title: "Moderation Integration"}, From: member, Text: text}}); err != nil {
			t.Fatalf("rate limit message %q: %v", text, err)
		}
	}
	calls.Lock()
	rateMethods := strings.Join(calls.methods, ",")
	calls.Unlock()
	for _, required := range []string{"deleteMessage", "restrictChatMember", "sendMessage"} {
		if !strings.Contains(rateMethods, required) {
			t.Fatalf("rate limit method %s was not called: %s", required, rateMethods)
		}
	}
	_, err = db.ExecContext(ctx, `UPDATE message_control_settings SET auto_delete_types_json=?,auto_delete_long_text_length=3,rate_limit_enabled=0,long_text_action='warn',long_text_action_duration_seconds=60,long_text_reply=? WHERE chat_id=?`, `{"long_text":true}`, "long {user_id}", chatID)
	if err != nil {
		t.Fatal(err)
	}
	calls.Lock()
	calls.methods = nil
	calls.payloads = nil
	calls.Unlock()
	runtime.invalidateCaches(chatID)
	if err := runtime.handle(ctx, Update{ID: 8103, Message: &Message{MessageID: 8103, Chat: Chat{ID: chatID, Type: "supergroup", Title: "Moderation Integration"}, From: member, Text: "long message"}}); err != nil {
		t.Fatalf("long message limit: %v", err)
	}
	var longWarningCount int
	if err := db.QueryRowContext(ctx, "SELECT warn_count FROM moderation_warnings WHERE chat_id=? AND user_id=?", chatID, memberID).Scan(&longWarningCount); err != nil {
		t.Fatal(err)
	}
	if longWarningCount != 1 {
		t.Fatalf("long message warning count=%d, want 1", longWarningCount)
	}
	if err := runtime.handle(ctx, Update{ID: 8103, Message: &Message{MessageID: 8103, Chat: Chat{ID: chatID, Type: "supergroup", Title: "Moderation Integration"}, From: member, Text: "long message"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT warn_count FROM moderation_warnings WHERE chat_id=? AND user_id=?", chatID, memberID).Scan(&longWarningCount); err != nil || longWarningCount != 1 {
		t.Fatalf("replayed update added a warning: count=%d err=%v", longWarningCount, err)
	}
	calls.Lock()
	longMethods := strings.Join(calls.methods, ",")
	calls.Unlock()
	for _, required := range []string{"deleteMessage", "sendMessage"} {
		if !strings.Contains(longMethods, required) {
			t.Fatalf("long message limit method %s was not called: %s", required, longMethods)
		}
	}
	_, err = db.ExecContext(ctx, "UPDATE message_control_settings SET auto_delete_types_json=?,rate_limit_enabled=0,long_text_action='none' WHERE chat_id=?", `{"long_text":false}`, chatID)
	if err != nil {
		t.Fatal(err)
	}
	runtime.invalidateCaches(chatID)
	admin := &User{ID: adminID, FirstName: "Admin", Username: "fixture_admin"}
	target := &User{ID: targetID, FirstName: "Target", Username: "fixture_target"}
	messageID := int64(8000)
	runCommand := func(actor *User, text string) {
		messageID++
		message := &Message{
			MessageID: messageID, Chat: Chat{ID: chatID, Type: "supergroup", Title: "Moderation Integration"},
			From: actor, Text: text,
			ReplyToMessage: &Message{MessageID: 7003, Chat: Chat{ID: chatID, Type: "supergroup"}, From: target, Text: "target message"},
		}
		if err := runtime.handle(ctx, Update{ID: messageID, Message: message}); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
	}
	for _, command := range []string{"/mute 10m spam", "/unmute", "/warn spam", "/unwarn", "/ban spam", "/unban", "/kick spam"} {
		runCommand(admin, command)
	}
	runCommand(&User{ID: memberID, FirstName: "Reporter", Username: "fixture_reporter"}, "/report ad")

	var warningCount int
	if err := db.QueryRowContext(ctx, "SELECT warn_count FROM moderation_warnings WHERE chat_id=? AND user_id=?", chatID, targetID).Scan(&warningCount); err != nil {
		t.Fatal(err)
	}
	if warningCount != 0 {
		t.Fatalf("warning count=%d, want 0", warningCount)
	}
	calls.Lock()
	methods := strings.Join(calls.methods, ",")
	calls.Unlock()
	for _, required := range []string{"restrictChatMember", "banChatMember", "unbanChatMember", "sendMessage"} {
		if !strings.Contains(methods, required) {
			t.Fatalf("Telegram method %s was not called: %s", required, methods)
		}
	}

	crBotExec(t, db, "UPDATE message_control_settings SET command_delete_mode='all' WHERE chat_id=?", chatID)
	runtime.invalidateCaches(chatID)
	mutationsSince := func(start int) (deleted []int64, bans []map[string]any) {
		calls.Lock()
		defer calls.Unlock()
		for index := start; index < len(calls.methods); index++ {
			payload := calls.payloads[index]
			switch calls.methods[index] {
			case "deleteMessage":
				deleted = append(deleted, int64(payload["message_id"].(float64)))
			case "banChatMember":
				bans = append(bans, payload)
			case "deleteMessages":
				t.Fatal("dban used batch deletion")
			}
		}
		return deleted, bans
	}
	start := len(calls.methods)
	messageID++
	noReply := &Message{MessageID: messageID, Chat: Chat{ID: chatID, Type: "supergroup"}, From: admin, Text: "/dban 930102"}
	if err := runtime.handle(ctx, Update{ID: messageID, Message: noReply}); err != nil {
		t.Fatal(err)
	}
	if deleted, bans := mutationsSince(start); len(deleted) != 0 || len(bans) != 0 {
		t.Fatalf("dban without reply deleted %v, banned with %v", deleted, bans)
	}
	for _, mode := range []string{"count", "days", "all"} {
		crBotExec(t, db, "UPDATE moderation_command_settings SET dban_delete_mode=? WHERE chat_id=?", mode, chatID)
		start = len(calls.methods)
		runCommand(admin, "/dban spam")
		deleted, bans := mutationsSince(start)
		if len(deleted) != 1 || deleted[0] != 7003 || len(bans) != 1 || bans[0]["revoke_messages"] != false || bans[0]["user_id"] != float64(targetID) {
			t.Fatalf("dban with legacy setting %q deleted %v, banned with %v", mode, deleted, bans)
		}
	}

	deleteQueueID := int64(889901)
	_, _ = db.ExecContext(ctx, "DELETE FROM bot_message_delete_queue WHERE chat_id=? AND message_id=?", chatID, deleteQueueID)
	_, err = db.ExecContext(ctx, "INSERT INTO bot_message_delete_queue (chat_id,message_id,delete_at) VALUES (?,?,UTC_TIMESTAMP()-INTERVAL 1 SECOND)", chatID, deleteQueueID)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.processMessageDeletes(ctx); err != nil {
		t.Fatal(err)
	}
	var remainingDeletes int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bot_message_delete_queue WHERE chat_id=? AND message_id=?", chatID, deleteQueueID).Scan(&remainingDeletes); err != nil {
		t.Fatal(err)
	}
	if remainingDeletes != 0 {
		t.Fatalf("processed delete queue row remains: %d", remainingDeletes)
	}

	expiredToken := "expired-token-930103"
	calls.Lock()
	calls.methods = nil
	calls.payloads = nil
	calls.Unlock()
	_, _ = db.ExecContext(ctx, "DELETE FROM quiz_tokens WHERE token=?", expiredToken)
	_, _ = db.ExecContext(ctx, "DELETE FROM verification_completions WHERE token=?", expiredToken)
	_, _ = db.ExecContext(ctx, "DELETE FROM action_ledger WHERE event_key IN (?,?)", "verify:"+expiredToken, "verify:"+expiredToken+":completion")
	_, err = db.ExecContext(ctx, `INSERT INTO quiz_tokens (token,user_id,chat_id,tg_user_chat_id,group_message_id,private_message_id,username,first_name,verification_mode,expires_at,used) VALUES (?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP()-INTERVAL 1 MINUTE,0)`, expiredToken, memberID, chatID, memberID, 8123, 8124, "fixture_reporter", "Reporter", "full_quiz")
	_, _ = db.ExecContext(ctx, `INSERT INTO verification_current (chat_id,user_id,token) VALUES (?,?,?) ON DUPLICATE KEY UPDATE token=VALUES(token)`, chatID, memberID, expiredToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.processExpiredTokens(ctx); err != nil {
		t.Fatal(err)
	}
	var used int
	if err := db.QueryRowContext(ctx, "SELECT used FROM quiz_tokens WHERE token=?", expiredToken).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used != 1 {
		t.Fatalf("expired token used=%d, want 1", used)
	}
	calls.Lock()
	expiryMethods := append([]string(nil), calls.methods...)
	expiryPayloads := append([]map[string]any(nil), calls.payloads...)
	calls.Unlock()
	wantOrder := []string{"getChatMember", "getChatMember", "declineChatJoinRequest", "getChatMember", "banChatMember", "sendMessage", "sendMessage"}
	if len(expiryMethods) < len(wantOrder) {
		t.Fatalf("verification expiry calls=%v, want prefix %v", expiryMethods, wantOrder)
	}
	for index, method := range wantOrder {
		if expiryMethods[index] != method {
			t.Fatalf("verification expiry calls=%v, want prefix %v", expiryMethods, wantOrder)
		}
	}
	var queued int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bot_message_delete_queue WHERE chat_id IN (?,?) AND message_id IN (8123,8124)", chatID, memberID).Scan(&queued); err != nil || queued != 2 {
		t.Fatalf("cleanup not persisted: %d %v", queued, err)
	}
	banUntil, ok := expiryPayloads[4]["until_date"].(float64)
	if !ok || int64(banUntil) <= time.Now().Unix() {
		t.Fatalf("verification timeout did not use a temporary ban: %#v", expiryPayloads[3])
	}
}
