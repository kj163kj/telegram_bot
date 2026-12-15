package bot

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

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
	"telegram-verify/go-backend/internal/verification"
)

func TestMySQLApprovalRecoveryRevalidatesCurrentChannel(t *testing.T) {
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
	if err := database.Bootstrap(ctx, db, cfg); err != nil {
		t.Fatal(err)
	}
	for index, scenario := range []struct {
		name          string
		changedTarget bool
		relinked      bool
		manual        bool
		manualRetry   bool
	}{
		{name: "withdrawn membership"},
		{name: "changed Telegram discussion channel", relinked: true},
		{name: "changed required channel", changedTarget: true},
		{name: "persisted administrator approval", manual: true},
		{name: "explicit administrator override", manualRetry: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			chatID, userID := int64(-991710-index), int64(991710+index)
			channelID := int64(-100991710)
			var linked atomic.Int64
			if scenario.relinked {
				chatID -= 1_000_000_000_000
				linked.Store(channelID)
			}
			var joined atomic.Bool
			joined.Store(!scenario.manual)
			var approvals, channelChecks, checkedChannel atomic.Int64
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var payload struct {
					ChatID int64 `json:"chat_id"`
				}
				if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
					t.Error(err)
					return
				}
				result := any(true)
				switch {
				case strings.HasSuffix(req.URL.Path, "/getChat"):
					result = map[string]any{"type": "supergroup", "id": chatID, "linked_chat_id": linked.Load()}
				case strings.HasSuffix(req.URL.Path, "/getChatMember"):
					status := "left"
					if payload.ChatID != chatID {
						channelChecks.Add(1)
						checkedChannel.Store(payload.ChatID)
						if joined.Load() {
							status = "member"
						}
					}
					result = map[string]any{"status": status}
				case strings.HasSuffix(req.URL.Path, "/approveChatJoinRequest"):
					if approvals.Add(1) == 1 {
						w.WriteHeader(http.StatusTooManyRequests)
						_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"retry","parameters":{"retry_after":1}}`))
						return
					}
				case strings.HasSuffix(req.URL.Path, "/sendMessage"):
					result = map[string]any{"message_id": 991710}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
			}))
			defer upstream.Close()
			localConfig := cfg
			localConfig.TelegramAPIBaseURL = upstream.URL
			data := store.New(db, time.Second)
			runtime := NewRuntime(localConfig, db, data)
			token := fmt.Sprintf("approval-recovery-%d-%d", index, time.Now().UnixNano())
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Approval Recovery',1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
			if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{
				"require_channel_join": "1", "required_channel_chat_id": fmt.Sprint(channelID),
				"verification_success_group_enabled": "0", "verification_success_private_enabled": "0",
			}); err != nil {
				t.Fatal(err)
			}
			exec(`INSERT INTO quiz_tokens (token,chat_id,user_id,expires_at,human_verification_completed,channel_join_verified) VALUES (?,?,?,UTC_TIMESTAMP()+INTERVAL 5 MINUTE,1,1)`, token, chatID, userID)
			exec("INSERT INTO verification_current (chat_id,user_id,token) VALUES (?,?,?) ON DUPLICATE KEY UPDATE token=VALUES(token)", chatID, userID, token)
			defer func() {
				for _, query := range []string{
					"DELETE FROM action_ledger WHERE event_key IN (CONCAT('verify:',?),CONCAT('verify:',?,':completion'))",
				} {
					_, _ = db.ExecContext(ctx, query, token, token)
				}
				_, _ = db.ExecContext(ctx, "DELETE FROM verification_completions WHERE token=?", token)
				_, _ = db.ExecContext(ctx, "DELETE FROM verification_current WHERE token=?", token)
				_, _ = db.ExecContext(ctx, "DELETE FROM quiz_tokens WHERE token=?", token)
				_, _ = db.ExecContext(ctx, "DELETE FROM admin_logs WHERE chat_id=?", chatID)
				_, _ = db.ExecContext(ctx, "DELETE FROM group_settings WHERE chat_id=?", chatID)
				_, _ = db.ExecContext(ctx, "DELETE FROM configuration_versions WHERE resource=?", fmt.Sprintf("group:%d", chatID))
				_, _ = db.ExecContext(ctx, "DELETE FROM `groups` WHERE chat_id=?", chatID)
			}()
			decide := func(manual bool) error {
				release, err := verification.LockToken(ctx, db, token)
				if err != nil {
					return err
				}
				defer release()
				decisionCtx := ctx
				if manual {
					decisionCtx = verification.WithManualApproval(ctx)
				}
				return verification.Decide(decisionCtx, db, runtime.tg, token, "approve")
			}
			var apiErr *telegram.APIError
			if err := decide(scenario.manual); !errors.As(err, &apiErr) || apiErr.ErrorCode != 429 {
				t.Fatalf("first approval should fail with 429: %v", err)
			}
			exec("UPDATE quiz_tokens SET expires_at=UTC_TIMESTAMP()-INTERVAL 1 SECOND,retry_at=UTC_TIMESTAMP()-INTERVAL 1 SECOND WHERE token=?", token)
			joined.Store(scenario.relinked)
			if scenario.relinked {
				linked.Store(channelID - 1)
			}
			if scenario.changedTarget {
				channelID--
				if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"required_channel_chat_id": fmt.Sprint(channelID)}); err != nil {
					t.Fatal(err)
				}
			}
			err := runtime.expireToken(ctx, token)
			if scenario.manual {
				if err != nil || channelChecks.Load() != 0 {
					t.Fatalf("explicit manual decision was reclassified: %v checks=%d", err, channelChecks.Load())
				}
			} else {
				if !errors.Is(err, verification.ErrApprovalRequirements) || approvals.Load() != 1 || checkedChannel.Load() != channelID {
					t.Fatalf("stale automatic approval executed: err=%v calls=%d channel=%d", err, approvals.Load(), checkedChannel.Load())
				}
				var used, verified bool
				if err := db.QueryRowContext(ctx, "SELECT used,channel_join_verified FROM quiz_tokens WHERE token=?", token).Scan(&used, &verified); err != nil || used || verified {
					t.Fatalf("blocked approval state: used=%v verified=%v err=%v", used, verified, err)
				}
				if scenario.manualRetry {
					err = decide(true)
				} else {
					linked.Store(channelID)
					joined.Store(true)
					err = runtime.expireToken(ctx, token)
				}
				if err != nil {
					t.Fatalf("eligible or explicitly authorized recovery failed: %v", err)
				}
			}
			var used bool
			var source string
			if err := db.QueryRowContext(ctx, "SELECT used,decision_source FROM quiz_tokens WHERE token=?", token).Scan(&used, &source); err != nil {
				t.Fatal(err)
			}
			wantSource := "automatic"
			if scenario.manual || scenario.manualRetry {
				wantSource = "manual"
			}
			if !used || source != wantSource || approvals.Load() != 2 {
				t.Fatalf("used=%v source=%s calls=%d", used, source, approvals.Load())
			}
		})
	}
}
