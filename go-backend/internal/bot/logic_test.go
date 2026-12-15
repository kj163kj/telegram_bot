package bot

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	mysql "github.com/go-sql-driver/mysql"

	"telegram-verify/go-backend/internal/telegram"
)

type botTestToken string

func (token botTestToken) BotToken(context.Context) (string, error) { return string(token), nil }

func TestTelegramUpdateFixtures(t *testing.T) {
	body, err := os.ReadFile("testdata/telegram_updates.json")
	if err != nil {
		t.Fatal(err)
	}
	var updates []Update
	if err := json.Unmarshal(body, &updates); err != nil {
		t.Fatal(err)
	}
	if len(updates) != 6 {
		t.Fatalf("fixture count=%d, want 6", len(updates))
	}
	seen := make(map[int64]bool, len(updates))
	for _, update := range updates {
		if update.ID <= 0 || seen[update.ID] {
			t.Fatalf("invalid or duplicate update_id %d", update.ID)
		}
		seen[update.ID] = true
		if update.ChatID() == 0 || shardForUpdate(mustMarshalUpdate(t, update), 32) < 0 {
			t.Fatalf("fixture update %d has no routable subject", update.ID)
		}
	}
	if updates[3].Message == nil || !anonymousAdmin(updates[3].Message) {
		t.Fatal("anonymous administrator fixture was not recognized")
	}
}

