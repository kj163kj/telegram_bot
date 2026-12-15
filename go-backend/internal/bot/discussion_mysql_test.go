package bot

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/discussion"
	"telegram-verify/go-backend/internal/telegram"
)

func TestMySQLDiscussionPostAutomation(t *testing.T) {
	ctx, db, _ := crBotDB(t)
	const groupID int64 = -1001234081111
	const channelID int64 = -1001234081112
	crBotExec(t, db, "INSERT INTO `groups` (chat_id,title,chat_type,enabled) VALUES (?,'Discussion','supergroup',1)", groupID)
	defer crBotExec(t, db, "DELETE FROM `groups` WHERE chat_id=?", groupID)
	defer crBotExec(t, db, "DELETE FROM discussion_settings WHERE chat_id=?", groupID)
	defer crBotExec(t, db, "DELETE FROM admin_logs WHERE chat_id=?", groupID)
	var linked atomic.Bool
	var edits, unpins, deletes atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			ChatID    int64 `json:"chat_id"`
			MessageID int64 `json:"message_id"`
			Markup    struct {
				Rows [][]discussion.Button `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
		}
		var result any = true
		switch method := path.Base(r.URL.Path); method {
		case "getChat":
			peer, kind := groupID, "channel"
			if p.ChatID == groupID {
				peer, kind = channelID, "supergroup"
			}
			if !linked.Load() {
				peer--
			}
			result = map[string]any{"type": kind, "linked_chat_id": peer}
		case "editMessageReplyMarkup":
			rows := p.Markup.Rows
			if p.ChatID != channelID || p.MessageID != 12 || len(rows) != 2 || len(rows[0]) != 2 || len(rows[1]) != 1 || rows[1][0].URL != "https://t.me/news" {
				t.Errorf("wrong channel keyboard %+v", p)
			}
			edits.Add(1)
		case "deleteMessage":
			if p.ChatID != groupID || p.MessageID != 99 {
				t.Errorf("wrong deletion target %+v", p)
			}
			deletes.Add(1)
		case "unpinChatMessage":
			if p.ChatID != groupID || p.MessageID != 88 {
				t.Errorf("unpin missed exact forward: %+v", p)
			}
			unpins.Add(1)
		default:
			t.Errorf("unexpected Telegram mutation %s", method)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	rt := &Runtime{db: db, tg: telegram.NewClient(upstream.URL, botTestToken("fixture"), time.Second)}
	var post Update
	if err := json.Unmarshal([]byte(`{"channel_post":{"message_id":12,"chat":{"id":-1001234081112,"type":"channel"},"text":"/ban"}}`), &post); err != nil || post.ChatID() != channelID {
		t.Fatalf("channel routing failed: %v", err)
	}
	post.ID = time.Now().UnixNano()
	defer crBotExec(t, db, "DELETE FROM action_ledger WHERE event_key=?", fmt.Sprintf("update:%d", post.ID))
	post.ChannelPost.Date = time.Now().Unix() + 60
	forward := &Message{Date: post.ChannelPost.Date, MessageID: 88, Chat: Chat{ID: groupID, Type: "supergroup"}, SenderChat: &post.ChannelPost.Chat, IsAutomaticForward: true, Text: "/ban"}
	run := func(wantEdits, wantUnpins int32) {
		t.Helper()
		if err := rt.handle(ctx, post); err != nil {
			t.Fatal(err)
		}
		if err := rt.handleMessageVersion(ctx, forward); err != nil {
			t.Fatal(err)
		}
		if edits.Load() != wantEdits || unpins.Load() != wantUnpins {
			t.Fatalf("edits=%d unpins=%d", edits.Load(), unpins.Load())
		}
	}
	options := discussion.Settings{Enabled: true, CommentsEnabled: true, Columns: 2, ButtonsEnabled: true, Buttons: []discussion.Button{
		{Text: "首页", URL: "https://example.com"}, {Text: "群组", URL: "tg://resolve?domain=example"}, {Text: "公告", URL: "https://t.me/news"},
	}}
	run(0, 0) // no configuration
	if err := discussion.Save(ctx, db, groupID, channelID, 0, 1, options); err != nil {
		t.Fatal(err)
	}
	run(0, 0) // Telegram relinked the group
	linked.Store(true)
	crBotExec(t, db, "UPDATE `groups` SET enabled=0 WHERE chat_id=?", groupID)
	run(0, 0)
	crBotExec(t, db, "UPDATE `groups` SET enabled=1 WHERE chat_id=?", groupID)
	crBotExec(t, db, "UPDATE discussion_settings SET updated_at=UTC_TIMESTAMP()+INTERVAL 1 DAY WHERE chat_id=?", groupID)
	run(0, 0) // queued before settings changed
	options.Enabled = false
	if err := discussion.Save(ctx, db, groupID, channelID, 1, 1, options); err != nil {
		t.Fatal(err)
	}
	run(0, 0)
	options.Enabled, options.ButtonsEnabled, options.AutoPin = true, false, true
	if err := discussion.Save(ctx, db, groupID, channelID, 2, 1, options); err != nil {
		t.Fatal(err)
	}
	run(0, 0) // preserve native pin
	options.ButtonsEnabled, options.AutoPin = true, false
	if err := discussion.Save(ctx, db, groupID, channelID, 3, 1, options); err != nil {
		t.Fatal(err)
	}
	var savedAt int64
	if err := db.QueryRowContext(ctx, "SELECT TIMESTAMPDIFF(SECOND,'1970-01-01',updated_at) FROM discussion_settings WHERE chat_id=?", groupID).Scan(&savedAt); err != nil {
		t.Fatal(err)
	}
	post.ChannelPost.Date = savedAt - 3600
	forward.Date = savedAt + 10
	forward.ForwardOrigin = json.RawMessage(fmt.Sprintf(`{"type":"channel","date":%d}`, post.ChannelPost.Date))
	run(0, 0) // delayed post and new copy of a historical post
	post.ChannelPost.Date = savedAt
	forward.ForwardOrigin = json.RawMessage(fmt.Sprintf(`{"type":"channel","date":%d}`, savedAt))
	run(0, 0) // impossible to tell whether a same-second post was already live
	post.ChannelPost.Date = savedAt + 1
	forward.ForwardOrigin = json.RawMessage(fmt.Sprintf(`{"type":"channel","date":%d}`, post.ChannelPost.Date))
	run(1, 1)
	forward.EditDate = forward.Date + 1
	run(1, 1) // redelivery of post, edit of automatic forward

	// Closing comments must only remove the exact new automatic group copy.
	options.CommentsEnabled = false
	if err := discussion.Save(ctx, db, groupID, channelID, 4, 1, options); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT TIMESTAMPDIFF(SECOND,'1970-01-01',updated_at) FROM discussion_settings WHERE chat_id=?", groupID).Scan(&savedAt); err != nil {
		t.Fatal(err)
	}
	forward.MessageID = 99
	forward.Date = savedAt + 10
	origin := func(id, date int64) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"type":"channel","chat":{"type":"channel","id":%d},"message_id":13,"date":%d}`, id, date))
	}
	checkCopy := func(want int32) {
		t.Helper()
		if err := rt.handleDiscussionForward(ctx, forward); err != nil {
			t.Fatal(err)
		}
		if deletes.Load() != want || unpins.Load() != 1 {
			t.Fatalf("deletes=%d unpins=%d", deletes.Load(), unpins.Load())
		}
	}
	forward.ForwardOrigin = origin(channelID, savedAt+1)
	checkCopy(0) // edit
	forward.EditDate = 0
	forward.IsAutomaticForward = false
	checkCopy(0) // ordinary forward
	forward.IsAutomaticForward = true
	forward.ForwardOrigin = nil
	checkCopy(0)
	forward.ForwardOrigin = origin(channelID-1, savedAt+1)
	checkCopy(0)
	forward.ForwardOrigin = origin(channelID, savedAt-1)
	checkCopy(0)
	forward.ForwardOrigin = origin(channelID, savedAt)
	checkCopy(0)
	forward.ForwardOrigin = origin(channelID, savedAt+1)
	linked.Store(false)
	checkCopy(0)
	linked.Store(true)
	checkCopy(1)
	options.CommentsEnabled, options.AutoPin = true, true
	if err := discussion.Save(ctx, db, groupID, channelID, 5, 1, options); err != nil {
		t.Fatal(err)
	}
	checkCopy(1)
}
