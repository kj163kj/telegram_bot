package bot

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

func TestMySQLDirectJoinIsMutedUntilVerified(t *testing.T) {
	ctx, db, cfg := crBotDB(t)
	const muteChat, requestChat = int64(-970200), int64(-970201)
	const adminID = int64(970299)
	clean := func() {
		for _, chatID := range []int64{muteChat, requestChat} {
			for _, query := range []string{
				"DELETE FROM verification_completions WHERE token IN (SELECT token FROM quiz_tokens WHERE chat_id=?)",
				"DELETE FROM verification_current WHERE chat_id=?",
				"DELETE FROM quiz_tokens WHERE chat_id=?",
				"DELETE FROM verification_cooldowns WHERE chat_id=?",
				"DELETE FROM member_restriction_snapshots WHERE chat_id=?",
				"DELETE FROM member_observation WHERE chat_id=?",
				"DELETE FROM bot_message_delete_queue WHERE chat_id=?",
				"DELETE FROM admin_logs WHERE chat_id=?",
				"DELETE FROM group_settings WHERE chat_id=?",
			} {
				crBotExec(t, db, query, chatID)
			}
		}
	}
	clean()
	t.Cleanup(clean)

	var mu sync.Mutex
	members := map[int64]map[string]any{adminID: {"status": "administrator"}}
	calls := map[string][]map[string]any{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		mu.Lock()
		defer mu.Unlock()
		calls[method] = append(calls[method], payload)
		userID := telegram.Int64(payload["user_id"])
		result := any(true)
		switch method {
		case "getMe":
			result = map[string]any{"username": "fixture_bot"}
		case "getChatMember":
			member := members[userID]
			if member == nil {
				member = map[string]any{"status": "member"}
			}
			result = member
		case "restrictChatMember":
			next := map[string]any{"status": "restricted", "is_member": true, "until_date": telegram.Int64(payload["until_date"])}
			for key, value := range payload["permissions"].(map[string]any) {
				next[key] = value
			}
			members[userID] = next
		case "banChatMember":
			members[userID] = map[string]any{"status": "kicked", "until_date": telegram.Int64(payload["until_date"])}
		case "sendMessage":
			result = map[string]any{"message_id": len(calls[method]) + 700}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	count := func(method string, match func(map[string]any) bool) int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, payload := range calls[method] {
			if match == nil || match(payload) {
				n++
			}
		}
		return n
	}
	forUser := func(userID int64) func(map[string]any) bool {
		return func(payload map[string]any) bool { return telegram.Int64(payload["user_id"]) == userID }
	}
	toChat := func(chatID int64) func(map[string]any) bool {
		return func(payload map[string]any) bool { return telegram.Int64(payload["chat_id"]) == chatID }
	}

	cfg.TelegramAPIBaseURL = upstream.URL
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "join-gate-fixture", "site_url": "https://example.test", "self_delete_enabled": "0"}); err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{"join_gate_mode": "mute_on_join", "verification_mode": "full_quiz", "require_channel_join": "0", "raid_alert_enabled": "0", "quiz_expires_minutes": "15", "cooldown_minutes": "10"}
	for _, kind := range []string{"success", "failure", "timeout"} {
		for _, scope := range []string{"group", "private"} {
			settings["verification_"+kind+"_"+scope+"_enabled"] = "0"
		}
	}
	for chatID, mode := range map[int64]string{muteChat: "mute_on_join", requestChat: "join_request"} {
		crBotExec(t, db, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Join gate',1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
		settings["join_gate_mode"] = mode
		if err := data.UpdateGroupSettings(ctx, chatID, settings); err != nil {
			t.Fatal(err)
		}
	}
	r := NewRuntime(cfg, db, data)
	prefix := fmt.Sprintf("join-gate:%d:", time.Now().UnixNano())
	join := func(key string, chatID int64, user, from User, edit func(*ChatMemberEvent)) {
		t.Helper()
		event := &ChatMemberEvent{
			Chat: Chat{ID: chatID, Title: "Join gate", Type: "supergroup"}, From: from, Date: time.Now().Unix(),
			OldChatMember: ChatMember{Status: "left", User: user}, NewChatMember: ChatMember{Status: "member", User: user},
		}
		if edit != nil {
			edit(event)
		}
		if err := r.handleChatMember(actions.WithEvent(ctx, db, prefix+key), event); err != nil {
			t.Fatalf("join %s: %v", key, err)
		}
	}
	tokensOf := func(chatID, userID int64) []map[string]any {
		rows, err := r.queryMaps(ctx, "SELECT token,join_method,used,status,COALESCE(group_message_id,0) AS group_message_id FROM quiz_tokens WHERE chat_id=? AND user_id=?", chatID, userID)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}

	newcomer := User{ID: 970201, FirstName: "Newcomer"}
	join("first", muteChat, newcomer, newcomer, nil)
	tokens := tokensOf(muteChat, newcomer.ID)
	if len(tokens) != 1 || stringValue(tokens[0]["join_method"]) != "mute" || boolValue(tokens[0]["used"]) {
		t.Fatalf("tokens after a direct join: %+v", tokens)
	}
	token := stringValue(tokens[0]["token"])
	if count("restrictChatMember", forUser(newcomer.ID)) != 1 {
		t.Fatalf("restricts=%d", count("restrictChatMember", forUser(newcomer.ID)))
	}
	invites := count("sendMessage", func(payload map[string]any) bool {
		markup, _ := json.Marshal(payload["reply_markup"])
		return telegram.Int64(payload["chat_id"]) == muteChat && strings.Contains(string(markup), "start=verify_"+token)
	})
	if invites != 1 || telegram.Int64(tokens[0]["group_message_id"]) == 0 {
		t.Fatalf("group invites=%d message=%v", invites, tokens[0]["group_message_id"])
	}
	if count("sendMessage", toChat(newcomer.ID)) != 0 {
		t.Fatal("a member who never opened the bot cannot be messaged privately")
	}

	// The same update again, then a rejoin: one verification, one mute, one invite.
	join("first", muteChat, newcomer, newcomer, nil)
	join("rejoin", muteChat, newcomer, newcomer, func(event *ChatMemberEvent) { event.OldChatMember.Status = "left" })
	if got := tokensOf(muteChat, newcomer.ID); len(got) != 1 || count("restrictChatMember", forUser(newcomer.ID)) != 1 || count("sendMessage", toChat(muteChat)) != 1 {
		t.Fatalf("repeat join: tokens=%d restricts=%d invites=%d", len(got), count("restrictChatMember", forUser(newcomer.ID)), count("sendMessage", toChat(muteChat)))
	}

	// Members who passed a join request, members added by an administrator
	// (anonymous ones too), and groups that keep Telegram's join requests are
	// left alone.
	requested := User{ID: 970202, FirstName: "Requested"}
	join("request", muteChat, requested, requested, func(event *ChatMemberEvent) { event.ViaJoinRequest = true })
	linked := User{ID: 970203, FirstName: "Linked"}
	join("link", muteChat, linked, linked, func(event *ChatMemberEvent) { event.InviteLink = &ChatInviteLink{CreatesJoinRequest: true} })
	added := User{ID: 970204, FirstName: "Added"}
	join("added", muteChat, added, User{ID: adminID, FirstName: "Admin"}, nil)
	anonymously := User{ID: 970206, FirstName: "Anonymously"}
	join("added-anonymously", muteChat, anonymously, User{ID: groupAnonymousBotID, IsBot: true, FirstName: "Group"}, nil)
	direct := User{ID: 970205, FirstName: "Direct"}
	join("request-mode", requestChat, direct, direct, nil)
	for _, item := range []struct {
		chatID int64
		user   User
	}{{muteChat, requested}, {muteChat, linked}, {muteChat, added}, {muteChat, anonymously}, {requestChat, direct}} {
		if len(tokensOf(item.chatID, item.user.ID)) != 0 || count("restrictChatMember", forUser(item.user.ID)) != 0 {
			t.Fatalf("user %d was gated", item.user.ID)
		}
	}

	// A timeout removes the muted member, who is not treated as already admitted.
	crBotExec(t, db, "UPDATE quiz_tokens SET expires_at=UTC_TIMESTAMP()-INTERVAL 1 SECOND WHERE token=?", token)
	if err := r.expireToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRowContext(ctx, "SELECT status FROM quiz_tokens WHERE token=?", token).Scan(&status); err != nil || status != "declined" {
		t.Fatalf("status=%s err=%v", status, err)
	}
	if count("banChatMember", forUser(newcomer.ID)) != 1 {
		t.Fatalf("bans after timeout=%d", count("banChatMember", forUser(newcomer.ID)))
	}

	// Joining again during the cooldown removes the member without a new verification.
	join("cooldown", muteChat, newcomer, newcomer, nil)
	if got := tokensOf(muteChat, newcomer.ID); len(got) != 1 || count("banChatMember", forUser(newcomer.ID)) != 2 {
		t.Fatalf("cooldown rejoin: tokens=%d bans=%d", len(got), count("banChatMember", forUser(newcomer.ID)))
	}
}
