package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

func TestGroupStatusRequiresRealChatAndExplicitState(t *testing.T) {
	server := &Server{}
	router := chi.NewRouter()
	router.Patch("/groups/{chatID}/status", server.setGroupStatus)
	handler, token := crIdentityHandler(t, auth.Admin{ID: 1, Role: "super_admin", Active: true}, router)
	for _, test := range []struct{ path, body string }{
		{"/groups/0/status", `{"enabled":false}`},
		{"/groups/-1/status", `{}`},
		{"/groups/-1/status", `{"enabled":null}`},
	} {
		out := crRequest(handler, token, http.MethodPatch, test.path, test.body)
		if out.Code != http.StatusBadRequest {
			t.Errorf("status for %s %s = %d, want 400", test.path, test.body, out.Code)
		}
	}
}

func TestMySQLGroupStatusToggle(t *testing.T) {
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
	chatID := -time.Now().UnixMilli()
	pendingID, deniedID := chatID-1, chatID-2
	oldID, upgradedID := chatID-3, chatID-4
	reviewOldID, reviewNewID := chatID-5, chatID-6
	adminID := -chatID
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		exec("DELETE FROM admin_group_permissions WHERE admin_id=?", adminID)
		exec("DELETE FROM group_join_requests WHERE chat_id IN (?,?)", pendingID, deniedID)
		exec("DELETE FROM group_migrations WHERE old_chat_id IN (?,?)", oldID, reviewOldID)
		exec("DELETE FROM `groups` WHERE chat_id BETWEEN ? AND ?", reviewNewID, chatID)
	}()
	for id := reviewNewID; id <= chatID; id++ {
		exec("INSERT INTO `groups` (chat_id,enabled) VALUES (?,0)", id)
	}
	exec("INSERT INTO group_join_requests (chat_id,status) VALUES (?,'pending'),(?,'denied')", pendingID, deniedID)
	exec("INSERT INTO group_migrations (old_chat_id,new_chat_id,status) VALUES (?,?,'done'),(?,?,'needs_review')", oldID, upgradedID, reviewOldID, reviewNewID)
	exec("INSERT INTO admin_group_permissions (admin_id,chat_id) VALUES (?,?)", adminID, chatID)
	s := New(cfg, store.New(db, time.Second))
	router := chi.NewRouter()
	router.Get("/groups", s.listGroups)
	router.Patch("/groups/{chatID}/status", s.setGroupStatus)
	super, superToken := crIdentityHandler(t, auth.Admin{ID: 1, Role: "super_admin", Active: true}, router)
	groupAdmin, groupToken := crIdentityHandler(t, auth.Admin{ID: adminID, Role: "group_admin", Active: true}, router)
	call := func(handler http.Handler, token string, id int64, enabled bool, want int) {
		t.Helper()
		out := crRequest(handler, token, http.MethodPatch, fmt.Sprintf("/groups/%d/status", id), fmt.Sprintf(`{"enabled":%t}`, enabled))
		if out.Code != want {
			t.Fatalf("setting group %d enabled=%t returned %d, want %d (%s)", id, enabled, out.Code, want, out.Body.String())
		}
		if want == http.StatusOK {
			var result struct{ Enabled *bool }
			if err := json.Unmarshal(out.Body.Bytes(), &result); err != nil || result.Enabled == nil || *result.Enabled != enabled {
				t.Fatalf("setting group %d enabled=%t returned %s", id, enabled, out.Body.String())
			}
		}
	}
	call(groupAdmin, groupToken, chatID, true, http.StatusOK)
	call(groupAdmin, groupToken, chatID, false, http.StatusOK)
	call(groupAdmin, groupToken, chatID, false, http.StatusOK)
	call(groupAdmin, groupToken, upgradedID, true, http.StatusForbidden)
	call(super, superToken, upgradedID, true, http.StatusOK)
	call(super, superToken, reviewNewID-1, false, http.StatusNotFound)
	lockedGroups := []int64{pendingID, deniedID, oldID, reviewOldID, reviewNewID}
	for _, id := range lockedGroups {
		call(super, superToken, id, true, http.StatusConflict)
	}

	type groupStatus struct {
		Locked  int `json:"status_locked"`
		Enabled int `json:"enabled"`
	}
	list := func(handler http.Handler, token string) map[int64]groupStatus {
		t.Helper()
		out := crRequest(handler, token, http.MethodGet, "/groups", "")
		if out.Code != http.StatusOK {
			t.Fatalf("listing groups returned %d (%s)", out.Code, out.Body.String())
		}
		var result struct {
			Items []struct {
				ID int64 `json:"chat_id"`
				groupStatus
			}
		}
		if err := json.Unmarshal(out.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		items := make(map[int64]groupStatus)
		for _, item := range result.Items {
			items[item.ID] = item.groupStatus
		}
		return items
	}
	want := map[int64]groupStatus{chatID: {}, upgradedID: {Enabled: 1}}
	for _, id := range lockedGroups {
		want[id] = groupStatus{Locked: 1}
	}
	got := list(super, superToken)
	for id, status := range want {
		if item, exists := got[id]; !exists || item != status {
			t.Errorf("group %d status = %+v, want %+v", id, item, status)
		}
	}
	allowed := list(groupAdmin, groupToken)
	if status, found := allowed[chatID]; len(allowed) != 1 || !found || status != want[chatID] {
		t.Errorf("group administrator list = %+v, want only group %d", allowed, chatID)
	}
}
