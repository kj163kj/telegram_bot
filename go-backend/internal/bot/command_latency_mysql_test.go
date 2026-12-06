package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

const (
	latencyChatID   = int64(-937001)
	latencyActorID  = int64(937001)
	latencyTargetID = int64(937002)
	latencyAdminID  = int64(937003)
	latencyBannedID = int64(937004)
	latencyBotName  = "nm_latency_bot"
)

type latencyCall struct {
	Method  string
	At      time.Time
	Payload map[string]any
}

// latencyTelegram is a stateless Bot API stand-in with a fixed round-trip
// delay, so tests can count the sequential calls on the command path.
type latencyTelegram struct {
	delay   time.Duration
	mu      sync.Mutex
	calls   []latencyCall
	nextID  int64
	waiters map[int64]chan time.Time
}

func (f *latencyTelegram) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	arrived := time.Now()
	method := request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
	payload := map[string]any{}
	_ = json.NewDecoder(request.Body).Decode(&payload)
	time.Sleep(f.delay)
	result := any(true)
	f.mu.Lock()
	f.calls = append(f.calls, latencyCall{Method: method, At: arrived, Payload: payload})
	switch method {
	case "getMe":
		result = map[string]any{"id": 937000, "is_bot": true, "username": latencyBotName}
	case "getChatMember":
		status := "member"
		if id := int64(payload["user_id"].(float64)); id == latencyActorID || id == latencyAdminID {
			status = "administrator"
		} else if id == latencyBannedID {
			status = "kicked"
		}
		result = map[string]any{"status": status, "user": map[string]any{"id": payload["user_id"]}}
	case "getChat":
		result = map[string]any{"id": payload["chat_id"], "type": "supergroup", "permissions": fullPermissions(true)}
	case "sendMessage":
		f.nextID++
		result = map[string]any{"message_id": 800000 + f.nextID, "chat": map[string]any{"id": payload["chat_id"]}, "text": payload["text"]}
		if replyTo, ok := payload["reply_to_message_id"].(float64); ok {
			if waiter := f.waiters[int64(replyTo)]; waiter != nil {
				waiter <- time.Now()
				delete(f.waiters, int64(replyTo))
			}
		}
	}
	f.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func (f *latencyTelegram) expectReply(messageID int64) chan time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	waiter := make(chan time.Time, 1)
	f.waiters[messageID] = waiter
	return waiter
}

func (f *latencyTelegram) callsSince(start time.Time) []latencyCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var result []latencyCall
	for _, call := range f.calls {
		if !call.At.Before(start) {
			result = append(result, call)
		}
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].At.Before(result[j].At) })
	return result
}

type commandPathFixture struct {
	ctx     context.Context
	cfg     config.Config
	db      *database.DB
	fake    *latencyTelegram
	runtime *Runtime
}

func newCommandPathFixture(t *testing.T, delay time.Duration) *commandPathFixture {
	t.Helper()
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("set NMVERIFY_RUN_MYSQL_TESTS=1 with an isolated MySQL database")
	}
	fake := &latencyTelegram{delay: delay, waiters: map[int64]chan time.Time{}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	cfg := config.Load()
	cfg.WebhookSecret = "0123456789abcdef0123456789abcdef"
	cfg.TelegramAPIBaseURL = server.URL
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	if err := database.Bootstrap(ctx, db, cfg); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Minute)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "latency-token", "site_url": "https://example.test", "self_delete_enabled": "0"}); err != nil {
		t.Fatal(err)
	}
	f := &commandPathFixture{ctx: ctx, cfg: cfg, db: db, fake: fake}
	f.exec(t, "DELETE FROM telegram_update_queue WHERE group_id=?", latencyChatID)
	f.exec(t, "DELETE FROM telegram_queue_group_order WHERE group_id=?", latencyChatID)
	f.exec(t, "DELETE FROM moderation_command_settings WHERE chat_id=?", latencyChatID)
	f.exec(t, "DELETE FROM command_confirmations WHERE JSON_EXTRACT(payload_json,'$.ChatID')=?", latencyChatID)
	f.exec(t, "DELETE FROM group_bot_admins WHERE chat_id=?", latencyChatID)
	f.exec(t, "DELETE FROM admins WHERE telegram_user_id IN (?,?,?)", latencyActorID, latencyTargetID, latencyAdminID)
	f.exec(t, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Latency',1) ON DUPLICATE KEY UPDATE enabled=1", latencyChatID)
	f.exec(t, "INSERT INTO message_control_settings (chat_id,auto_delete_types_json,channel_whitelist_json,rate_weights_json,long_text_reply,rate_limit_reply,command_delete_mode) VALUES (?,'{}','[]','{}','','','managed') ON DUPLICATE KEY UPDATE auto_delete_enabled=0,rate_limit_enabled=0,command_delete_mode='managed'", latencyChatID)
	if err := data.SeedGroupSettings(ctx, latencyChatID); err != nil {
		t.Fatal(err)
	}
	f.runtime = NewRuntime(cfg, db, data)
	return f
}

