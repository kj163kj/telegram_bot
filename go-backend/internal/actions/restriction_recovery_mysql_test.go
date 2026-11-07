package actions_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/telegram"
)

func restrictionReviewDB(t *testing.T) *database.DB {
	t.Helper()
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	db, err := database.Open(context.Background(), config.Load())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := migrate.Run(context.Background(), db.DB); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMySQLRetryChecksFrozenRestrictionDeadline(t *testing.T) {
	db := restrictionReviewDB(t)
	for _, method := range []string{"restrictChatMember", "banChatMember"} {
		t.Run(method, func(t *testing.T) {
			var calls atomic.Int64
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"retry","parameters":{"retry_after":45}}`))
			}))
			defer upstream.Close()
			tg := telegram.NewClient(upstream.URL, fixtureToken("fixture"), time.Second)
			event := fmt.Sprintf("review-deadline:%s:%d", method, time.Now().UnixNano())
			ctx := actions.WithEvent(context.Background(), db, event)
			payload := map[string]any{"chat_id": -991601, "user_id": 991602, "until_date": time.Now().Add(time.Minute).Unix()}
			if method == "restrictChatMember" {
				payload["permissions"] = map[string]bool{"can_send_messages": false}
				payload["use_independent_chat_permissions"] = true
			}
			var apiErr *telegram.APIError
			if err := tg.Call(ctx, method, payload, nil); !errors.As(err, &apiErr) || apiErr.ErrorCode != 429 {
				t.Fatalf("initial mutation: %v", err)
			}
			// Simulate the frozen deadline entering the dangerous retry window,
			// without slowing the suite down with a real 45-second backoff.
			if _, err := db.ExecContext(ctx, "UPDATE action_ledger SET payload_json=JSON_SET(payload_json,'$.until_date',?) WHERE event_key=?", time.Now().Add(10*time.Second).Unix(), event); err != nil {
				t.Fatal(err)
			}
			payload["until_date"] = time.Now().Add(time.Hour).Unix()
			for i := 0; i < 2; i++ {
				err := tg.Call(ctx, method, payload, nil)
				if !errors.Is(err, telegram.ErrUnsafeDeadline) || errors.Is(err, actions.ErrUnknown) {
					t.Fatalf("retry should be a definite unsent failure, got %v", err)
				}
			}
			if calls.Load() != 1 {
				t.Fatalf("expired frozen mutation was sent %d times", calls.Load())
			}
			var status string
			if err := db.QueryRowContext(ctx, "SELECT status FROM action_ledger WHERE event_key=?", event).Scan(&status); err != nil || status != "failed" {
				t.Fatalf("ledger status=%s err=%v", status, err)
			}
		})
	}
}

func TestMySQLLostRestorationResponseConvergesToSucceeded(t *testing.T) {
	db := restrictionReviewDB(t)
	var mutations, queries atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "getChatMember") {
			queries.Add(1)
			_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"member"}}`))
			return
		}
		mutations.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	defer upstream.Close()
	permissions := map[string]any{}
	for _, field := range []string{
		"can_send_messages", "can_send_audios", "can_send_documents", "can_send_photos",
		"can_send_videos", "can_send_video_notes", "can_send_voice_notes", "can_send_polls",
		"can_send_other_messages", "can_add_web_page_previews", "can_change_info",
		"can_invite_users", "can_pin_messages", "can_manage_topics",
	} {
		permissions[field] = true
	}
	event := fmt.Sprintf("review-restoration:%d", time.Now().UnixNano())
	ctx := actions.WithEvent(context.Background(), db, event)
	tg := telegram.NewClient(upstream.URL, fixtureToken("fixture"), time.Second)
	for i := 0; i < 2; i++ {
		if err := tg.RestrictChatMember(ctx, -991603, 991604, permissions, nil); err != nil {
			t.Fatal(err)
		}
	}
	var status string
	var result json.RawMessage
	if err := db.QueryRowContext(ctx, "SELECT status,result_json FROM action_ledger WHERE event_key=?", event).Scan(&status, &result); err != nil {
		t.Fatal(err)
	}
	if status != "succeeded" || string(result) != "true" || mutations.Load() != 1 || queries.Load() != 1 {
		t.Fatalf("status=%s result=%s mutations=%d queries=%d", status, result, mutations.Load(), queries.Load())
	}
}
