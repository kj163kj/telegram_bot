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

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

func TestMySQLSlowAIEditAndPersistedResultBudget(t *testing.T) {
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
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "ai-jobs-fixture"}); err != nil {
		t.Fatal(err)
	}
	const chatID, userID = int64(-970401), int64(970402)
	resetModerationFixture(t, db, chatID)
	started, release := make(chan struct{}), make(chan struct{})
	var aiCalls, mutations atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		result := any(true)
		switch {
		case strings.HasSuffix(req.URL.Path, "completions"):
			if aiCalls.Add(1) == 1 {
				close(started)
				<-release
			}
			result = map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"status":"violation","type_key":"ad","confidence":0.99}`}}}}
			_ = json.NewEncoder(w).Encode(result)
			return
		case strings.HasSuffix(req.URL.Path, "getChatMember"):
			result = map[string]any{"status": "member"}
		case strings.HasSuffix(req.URL.Path, "deleteMessage"), strings.HasSuffix(req.URL.Path, "restrictChatMember"), strings.HasSuffix(req.URL.Path, "banChatMember"):
			mutations.Add(1)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	runtime := NewRuntime(cfg, db, data)
	runtime.aiHTTP = upstream.Client()
	_, err = db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,enabled) VALUES (?,1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, "INSERT INTO spam_filter_settings (chat_id,enabled,use_context) VALUES (?,1,0) ON DUPLICATE KEY UPDATE enabled=1,use_context=0", chatID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, "INSERT INTO spam_filter_rules (chat_id,type_key,label,prompt,action) VALUES (?,'ad','ad','ad','temp_mute') ON DUPLICATE KEY UPDATE active=1", chatID)
	if err != nil {
		t.Fatal(err)
	}
	inserted, err := db.ExecContext(ctx, "INSERT INTO ai_models (name,model,api_format,base_url,active,stream_enabled,daily_call_limit) VALUES ('job-test','fixture','openai_chat_completions',?,1,0,3)", upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	modelID, _ := inserted.LastInsertId()
	defer db.ExecContext(ctx, "DELETE FROM ai_models WHERE id=?", modelID)
	message := &Message{MessageID: 1, From: &User{ID: userID}, Chat: Chat{ID: chatID, Type: "supergroup"}, Text: "ad"}
	if err := runtime.handle(ctx, Update{ID: time.Now().UnixNano(), Message: message}); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- runtime.processNextContentJobForChat(ctx, chatID) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("AI not started")
	}
	edited := *message
	edited.Text = "corrected"
	payload, _ := json.Marshal(Update{ID: time.Now().UnixNano(), EditedMessage: &edited})
	var update Update
	_ = json.Unmarshal(payload, &update)
	if err := runtime.queue.Enqueue(ctx, update.ID, payload); err != nil {
		close(release)
		t.Fatal(err)
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	var state string
	if err := db.QueryRowContext(ctx, "SELECT status FROM content_jobs WHERE chat_id=?", chatID).Scan(&state); err != nil || state != "superseded" || mutations.Load() != 0 {
		t.Fatalf("state=%s mutations=%d err=%v", state, mutations.Load(), err)
	}
	item, err := runtime.queryMaps(ctx, "SELECT * FROM ai_models WHERE id=?", modelID)
	if err != nil {
		t.Fatal(err)
	}
	event := actions.WithEvent(ctx, db, fmt.Sprintf("saved-ai:%d", time.Now().UnixNano()))
	for i := 0; i < 2; i++ {
		if _, err := runtime.callAIModel(event, "budget", nil, item[0]); err != nil {
			t.Fatal(err)
		}
	}
	if aiCalls.Load() != 2 {
		t.Fatalf("cached call repeated: %d", aiCalls.Load())
	}
	item[0]["reasoning_effort"] = "high"
	if _, err := runtime.callAIModel(event, "budget", nil, item[0]); err != nil {
		t.Fatal(err)
	}
	if aiCalls.Load() != 3 {
		t.Fatalf("changed reasoning effort reused the previous result: calls=%d", aiCalls.Load())
	}
	if _, err := runtime.callAIModel(ctx, "exhausted", nil, item[0]); err == nil {
		t.Fatal("budget bypass")
	}
	guard := context.WithValue(ctx, messageGuardKey{}, messageGuard{chatID, message.MessageID, messageEventKey(message)})
	if _, err := runtime.applyContentAction(guard, chatID, userID, "warn", 1, "stale"); !errors.Is(err, errStaleMessage) {
		t.Fatalf("stale action accepted: %v", err)
	}
}
