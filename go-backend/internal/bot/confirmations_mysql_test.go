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