func (f *commandPathFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := f.db.ExecContext(f.ctx, query, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *commandPathFixture) reset(t *testing.T) {
	t.Helper()
	resetModerationFixture(t, f.db, latencyChatID)
	f.exec(t, "DELETE FROM moderation_penalties WHERE chat_id=?", latencyChatID)
}

func (f *commandPathFixture) command(updateID, messageID int64, text string, from *User, sender *Chat, target int64) Update {
	return Update{ID: updateID, Message: &Message{
		MessageID: messageID, Date: time.Now().Unix(), Text: text, From: from, SenderChat: sender,
		Chat: Chat{ID: latencyChatID, Type: "supergroup", Title: "Latency"},
		ReplyToMessage: &Message{MessageID: messageID - 1, Text: "spam", Date: time.Now().Unix(),
			Chat: Chat{ID: latencyChatID, Type: "supergroup"}, From: &User{ID: target, FirstName: "Target"}},
	}}
}

// sequentialRounds counts the Telegram round trips on the critical path:
// calls started within half a round trip of each other ran concurrently.
func sequentialRounds(calls []latencyCall, delay time.Duration) int {
	rounds := 0
	var started time.Time
	for _, call := range calls {
		if rounds == 0 || call.At.Sub(started) >= delay/2 {
			rounds++
			started = call.At
		}
	}
	return rounds
}

type latencySample struct {
	reply, done                time.Duration
	beforeReply, rounds, total int
	methodsBeforeReply         []string
}

// TestMySQLCommandReplyLatency sends moderation commands through the webhook,
// queue and handler, and bounds the Telegram round trips before the reply.
// NMVERIFY_LATENCY_TG_DELAY and NMVERIFY_LATENCY_ITERATIONS turn it into a
// local benchmark; NMVERIFY_LATENCY_CASES selects commands.
func TestMySQLCommandReplyLatency(t *testing.T) {
	delay := 40 * time.Millisecond
	if raw := os.Getenv("NMVERIFY_LATENCY_TG_DELAY"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil {
			t.Fatal(err)
		}
		delay = parsed
	}
	iterations := 1
	if raw := os.Getenv("NMVERIFY_LATENCY_ITERATIONS"); raw != "" {
		fmt.Sscan(raw, &iterations)
	}
	f := newCommandPathFixture(t, delay)
	// Measure the steady state: the Bot username is resolved once per token.
	if _, err := f.runtime.botUsername(f.ctx); err != nil {
		t.Fatal(err)
	}
	queueCtx, stopQueue := context.WithCancel(f.ctx)
	queueDone := make(chan struct{})
	go func() {
		defer close(queueDone)
		f.runtime.queue.Run(queueCtx)
	}()
	defer func() {
		stopQueue()
		<-queueDone
	}()

	cases := []struct {
		name, text string
		maxRounds  int
	}{
		// Operator precheck; locked operator and target rechecks together;
		// the mutation(s); the reply.
		{"ban", "/ban spam", 4},
		{"ban@bot", "/ban@" + latencyBotName + " spam", 4},
		// Plus the locked member and group-permission reads before restricting.
		{"mute", "/mute 10m spam", 5},
		// Plus the target check inside the warning transaction.
		{"warn", "/warn spam", 4},
		{"kick", "/kick spam", 5},
	}
	if only := os.Getenv("NMVERIFY_LATENCY_CASES"); only != "" {
		selected := cases[:0]
		for _, test := range cases {
			if strings.Contains(","+only+",", ","+test.name+",") {
				selected = append(selected, test)
			}
		}
		cases = selected
	}
	updateID := int64(9370000)
	messageID := int64(5000)
	results := map[string][]latencySample{}
	for iteration := 0; iteration < iterations; iteration++ {
		for _, test := range cases {
			f.reset(t)
			updateID++
			messageID += 2
			body, _ := json.Marshal(f.command(updateID, messageID, test.text, &User{ID: latencyActorID, FirstName: "Admin"}, nil, latencyTargetID))
			reply := f.fake.expectReply(messageID)
			started := time.Now()
			request := httptest.NewRequest(http.MethodPost, f.cfg.WebhookPath, strings.NewReader(string(body)))
			request.Header.Set("X-Telegram-Bot-Api-Secret-Token", f.cfg.WebhookSecret)
			response := httptest.NewRecorder()
			f.runtime.handler().ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("%s webhook status=%d", test.name, response.Code)
			}
			var replied time.Time
			select {
			case replied = <-reply:
			case <-time.After(20 * time.Second):
				var status, lastError string
				_ = f.db.QueryRowContext(f.ctx, "SELECT status,COALESCE(last_error,'') FROM telegram_update_queue WHERE update_id=?", updateID).Scan(&status, &lastError)
				t.Fatalf("%s: no command reply; queue status=%s error=%s", test.name, status, lastError)
			}
			var done time.Time
			for deadline := time.Now().Add(20 * time.Second); ; {
				var status string
				if err := f.db.QueryRowContext(f.ctx, "SELECT status FROM telegram_update_queue WHERE update_id=?", updateID).Scan(&status); err != nil {
					t.Fatal(err)
				}
				if status == "done" {
					done = time.Now()
					break
				}
				if status == "failed" || time.Now().After(deadline) {
					t.Fatalf("%s: queue status=%s", test.name, status)
				}
				time.Sleep(2 * time.Millisecond)
			}
			calls := f.fake.callsSince(started)
			sample := latencySample{reply: replied.Sub(started), done: done.Sub(started), total: len(calls)}
			var before []latencyCall
			for _, call := range calls {
				if call.At.Before(replied.Add(-delay)) {
					before = append(before, call)
					sample.methodsBeforeReply = append(sample.methodsBeforeReply, call.Method)
				}
			}
			sample.beforeReply, sample.rounds = len(before), sequentialRounds(before, delay)
			if delay > 0 && sample.rounds > test.maxRounds {
				t.Errorf("%s: %d sequential Telegram round trips before the reply, want at most %d: %s", test.name, sample.rounds, test.maxRounds, strings.Join(sample.methodsBeforeReply, ","))
			}
			results[test.name] = append(results[test.name], sample)
		}
	}
	t.Logf("simulated Telegram round trip %s, %d iterations", delay, iterations)
	for _, test := range cases {
		samples := results[test.name]
		replies := make([]time.Duration, len(samples))
		dones := make([]time.Duration, len(samples))
		for i, sample := range samples {
			replies[i], dones[i] = sample.reply, sample.done
		}
		sort.Slice(replies, func(i, j int) bool { return replies[i] < replies[j] })
		sort.Slice(dones, func(i, j int) bool { return dones[i] < dones[j] })
		last := samples[len(samples)-1]
		t.Logf("%-8s reply median=%-8s max=%-8s done median=%-8s rounds before reply=%d calls=%d total=%d [%s]",
			test.name, replies[len(replies)/2].Round(time.Millisecond), replies[len(replies)-1].Round(time.Millisecond),
			dones[len(dones)/2].Round(time.Millisecond), last.rounds, last.beforeReply, last.total, strings.Join(last.methodsBeforeReply, ","))
	}
}

