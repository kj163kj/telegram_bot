package bot

import (
	"context"
	"encoding/json"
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

// edgeFixture is a group with AI review on, one "ad" rule (perm_mute) and a
// fake Telegram and AI service. AI requests for texts containing "ORIGINAL-"
// hang until cancelled; any other text is a confident ad.
type edgeFixture struct {
	t                 *testing.T
	ctx               context.Context
	db                *database.DB
	runtime           *Runtime
	chatID, member    int64
	admin, otherAdmin int64
	aiStarted         chan struct{}
	mu                sync.Mutex
	sent              []string
	memberStatus      string // "error" makes getChatMember fail
	deleteGone        bool
	updateID          int64
}

func newEdgeFixture(t *testing.T, chatID int64) *edgeFixture {
	t.Helper()
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "ai-review-edges"}); err != nil {
		t.Fatal(err)
	}
	f := &edgeFixture{t: t, ctx: ctx, db: db, chatID: chatID, member: -chatID%1000000 + 1, admin: -chatID%1000000 + 99, otherAdmin: -chatID%1000000 + 98,
		aiStarted: make(chan struct{}, 4), memberStatus: "member", updateID: time.Now().UnixNano()}
	resetModerationFixture(t, db, chatID)
	upstream := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(upstream.Close)
	cfg.TelegramAPIBaseURL = upstream.URL
	f.runtime = NewRuntime(cfg, db, data)
	f.runtime.aiHTTP = upstream.Client()
	cleanup := func() {
		for _, table := range []string{"spam_filter_settings", "spam_filter_rules", "moderation_reviews", "content_jobs", "ai_review_outages", "group_bot_admins", "notification_outbox", "admin_logs", "ai_verdict_cache", "message_versions", "bot_message_delete_queue"} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE chat_id=?", chatID)
		}
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_breakers WHERE model_id IN (SELECT id FROM ai_models WHERE model='edges-fixture')")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_model_usage WHERE model_id IN (SELECT id FROM ai_models WHERE model='edges-fixture')")
		_, _ = db.ExecContext(context.Background(), "DELETE FROM ai_models WHERE model='edges-fixture'")
	}
	cleanup()
	t.Cleanup(cleanup)
	f.exec("UPDATE ai_models SET active=0, backup=0")
	f.exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Edges',1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
	f.exec("INSERT INTO spam_filter_settings (chat_id,enabled,use_context,skip_admins) VALUES (?,1,0,0)", chatID)
	f.exec("INSERT INTO spam_filter_rules (chat_id,type_key,label,prompt,action) VALUES (?,'ad','ad','ad','perm_mute')", chatID)
	f.exec("INSERT INTO group_bot_admins (chat_id,user_id,label,active,source,notify_enabled) VALUES (?,?,'Admin',1,'manual',1)", chatID, f.admin)
	f.exec("INSERT INTO ai_models (name,model,api_format,base_url,active,stream_enabled,daily_call_limit) VALUES ('边界模型','edges-fixture','openai_chat_completions',?,1,0,1000)", upstream.URL)
	return f
}

