package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestMySQLMTProtoAccountIsForSuperAdmins(t *testing.T) {
	f := newCRAuthFixture(t)
	f.exec("DELETE FROM mtproto_account")
	original, err := f.server.store.Settings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.exec("DELETE FROM mtproto_account")
		for _, key := range []string{"telegram_api_id", "telegram_api_hash"} {
			f.exec("UPDATE settings SET value=? WHERE `key`=?", original[key], key)
		}
	})
	f.exec("UPDATE settings SET value='' WHERE `key` IN ('telegram_api_id','telegram_api_hash')")
	super := f.token(f.admin("super_admin", true).ID)
	scoped := f.token(f.admin("group_admin", true).ID)

	for _, call := range []struct{ method, path string }{
		{http.MethodGet, "/api/admin/mtproto"},
		{http.MethodPost, "/api/admin/mtproto/code"},
		{http.MethodPost, "/api/admin/mtproto/sign-in"},
		{http.MethodPost, "/api/admin/mtproto/password"},
		{http.MethodPost, "/api/admin/mtproto/logout"},
	} {
		crStatus(t, f.call(scoped, call.method, call.path, map[string]any{}), http.StatusForbidden)
	}

	read := f.call(super, http.MethodGet, "/api/admin/mtproto", nil)
	crStatus(t, read, http.StatusOK)
	var account map[string]any
	if err := json.Unmarshal(read.Body.Bytes(), &account); err != nil {
		t.Fatal(err)
	}
	if account["status"] != "logged_out" || account["configured"] != false || account["device"] != "iPad" {
		t.Fatalf("account before login: %v", account)
	}

	// Invalid input, or no Telegram app in 系统配置, is refused before
	// anything reaches Telegram.
	crStatus(t, f.call(super, http.MethodPost, "/api/admin/mtproto/code", map[string]any{"phone": "13800000000"}), http.StatusBadRequest)
	noApp := f.call(super, http.MethodPost, "/api/admin/mtproto/code", map[string]any{"phone": "+8613800000000"})
	crStatus(t, noApp, http.StatusBadRequest)
	if !strings.Contains(noApp.Body.String(), "系统配置") {
		t.Fatalf("login without the app: %s", noApp.Body.String())
	}
	signIn := f.call(super, http.MethodPost, "/api/admin/mtproto/sign-in", map[string]any{"code": "12345"})
	crStatus(t, signIn, http.StatusBadRequest)
	if !strings.Contains(signIn.Body.String(), "请先获取验证码") {
		t.Fatalf("sign-in without a code: %s", signIn.Body.String())
	}
	crStatus(t, f.call(super, http.MethodPost, "/api/admin/mtproto/password", map[string]any{"password": "x"}), http.StatusBadRequest)
	crStatus(t, f.call(super, http.MethodPost, "/api/admin/mtproto/logout", map[string]any{}), http.StatusOK)
}

func TestMySQLDeletedCleanupGroupPage(t *testing.T) {
	f := newCRAuthFixture(t)
	const chatID, otherChat int64 = -1000009804101, -1000009804102
	clean := func() {
		for _, table := range []string{"deleted_cleanup_runs", "deleted_account_cleanups"} {
			f.exec("DELETE FROM "+table+" WHERE chat_id IN (?,?)", chatID, otherChat)
		}
		f.exec("DELETE FROM admin_logs WHERE event_type='deleted_cleanup_requested' AND chat_id IN (?,?)", chatID, otherChat)
		f.exec("DELETE FROM `groups` WHERE chat_id IN (?,?)", chatID, otherChat)
	}
	clean()
	t.Cleanup(clean)
	f.exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Cleanup',1),(?,'Other',1)", chatID, otherChat)
	f.exec("INSERT INTO deleted_cleanup_runs (chat_id,started_at,finished_at,status,removed_checked,members_checked,unbanned,kicked) VALUES (?,UTC_TIMESTAMP(),UTC_TIMESTAMP(),'done',5,40,2,1)", chatID)
	f.exec("INSERT INTO deleted_account_cleanups (chat_id,user_id,action,status,error) VALUES (?,1,'unban','done',NULL),(?,2,'unban','done',NULL),(?,3,'kick','done',NULL),(?,4,'kick','failed','用户不可移出'),(?,5,'kick','done',NULL)", chatID, chatID, chatID, chatID, otherChat)

	super := f.token(f.admin("super_admin", true).ID)
	path := fmt.Sprintf("/api/admin/groups/%d/deleted-cleanup", chatID)
	read := f.call(super, http.MethodGet, path, nil)
	crStatus(t, read, http.StatusOK)
	var page struct {
		Account struct {
			Status string `json:"status"`
		} `json:"account"`
		Run    map[string]any `json:"run"`
		Totals struct {
			Unbanned json.Number `json:"unbanned"`
			Kicked   json.Number `json:"kicked"`
		} `json:"totals"`
		Records []struct {
			UserID int64  `json:"user_id"`
			Action string `json:"action"`
			Status string `json:"status"`
			Error  string `json:"error"`
		} `json:"records"`
	}
	if err := json.Unmarshal(read.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Account.Status != "logged_out" || page.Run["status"] != "done" || page.Totals.Unbanned.String() != "2" || page.Totals.Kicked.String() != "1" || len(page.Records) != 4 {
		t.Fatalf("page: %+v", page)
	}
	if page.Records[0].UserID != 4 || page.Records[0].Status != "failed" || page.Records[0].Error == "" {
		t.Fatalf("records are newest first with their error: %+v", page.Records)
	}

	runOut := f.call(super, http.MethodPost, path+"/run", map[string]any{})
	if runOut.Code != http.StatusOK {
		t.Fatalf("run request: %d %s", runOut.Code, runOut.Body.String())
	}
	var requested int
	if err := f.db.QueryRowContext(f.ctx, "SELECT COUNT(*) FROM deleted_cleanup_runs WHERE chat_id=? AND requested_at IS NOT NULL", chatID).Scan(&requested); err != nil || requested != 1 {
		t.Fatalf("run request: %d %v", requested, err)
	}
	crStatus(t, f.call(super, http.MethodPost, "/api/admin/groups/0/deleted-cleanup/run", map[string]any{}), http.StatusBadRequest)

	// A group administrator sees only the groups granted to them.
	scoped := f.admin("group_admin", true)
	f.exec("INSERT INTO admin_group_permissions (admin_id,chat_id) VALUES (?,?)", scoped.ID, otherChat)
	scopedToken := f.token(scoped.ID)
	crStatus(t, f.call(scopedToken, http.MethodGet, path, nil), http.StatusForbidden)
	crStatus(t, f.call(scopedToken, http.MethodPost, path+"/run", map[string]any{}), http.StatusForbidden)
	crStatus(t, f.call(scopedToken, http.MethodGet, fmt.Sprintf("/api/admin/groups/%d/deleted-cleanup", otherChat), nil), http.StatusOK)
}
