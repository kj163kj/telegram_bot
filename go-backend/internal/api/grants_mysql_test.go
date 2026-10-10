package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

func TestMySQLTelegramGrantsPreserveManualDecisions(t *testing.T) {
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
	const chatID, userID = int64(-960070), int64(960071)
	var revoked, unavailable atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unavailable.Load() {
			fmt.Fprint(w, `{"ok":false,"error_code":403,"description":"unavailable"}`)
			return
		}
		state := "administrator"
		if revoked.Load() {
			state = "member"
		}
		fmt.Fprintf(w, `{"ok":true,"result":{"status":%q}}`, state)
	}))
	defer upstream.Close()
	cfg.TelegramAPIBaseURL = upstream.URL
	data := store.New(db, time.Second)
	s := New(cfg, data)
	_, _ = db.ExecContext(ctx, "DELETE FROM admins WHERE telegram_user_id=?", userID)
	_, _ = db.ExecContext(ctx, "DELETE FROM group_bot_admins WHERE chat_id=?", chatID)
	members := []map[string]any{{"user": map[string]any{"id": userID, "first_name": "Fixture"}}}
	if err := s.syncTelegramAdmins(ctx, chatID, members); err != nil {
		t.Fatal(err)
	}
	var backend int
	if err := db.QueryRowContext(ctx, "SELECT backend_authorized FROM group_bot_admins WHERE chat_id=? AND user_id=?", chatID, userID).Scan(&backend); err != nil || backend != 0 {
		t.Fatalf("sync granted backend: %d %v", backend, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE group_bot_admins SET backend_authorized=1 WHERE chat_id=?", chatID); err != nil {
		t.Fatal(err)
	}
	admin, err := s.ensureTelegramAdmin(ctx, map[string]any{"id": userID, "first_name": "Fixture"})
	if err != nil || admin == nil || admin.AuthorizationSource != "telegram" {
		t.Fatalf("admin=%v err=%v", admin, err)
	}
	if allowed, err := s.chatAuthorization(ctx, *admin, chatID); err != nil || !allowed {
		t.Fatalf("grant not authorized: %v %v", allowed, err)
	}
	revoked.Store(true)
	if allowed, err := s.chatAuthorization(ctx, *admin, chatID); err != nil || allowed {
		t.Fatalf("revocation cached: %v %v", allowed, err)
	}
	unavailable.Store(true)
	if allowed, err := s.chatAuthorization(ctx, *admin, chatID); err == nil || allowed {
		t.Fatalf("lookup failure authorized: %v %v", allowed, err)
	}
	unavailable.Store(false)
	revoked.Store(false)
	if _, err := db.ExecContext(ctx, "UPDATE group_bot_admins SET active=0,backend_authorized=0,management_authorized=0 WHERE chat_id=?", chatID); err != nil {
		t.Fatal(err)
	}
	if err := s.syncTelegramAdmins(ctx, chatID, members); err != nil {
		t.Fatal(err)
	}
	var active int
	if err := db.QueryRowContext(ctx, "SELECT active,backend_authorized FROM group_bot_admins WHERE chat_id=?", chatID).Scan(&active, &backend); err != nil || active != 0 || backend != 0 {
		t.Fatalf("sync overwrote decision: %d %d %v", active, backend, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE admins SET active=0 WHERE id=?", admin.ID); err != nil {
		t.Fatal(err)
	}
	if result, err := s.ensureTelegramAdmin(ctx, map[string]any{"id": userID}); err != nil || result != nil {
		t.Fatalf("disabled login succeeded: %v %v", result, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE admins SET active=1,authorization_source='manual' WHERE id=?", admin.ID); err != nil {
		t.Fatal(err)
	}
	result, err := s.ensureTelegramAdmin(ctx, map[string]any{"id": userID})
	if err != nil || result == nil {
		t.Fatalf("manual grant lost: %v %v", result, err)
	}
	var permissions int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_group_permissions WHERE admin_id=? AND chat_id=?", admin.ID, chatID).Scan(&permissions); err != nil || permissions != 1 {
		t.Fatalf("manual permission overwritten: %d %v", permissions, err)
	}
}