// The target check moved inside the member lock; its refusal must still be the
// direct reply it was before, without retries or a Telegram mutation.
func TestMySQLProtectedCommandTargetIsRefusedWithoutMutation(t *testing.T) {
	f := newCommandPathFixture(t, 0)
	admin := &User{ID: latencyActorID, FirstName: "Admin"}
	mutations := func(calls []latencyCall) []string {
		var result []string
		for _, call := range calls {
			switch call.Method {
			case "banChatMember", "unbanChatMember", "restrictChatMember":
				result = append(result, call.Method)
			}
		}
		return result
	}
	replyText := func(calls []latencyCall, messageID int64) string {
		for _, call := range calls {
			if replyTo, _ := call.Payload["reply_to_message_id"].(float64); call.Method == "sendMessage" && int64(replyTo) == messageID {
				text, _ := call.Payload["text"].(string)
				return text
			}
		}
		return ""
	}
	updateID, messageID := int64(9371000), int64(6000)
	for _, test := range []struct {
		name     string
		text     string
		sender   *Chat
		target   int64
		reply    string
		mutation []string
	}{
		{"protected target", "/ban spam", nil, latencyAdminID, protectedTargetReply, nil},
		{"protected mute target", "/mute 10m spam", nil, latencyAdminID, protectedTargetReply, nil},
		{"anonymous admin protected target", "/ban spam", &Chat{ID: latencyChatID, Type: "supergroup"}, latencyAdminID, protectedTargetReply, nil},
		{"member target", "/ban spam", nil, latencyTargetID, "🚫 <b>已封禁</b>", []string{"banChatMember"}},
		// Cleaning up a banned member's other messages: /dban deletes the
		// replied message and leaves the ban as it is.
		{"banned target dban", "/dban spam", nil, latencyBannedID, "🚫 <b>该用户已处于封禁状态</b>", nil},
		{"banned target ban", "/ban spam", nil, latencyBannedID, alreadyBannedReply, nil},
		{"banned target kick", "/kick spam", nil, latencyBannedID, alreadyBannedReply, nil},
		{"anonymous admin banned kick", "/kick spam", &Chat{ID: latencyChatID, Type: "supergroup"}, latencyBannedID, alreadyBannedReply, nil},
		{"protected dban target", "/dban spam", nil, latencyAdminID, protectedTargetReply, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			f.reset(t)
			updateID++
			messageID += 2
			started := time.Now()
			if err := f.runtime.handle(f.ctx, f.command(updateID, messageID, test.text, admin, test.sender, test.target)); err != nil {
				t.Fatalf("handle: %v", err)
			}
			calls := f.fake.callsSince(started)
			if got := replyText(calls, messageID); !strings.HasPrefix(got, test.reply) {
				t.Fatalf("reply=%q, want prefix %q", got, test.reply)
			}
			if got := mutations(calls); strings.Join(got, ",") != strings.Join(test.mutation, ",") {
				t.Fatalf("Telegram mutations=%v, want %v", got, test.mutation)
			}
			deletedReply := false
			for _, call := range calls {
				if id, _ := call.Payload["message_id"].(float64); call.Method == "deleteMessage" && int64(id) == messageID-1 {
					deletedReply = true
				}
			}
			if wantDelete := test.name == "banned target dban"; deletedReply != wantDelete {
				t.Fatalf("replied message deleted=%v, want %v", deletedReply, wantDelete)
			}
			var confirmations int
			if err := f.db.QueryRowContext(f.ctx, "SELECT COUNT(*) FROM command_confirmations WHERE JSON_EXTRACT(payload_json,'$.ChatID')=?", latencyChatID).Scan(&confirmations); err != nil || confirmations != 0 {
				t.Fatalf("confirmations=%d err=%v, want none", confirmations, err)
			}
		})
	}
}