func mustMarshalUpdate(t *testing.T, update Update) []byte {
	t.Helper()
	body, err := json.Marshal(update)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestParseCommand(t *testing.T) {
	tests := []struct {
		input   string
		command string
		target  string
	}{
		{"/mute 10m reason", "mute", ""},
		{"/REPORT@NmVerify_bot ad", "report", "nmverify_bot"},
		{"ordinary message", "", ""},
		{"/unknown", "unknown", ""},
	}
	for _, test := range tests {
		command, target := parseCommand(test.input)
		if command != test.command || target != test.target {
			t.Fatalf("parseCommand(%q)=(%q,%q), want (%q,%q)", test.input, command, target, test.command, test.target)
		}
	}
}

func TestQueueInsertRetryable(t *testing.T) {
	if !queueInsertRetryable(&mysql.MySQLError{Number: 1213}) || !queueInsertRetryable(&mysql.MySQLError{Number: 1205}) {
		t.Fatal("deadlock and lock-wait errors should be retried")
	}
	if queueInsertRetryable(&mysql.MySQLError{Number: 1064}) || queueInsertRetryable(errors.New("network failure")) {
		t.Fatal("permanent and unrelated errors should not use the insert retry path")
	}
	if !queueInsertRetryable(driver.ErrBadConn) {
		t.Fatal("bad connections should be retried")
	}
}

func TestParseDuration(t *testing.T) {
	tests := map[string]int{"30s": 30, "10m": 600, "2h": 7200, "3d": 259200, "bad": 0}
	for input, expected := range tests {
		actual, _ := parseDuration(input)
		if actual != expected {
			t.Fatalf("parseDuration(%q)=%d, want %d", input, actual, expected)
		}
	}
}

func TestParseTarget(t *testing.T) {
	replied := &Message{Text: "/ban spam", ReplyToMessage: &Message{From: &User{ID: 42, Username: "target"}}}
	id, name, reason, _, errText := parseTarget(replied, "ban")
	if errText != "" || id != 42 || name != `<a href="tg://user?id=42">@target</a>` || reason != "spam" {
		t.Fatalf("unexpected reply target: id=%d name=%q reason=%q err=%q", id, name, reason, errText)
	}
	explicit := &Message{Text: "/mute 5933044772 2h ads"}
	id, _, reason, duration, errText := parseTarget(explicit, "mute")
	if errText != "" || id != 5933044772 || duration != 7200 || reason != "ads" {
		t.Fatalf("unexpected explicit target: id=%d duration=%d reason=%q err=%q", id, duration, reason, errText)
	}
}

func TestParseDBanRequiresSameChatUserReply(t *testing.T) {
	chat := Chat{ID: -1001, Type: "supergroup"}
	command := Message{MessageID: 101, Chat: chat, Text: "/dban 999 spam"}
	reply := Message{MessageID: 90, Chat: chat, From: &User{ID: 42}}
	for name, candidate := range map[string]*Message{
		"no reply":      nil,
		"anonymous":     {MessageID: 90, Chat: chat, From: &User{ID: 42}, SenderChat: &chat},
		"bot result":    {MessageID: 90, Chat: chat, From: &User{ID: 42, IsBot: true}},
		"cross chat":    {MessageID: 90, Chat: Chat{ID: -1002}, From: &User{ID: 42}},
		"missing ID":    {Chat: chat, From: &User{ID: 42}},
		"self-reply ID": {MessageID: command.MessageID, Chat: chat, From: &User{ID: 42}},
	} {
		t.Run(name, func(t *testing.T) {
			message := command
			message.ReplyToMessage = candidate
			id, _, _, _, errText := parseTarget(&message, "dban")
			if id != 0 || errText == "" {
				t.Fatalf("invalid reply parsed as target %d, error=%q", id, errText)
			}
		})
	}
	command.ReplyToMessage = &reply
	id, _, reason, _, errText := parseTarget(&command, "dban")
	if id != reply.From.ID || reason != "999 spam" || errText != "" {
		t.Fatalf("reply target=%d, reason=%q, error=%q", id, reason, errText)
	}
}

func TestRoleAllowed(t *testing.T) {
	settings := map[string]string{"ban_allowed_roles": "super_admin,admin", "report_allowed_roles": "member"}
	if !roleAllowed(settings, "ban", "admin") || roleAllowed(settings, "ban", "member") {
		t.Fatal("ban role matrix is incorrect")
	}
	if !roleAllowed(settings, "report", "member") || roleAllowed(settings, "report", "admin") {
		t.Fatal("report role matrix is incorrect")
	}
}

func TestMatchRule(t *testing.T) {
	if !matchRule("This contains Advertising", map[string]any{"pattern": "advertising", "match_type": "keyword", "match_mode": "fuzzy"}) {
		t.Fatal("fuzzy keyword should match case-insensitively")
	}
	if matchRule("not exact", map[string]any{"pattern": "exact", "match_type": "keyword", "match_mode": "exact"}) {
		t.Fatal("exact keyword should require the whole message")
	}
	if !matchRule("prefix code-123 suffix", map[string]any{"pattern": `code-\d+`, "match_type": "regex", "match_mode": "exact"}) {
		t.Fatal("regex should match")
	}
}

func TestEditCommandConfirmationReplacesTextAndRemovesButtons(t *testing.T) {
	var method string
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		method = request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer server.Close()

	runtime := &Runtime{tg: telegram.NewClient(server.URL, botTestToken("test-token"), time.Second)}
	pending := pendingCommand{ChatID: -1001, ConfirmationMessageID: 88}
	if err := runtime.editCommandConfirmation(context.Background(), pending, "已禁言用户 test"); err != nil {
		t.Fatal(err)
	}
	if method != "editMessageText" || int64(payload["chat_id"].(float64)) != -1001 || int64(payload["message_id"].(float64)) != 88 {
		t.Fatalf("unexpected edit request: method=%q payload=%#v", method, payload)
	}
	markup, ok := payload["reply_markup"].(map[string]any)
	if !ok {
		t.Fatalf("missing reply markup: %#v", payload["reply_markup"])
	}
	keyboard, ok := markup["inline_keyboard"].([]any)
	if !ok || len(keyboard) != 0 {
		t.Fatalf("confirmation buttons were not removed: %#v", markup["inline_keyboard"])
	}
}

func TestResolveJoinUsesOfficialMethod(t *testing.T) {
	var method string
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		method = request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer server.Close()

	runtime := &Runtime{tg: telegram.NewClient(server.URL, botTestToken("test-token"), time.Second)}
	if err := runtime.resolveJoin(context.Background(), -1001, 42, "decline"); err != nil {
		t.Fatal(err)
	}
	if method != "declineChatJoinRequest" {
		t.Fatalf("method=%q, want declineChatJoinRequest", method)
	}
	if int64(payload["chat_id"].(float64)) != -1001 || int64(payload["user_id"].(float64)) != 42 {
		t.Fatalf("unexpected join request payload: %#v", payload)
	}
}

func TestScheduledActiveAcrossMidnight(t *testing.T) {
	task := map[string]any{
		"start_time": "23:00", "end_time": "02:00", "timezone_offset_minutes": 0,
		"weekdays_json": `[1]`,
	}
	mondayLate := time.Date(2026, 7, 20, 23, 30, 0, 0, time.UTC)
	tuesdayEarly := time.Date(2026, 7, 21, 1, 30, 0, 0, time.UTC)
	tuesdayLate := time.Date(2026, 7, 21, 3, 0, 0, 0, time.UTC)
	if !scheduledActive(task, mondayLate) || !scheduledActive(task, tuesdayEarly) || scheduledActive(task, tuesdayLate) {
		t.Fatal("cross-midnight schedule window is incorrect")
	}
}

func TestScheduledTaskTransitions(t *testing.T) {
	previous := scheduledIDs("1|2")
	current := scheduledIDs("2|3")
	started := scheduledDifference(current, previous)
	ended := scheduledDifference(previous, current)
	if len(started) != 1 || !started["3"] {
		t.Fatalf("started=%v, want task 3", started)
	}
	if len(ended) != 1 || !ended["1"] {
		t.Fatalf("ended=%v, want task 1", ended)
	}

	allEnded := scheduledDifference(previous, scheduledIDs(""))
	if len(allEnded) != 2 || !allEnded["1"] || !allEnded["2"] {
		t.Fatalf("allEnded=%v, want tasks 1 and 2", allEnded)
	}
	if unchanged := scheduledDifference(previous, scheduledIDs("1|2")); len(unchanged) != 0 {
		t.Fatalf("unchanged signature produced transitions: %v", unchanged)
	}
}

func TestScheduledMessageRendersTaskVariables(t *testing.T) {
	task := map[string]any{
		"name":            "<Night & Quiet>",
		"start_time":      "23:00",
		"end_time":        "08:00",
		"release_message": `<b>{task_name}</b> {start_time}-{end_time}`,
	}
	actual := scheduledMessage(task, "release_message")
	expected := `<b>&lt;Night &amp; Quiet&gt;</b> 23:00-08:00`
	if actual != expected {
		t.Fatalf("scheduledMessage=%q, want %q", actual, expected)
	}
	if scheduledMessage(task, "trigger_message") != "" {
		t.Fatal("empty scheduled message should not render")
	}
}

func TestShardForUpdateUsesChat(t *testing.T) {
	first, _ := json.Marshal(Update{ID: 1, Message: &Message{Chat: Chat{ID: -1001}, From: &User{ID: 10}}})
	second, _ := json.Marshal(Update{ID: 2, Message: &Message{Chat: Chat{ID: -1001}, From: &User{ID: 11}}})
	third, _ := json.Marshal(Update{ID: 3, Message: &Message{Chat: Chat{ID: -1002}, From: &User{ID: 10}}})
	if shardForUpdate(first, 32) != shardForUpdate(second, 32) {
		t.Fatal("updates from the same chat must share a shard")
	}
	if shardForUpdate(first, 32) == shardForUpdate(third, 32) && hashShard("-1001", 32) != hashShard("-1002", 32) {
		t.Fatal("different chats should use their own hash input")
	}
}

func TestVerificationMarkupUsesWebAppObject(t *testing.T) {
	markup := verificationMarkup("https://example.com/quiz")
	rows := markup["inline_keyboard"].([][]map[string]any)
	if len(rows) != 1 || len(rows[0]) != 1 {
		t.Fatalf("private verification must not expose channel actions before human verification: %#v", rows)
	}
	webApp, ok := rows[0][0]["web_app"].(map[string]string)
	if !ok || webApp["url"] != "https://example.com/quiz" {
		t.Fatalf("unexpected web_app payload: %#v", rows[0][0]["web_app"])
	}
}

func TestGroupVerificationMarkupUsesSinglePrivateEntryAndAdminActions(t *testing.T) {
	markup := groupVerificationMarkup("nmverify_bot", "0123456789abcdef0123456789abcdef", 42, -1001)
	rows := markup["inline_keyboard"].([][]map[string]string)
	if len(rows) != 2 || len(rows[0]) != 1 || len(rows[1]) != 3 {
		t.Fatalf("unexpected group verification rows: %#v", rows)
	}
	if rows[0][0]["text"] != "在私聊中验证" || rows[0][0]["url"] != "https://t.me/nmverify_bot?start=verify_0123456789abcdef0123456789abcdef" {
		t.Fatalf("unexpected private verification entry: %#v", rows[0][0])
	}
	if rows[1][0]["text"] != "跳过验证" || rows[1][0]["callback_data"] != "skip_verify:42:-1001" {
		t.Fatalf("unexpected approve action: %#v", rows[1][0])
	}
	if rows[1][1]["text"] != "拒绝入群" || rows[1][1]["callback_data"] != "reject_verify:0123456789abcdef0123456789abcdef" {
		t.Fatalf("unexpected decline action: %#v", rows[1][1])
	}
	if rows[1][2]["text"] != "拒绝并封禁" || rows[1][2]["callback_data"] != "ban_verify:0123456789abcdef0123456789abcdef" {
		t.Fatalf("unexpected permanent ban action: %#v", rows[2][0])
	}
	for _, button := range []map[string]string{rows[1][1], rows[1][2]} {
		if len(button["callback_data"]) > 64 {
			t.Fatalf("callback data exceeds Telegram's 64-byte limit: %d", len(button["callback_data"]))
		}
	}
}

func TestParseAIStreamFormats(t *testing.T) {
	chat := "data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"status\\\":\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"\\\"clean\\\"}\"}}]}\n\ndata: [DONE]\n"
	content, err := parseAIStream(strings.NewReader(chat))
	if err != nil || content != `{"status":"clean"}` {
		t.Fatalf("chat stream: content=%q err=%v", content, err)
	}
	responses := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"{\\\"match\\\":\"}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"true}\"}\n"
	content, err = parseAIStream(strings.NewReader(responses))
	if err != nil || content != `{"match":true}` {
		t.Fatalf("responses stream: content=%q err=%v", content, err)
	}
	anthropic := "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"{\\\"match\\\":false}\"}}\n"
	content, err = parseAIStream(strings.NewReader(anthropic))
	if err != nil || content != `{"match":false}` {
		t.Fatalf("anthropic stream: content=%q err=%v", content, err)
	}
}

func TestParseAIJSONFormats(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"chat_completions", `{"choices":[{"message":{"content":"{\"status\":\"clean\"}"}}]}`, `{"status":"clean"}`},
		{"responses", `{"output":[{"content":[{"type":"output_text","text":"{\"match\":true}"}]}]}`, `{"match":true}`},
		{"anthropic", `{"content":[{"type":"text","text":"{\"match\":false}"}]}`, `{"match":false}`},
	}
	for _, test := range tests {
		actual, err := parseAIEnvelope([]byte(test.body))
		if err != nil || actual != test.want {
			t.Fatalf("%s: content=%q err=%v", test.name, actual, err)
		}
	}
}

