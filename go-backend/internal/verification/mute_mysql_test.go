package verification

import (
	"context"
	"encoding/json"
	"errors"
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
	"telegram-verify/go-backend/internal/telegram"
)

// muteFixture is a Telegram stand-in that keeps each member's state, so the
// verification sees the effect of its own restrict and ban calls.
type muteFixture struct {
	mu      sync.Mutex
	members map[int64]map[string]any
	calls   map[int64][]muteCall
}

type muteCall struct {
	Method  string
	Payload map[string]any
}

func (f *muteFixture) set(userID int64, member map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.members[userID] = member
}

func (f *muteFixture) member(userID int64) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	copied := map[string]any{"status": "left"}
	for key, value := range f.members[userID] {
		copied[key] = value
	}
	return copied
}

func (f *muteFixture) methodCalls(userID int64, method string) []muteCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var result []muteCall
	for _, call := range f.calls[userID] {
		if call.Method == method {
			result = append(result, call)
		}
	}
	return result
}

func (f *muteFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var payload map[string]any
	_ = json.NewDecoder(r.Body).Decode(&payload)
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	userID := telegram.Int64(payload["user_id"])
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[userID] = append(f.calls[userID], muteCall{method, payload})
	current := f.members[userID]
	if current == nil {
		current = map[string]any{"status": "left"}
	}
	present := current["status"] == "member" || current["is_member"] == true
	result := any(true)
	switch method {
	case "getChatMember":
		result = current
	case "restrictChatMember":
		permissions, _ := payload["permissions"].(map[string]any)
		if restoresAll(permissions) && payload["until_date"] == nil {
			f.members[userID] = map[string]any{"status": "member"}
			break
		}
		next := map[string]any{"status": "restricted", "is_member": present, "until_date": telegram.Int64(payload["until_date"])}
		for key, value := range permissions {
			next[key] = value
		}
		f.members[userID] = next
	case "banChatMember":
		f.members[userID] = map[string]any{"status": "kicked", "until_date": telegram.Int64(payload["until_date"])}
	case "approveChatJoinRequest":
		next := map[string]any{"status": "member"}
		if current["status"] == "restricted" {
			next = map[string]any{}
			for key, value := range current {
				next[key] = value
			}
			next["is_member"] = true
		}
		f.members[userID] = next
	case "sendMessage":
		result = map[string]any{"message_id": 501}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func restoresAll(permissions map[string]any) bool {
	for _, field := range permissionFields {
		if permissions[field] != true {
			return false
		}
	}
	return true
}

func TestMySQLMutedVerificationLiftsOrRemoves(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, config.Load())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	const chatID = int64(-970100)
	clean := func() {
		for _, query := range []string{
			"DELETE FROM verification_completions WHERE token IN (SELECT token FROM quiz_tokens WHERE chat_id=?)",
			"DELETE FROM verification_current WHERE chat_id=?",
			"DELETE FROM quiz_tokens WHERE chat_id=?",
			"DELETE FROM verification_cooldowns WHERE chat_id=?",
			"DELETE FROM member_restriction_snapshots WHERE chat_id=?",
			"DELETE FROM bot_message_delete_queue WHERE chat_id=?",
		} {
			if _, err := db.ExecContext(ctx, query, chatID); err != nil {
				t.Fatal(err)
			}
		}
	}
	clean()
	defer clean()
	data := store.New(db, time.Second)
	if _, err := db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Mute gate',1) ON DUPLICATE KEY UPDATE enabled=1", chatID); err != nil {
		t.Fatal(err)
	}
	quiet := map[string]string{"require_channel_join": "0", "cooldown_minutes": "5"}
	for _, kind := range []string{"success", "failure", "timeout"} {
		for _, scope := range []string{"group", "private"} {
			quiet["verification_"+kind+"_"+scope+"_enabled"] = "0"
		}
	}
	if err := data.UpdateGroupSettings(ctx, chatID, quiet); err != nil {
		t.Fatal(err)
	}
	fixture := &muteFixture{members: map[int64]map[string]any{}, calls: map[int64][]muteCall{}}
	upstream := httptest.NewServer(fixture)
	defer upstream.Close()
	tg := telegram.NewClient(upstream.URL, data, time.Second)

	newToken := func(userID int64, method string) string {
		token := fmt.Sprintf("mute-%d-%d", userID, time.Now().UnixNano())
		if _, err := db.ExecContext(ctx, "INSERT INTO quiz_tokens (token,chat_id,user_id,tg_user_chat_id,expires_at,join_method) VALUES (?,?,?,?,UTC_TIMESTAMP()+INTERVAL 15 MINUTE,?)", token, chatID, userID, userID, method); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO verification_current (chat_id,user_id,token) VALUES (?,?,?) ON DUPLICATE KEY UPDATE token=VALUES(token)", chatID, userID, token); err != nil {
			t.Fatal(err)
		}
		return token
	}
	locked := func(userID int64, run func() error) error {
		release, err := Lock(ctx, db, chatID, userID)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		return run()
	}
	mute := func(userID int64, token string) {
		t.Helper()
		var muted bool
		if err := locked(userID, func() (err error) { muted, err = MuteMember(ctx, db, tg, token, chatID, userID); return err }); err != nil || !muted {
			t.Fatalf("mute %d: muted=%v err=%v", userID, muted, err)
		}
	}
	decide := func(userID int64, token, decision string, decideCtx context.Context) {
		t.Helper()
		if err := locked(userID, func() error { return Decide(decideCtx, db, tg, token, decision) }); err != nil {
			t.Fatalf("decide %d %s: %v", userID, decision, err)
		}
	}
	tokenStatus := func(token string) string {
		var status string
		if err := db.QueryRowContext(ctx, "SELECT status FROM quiz_tokens WHERE token=?", token).Scan(&status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	snapshots := func(userID int64) int {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM member_restriction_snapshots WHERE chat_id=? AND user_id=?", chatID, userID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	nearCooldown := func(userID int64, want time.Duration) {
		t.Helper()
		bans := fixture.methodCalls(userID, "banChatMember")
		if len(bans) != 1 {
			t.Fatalf("user %d bans=%d", userID, len(bans))
		}
		until := time.Unix(telegram.Int64(bans[0].Payload["until_date"]), 0)
		if gap := time.Until(until) - want; gap < -15*time.Second || gap > 15*time.Second {
			t.Fatalf("user %d banned until %s, want about %s from now", userID, until, want)
		}
		if fixture.member(userID)["status"] != "kicked" || snapshots(userID) != 0 {
			t.Fatalf("user %d not removed cleanly: %v snapshots=%d", userID, fixture.member(userID), snapshots(userID))
		}
	}

	t.Run("approval lifts the mute of a regular member", func(t *testing.T) {
		const userID = int64(970101)
		fixture.set(userID, map[string]any{"status": "member"})
		token := newToken(userID, JoinMethodMute)
		mute(userID, token)
		restricts := fixture.methodCalls(userID, "restrictChatMember")
		if len(restricts) != 1 || restricts[0].Payload["until_date"] != nil || restoresAll(restricts[0].Payload["permissions"].(map[string]any)) {
			t.Fatalf("mute call: %+v", restricts)
		}
		for field, value := range restricts[0].Payload["permissions"].(map[string]any) {
			if value != false {
				t.Fatalf("mute left %s=%v", field, value)
			}
		}
		// A retry finds the member muted and keeps the original prior state.
		mute(userID, token)
		if got := len(fixture.methodCalls(userID, "restrictChatMember")); got != 1 {
			t.Fatalf("retry restricted again: %d", got)
		}
		decide(userID, token, "approve", ctx)
		restricts = fixture.methodCalls(userID, "restrictChatMember")
		if len(restricts) != 2 || !restoresAll(restricts[1].Payload["permissions"].(map[string]any)) || restricts[1].Payload["until_date"] != nil {
			t.Fatalf("approval did not lift every restriction: %+v", restricts)
		}
		if tokenStatus(token) != "approved" || snapshots(userID) != 0 || fixture.member(userID)["status"] != "member" {
			t.Fatalf("status=%s snapshots=%d member=%v", tokenStatus(token), snapshots(userID), fixture.member(userID))
		}
		if len(fixture.methodCalls(userID, "approveChatJoinRequest")) != 0 {
			t.Fatal("a muted member has no join request to approve")
		}
	})

	t.Run("approval restores an earlier restriction", func(t *testing.T) {
		const userID = int64(970102)
		earlier := map[string]any{"status": "restricted", "is_member": true, "until_date": int64(0)}
		for _, field := range permissionFields {
			earlier[field] = field != "can_send_photos"
		}
		fixture.set(userID, earlier)
		token := newToken(userID, JoinMethodMute)
		mute(userID, token)
		decide(userID, token, "approve", WithManualApproval(ctx))
		restricts := fixture.methodCalls(userID, "restrictChatMember")
		if len(restricts) != 2 {
			t.Fatalf("restricts=%d", len(restricts))
		}
		restored := restricts[1].Payload["permissions"].(map[string]any)
		for _, field := range permissionFields {
			if restored[field] != (field != "can_send_photos") {
				t.Fatalf("restored %s=%v", field, restored[field])
			}
		}
		if tokenStatus(token) != "approved" || snapshots(userID) != 0 {
			t.Fatalf("status=%s snapshots=%d", tokenStatus(token), snapshots(userID))
		}
	})

	t.Run("a timeout removes the member for its cooldown", func(t *testing.T) {
		const userID = int64(970103)
		fixture.set(userID, map[string]any{"status": "member"})
		token := newToken(userID, JoinMethodMute)
		mute(userID, token)
		decide(userID, token, "decline", WithCompletion(ctx, "timeout", 7*60))
		nearCooldown(userID, 7*time.Minute)
		var cooldowns int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM verification_cooldowns WHERE chat_id=? AND user_id=? AND until_at>UTC_TIMESTAMP()", chatID, userID).Scan(&cooldowns); err != nil || cooldowns != 1 {
			t.Fatalf("cooldowns=%d err=%v", cooldowns, err)
		}
		if tokenStatus(token) != "declined" || len(fixture.methodCalls(userID, "declineChatJoinRequest")) != 0 {
			t.Fatalf("status=%s", tokenStatus(token))
		}
	})

	t.Run("a manual rejection uses the group cooldown", func(t *testing.T) {
		const userID = int64(970104)
		fixture.set(userID, map[string]any{"status": "member"})
		token := newToken(userID, JoinMethodMute)
		mute(userID, token)
		decide(userID, token, "decline", ctx)
		nearCooldown(userID, 5*time.Minute)
		if tokenStatus(token) != "declined" {
			t.Fatalf("status=%s", tokenStatus(token))
		}
	})

	t.Run("approval leaves a moderation mute in place", func(t *testing.T) {
		const userID = int64(970105)
		fixture.set(userID, map[string]any{"status": "member"})
		token := newToken(userID, JoinMethodMute)
		mute(userID, token)
		// What the moderation mute does to a pending verification's snapshot.
		if _, err := db.ExecContext(ctx, "UPDATE member_restriction_snapshots SET source='moderation' WHERE chat_id=? AND user_id=?", chatID, userID); err != nil {
			t.Fatal(err)
		}
		decide(userID, token, "approve", ctx)
		if got := len(fixture.methodCalls(userID, "restrictChatMember")); got != 1 {
			t.Fatalf("approval lifted a moderation mute: restricts=%d", got)
		}
		if tokenStatus(token) != "approved" || snapshots(userID) != 1 || fixture.member(userID)["status"] != "restricted" {
			t.Fatalf("status=%s snapshots=%d member=%v", tokenStatus(token), snapshots(userID), fixture.member(userID))
		}
	})

	t.Run("a promoted member is not removed", func(t *testing.T) {
		const userID = int64(970106)
		fixture.set(userID, map[string]any{"status": "member"})
		token := newToken(userID, JoinMethodMute)
		mute(userID, token)
		fixture.set(userID, map[string]any{"status": "administrator"})
		err := locked(userID, func() error { return Decide(WithCompletion(ctx, "timeout", 300), db, tg, token, "decline") })
		if !errors.Is(err, ErrStale) {
			t.Fatalf("decline of an administrator: %v", err)
		}
		if tokenStatus(token) != "already_member" || len(fixture.methodCalls(userID, "banChatMember")) != 0 {
			t.Fatalf("status=%s bans=%d", tokenStatus(token), len(fixture.methodCalls(userID, "banChatMember")))
		}
	})

	t.Run("a join request approval releases a leftover mute", func(t *testing.T) {
		const userID = int64(970107)
		// Left while muted by an earlier verification, then asked to join.
		leftover := map[string]any{"status": "restricted", "is_member": false, "until_date": int64(0)}
		for _, field := range permissionFields {
			leftover[field] = false
		}
		fixture.set(userID, leftover)
		if _, err := db.ExecContext(ctx, "INSERT INTO member_restriction_snapshots (chat_id,user_id,permissions_json,applied_permissions_json,prior_until,source) VALUES (?,?,?,?,0,'verification')", chatID, userID, mustJSON(allPermissions(true)), mustJSON(allPermissions(false))); err != nil {
			t.Fatal(err)
		}
		token := newToken(userID, JoinMethodRequest)
		decide(userID, token, "approve", ctx)
		if len(fixture.methodCalls(userID, "approveChatJoinRequest")) != 1 {
			t.Fatal("join request not approved")
		}
		restricts := fixture.methodCalls(userID, "restrictChatMember")
		if len(restricts) != 1 || !restoresAll(restricts[0].Payload["permissions"].(map[string]any)) {
			t.Fatalf("leftover mute kept: %+v", restricts)
		}
		if fixture.member(userID)["status"] != "member" || snapshots(userID) != 0 {
			t.Fatalf("member=%v snapshots=%d", fixture.member(userID), snapshots(userID))
		}
	})

	// The ban lasts the group's cooldown exactly, even when it is a single
	// minute: shorter than the old two-minute floor.
	t.Run("a one-minute cooldown bans for one minute", func(t *testing.T) {
		const userID = int64(970109)
		fixture.set(userID, map[string]any{"status": "member"})
		token := newToken(userID, JoinMethodMute)
		mute(userID, token)
		decide(userID, token, "decline", WithCompletion(ctx, "failure", 60))
		nearCooldown(userID, time.Minute)
	})

	t.Run("a member who left is banned for a one-minute cooldown too", func(t *testing.T) {
		const userID = int64(970110)
		fixture.set(userID, map[string]any{"status": "left"})
		token := newToken(userID, JoinMethodMute)
		decide(userID, token, "decline", WithCompletion(ctx, "failure", 60))
		nearCooldown(userID, time.Minute)
	})

	// 拒绝并永久封禁: the ban has no end and no cooldown is kept, whether the
	// user joined directly and was muted or sent a join request.
	permanent := func(t *testing.T, userID int64) {
		t.Helper()
		bans := fixture.methodCalls(userID, "banChatMember")
		if len(bans) != 1 {
			t.Fatalf("user %d bans=%d, want one", userID, len(bans))
		}
		if until, ok := bans[0].Payload["until_date"]; ok {
			t.Fatalf("user %d banned until %v, want a permanent ban", userID, until)
		}
		var cooldowns int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM verification_cooldowns WHERE chat_id=? AND user_id=?", chatID, userID).Scan(&cooldowns); err != nil || cooldowns != 0 {
			t.Fatalf("user %d cooldowns=%d err=%v", userID, cooldowns, err)
		}
	}
	t.Run("a permanent ban removes a muted member for good", func(t *testing.T) {
		const userID = int64(970111)
		fixture.set(userID, map[string]any{"status": "member"})
		token := newToken(userID, JoinMethodMute)
		mute(userID, token)
		decide(userID, token, "decline", WithPermanentBan(ctx))
		permanent(t, userID)
		if tokenStatus(token) != "declined" || fixture.member(userID)["status"] != "kicked" || snapshots(userID) != 0 {
			t.Fatalf("status=%s member=%v snapshots=%d", tokenStatus(token), fixture.member(userID), snapshots(userID))
		}
	})

	t.Run("a permanent ban declines a join request and bans for good", func(t *testing.T) {
		const userID = int64(970112)
		token := newToken(userID, JoinMethodRequest)
		decide(userID, token, "decline", WithPermanentBan(ctx))
		if len(fixture.methodCalls(userID, "declineChatJoinRequest")) != 1 {
			t.Fatal("join request not declined")
		}
		permanent(t, userID)
	})

	t.Run("a join request approval without a leftover mute is unchanged", func(t *testing.T) {
		const userID = int64(970108)
		token := newToken(userID, JoinMethodRequest)
		decide(userID, token, "approve", ctx)
		if len(fixture.methodCalls(userID, "approveChatJoinRequest")) != 1 || len(fixture.methodCalls(userID, "restrictChatMember")) != 0 {
			t.Fatalf("calls: %+v", fixture.calls[userID])
		}
	})
}
