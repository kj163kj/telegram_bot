package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/verification"
)

func TestMySQLQuizBusyThenApproved(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	const botToken = "quiz-busy-regression-fixture"
	const channelID = int64(-100988015)
	const userID = int64(988015)
	chatID := -time.Now().UnixNano()
	token := fmt.Sprintf("quiz-busy-%d", time.Now().UnixNano())
	var approvals atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			ChatID int64 `json:"chat_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		result := any(true)
		switch {
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			result = map[string]any{"type": "supergroup", "id": chatID, "linked_chat_id": channelID}
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			status := "left"
			if payload.ChatID == channelID {
				status = "member"
			}
			result = map[string]any{"status": status}
		case strings.HasSuffix(r.URL.Path, "/approveChatJoinRequest"):
			approvals.Add(1)
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			result = map[string]any{"message_id": 988015}
		}
		w.Header().Set("Content-Type", "application/json")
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
	if err := database.Bootstrap(ctx, db, cfg); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	originalBotToken, err := data.Setting(ctx, "bot_token", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": botToken}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := data.UpdateSettings(ctx, map[string]string{"bot_token": originalBotToken}); err != nil {
			t.Error(err)
		}
	}()
	if _, err := db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Quiz Busy Regression',1)", chatID); err != nil {
		t.Fatal(err)
	}
	defer db.ExecContext(ctx, "DELETE FROM `groups` WHERE chat_id=?", chatID)
	defer db.ExecContext(ctx, "DELETE FROM configuration_versions WHERE resource=?", fmt.Sprintf("group:%d", chatID))
	defer db.ExecContext(ctx, "DELETE FROM group_settings WHERE chat_id=?", chatID)
	if err := data.SeedGroupSettings(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{
		"require_channel_join": "1", "required_channel_chat_id": fmt.Sprint(channelID),
		"verification_success_group_enabled": "0", "verification_success_private_enabled": "0",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO quiz_tokens (token,chat_id,user_id,expires_at,telegram_init_data_hash,human_verification_completed,turnstile_verified) VALUES (?,?,?,UTC_TIMESTAMP()+INTERVAL 10 MINUTE,'fixture',1,1)`, token, chatID, userID); err != nil {
		t.Fatal(err)
	}
	defer db.ExecContext(ctx, "DELETE FROM quiz_tokens WHERE token=?", token)
	defer db.ExecContext(ctx, "DELETE FROM action_ledger WHERE event_key IN (?,?)", "verify:"+token, "verify:"+token+":completion")
	defer db.ExecContext(ctx, "DELETE FROM verification_completions WHERE token=?", token)
	defer db.ExecContext(ctx, "DELETE FROM admin_logs WHERE chat_id=?", chatID)
	if _, err := db.ExecContext(ctx, "INSERT INTO verification_current (chat_id,user_id,token) VALUES (?,?,?)", chatID, userID, token); err != nil {
		t.Fatal(err)
	}
	defer db.ExecContext(ctx, "DELETE FROM verification_current WHERE chat_id=? AND user_id=?", chatID, userID)
	handler := New(cfg, data).Handler()
	identity := signedInitData(botToken, userID)
	membership := func() (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/quiz/channel-membership", strings.NewReader(mustJSON(map[string]string{"token": token})))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Telegram-Init-Data", identity)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		var body map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return response, body
	}

	release, err := verification.LockToken(ctx, db, token)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	response, body := membership()
	if response.Code != http.StatusConflict || body["code"] != "verification_busy" || response.Header().Get("Retry-After") != "4" || body["request_id"] == "" {
		t.Fatalf("busy contract: status=%d headers=%v body=%v", response.Code, response.Header(), body)
	}
	if approvals.Load() != 0 {
		t.Fatal("busy request performed a Telegram approval")
	}
	status := map[string]any{}
	assertJSONStatus(t, handler, http.MethodGet, "/api/quiz/status?token="+token, nil, http.StatusOK, &status, identity)
	if status["terminal"] != false || status["approved"] != false {
		t.Fatalf("busy token became terminal: %v", status)
	}
	release()

	for i := 0; i < 2; i++ {
		response, body = membership()
		if response.Code != http.StatusOK || body["approved"] != true {
			t.Fatalf("retry after release failed: status=%d body=%v", response.Code, body)
		}
	}
	if approvals.Load() != 1 {
		t.Fatalf("approval count=%d, want one", approvals.Load())
	}
	assertJSONStatus(t, handler, http.MethodGet, "/api/quiz/status?token="+token, nil, http.StatusOK, &status, identity)
	if status["terminal"] != true || status["approved"] != true {
		t.Fatalf("approval not persisted: %v", status)
	}
	// A real terminal conflict retains its generic code and has no busy retry
	// hint, so clients must continue to stop on this response.
	if _, err := db.ExecContext(ctx, "UPDATE quiz_tokens SET status='declined' WHERE token=?", token); err != nil {
		t.Fatal(err)
	}
	response, body = membership()
	if response.Code != http.StatusConflict || body["code"] != "conflict" || response.Header().Get("Retry-After") != "" {
		t.Fatalf("terminal conflict became retryable: status=%d headers=%v body=%v", response.Code, response.Header(), body)
	}
}