func TestTemplateAndCommandReplyHTML(t *testing.T) {
	user := User{ID: 42, FirstName: "<Admin>", Username: "linked_user"}
	text := render("你好 {username}，欢迎进入 {group_name}", templateValues(user, "A&B", nil))
	if !strings.Contains(text, `href="tg://user?id=42"`) || !strings.Contains(text, "A&amp;B") {
		t.Fatalf("unexpected rendered template: %s", text)
	}
	result := commandSuccess("mute", mentionHTML(user), user.ID, `<script>`, 0, 0, nil)
	if strings.Contains(result, "<script>") || !strings.Contains(result, `href="tg://user?id=42"`) || !strings.Contains(result, "&lt;script&gt;") {
		t.Fatalf("unsafe command result: %s", result)
	}
}

func TestTemplateValuesUseSelectedMarkdownLinkFormat(t *testing.T) {
	user := User{ID: 42, Username: "linked_user"}
	markdown := templateValuesForParseMode(user, "A&B", nil, "Markdown")
	if markdown["username"] != `[@linked\_user](tg://user?id=42)` || markdown["user_id"] != `[42](tg://user?id=42)` || markdown["group_name"] != "A&B" {
		t.Fatalf("unexpected legacy Markdown values: %#v", markdown)
	}
	markdownV2 := templateValuesForParseMode(user, "A.B", nil, "MarkdownV2")
	if markdownV2["group_name"] != `A\.B` || !strings.Contains(markdownV2["username"], `[@linked\_user]`) || !strings.Contains(markdownV2["user_id"], `[42]`) {
		t.Fatalf("unexpected MarkdownV2 values: %#v", markdownV2)
	}
}

