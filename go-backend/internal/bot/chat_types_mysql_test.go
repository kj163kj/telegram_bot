package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

// The bot manages groups only: a channel's join request is ignored, and a
// channel stored by an older version is removed once getChat names its type.
func TestMySQLChannelsAreNotStored(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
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
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "chat-types"}); err != nil {
		t.Fatal(err)
	}
	const channelID, groupID, goneID, newChannelID = int64(-1009760001), int64(-1009760002), int64(-1009760003), int64(-1009760004)
	types := map[int64]string{channelID: "channel", groupID: "supergroup"}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		chatID := telegram.Int64(payload["chat_id"])
		if kind, ok := types[chatID]; ok {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"id": chatID, "type": kind}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": "Bad Request: chat not found"})
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	runtime := NewRuntime(cfg, db, data)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	ids := []any{channelID, groupID, goneID, newChannelID}
	cleanup := func() {
		for _, table := range []string{"group_settings", "group_join_requests", "group_bot_admins", "`groups`"} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE chat_id IN (?,?,?,?)", ids...)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	// What older versions left behind: rows without a type.
	for _, id := range []int64{channelID, groupID, goneID} {
		exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'fixture',1)", id)
		if err := data.SeedGroupSettings(ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	if err := runtime.handleJoinRequest(ctx, &ChatJoinRequest{Chat: Chat{ID: newChannelID, Type: "channel", Title: "A channel"}, From: User{ID: 976001}, Date: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count("SELECT COUNT(*) FROM `groups` WHERE chat_id=?", newChannelID); n != 0 {
		t.Fatal("a channel's join request stored the channel")
	}

	if err := runtime.resolveChatTypes(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT COUNT(*) FROM `groups` WHERE chat_id=?", channelID) + count("SELECT COUNT(*) FROM group_settings WHERE chat_id=?", channelID); n != 0 {
		t.Fatalf("the stored channel was not removed: %d rows", n)
	}
	var groupType, goneType string
	if err := db.QueryRowContext(ctx, "SELECT chat_type FROM `groups` WHERE chat_id=?", groupID).Scan(&groupType); err != nil || groupType != "supergroup" {
		t.Fatalf("group type=%q err=%v", groupType, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT chat_type FROM `groups` WHERE chat_id=?", goneID).Scan(&goneType); err != nil || goneType != chatTypeUnavailable {
		t.Fatalf("unavailable chat type=%q err=%v", goneType, err)
	}
	if n := count("SELECT COUNT(*) FROM group_settings WHERE chat_id=?", groupID); n == 0 {
		t.Fatal("the group lost its settings")
	}
	// A group seen again records its type.
	exec("UPDATE `groups` SET chat_type=NULL WHERE chat_id=?", groupID)
	if err := runtime.upsertGroup(ctx, Chat{ID: groupID, Type: "supergroup", Title: "fixture"}); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT chat_type FROM `groups` WHERE chat_id=?", groupID).Scan(&groupType); err != nil || groupType != "supergroup" {
		t.Fatalf("upserted group type=%q err=%v", groupType, err)
	}
}
