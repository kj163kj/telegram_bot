package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

func TestMySQLLoginContract(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("set NMVERIFY_RUN_MYSQL_TESTS=1 with an isolated MySQL database")
	}
	ctx := context.Background()
	cfg := config.Load()
	cfg.InitialAdminUsername = fmt.Sprintf("login-contract-%d", time.Now().UnixNano())
	cfg.InitialAdminPassword = "integration-test-password-9876"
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
	hash, err := auth.HashPassword(cfg.InitialAdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO admins (username,password_hash,role,active,first_login_completed) VALUES (?,?,'super_admin',1,1) ON DUPLICATE KEY UPDATE password_hash=VALUES(password_hash),active=1", cfg.InitialAdminUsername, hash); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = db.ExecContext(ctx, "DELETE FROM admin_sessions WHERE admin_id IN (SELECT id FROM admins WHERE username=?)", cfg.InitialAdminUsername)
		_, _ = db.ExecContext(ctx, "DELETE FROM admins WHERE username=?", cfg.InitialAdminUsername)
	}()
	server := New(cfg, store.New(db, time.Second)).Handler()
	body, _ := json.Marshal(map[string]string{"username": cfg.InitialAdminUsername, "password": cfg.InitialAdminPassword})
	request := httptest.NewRequest(http.MethodPost, "/api/admin/login", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", response.Code, response.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	token, _ := payload["access_token"].(string)
	if token == "" {
		t.Fatalf("login response has no access_token: %s", response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/admin/settings", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("settings status=%d body=%s", response.Code, response.Body.String())
	}
	var rowVersion int64
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodGet} {
		request = httptest.NewRequest(method, "/api/admin/groups/0/message-control", strings.NewReader(`{"long_text_reply":"test reply","rate_limit_reply":"rate reply"}`))
		request.Header.Set("Authorization", "Bearer "+token)
		if method == http.MethodPut {
			request.Header.Set("X-Expected-Version", fmt.Sprint(rowVersion))
		}
		response = httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("message-control %s status=%d body=%s", method, response.Code, response.Body.String())
		}
		var saved struct {
			Version int64 `json:"version"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &saved); err != nil {
			t.Fatal(err)
		}
		rowVersion = saved.Version
	}
	legacyHash, err := auth.HashPassword("123456")
	if err != nil {
		t.Fatal(err)
	}
	// Restore the fixture as well as the temporary login account. Leaving only
	// this disabled legacy account would correctly block the next Bootstrap.
	var previousHash string
	var previousActive int
	err = db.QueryRowContext(ctx, "SELECT password_hash,active FROM admins WHERE username='admin'").Scan(&previousHash, &previousActive)
	if err != nil && err != sql.ErrNoRows {
		t.Fatal(err)
	}
	legacyExisted := err == nil
	defer func() {
		if legacyExisted {
			if _, err := db.ExecContext(ctx, "UPDATE admins SET password_hash=?,active=? WHERE username='admin'", previousHash, previousActive); err != nil {
				t.Errorf("restore legacy administrator fixture: %v", err)
			}
		} else {
			if _, err := db.ExecContext(ctx, "DELETE FROM admin_sessions WHERE admin_id IN (SELECT id FROM admins WHERE username='admin')"); err != nil {
				t.Errorf("remove legacy fixture sessions: %v", err)
			}
			if _, err := db.ExecContext(ctx, "DELETE FROM admins WHERE username='admin'"); err != nil {
				t.Errorf("remove legacy administrator fixture: %v", err)
			}
		}
	}()
	_, err = db.ExecContext(ctx, "INSERT INTO admins (username,password_hash,role,active,first_login_completed) VALUES ('admin',?,'super_admin',1,1) ON DUPLICATE KEY UPDATE password_hash=VALUES(password_hash),active=1", legacyHash)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Bootstrap(ctx, db, cfg); err != nil {
		t.Fatal(err)
	}
	var active int
	if err := db.QueryRowContext(ctx, "SELECT active FROM admins WHERE username='admin'").Scan(&active); err != nil || active != 0 {
		t.Fatalf("legacy admin not disabled: active=%d err=%v", active, err)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/admin/admin-users", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"username":"admin"`) {
		t.Fatalf("legacy admin absent from audit list: %d %s", response.Code, response.Body.String())
	}
}

