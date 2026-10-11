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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/reviewcase"
	"telegram-verify/go-backend/internal/store"
)

func TestMySQLReviewDecisionsAndGroupObservation(t *testing.T) {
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
	const chatID, userID = int64(-985101), int64(985102)
	resetModerationFixture(t, db, chatID)
	for _, table := range []string{"review_reporters", "notification_outbox"} {
		query := "DELETE FROM review_reporters WHERE review_id IN (SELECT id FROM moderation_reviews WHERE chat_id=?)"
		args := []any{chatID}
		if table == "notification_outbox" {
			query = "DELETE FROM notification_outbox WHERE event_key LIKE 'review:%'"
			args = nil
		}
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"moderation_reviews", "moderation_penalties", "safety_join_events", "safety_message_events", "member_observation", "group_protection"} {
		if _, err := db.ExecContext(ctx, "DELETE FROM "+table+" WHERE chat_id=?", chatID); err != nil {
			t.Fatal(err)
		}
	}
	var bans atomic.Int64
	var muteUntil atomic.Int64
	var throttle atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		result := any(true)
		if strings.HasSuffix(req.URL.Path, "getChatMember") {
			result = map[string]any{"status": "member"}
		}
		if strings.HasSuffix(req.URL.Path, "getChatAdministrators") {
			result = []any{}
		}
		if strings.HasSuffix(req.URL.Path, "getChat") {
			result = map[string]any{"permissions": fullPermissions(true)}
		}
		if strings.HasSuffix(req.URL.Path, "restrictChatMember") {
			var payload struct {
				Until int64 `json:"until_date"`
			}
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			muteUntil.Store(payload.Until)
		}
		if strings.HasSuffix(req.URL.Path, "banChatMember") {
			if throttle.Load() {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 429, "description": "retry", "parameters": map[string]any{"retry_after": 1}})
				return
			}
			bans.Add(1)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "review-test"}); err != nil {
		t.Fatal(err)
	}
	r := NewRuntime(cfg, db, data)
	if _, err := db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Review fixture',1) ON DUPLICATE KEY UPDATE enabled=1", chatID); err != nil {
		t.Fatal(err)
	}
	result, err := db.ExecContext(ctx, "INSERT INTO admins (username,password_hash,role,active) VALUES ('review-fixture','test','super_admin',1) ON DUPLICATE KEY UPDATE active=1,role='super_admin'")
	if err != nil {
		t.Fatal(err)
	}
	_ = result
	var adminID int64
	if err := db.QueryRowContext(ctx, "SELECT id FROM admins WHERE username='review-fixture'").Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	actor := reviewcase.Actor{Kind: "backend", ID: adminID}
	newCase := func(key, source, version string) int64 {
		t.Helper()
		result, err := db.ExecContext(ctx, "INSERT INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json,source,evidence_version) VALUES (?,?,?,77,'evidence','{}',?,?)", key, chatID, userID, source, version)
		if err != nil {
			t.Fatal(err)
		}
		id, err := result.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	t.Run("concurrent claims and once-only rejection notification", func(t *testing.T) {
		id := newCase("review-fixture:claim", "report", "")
		var wins atomic.Int64
		var wg sync.WaitGroup
		for i := 0; i < 12; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := reviewcase.Claim(ctx, db, id, actor)
				if err == nil {
					wins.Add(1)
				} else if !errors.Is(err, reviewcase.ErrConflict) {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Fatalf("claim winners=%d", wins.Load())
		}
		if err := reviewcase.Submit(ctx, db, id, reviewcase.Actor{Kind: "backend", ID: adminID + 1}, reviewcase.Decision{Status: "resolved", Action: "ban"}); !errors.Is(err, reviewcase.ErrConflict) {
			t.Fatalf("foreign claim: %v", err)
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO review_reporters (review_id,user_id,reason) VALUES (?,?,'report')", id, userID); err != nil {
			t.Fatal(err)
		}
		d := reviewcase.Decision{Status: "rejected", Action: "none", Resolution: "dismissed"}
		if err := reviewcase.Submit(ctx, db, id, actor, d); err != nil {
			t.Fatal(err)
		}
		if err := reviewcase.Submit(ctx, db, id, actor, d); !errors.Is(err, reviewcase.ErrConflict) {
			t.Fatalf("duplicate decision: %v", err)
		}
		var count int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM notification_outbox WHERE event_key=?", fmt.Sprintf("review:%d:reporter:%d", id, userID)).Scan(&count); err != nil || count != 1 {
			t.Fatalf("notifications=%d err=%v", count, err)
		}
	})
	t.Run("report deduplication", func(t *testing.T) {
		state := reportState{ChatID: chatID, MessageID: 78, TargetID: userID, ReporterID: 985103, Reason: "spam"}
		id, err := r.persistReport(ctx, state, "spam", "report-version")
		if err != nil {
			t.Fatal(err)
		}
		state.ReporterID++
		other, err := r.persistReport(ctx, state, "spam", "report-version")
		if err != nil || id != other {
			t.Fatalf("duplicate report id=%d other=%d err=%v", id, other, err)
		}
		if _, err := r.persistReport(ctx, state, "spam", "report-version"); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM review_reporters WHERE review_id=?", id).Scan(&count); err != nil || count != 2 {
			t.Fatalf("reporters=%d err=%v", count, err)
		}
	})
	t.Run("restart and Telegram throttling", func(t *testing.T) {
		id := newCase("review-fixture:retry", "ai", "")
		if err := reviewcase.Submit(ctx, db, id, actor, reviewcase.Decision{Status: "resolved", Action: "ban"}); err != nil {
			t.Fatal(err)
		}
		throttle.Store(true)
		if err := r.executeReviewDecision(ctx, id); err != nil {
			t.Fatal(err)
		}
		var state string
		if err := db.QueryRowContext(ctx, "SELECT decision_status FROM moderation_reviews WHERE id=?", id).Scan(&state); err != nil || state != "pending" {
			t.Fatalf("state=%s err=%v", state, err)
		}
		throttle.Store(false)
		r = NewRuntime(cfg, db, data)
		if err := r.executeReviewDecision(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := r.executeReviewDecision(ctx, id); err != nil {
			t.Fatal(err)
		}
		if bans.Load() != 1 {
			t.Fatalf("bans=%d", bans.Load())
		}
	})
	t.Run("stale evidence and disabled actor", func(t *testing.T) {
		for _, disabled := range []bool{false, true} {
			id := newCase(fmt.Sprintf("review-fixture:stale:%v", disabled), "report", "old")
			_, err := db.ExecContext(ctx, "INSERT INTO message_versions (chat_id,message_id,update_id,event_key) VALUES (?,77,99,'new') ON DUPLICATE KEY UPDATE event_key='new'", chatID)
			if err != nil {
				t.Fatal(err)
			}
			if err := reviewcase.Submit(ctx, db, id, actor, reviewcase.Decision{Status: "resolved", Action: "ban"}); err != nil {
				t.Fatal(err)
			}
			if disabled {
				if _, err := db.ExecContext(ctx, "UPDATE admins SET active=0 WHERE id=?", adminID); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.executeReviewDecision(ctx, id); err != nil {
				t.Fatal(err)
			}
			var state string
			if err := db.QueryRowContext(ctx, "SELECT decision_status FROM moderation_reviews WHERE id=?", id).Scan(&state); err != nil || state != "failed" {
				t.Fatalf("state=%s err=%v", state, err)
			}
		}
		_, _ = db.ExecContext(ctx, "UPDATE admins SET active=1 WHERE id=?", adminID)
		if bans.Load() != 1 {
			t.Fatal("unsafe decision punished member")
		}
	})
	t.Run("appeal preserves newer restrictions and original warning", func(t *testing.T) {
		result, err := db.ExecContext(ctx, "INSERT INTO moderation_penalties (event_key,chat_id,user_id,action,reason) VALUES ('review-fixture:old',?,?,'ban','')", chatID, userID)
		if err != nil {
			t.Fatal(err)
		}
		penalty, _ := result.LastInsertId()
		_, err = db.ExecContext(ctx, "INSERT INTO moderation_penalties (event_key,chat_id,user_id,action,reason) VALUES ('review-fixture:new',?,?,'ban','')", chatID, userID)
		if err != nil {
			t.Fatal(err)
		}
		row := map[string]any{"source": "appeal", "chat_id": chatID, "user_id": userID, "result_json": mustJSON(map[string]any{"penalty_id": penalty})}
		if err := r.checkAppealReversal(ctx, row, "unban"); err == nil {
			t.Fatal("newer restriction ignored")
		}
		_, _ = db.ExecContext(ctx, "INSERT INTO moderation_command_settings (chat_id,warn_threshold,warn_action) VALUES (?,100,'none') ON DUPLICATE KEY UPDATE warn_threshold=100,warn_action='none'", chatID)
		for _, key := range []string{"review-fixture:warn1", "review-fixture:warn2"} {
			if _, err := r.applyContentAction(actions.WithEvent(ctx, db, key), chatID, userID, "warn", 0, ""); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := r.removeSpecificWarning(actions.WithEvent(ctx, db, "review-fixture:undo"), chatID, userID, "review-fixture:warn1"); err != nil {
			t.Fatal(err)
		}
		var remaining int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM warning_events WHERE event_key='review-fixture:warn2' AND revoked_at IS NULL").Scan(&remaining); err != nil || remaining != 1 {
			t.Fatal("wrong warning revoked", err)
		}
	})
	t.Run("disabled and observation-only defaults", func(t *testing.T) {
		if err := data.SeedGroupSettings(ctx, chatID); err != nil {
			t.Fatal(err)
		}
		if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"observation_enabled": "0", "duplicate_ad_enabled": "0"}); err != nil {
			t.Fatal(err)
		}
		message := &Message{MessageID: 80, Chat: Chat{ID: chatID, Type: "supergroup"}, From: &User{ID: userID}, Text: "https://example.test/ad"}
		if handled, err := r.observeContent(actions.WithEvent(ctx, db, messageEventKey(message)), message); err != nil || handled {
			t.Fatalf("disabled handled=%v err=%v", handled, err)
		}
		if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"observation_enabled": "1", "observation_action": "observe", "observation_link_enabled": "1"}); err != nil {
			t.Fatal(err)
		}
		if err := r.noteJoined(ctx, chatID, userID, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if handled, err := r.observeContent(actions.WithEvent(ctx, db, messageEventKey(message)), message); err != nil || handled {
				t.Fatalf("observe handled=%v err=%v", handled, err)
			}
		}
		var count int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM moderation_reviews WHERE chat_id=? AND source='observation'", chatID).Scan(&count); err != nil || count != 1 {
			t.Fatalf("observations=%d err=%v", count, err)
		}
		if bans.Load() != 1 {
			t.Fatal("observation punished user")
		}
	})
	t.Run("duplicate mute duration is independent of new member observation", func(t *testing.T) {
		if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"observation_enabled": "0", "observation_mute_minutes": "20", "duplicate_ad_enabled": "1", "duplicate_ad_threshold": "2", "duplicate_ad_action": "temp_mute", "duplicate_ad_mute_minutes": "7"}); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			message := &Message{MessageID: int64(90 + i), Chat: Chat{ID: chatID, Type: "supergroup"}, From: &User{ID: userID}, Text: "https://example.test/independent"}
			handled, err := r.observeContent(actions.WithEvent(ctx, db, messageEventKey(message)), message)
			if err != nil || handled != (i == 1) {
				t.Fatalf("handled=%v err=%v", handled, err)
			}
		}
		seconds := muteUntil.Load() - time.Now().Unix()
		if seconds < 410 || seconds > 420 {
			t.Fatalf("mute duration=%d seconds; expected seven minutes", seconds)
		}
	})
	t.Run("raid threshold and repeated update", func(t *testing.T) {
		settings := map[string]string{"raid_alert_enabled": "1", "raid_threshold": "20", "raid_window_seconds": "60"}
		for i := 0; i < 20; i++ {
			event := &ChatJoinRequest{Chat: Chat{ID: chatID}, From: User{ID: int64(100 + i)}, Date: time.Now().Unix()}
			for duplicate := 0; duplicate < 2; duplicate++ {
				if err := r.observeJoinRequest(actions.WithEvent(ctx, db, fmt.Sprintf("raid-fixture:%d", i)), event, settings); err != nil {
					t.Fatal(err)
				}
			}
		}
		var count int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM safety_join_events WHERE chat_id=?", chatID).Scan(&count); err != nil || count != 20 {
			t.Fatalf("join events=%d err=%v", count, err)
		}
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM moderation_reviews WHERE chat_id=? AND source='raid'", chatID).Scan(&count); err != nil || count != 1 {
			t.Fatalf("raid alerts=%d err=%v", count, err)
		}
	})
}
