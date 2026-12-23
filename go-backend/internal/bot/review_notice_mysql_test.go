package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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

// An AI ticket notice names the group, links the message, states the
// suggestion and carries one row of three buttons. Only group admins can use
// them; the suggested button deletes the message and applies the rule; a
// second admin is told the ticket is already handled; 判为正常 rejects the
// flag; appeal notices offer to reverse or keep the penalty.
func TestMySQLReviewNoticeButtons(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "review-notice", "site_url": "https://admin.example.com/"}); err != nil {
		t.Fatal(err)
	}
	const chatID = int64(-1001009744001)
	const memberID, adminID, otherAdminID, strangerID = int64(974402), int64(974499), int64(974498), int64(974497)
	resetModerationFixture(t, db, chatID)
	var mu sync.Mutex
	var sent []string
	verdict := `{"status":"violation","type_key":"ad","confidence":0.6}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		raw, _ := io.ReadAll(req.Body)
		if method == "completions" {
			mu.Lock()
			content := verdict
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
			return
		}
		mu.Lock()
		sent = append(sent, method+" "+string(raw))
		mu.Unlock()
		result := any(true)
		switch method {
		case "getChatMember":
			result = map[string]any{"status": "member", "user": map[string]any{"id": memberID}}
		case "sendMessage":
			result = map[string]any{"message_id": 5000 + len(sent), "chat": map[string]any{"id": chatID}, "date": time.Now().Unix()}
		case "getChat":
			result = map[string]any{"id": chatID, "type": "supergroup", "title": "技术交流群", "permissions": map[string]any{
				"can_send_messages": true, "can_send_audios": true, "can_send_documents": true, "can_send_photos": true, "can_send_videos": true,
				"can_send_video_notes": true, "can_send_voice_notes": true, "can_send_polls": true, "can_send_other_messages": true,
				"can_add_web_page_previews": true, "can_change_info": false, "can_invite_users": true, "can_pin_messages": false, "can_manage_topics": false,
			}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	runtime := NewRuntime(cfg, db, data)
	runtime.aiHTTP = upstream.Client()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	calls := func(method string) []string {
		mu.Lock()
		defer mu.Unlock()
		out := []string{}
		for _, call := range sent {
			if strings.HasPrefix(call, method+" ") {
				out = append(out, strings.TrimPrefix(call, method+" "))
			}
		}
		return out
	}
	cleanup := func() {
		for _, table := range []string{"spam_filter_settings", "spam_filter_rules", "moderation_reviews", "content_jobs", "ai_review_outages", "group_bot_admins", "notification_outbox", "admin_logs", "ai_verdict_cache"} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE chat_id=?", chatID)
		}
		// The ticket's key repeats on a second run, so the notices sent for it
		// before must not be taken for this run's.
		_, _ = db.ExecContext(context.Background(), "DELETE FROM action_ledger WHERE event_key LIKE ?", fmt.Sprintf("notice:ai:%d:%%", chatID))
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_health WHERE model_id IN (SELECT id FROM ai_models WHERE model='notice-fixture')")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_usage WHERE model_id IN (SELECT id FROM ai_models WHERE model='notice-fixture')")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_models WHERE model='notice-fixture'")
	}
	cleanup()
	t.Cleanup(cleanup)
	exec("UPDATE ai_models SET active=0, backup=0")
	exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'技术交流群',1) ON DUPLICATE KEY UPDATE title='技术交流群',enabled=1", chatID)
	exec("INSERT INTO spam_filter_settings (chat_id,enabled,use_context) VALUES (?,1,0)", chatID)
	exec("INSERT INTO spam_filter_rules (chat_id,type_key,label,prompt,action,duration_minutes) VALUES (?,'ad','广告','ad','temp_mute',60)", chatID)
	for _, id := range []int64{adminID, otherAdminID} {
		exec("INSERT INTO group_bot_admins (chat_id,user_id,label,active,source,notify_enabled,management_authorized) VALUES (?,?,'Admin',1,'manual',1,1)", chatID, id)
	}
	exec("INSERT INTO ai_models (name,model,api_format,base_url,active,stream_enabled,daily_call_limit) VALUES ('通知模型','notice-fixture','openai_chat_completions',?,1,0,1000)", upstream.URL)

	message := &Message{MessageID: 55, From: &User{ID: memberID, FirstName: "Member"}, Chat: Chat{ID: chatID, Type: "supergroup", Title: "技术交流群"}, Text: "需要代充的私聊我，价格优惠，量大从优，欢迎咨询"}
	if err := runtime.handle(ctx, Update{ID: time.Now().UnixNano(), Message: message}); err != nil {
		t.Fatal(err)
	}
	if err := runtime.processNextContentJobForChat(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	var reviewID int64
	if err := db.QueryRowContext(ctx, "SELECT id FROM moderation_reviews WHERE chat_id=? AND source='ai'", chatID).Scan(&reviewID); err != nil {
		t.Fatalf("low-confidence verdict created no review: %v", err)
	}
	var raw string
	if err := db.QueryRowContext(ctx, "SELECT payload_json FROM notification_outbox WHERE chat_id=? AND JSON_EXTRACT(payload_json,'$.chat_id')=?", chatID, adminID).Scan(&raw); err != nil {
		t.Fatalf("no notice for the admin: %v", err)
	}
	var notice struct {
		Text      string `json:"text"`
		ParseMode string `json:"parse_mode"`
		Markup    struct {
			Keyboard [][]map[string]string `json:"inline_keyboard"`
		} `json:"reply_markup"`
	}
	if err := json.Unmarshal([]byte(raw), &notice); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{fmt.Sprintf("🤖 <b>AI 审核待复核 #%d</b>", reviewID), "群：<b>技术交流群</b>", `消息：<a href="https://t.me/c/1009744001/55">查看原消息</a>`,
		"建议：<b>删除消息并禁言 60 分钟</b>", "违规 · 广告", "<blockquote expandable>需要代充的私聊我"} {
		if !strings.Contains(notice.Text, want) {
			t.Fatalf("notice text lacks %q:\n%s", want, notice.Text)
		}
	}
	if err := checkTelegramHTML(notice.Text); err != nil || notice.ParseMode != "HTML" {
		t.Fatalf("notice parse_mode=%q html error=%v", notice.ParseMode, err)
	}
	if len(notice.Markup.Keyboard) != 1 || len(notice.Markup.Keyboard[0]) != 3 {
		t.Fatalf("notice buttons=%v, want one row of three", notice.Markup.Keyboard)
	}
	row := notice.Markup.Keyboard[0]
	if row[0]["text"] != "删除并禁言" || row[0]["callback_data"] != fmt.Sprintf("rv:%d:a", reviewID) || row[1]["text"] != "判为正常" || row[2]["url"] != "https://admin.example.com/admin" {
		t.Fatalf("notice buttons=%v", row)
	}

	deliverNotices(t, runtime, func(query string, args ...any) (n int) {
		if err := db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}, chatID)
	press := func(user int64, choice string) {
		t.Helper()
		callback := &CallbackQuery{ID: fmt.Sprintf("cb-%d-%s", user, choice), From: User{ID: user, FirstName: "Admin"}, Data: fmt.Sprintf("rv:%d:%s", reviewID, choice),
			Message: &Message{MessageID: 900, Chat: Chat{ID: user, Type: "private"}, Text: notice.Text}}
		if err := runtime.handleCallback(ctx, callback); err != nil {
			t.Fatal(err)
		}
	}
	answers := func() string { return strings.Join(calls("answerCallbackQuery"), "\n") }

	press(strangerID, "a")
	if !strings.Contains(answers(), "仅该群管理员可处理") {
		t.Fatalf("a non-admin was not refused: %s", answers())
	}
	press(adminID, "a")
	if err := runtime.processReviewDecisions(ctx); err != nil {
		t.Fatal(err)
	}
	var status, decisionStatus, decisionError string
	if err := db.QueryRowContext(ctx, "SELECT status,decision_status,COALESCE(decision_error,'') FROM moderation_reviews WHERE id=?", reviewID).Scan(&status, &decisionStatus, &decisionError); err != nil {
		t.Fatal(err)
	}
	if status != "resolved" || decisionStatus != "done" {
		mu.Lock()
		methods := []string{}
		for _, call := range sent {
			methods = append(methods, strings.SplitN(call, " ", 2)[0])
		}
		mu.Unlock()
		t.Fatalf("suggested decision status=%s decision=%s error=%s telegram calls=%v", status, decisionStatus, decisionError, methods)
	}
	if deletes := calls("deleteMessage"); len(deletes) != 1 || !strings.Contains(deletes[0], `"message_id":55`) {
		t.Fatalf("deleteMessage calls=%v", deletes)
	}
	if restricts := calls("restrictChatMember"); len(restricts) != 1 || !strings.Contains(restricts[0], fmt.Sprint(memberID)) {
		t.Fatalf("restrictChatMember calls=%v", restricts)
	}
	edits := calls("editMessageText")
	var edit struct {
		Text      string `json:"text"`
		ParseMode string `json:"parse_mode"`
	}
	if len(edits) != 2 || json.Unmarshal([]byte(edits[0]), &edit) != nil {
		t.Fatalf("editMessageText calls=%v", edits)
	}
	// Both administrators' notices keep their formatting and add who handled
	// the ticket.
	if !strings.Contains(edit.Text, "✅ <b>已处理</b>：Telegram 管理员 Admin：删除消息并禁言 60 分钟") || !strings.Contains(edit.Text, fmt.Sprintf("🤖 <b>AI 审核待复核 #%d</b>", reviewID)) ||
		edit.ParseMode != "HTML" || checkTelegramHTML(edit.Text) != nil {
		t.Fatalf("notice was not marked as handled: %+v", edit)
	}
	press(otherAdminID, "c")
	if !strings.Contains(answers(), "该工单已被其他管理员处理") {
		t.Fatalf("a second admin was not told the ticket is handled: %s", answers())
	}

	// 判为正常 on a fresh AI ticket rejects it without any Telegram action.
	exec("INSERT INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json,evidence_version) VALUES ('notice-clean',?,?,56,'普通聊天','{\"status\":\"uncertain\",\"confidence\":0.5}','v')", chatID, memberID)
	if err := db.QueryRowContext(ctx, "SELECT id FROM moderation_reviews WHERE event_key='notice-clean'").Scan(&reviewID); err != nil {
		t.Fatal(err)
	}
	press(adminID, "c")
	if err := db.QueryRowContext(ctx, "SELECT status,decision_status FROM moderation_reviews WHERE id=?", reviewID).Scan(&status, &decisionStatus); err != nil {
		t.Fatal(err)
	}
	if status != "rejected" || decisionStatus != "done" {
		t.Fatalf("判为正常 status=%s decision=%s", status, decisionStatus)
	}

	// Appeal notices offer reversing or keeping the penalty.
	exec("INSERT INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json,source) VALUES ('notice-appeal',?,?,0,'申诉','{\"penalty_id\":1,\"action\":\"temp_mute\"}','appeal')", chatID, memberID)
	rows, err := runtime.queryMaps(ctx, "SELECT * FROM moderation_reviews WHERE event_key='notice-appeal'")
	if err != nil || len(rows) != 1 {
		t.Fatalf("appeal fixture: %v", err)
	}
	text, markup := runtime.reviewNotice(ctx, rows[0])
	if !strings.Contains(text, "📨 <b>处罚申诉 #") || !strings.Contains(text, "申诉理由：\n<blockquote>申诉</blockquote>") {
		t.Fatalf("appeal notice text:\n%s", text)
	}
	buttons := markup["inline_keyboard"].([][]map[string]any)
	if len(buttons) != 1 || len(buttons[0]) != 3 || buttons[0][0]["text"] != "撤销处罚" || buttons[0][1]["text"] != "维持处罚" {
		t.Fatalf("appeal buttons=%v", buttons)
	}
}
