package bot

import (
	"context"
	"encoding/json"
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

func TestMySQLJoinRequestIgnoresRemovedNullProtection(t *testing.T) {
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
	const chatID, userID = int64(-988111), int64(988112)
	for _, query := range []string{
		"INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Null protection regression',1) ON DUPLICATE KEY UPDATE enabled=1",
		"INSERT INTO group_protection (chat_id,until_at) VALUES (?,NULL) ON DUPLICATE KEY UPDATE until_at=NULL",
		"DELETE FROM verification_cooldowns WHERE chat_id=?",
	} {
		if _, err := db.ExecContext(ctx, query, chatID); err != nil {
			t.Fatal(err)
		}
	}
	defer db.ExecContext(ctx, "DELETE FROM group_protection WHERE chat_id=?", chatID)
	var approved atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "approveChatJoinRequest") {
			approved.Add(1)
		} else {
			t.Errorf("unexpected Telegram call: %s", req.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	data := store.New(db, time.Second)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "null-protection-fixture"}); err != nil {
		t.Fatal(err)
	}
	if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"verification_mode": "auto_approve", "require_channel_join": "0", "raid_alert_enabled": "0"}); err != nil {
		t.Fatal(err)
	}
	r := NewRuntime(cfg, db, data)
	event := &ChatJoinRequest{Chat: Chat{ID: chatID, Type: "supergroup"}, From: User{ID: userID}, Date: time.Now().Unix()}
	if err := r.handleJoinRequest(actions.WithEvent(ctx, db, fmt.Sprintf("null-protection-regression:%d", time.Now().UnixNano())), event); err != nil {
		t.Fatal(err)
	}
	if approved.Load() != 1 {
		t.Fatalf("approvals=%d", approved.Load())
	}
}
