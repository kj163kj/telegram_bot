package groupguard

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
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/configuration"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

func TestMySQLGuardGenerationsPolicyConcurrencyAndLeaveRetry(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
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
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "guard-fixture", "group_guard_mode": "super_admin_only"}); err != nil {
		t.Fatal(err)
	}
	const chatID = int64(-970301)
	req := Request{ChatID: chatID, EventKey: fmt.Sprint(time.Now().UnixNano()), Status: "pending"}
	version, _, err := Register(ctx, db, req)
	if err != nil {
		t.Fatal(err)
	}
	var decisions atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := Decide(ctx, db, chatID, version, 1, true, "test")
			if err == nil {
				decisions.Add(1)
			} else if !errors.Is(err, configuration.ErrConflict) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if decisions.Load() != 1 {
		t.Fatalf("decisions=%d", decisions.Load())
	}
	replay, status, err := Register(ctx, db, req)
	if err != nil || replay != version || status != "approved" {
		t.Fatalf("replay=%d status=%s err=%v", replay, status, err)
	}
	req.EventKey += "new"
	next, _, err := Register(ctx, db, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := Decide(ctx, db, chatID, version, 1, false, "test"); !errors.Is(err, configuration.ErrConflict) {
		t.Fatalf("old callback accepted: %v", err)
	}
	if err := data.UpdateSettings(ctx, map[string]string{"group_guard_mode": "deny_all"}); err != nil {
		t.Fatal(err)
	}
	if err := Decide(ctx, db, chatID, next, 1, true, "test"); !errors.Is(err, ErrPolicy) {
		t.Fatalf("policy bypass: %v", err)
	}
	if err := Decide(ctx, db, chatID, next, 1, false, "test"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	membership := "member"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := any(true)
		switch {
		case strings.HasSuffix(r.URL.Path, "getMe"):
			result = map[string]any{"id": 999}
		case strings.HasSuffix(r.URL.Path, "getChatMember"):
			result = map[string]any{"status": membership}
		case strings.HasSuffix(r.URL.Path, "leaveChat"):
			calls++
			if calls == 1 {
				fmt.Fprint(w, `{"ok":false,"error_code":429,"description":"rate limit","parameters":{"retry_after":2}}`)
				return
			}
			membership = "left"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	tg := telegram.NewClient(upstream.URL, data, time.Second)
	if err := RecoverLeave(ctx, db, tg, chatID); err != nil {
		t.Fatal(err)
	}
	var leave string
	if err := db.QueryRowContext(ctx, "SELECT leave_status FROM group_join_requests WHERE chat_id=?", chatID).Scan(&leave); err != nil || leave != "pending" {
		t.Fatalf("leave=%s err=%v", leave, err)
	}
	if err := RecoverLeave(ctx, db, tg, chatID); err != nil {
		t.Fatal(err)
	}
	if err := RecoverLeave(ctx, db, tg, chatID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT leave_status FROM group_join_requests WHERE chat_id=?", chatID).Scan(&leave); err != nil || leave != "done" || calls != 2 {
		t.Fatalf("leave=%s calls=%d err=%v", leave, calls, err)
	}
	if err := data.UpdateSettings(ctx, map[string]string{"group_guard_mode": "super_admin_only"}); err != nil {
		t.Fatal(err)
	}
}

// An administrator's 退出群组 withdraws the group's approval, stops its
// features at once and has the leave task leave the chat exactly once.
func TestMySQLAdminLeaveWithdrawsApprovalAndLeaves(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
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
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "guard-leave-fixture", "group_guard_mode": "super_admin_only"}); err != nil {
		t.Fatal(err)
	}
	const chatID = int64(-970311)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM group_join_requests WHERE chat_id=?", chatID)
		_, _ = db.ExecContext(context.Background(), "DELETE FROM `groups` WHERE chat_id=?", chatID)
	})
	if err := Leave(ctx, db, -970399, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leaving an unknown group: %v", err)
	}
	version, status, err := Register(ctx, db, Request{ChatID: chatID, Title: "Leave fixture", EventKey: fmt.Sprint("leave-", time.Now().UnixNano()), Status: "approved", Source: "test"})
	if err != nil || status != "approved" {
		t.Fatalf("register: status=%s err=%v", status, err)
	}
	for i := 0; i < 2; i++ { // A second click changes nothing.
		if err := Leave(ctx, db, chatID, 7); err != nil {
			t.Fatal(err)
		}
	}
	var next int64
	var leave string
	var enabled bool
	if err := db.QueryRowContext(ctx, "SELECT r.request_version,r.status,r.leave_status,g.enabled FROM group_join_requests r JOIN `groups` g ON g.chat_id=r.chat_id WHERE r.chat_id=?", chatID).Scan(&next, &status, &leave, &enabled); err != nil {
		t.Fatal(err)
	}
	if next != version+1 || status != "denied" || leave != "pending" || enabled {
		t.Fatalf("after leave: version=%d (was %d) status=%s leave=%s enabled=%v", next, version, status, leave, enabled)
	}
	leaves := 0
	membership := "administrator"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := any(true)
		switch {
		case strings.HasSuffix(r.URL.Path, "getMe"):
			result = map[string]any{"id": 999}
		case strings.HasSuffix(r.URL.Path, "getChatMember"):
			result = map[string]any{"status": membership}
		case strings.HasSuffix(r.URL.Path, "leaveChat"):
			leaves++
			membership = "left"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	tg := telegram.NewClient(upstream.URL, data, time.Second)
	for i := 0; i < 2; i++ {
		if err := RecoverLeave(ctx, db, tg, chatID); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.QueryRowContext(ctx, "SELECT leave_status FROM group_join_requests WHERE chat_id=?", chatID).Scan(&leave); err != nil || leave != "done" || leaves != 1 {
		t.Fatalf("leave=%s leaveChat calls=%d err=%v", leave, leaves, err)
	}
	if err := Leave(ctx, db, chatID, 7); err != nil {
		t.Fatal(err)
	}
	// Adding the bot back needs approval again.
	_, status, err = Register(ctx, db, Request{ChatID: chatID, Title: "Leave fixture", EventKey: fmt.Sprint("readd-", time.Now().UnixNano()), Status: "pending"})
	if err != nil || status != "pending" {
		t.Fatalf("re-added group: status=%s err=%v", status, err)
	}
}
