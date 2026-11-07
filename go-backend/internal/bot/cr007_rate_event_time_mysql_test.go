package bot

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/store"
)

func TestCR007MySQLBacklogOutOfOrderAndFrozenRateDecisions(t *testing.T) {
	ctx, db, cfg := crBotDB(t)
	var restrictions atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		result := any(true)
		switch req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:] {
		case "getChatMember":
			result = map[string]any{"status": "member"}
		case "getChat":
			result = map[string]any{"permissions": fullPermissions(true)}
		case "restrictChatMember":
			restrictions.Add(1)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	t.Cleanup(upstream.Close)
	cfg.TelegramAPIBaseURL = upstream.URL
	data := store.New(db, time.Millisecond)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "cr007-fixture"}); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(cfg, db, data)
	base := time.Now().UnixMicro()
	settings := map[string]any{"rate_limit_window_seconds": 60, "rate_limit_max_weight": 1, "rate_limit_restrict_seconds": 60}
	for index, name := range []string{"backlog", "out of order", "persisted positive decision"} {
		t.Run(name, func(t *testing.T) {
			chatID := -base - int64(index)
			crBotExec(t, db, "INSERT INTO `groups` (chat_id,enabled) VALUES (?,1)", chatID)
			t.Cleanup(func() {
				for _, table := range []string{"rate_limit_decisions", "member_restriction_snapshots", "bot_message_delete_queue", "groups"} {
					crBotExec(t, db, "DELETE FROM `"+table+"` WHERE chat_id=?", chatID)
				}
				crBotExec(t, db, "DELETE FROM action_ledger WHERE event_key LIKE ?", "message:"+stringValue(chatID)+":%")
				rateState.Lock()
				delete(rateState.events, [2]int64{chatID, 42})
				rateState.Unlock()
			})
			message := func(id int64, age time.Duration) *Message {
				return &Message{MessageID: id, Chat: Chat{ID: chatID, Type: "supergroup"}, From: &User{ID: 42}, Text: "message", Date: time.Now().Add(-age).Unix()}
			}
			before := restrictions.Load()
			switch name {
			case "backlog":
				longWindow := map[string]any{"rate_limit_window_seconds": 3600, "rate_limit_max_weight": 1, "rate_limit_restrict_seconds": 60}
				for id := int64(1); id <= 11; id++ {
					m := message(id, time.Duration(id)*2*time.Minute)
					for retry := 0; retry < 2; retry++ {
						if hit, err := runtime.applyRateLimit(ctx, m, longWindow); err != nil || hit {
							t.Fatalf("backlog message %d hit=%v err=%v", id, hit, err)
						}
					}
				}
				var count, hits int
				if err := db.QueryRowContext(ctx, "SELECT COUNT(*),COALESCE(SUM(triggered),0) FROM rate_limit_decisions WHERE chat_id=?", chatID).Scan(&count, &hits); err != nil || count != 11 || hits != 0 {
					t.Fatalf("backlog decisions=%d hits=%d err=%v", count, hits, err)
				}
			case "out of order":
				for _, m := range []*Message{message(1, 5*time.Second), message(2, 10*time.Second)} {
					if hit, err := runtime.applyRateLimit(ctx, m, settings); err != nil || hit {
						t.Fatalf("late event was punished: hit=%v err=%v", hit, err)
					}
				}
				live := message(3, 0)
				for retry := 0; retry < 2; retry++ {
					if hit, err := runtime.applyRateLimit(ctx, live, settings); err != nil || !hit {
						t.Fatalf("live burst/replay hit=%v err=%v", hit, err)
					}
				}
				if got := restrictions.Load() - before; got != 1 {
					t.Fatalf("live burst/replay sent %d restrictions, want 1", got)
				}
				return
			case "persisted positive decision":
				m := message(1, 2*time.Minute)
				crBotExec(t, db, "INSERT INTO rate_limit_decisions (event_key,chat_id,user_id,triggered,settings_json) VALUES (?,?,42,1,?)", messageEventKey(m), chatID, mustJSON(settings))
				if handled, err := runtime.applyRateLimit(ctx, m, settings); err != nil || !handled {
					t.Fatalf("old positive decision did not finish safely: %v %v", handled, err)
				}
				var actions int
				if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM action_ledger WHERE event_key=?", messageEventKey(m)).Scan(&actions); err != nil || actions != 0 {
					t.Fatalf("old decision started %d external actions: %v", actions, err)
				}
			}
			if restrictions.Load() != before {
				t.Fatal("backlog caused a new punishment")
			}
		})
	}
}