func TestMySQLQuizFlow(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("set NMVERIFY_RUN_MYSQL_TESTS=1 with an isolated MySQL database")
	}
	const botToken = "quiz-flow-token"
	var calls struct {
		sync.Mutex
		methods  []string
		payloads []map[string]any
	}
	fakeExternal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/captcha" {
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "hostname": "example.test", "challenge_ts": time.Now().UTC().Format(time.RFC3339), "action": "telegram_join_verify"})
			return
		}
		method := request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		calls.Lock()
		calls.methods = append(calls.methods, method)
		calls.payloads = append(calls.payloads, payload)
		calls.Unlock()
		result := any(true)
		if method == "sendMessage" {
			result = map[string]any{"message_id": 880001, "chat": map[string]any{"id": -920001}, "text": "ok"}
		} else if method == "getChatMember" {
			result = map[string]any{"status": "left", "user": map[string]any{"id": 920101}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer fakeExternal.Close()

	ctx := context.Background()
	cfg := config.Load()
	cfg.TelegramAPIBaseURL = fakeExternal.URL
	cfg.TurnstileVerifyURL = fakeExternal.URL + "/captcha"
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
	_, _ = db.ExecContext(ctx, "DELETE FROM captcha_consumed")
	if err := data.UpdateSettings(ctx, map[string]string{
		"bot_token": botToken, "captcha_provider": "turnstile", "cf_turnstile_secret": "test-secret", "site_url": "https://example.test",
	}); err != nil {
		t.Fatal(err)
	}
	chatID := int64(-920001)
	userID := int64(920101)
	_, _ = db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,?,1) ON DUPLICATE KEY UPDATE title=VALUES(title),enabled=1", chatID, "Quiz Integration")
	if err := data.SeedGroupSettings(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"quiz_count": "1", "required_correct_count": "1", "require_channel_join": "0"}); err != nil {
		t.Fatal(err)
	}
	_, _ = db.ExecContext(ctx, "DELETE FROM questions WHERE chat_id=?", chatID)
	result, err := db.ExecContext(ctx, `INSERT INTO questions (chat_id,content,option_a,option_b,option_c,option_d,answer,options_json,answer_index,active) VALUES (?,?,?,?,?,?,?,?,0,1)`, chatID, "2+2?", "4", "3", "", "", "A", `["4","3"]`)
	if err != nil {
		t.Fatal(err)
	}
	questionID, _ := result.LastInsertId()
	token := "quiz-flow-token-920101"
	_, _ = db.ExecContext(ctx, "DELETE FROM quiz_tokens WHERE token=?", token)
	_, _ = db.ExecContext(ctx, "DELETE FROM action_ledger WHERE event_key=?", "verify:"+token)
	_, _ = db.ExecContext(ctx, "DELETE FROM quiz_logs WHERE verification_token=?", token)
	_, _ = db.ExecContext(ctx, "DELETE FROM verification_completions WHERE token=?", token)
	_, _ = db.ExecContext(ctx, "DELETE FROM action_ledger WHERE event_key=?", "verify:"+token+":completion")
	_, err = db.ExecContext(ctx, `INSERT INTO quiz_tokens (token,user_id,chat_id,tg_user_chat_id,group_message_id,username,first_name,verification_mode,expires_at) VALUES (?,?,?,?,?,?,?,?,UTC_TIMESTAMP()+INTERVAL 10 MINUTE)`, token, userID, chatID, userID, 880000, "quiz_user", "Quiz", "full_quiz")
	_, _ = db.ExecContext(ctx, `INSERT INTO verification_current (chat_id,user_id,token) VALUES (?,?,?) ON DUPLICATE KEY UPDATE token=VALUES(token)`, chatID, userID, token)
	if err != nil {
		t.Fatal(err)
	}

	handler := New(cfg, data).Handler()
	initData := signedInitData(botToken, userID)
	assertJSONStatus(t, handler, http.MethodPost, "/api/quiz/validate-token", map[string]any{"token": token, "init_data": initData}, http.StatusOK, nil)
	assertJSONStatus(t, handler, http.MethodPost, "/api/quiz/captcha-verify", map[string]any{"token": token, "response_token": "captcha-once", "provider": "turnstile"}, http.StatusOK, nil)
	questions := map[string]any{}
	assertJSONStatus(t, handler, http.MethodGet, "/api/quiz/questions?token="+url.QueryEscape(token), nil, http.StatusOK, &questions)
	items, _ := questions["questions"].([]any)
	if len(items) != 1 {
		t.Fatalf("question count=%d response=%#v", len(items), questions)
	}
	submission := map[string]any{}
	assertJSONStatus(t, handler, http.MethodPost, "/api/quiz/submit", map[string]any{"token": token, "answers": map[string]string{strconv.FormatInt(questionID, 10): "0"}}, http.StatusOK, &submission)
	if submission["passed"] != true || submission["approved"] != true {
		t.Fatalf("unexpected submission response: %#v", submission)
	}
	var used, human int
	if err := db.QueryRowContext(ctx, "SELECT used,human_verification_completed FROM quiz_tokens WHERE token=?", token).Scan(&used, &human); err != nil {
		t.Fatal(err)
	}
	if used != 1 || human != 1 {
		t.Fatalf("token state used=%d human=%d", used, human)
	}

	channelToken := "quiz-channel-token-920101"
	if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{
		"require_channel_join":     "1",
		"required_channel_chat_id": "-920777",
		"required_channel_url":     "https://t.me/required_channel",
	}); err != nil {
		t.Fatal(err)
	}
	calls.Lock()
	calls.methods = nil
	calls.payloads = nil
	calls.Unlock()
	_, _ = db.ExecContext(ctx, "DELETE FROM quiz_tokens WHERE token=?", channelToken)
	_, _ = db.ExecContext(ctx, "DELETE FROM action_ledger WHERE event_key=?", "verify:"+channelToken)
	_, _ = db.ExecContext(ctx, "DELETE FROM quiz_logs WHERE verification_token=?", channelToken)
	_, _ = db.ExecContext(ctx, "DELETE FROM verification_completions WHERE token=?", channelToken)
	_, _ = db.ExecContext(ctx, "DELETE FROM action_ledger WHERE event_key=?", "verify:"+channelToken+":completion")
	_, err = db.ExecContext(ctx, `INSERT INTO quiz_tokens (token,user_id,chat_id,tg_user_chat_id,group_message_id,private_message_id,username,first_name,verification_mode,expires_at) VALUES (?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP()+INTERVAL 10 MINUTE)`, channelToken, userID, chatID, userID, 880020, 880021, "quiz_user", "Quiz", "full_quiz")
	_, _ = db.ExecContext(ctx, `UPDATE verification_current SET token=? WHERE chat_id=? AND user_id=?`, channelToken, chatID, userID)
	if err != nil {
		t.Fatal(err)
	}
	assertJSONStatus(t, handler, http.MethodPost, "/api/quiz/validate-token", map[string]any{"token": channelToken, "init_data": initData}, http.StatusOK, nil)
	assertJSONStatus(t, handler, http.MethodPost, "/api/quiz/captcha-verify", map[string]any{"token": channelToken, "response_token": "captcha-channel-once", "provider": "turnstile"}, http.StatusOK, nil)
	channelSubmission := map[string]any{}
	assertJSONStatus(t, handler, http.MethodGet, "/api/quiz/questions?token="+channelToken, nil, http.StatusOK, nil)
	assertJSONStatus(t, handler, http.MethodPost, "/api/quiz/submit", map[string]any{"token": channelToken, "answers": map[string]string{strconv.FormatInt(questionID, 10): "0"}}, http.StatusOK, &channelSubmission)
	if channelSubmission["passed"] != true || channelSubmission["approved"] != false || channelSubmission["channel_join_required"] != true {
		t.Fatalf("unexpected channel-pending submission response: %#v", channelSubmission)
	}
	calls.Lock()
	channelMethods := append([]string(nil), calls.methods...)
	channelPayloads := append([]map[string]any(nil), calls.payloads...)
	calls.Unlock()
	channelOrder := []string{"getChatMember", "sendMessage", "deleteMessage"}
	if len(channelMethods) < len(channelOrder) {
		t.Fatalf("channel reminder calls=%v, want prefix %v", channelMethods, channelOrder)
	}
	for index, method := range channelOrder {
		if channelMethods[index] != method {
			t.Fatalf("channel reminder calls=%v, want prefix %v", channelMethods, channelOrder)
		}
	}
	reminderMarkup, ok := channelPayloads[1]["reply_markup"].(map[string]any)
	if !ok || reminderMarkup["inline_keyboard"] == nil {
		t.Fatalf("channel reminder has no channel URL button: %#v", channelPayloads[1])
	}
	if int64(channelPayloads[2]["chat_id"].(float64)) != userID || int64(channelPayloads[2]["message_id"].(float64)) != 880021 {
		t.Fatalf("old private verification message was not replaced: %#v", channelPayloads[2])
	}
	var channelUsed, channelHuman, privateMessageID int
	if err := db.QueryRowContext(ctx, "SELECT used,human_verification_completed,private_message_id FROM quiz_tokens WHERE token=?", channelToken).Scan(&channelUsed, &channelHuman, &privateMessageID); err != nil {
		t.Fatal(err)
	}
	if channelUsed != 0 || channelHuman != 1 || privateMessageID != 880001 {
		t.Fatalf("channel-pending token state used=%d human=%d private_message_id=%d", channelUsed, channelHuman, privateMessageID)
	}
	if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"require_channel_join": "0"}); err != nil {
		t.Fatal(err)
	}

	failedToken := "quiz-failed-token-920101"
	calls.Lock()
	calls.methods = nil
	calls.payloads = nil
	calls.Unlock()
	_, _ = db.ExecContext(ctx, "DELETE FROM quiz_tokens WHERE token=?", failedToken)
	_, _ = db.ExecContext(ctx, "DELETE FROM action_ledger WHERE event_key=?", "verify:"+failedToken)
	_, _ = db.ExecContext(ctx, "DELETE FROM quiz_logs WHERE verification_token=?", failedToken)
	_, _ = db.ExecContext(ctx, "DELETE FROM verification_completions WHERE token=?", failedToken)
	_, _ = db.ExecContext(ctx, "DELETE FROM action_ledger WHERE event_key=?", "verify:"+failedToken+":completion")
	_, err = db.ExecContext(ctx, `INSERT INTO quiz_tokens (token,user_id,chat_id,tg_user_chat_id,group_message_id,private_message_id,username,first_name,verification_mode,expires_at) VALUES (?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP()+INTERVAL 10 MINUTE)`, failedToken, userID, chatID, userID, 880010, 880011, "quiz_user", "Quiz", "full_quiz")
	_, _ = db.ExecContext(ctx, `UPDATE verification_current SET token=? WHERE chat_id=? AND user_id=?`, failedToken, chatID, userID)
	if err != nil {
		t.Fatal(err)
	}
	failedInitData := signedInitData(botToken, userID)
	assertJSONStatus(t, handler, http.MethodPost, "/api/quiz/validate-token", map[string]any{"token": failedToken, "init_data": failedInitData}, http.StatusOK, nil)
	assertJSONStatus(t, handler, http.MethodPost, "/api/quiz/captcha-verify", map[string]any{"token": failedToken, "response_token": "captcha-failed-once", "provider": "turnstile"}, http.StatusOK, nil)
	failedSubmission := map[string]any{}
	assertJSONStatus(t, handler, http.MethodGet, "/api/quiz/questions?token="+failedToken, nil, http.StatusOK, nil)
	assertJSONStatus(t, handler, http.MethodPost, "/api/quiz/submit", map[string]any{"token": failedToken, "answers": map[string]string{strconv.FormatInt(questionID, 10): "1"}}, http.StatusOK, &failedSubmission)
	if failedSubmission["passed"] != false || failedSubmission["approved"] != false {
		t.Fatalf("unexpected failed submission response: %#v", failedSubmission)
	}
	calls.Lock()
	failureMethods := append([]string(nil), calls.methods...)
	failurePayloads := append([]map[string]any(nil), calls.payloads...)
	calls.Unlock()
	wantOrder := []string{"getChatMember", "declineChatJoinRequest", "getChatMember", "banChatMember", "sendMessage", "sendMessage"}
	if len(failureMethods) < len(wantOrder) {
		t.Fatalf("verification failure calls=%v, want prefix %v", failureMethods, wantOrder)
	}
	for index, method := range wantOrder {
		if failureMethods[index] != method {
			t.Fatalf("verification failure calls=%v, want prefix %v", failureMethods, wantOrder)
		}
	}
	var queued int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bot_message_delete_queue WHERE chat_id IN (?,?) AND message_id IN (880010,880011)", chatID, userID).Scan(&queued); err != nil || queued != 2 {
		t.Fatalf("cleanup was not persisted: %d %v", queued, err)
	}
	banUntil, ok := failurePayloads[3]["until_date"].(float64)
	if !ok || int64(banUntil) <= time.Now().Unix() {
		t.Fatalf("verification failure did not use a temporary ban: %#v", failurePayloads[3])
	}
}