func TestReportButtonsAndReason(t *testing.T) {
	state := reportState{ChatID: -1001, MessageID: 10, TargetID: 20}
	// Three actions on one row; member extras on a second row.
	rows := reportButtons(state, false, 0)
	if len(rows) != 1 || len(rows[0]) != 3 {
		t.Fatalf("administrator report layout=%v, want one row of three", rows)
	}
	for i, want := range []string{"rc:0:1", "rc:0:2", "rc:0:3"} {
		if rows[0][i]["callback_data"] != want {
			t.Fatalf("button %d callback=%q, want %q", i, rows[0][i]["callback_data"], want)
		}
	}
	rows = reportButtons(state, true, 30)
	if len(rows) != 2 || len(rows[0]) != 3 || len(rows[1]) != 2 || rows[1][0]["callback_data"] != "rc:0:4" || rows[1][1]["callback_data"] != "command_close:30" {
		t.Fatalf("member report layout=%v, want three actions then 我也要举报 and 关闭", rows)
	}
	if reason := parseReportReason("/report@nmverify_bot malicious ad"); reason != "malicious ad" {
		t.Fatalf("report reason=%q", reason)
	}
}

func BenchmarkShardForUpdate(b *testing.B) {
	payload := []byte(`{"update_id":1,"message":{"message_id":1,"chat":{"id":-100123,"type":"supergroup"},"from":{"id":7},"text":"hello"}}`)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = shardForUpdate(payload, 32)
	}
}

