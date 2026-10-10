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