func signedInitData(botToken string, userID int64) string {
	values := url.Values{}
	values.Set("auth_date", strconv.FormatInt(time.Now().Unix(), 10))
	values.Set("query_id", "AAEfixture")
	user, _ := json.Marshal(map[string]any{"id": userID, "first_name": "Quiz", "username": "quiz_user"})
	values.Set("user", string(user))
	check := []string{"auth_date=" + values.Get("auth_date"), "query_id=" + values.Get("query_id"), "user=" + values.Get("user")}
	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	_, _ = secretMAC.Write([]byte(botToken))
	checkMAC := hmac.New(sha256.New, secretMAC.Sum(nil))
	_, _ = checkMAC.Write([]byte(strings.Join(check, "\n")))
	values.Set("hash", hex.EncodeToString(checkMAC.Sum(nil)))
	return values.Encode()
}

func assertJSONStatus(t *testing.T, handler http.Handler, method, path string, payload any, expected int, target any, initData ...string) {
	t.Helper()
	var body bytes.Buffer
	if payload != nil {
		if err := json.NewEncoder(&body).Encode(payload); err != nil {
			t.Fatal(err)
		}
	}
	request := httptest.NewRequest(method, path, &body)
	request.Header.Set("Content-Type", "application/json")
	identity := signedInitData("quiz-flow-token", 920101)
	if len(initData) > 0 {
		identity = initData[0]
	}
	request.Header.Set("X-Telegram-Init-Data", identity)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != expected {
		t.Fatalf("%s %s status=%d body=%s", method, path, response.Code, response.Body.String())
	}
	if target != nil {
		if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
			t.Fatal(err)
		}
	}
}