// An anonymous admin's command waits for a confirmation click. The clicker is
// looked up once for the admin gate and operator precheck, and again inside
// the member lock before the mutation.
func TestMySQLAnonymousConfirmationLooksUpClickerOncePerCheck(t *testing.T) {
	f := newCommandPathFixture(t, 0)
	f.reset(t)
	anonymous := &Chat{ID: latencyChatID, Type: "supergroup"}
	const updateID, messageID = int64(9372001), int64(7001)
	if err := f.runtime.handle(f.ctx, f.command(updateID, messageID, "/ban spam", &User{ID: 1087968824, IsBot: true, FirstName: "Group"}, anonymous, latencyTargetID)); err != nil {
		t.Fatalf("anonymous command: %v", err)
	}
	var token string
	var confirmationID int64
	if err := f.db.QueryRowContext(f.ctx, "SELECT token,message_id FROM command_confirmations WHERE JSON_EXTRACT(payload_json,'$.ChatID')=?", latencyChatID).Scan(&token, &confirmationID); err != nil {
		t.Fatalf("confirmation not stored: %v", err)
	}
	click := func(id int64, from int64) []latencyCall {
		t.Helper()
		started := time.Now()
		update := Update{ID: id, CallbackQuery: &CallbackQuery{ID: fmt.Sprintf("callback-%d", id), From: User{ID: from, FirstName: "Clicker"},
			Message: &Message{MessageID: confirmationID, Chat: Chat{ID: latencyChatID, Type: "supergroup"}}, Data: "mc:" + token + ":confirm"}}
		if err := f.runtime.handle(f.ctx, update); err != nil {
			t.Fatalf("confirmation click: %v", err)
		}
		return f.fake.callsSince(started)
	}
	count := func(calls []latencyCall, method string, userID int64) int {
		total := 0
		for _, call := range calls {
			if call.Method == method && (userID == 0 || int64(call.Payload["user_id"].(float64)) == userID) {
				total++
			}
		}
		return total
	}

	calls := click(updateID+1, latencyTargetID)
	if count(calls, "banChatMember", 0) != 0 {
		t.Fatal("a member's click executed the command")
	}
	refused := false
	for _, call := range calls {
		if text, _ := call.Payload["text"].(string); call.Method == "answerCallbackQuery" && text == "仅群管理员可以确认匿名管理指令" {
			refused = true
		}
	}
	if !refused {
		t.Fatal("a member's click was not refused")
	}

	calls = click(updateID+2, latencyActorID)
	if count(calls, "banChatMember", latencyTargetID) != 1 {
		t.Fatalf("admin confirmation did not ban the target once: %v", calls)
	}
	if got := count(calls, "getChatMember", latencyActorID); got != 2 {
		t.Fatalf("clicker lookups=%d, want 2 (shared precheck, locked recheck)", got)
	}
	var status string
	if err := f.db.QueryRowContext(f.ctx, "SELECT status FROM command_confirmations WHERE token=?", token).Scan(&status); err != nil || status != "done" {
		t.Fatalf("confirmation status=%q err=%v", status, err)
	}
}