func (f *edgeFixture) serve(w http.ResponseWriter, req *http.Request) {
	method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
	raw, _ := io.ReadAll(req.Body)
	if method == "completions" {
		if strings.Contains(string(raw), "ORIGINAL-") {
			select {
			case f.aiStarted <- struct{}{}:
			default:
			}
			select {
			case <-req.Context().Done():
			case <-time.After(20 * time.Second):
			}
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"status":"violation","type_key":"ad","confidence":0.98}`}}}})
		return
	}
	f.mu.Lock()
	f.sent = append(f.sent, method+" "+string(raw))
	status, gone := f.memberStatus, f.deleteGone
	f.mu.Unlock()
	fail := func(description string) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": description})
	}
	var body struct {
		UserID int64 `json:"user_id"`
	}
	_ = json.Unmarshal(raw, &body)
	result := any(true)
	switch method {
	case "getChatMember":
		switch {
		case body.UserID == f.admin || body.UserID == f.otherAdmin:
			status = "administrator"
		case status == "error":
			fail("Bad Request: PARTICIPANT_ID_INVALID")
			return
		}
		result = map[string]any{"status": status, "until_date": 0, "user": map[string]any{"id": body.UserID}}
	case "deleteMessage":
		if gone {
			fail("Bad Request: message to delete not found")
			return
		}
	case "sendMessage":
		result = map[string]any{"message_id": 7000, "chat": map[string]any{"id": f.chatID}, "date": time.Now().Unix()}
	case "getChat":
		result = map[string]any{"id": f.chatID, "type": "supergroup", "title": "Edges", "permissions": map[string]any{
			"can_send_messages": true, "can_send_audios": true, "can_send_documents": true, "can_send_photos": true, "can_send_videos": true,
			"can_send_video_notes": true, "can_send_voice_notes": true, "can_send_polls": true, "can_send_other_messages": true,
			"can_add_web_page_previews": true, "can_change_info": false, "can_invite_users": true, "can_pin_messages": false, "can_manage_topics": false,
		}}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func (f *edgeFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.ExecContext(f.ctx, query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *edgeFixture) count(query string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRowContext(f.ctx, query, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *edgeFixture) set(status string, deleteGone bool) {
	f.mu.Lock()
	f.memberStatus, f.deleteGone, f.sent = status, deleteGone, nil
	f.mu.Unlock()
}

// calls lists the Telegram methods called since the last set.
func (f *edgeFixture) calls(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.sent {
		if strings.HasPrefix(call, method+" ") {
			n++
		}
	}
	return n
}

func (f *edgeFixture) message(id int64, text string) *Message {
	return &Message{MessageID: id, From: &User{ID: f.member, FirstName: "Member"}, Chat: Chat{ID: f.chatID, Type: "supergroup", Title: "Edges"}, Text: text}
}

func (f *edgeFixture) handle(update Update) {
	f.t.Helper()
	f.updateID++
	update.ID = f.updateID
	if err := f.runtime.handle(f.ctx, update); err != nil {
		f.t.Fatal(err)
	}
}

func (f *edgeFixture) process() {
	f.t.Helper()
	if err := f.runtime.processNextContentJobForChat(f.ctx, f.chatID); err != nil {
		f.t.Fatal(err)
	}
}

// Editing a message while its AI check runs cancels that check at once; the
// cancelled call is not an AI failure; the edited version is checked next
// and acted on.
func TestMySQLEditCancelsRunningAICheck(t *testing.T) {
	f := newEdgeFixture(t, -1001009749001)
	previous := supersedePoll
	supersedePoll = 20 * time.Millisecond
	t.Cleanup(func() { supersedePoll = previous })

	f.handle(Update{Message: f.message(101, "ORIGINAL-AD cheap cloud accounts for sale, contact me now")})
	started := time.Now()
	done := make(chan error, 1)
	go func() { done <- f.runtime.processNextContentJobForChat(f.ctx, f.chatID) }()
	select {
	case <-f.aiStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("the AI call for the original version never started")
	}
	edited := f.message(101, "EDITED-AD cheap cloud accounts for sale, contact me now please")
	edited.EditDate = time.Now().Unix()
	f.handle(Update{EditedMessage: edited})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the original version's AI call was not cancelled after the edit")
	}
	if elapsed := time.Since(started); elapsed > 4*time.Second {
		t.Fatalf("cancelling took %s", elapsed)
	}
	var status string
	if err := f.db.QueryRowContext(f.ctx, "SELECT status FROM content_jobs WHERE chat_id=? AND message_id=101 ORDER BY id LIMIT 1", f.chatID).Scan(&status); err != nil || status != "superseded" {
		t.Fatalf("original job status=%q err=%v, want superseded", status, err)
	}
	if n := f.count("SELECT COALESCE(MAX(consecutive_failures),0) FROM ai_model_breakers WHERE model_id IN (SELECT id FROM ai_models WHERE model='edges-fixture')"); n != 0 {
		t.Fatalf("a cancelled call counted %d model failures", n)
	}
	if n := f.count("SELECT COUNT(*) FROM ai_review_outages WHERE chat_id=?", f.chatID); n != 0 {
		t.Fatalf("a cancelled call recorded %d AI outages", n)
	}
	if n := f.count("SELECT COUNT(*) FROM admin_logs WHERE chat_id=? AND category='ai_review' AND JSON_EXTRACT(details_json,'$.details.ai_unavailable')=true", f.chatID); n != 0 {
		t.Fatalf("a cancelled call was logged as AI unavailable %d times", n)
	}

	f.process()
	if f.calls("deleteMessage") != 1 || f.calls("restrictChatMember") != 1 {
		t.Fatalf("edited version: deleteMessage=%d restrictChatMember=%d, want 1 and 1", f.calls("deleteMessage"), f.calls("restrictChatMember"))
	}
}