func BenchmarkRenderTemplate(b *testing.B) {
	values := templateValues(User{ID: 42, Username: "fixture"}, "Fixture Group", map[string]any{"remaining": 10})
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = render("你好 {username}，欢迎进入 {group_name}，剩余 {remaining} 分钟", values)
	}
}

func TestAutomaticDiscussionForwardSkipsModeration(t *testing.T) {
	var msg Message
	if err := json.Unmarshal([]byte(`{"chat":{"id":-1000000000001,"type":"supergroup"},"sender_chat":{"id":-1000000000002,"type":"channel"},"is_automatic_forward":true,"text":"/ban","edit_date":123}`), &msg); err != nil {
		t.Fatal(err)
	}
	// No database or Telegram client: neither moderation nor the command
	// handler should run on a discussion root, including edits.
	if err := (&Runtime{}).handleMessageVersion(t.Context(), &msg); err != nil {
		t.Fatal(err)
	}
	msg.IsAutomaticForward = false
	if got := matchingControlledType(&msg, nil, map[string]bool{"sender_chat": true}); got != "sender_chat" {
		t.Fatalf("ordinary channel message bypassed control: %q", got)
	}
}

func TestChannelPostButtonEligibility(t *testing.T) {
	base := Message{Chat: Chat{ID: -1001, Type: "channel"}, Date: 1, MessageID: 1, Photo: json.RawMessage(`[{}]`)}
	if !canAddPostButtons(&base) {
		t.Fatal("single photo without caption should be eligible")
	}
	for _, change := range []func(*Message){
		func(m *Message) { m.EditDate = 2 },
		func(m *Message) { m.MediaGroupID = "album" },
		func(m *Message) { m.Chat.Type = "supergroup" },
		func(m *Message) { m.ReplyMarkup = json.RawMessage(`{"inline_keyboard":[[{"text":"original"}]]}`) },
		func(m *Message) { m.Photo = nil; m.PinnedMessage = &base },
	} {
		m := base
		change(&m)
		if canAddPostButtons(&m) {
			t.Errorf("would edit protected post %+v", m)
		}
	}
}

func TestDiscussionEditsAreNeverNewPosts(t *testing.T) {
	for _, payload := range []string{
		`{"update_id":10,"edited_channel_post":{"message_id":7,"date":123,"text":"edited","chat":{"id":-1001,"type":"channel"}}}`,
		`{"update_id":11,"edited_message":{"message_id":8,"date":123,"is_automatic_forward":true,"chat":{"id":-1002,"type":"supergroup"},"sender_chat":{"type":"channel","id":-1001}}}`,
	} {
		var update Update
		if err := json.Unmarshal([]byte(payload), &update); err != nil {
			t.Fatal(err)
		}
		if err := (&Runtime{}).handle(t.Context(), update); err != nil {
			t.Fatal(err)
		}
	}
}