// An anonymous admin's /dban on a member who is already banned is confirmed
// like any other, and then only deletes the replied message.
func TestMySQLAnonymousDBanOnBannedMemberDeletesTheMessage(t *testing.T) {
	f := newCommandPathFixture(t, 0)
	f.reset(t)
	anonymous := &Chat{ID: latencyChatID, Type: "supergroup"}
	const updateID, messageID = int64(9373001), int64(7101)
	if err := f.runtime.handle(f.ctx, f.command(updateID, messageID, "/dban spam", &User{ID: 1087968824, IsBot: true, FirstName: "Group"}, anonymous, latencyBannedID)); err != nil {
		t.Fatalf("anonymous command: %v", err)
	}
	var token string
	var confirmationID int64
	if err := f.db.QueryRowContext(f.ctx, "SELECT token,message_id FROM command_confirmations WHERE JSON_EXTRACT(payload_json,'$.ChatID')=?", latencyChatID).Scan(&token, &confirmationID); err != nil {
		t.Fatalf("confirmation not stored: %v", err)
	}
	started := time.Now()
	update := Update{ID: updateID + 1, CallbackQuery: &CallbackQuery{ID: "callback-dban-banned", From: User{ID: latencyActorID, FirstName: "Clicker"},
		Message: &Message{MessageID: confirmationID, Chat: Chat{ID: latencyChatID, Type: "supergroup"}}, Data: "mc:" + token + ":confirm"}}
	if err := f.runtime.handle(f.ctx, update); err != nil {
		t.Fatalf("confirmation click: %v", err)
	}
	var bans, deletes int
	edited := ""
	for _, call := range f.fake.callsSince(started) {
		switch call.Method {
		case "banChatMember", "unbanChatMember", "restrictChatMember":
			bans++
		case "deleteMessage":
			if id, _ := call.Payload["message_id"].(float64); int64(id) == messageID-1 {
				deletes++
			}
		case "editMessageText":
			edited, _ = call.Payload["text"].(string)
		}
	}
	if bans != 0 || deletes != 1 || !strings.Contains(edited, "该用户已处于封禁状态") || !strings.Contains(edited, "已删除被回复的消息") {
		t.Fatalf("bans=%d deletes=%d edited=%q", bans, deletes, edited)
	}
	var penalties int
	if err := f.db.QueryRowContext(f.ctx, "SELECT COUNT(*) FROM moderation_penalties WHERE chat_id=? AND user_id=?", latencyChatID, latencyBannedID).Scan(&penalties); err != nil || penalties != 0 {
		t.Fatalf("an existing ban was recorded again: %d %v", penalties, err)
	}
}
