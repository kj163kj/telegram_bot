package api

import (
	"context"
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
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/verification"
)

func TestMySQLSnapshotAndDecisionRace(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	cfg := config.Load()
	var decisions atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "ChatJoinRequest") {
			decisions.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "getChatMember") {
			fmt.Fprint(w, `{"ok":true,"result":{"status":"left"}}`)
		} else if strings.HasSuffix(r.URL.Path, "sendMessage") {
			fmt.Fprint(w, `{"ok":true,"result":{"message_id":12345}}`)
		} else {
			fmt.Fprint(w, `{"ok":true,"result":true}`)
		}
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "snapshot-fixture"}); err != nil {
		t.Fatal(err)
	}
	chatID, userID := int64(-940001), int64(940101)
	if _, err := db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Decision Race',1) ON DUPLICATE KEY UPDATE enabled=1", chatID); err != nil {
		t.Fatal(err)
	}
	token := fmt.Sprintf("snapshot-%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, "DELETE FROM questions WHERE chat_id=?", chatID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := db.ExecContext(ctx, `INSERT INTO questions (chat_id,content,option_a,option_b,option_c,option_d,answer,options_json,answer_index,active) VALUES (?,'original','yes','no','','','A','["yes","no"]',0,1)`, chatID); err != nil {
			t.Fatal(err)
		}
	}
	if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"quiz_count": "2", "required_correct_count": "2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO quiz_tokens (token,chat_id,user_id,expires_at,telegram_init_data_hash,turnstile_verified) VALUES (?,?,?,UTC_TIMESTAMP()+INTERVAL 10 MINUTE,'fixture',1)`, token, chatID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO verification_current (chat_id,user_id,token) VALUES (?,?,?) ON DUPLICATE KEY UPDATE token=VALUES(token)`, chatID, userID, token); err != nil {
		t.Fatal(err)
	}
	server := New(cfg, data)
	record := &quizToken{Token: token, ChatID: chatID, UserID: userID}
	snapshot, required, err := server.createQuizSnapshot(ctx, record)
	if err != nil || len(snapshot) != 2 || required != 2 {
		t.Fatalf("snapshot=%v required=%d err=%v", snapshot, required, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE questions SET content='changed',answer_index=1 WHERE chat_id=?", chatID); err != nil {
		t.Fatal(err)
	}
	if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"required_correct_count": "1"}); err != nil {
		t.Fatal(err)
	}
	refreshed, threshold, err := server.createQuizSnapshot(ctx, record)
	if err != nil || mustJSON(refreshed) != mustJSON(snapshot) || threshold != 2 {
		t.Fatalf("snapshot changed: %v %d %v", refreshed, threshold, err)
	}
	assertJSONStatus(t, server.Handler(), http.MethodPost, "/api/quiz/submit", map[string]any{"token": token, "answers": map[int64]string{snapshot[0].ID: "0"}}, http.StatusBadRequest, nil, signedInitData("snapshot-fixture", userID))
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, decision := range []string{"approve", "decline"} {
		wg.Add(1)
		go func(decision string) {
			defer wg.Done()
			release, err := verification.LockToken(ctx, db, token)
			if err == nil {
				defer release()
				err = verification.Decide(ctx, db, server.telegram, token, decision)
			}
			errs <- err
		}(decision)
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		}
	}
	if success != 1 || decisions.Load() != 1 {
		t.Fatalf("concurrent decisions: success=%d external=%d", success, decisions.Load())
	}
}
