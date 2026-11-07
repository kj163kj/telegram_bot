package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

type crAuthFixture struct {
	t       *testing.T
	ctx     context.Context
	db      *database.DB
	server  *Server
	prefix  string
	admins  []int64
	logs    []int64
	botRows []int64
}

func newCRAuthFixture(t *testing.T) *crAuthFixture {
	t.Helper()
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires explicitly enabled isolated MySQL")
	}
	ctx := context.Background()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getChatMember") {
			fmt.Fprint(w, `{"ok":true,"result":{"status":"administrator"}}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}))
	t.Cleanup(upstream.Close)
	cfg.TelegramAPIBaseURL = upstream.URL
	cfg.BotInternalURL = upstream.URL
	cfg.JWTSecret = "isolated-review-test-signing-secret"
	f := &crAuthFixture{t: t, ctx: ctx, db: db, server: New(cfg, store.New(db, time.Millisecond)), prefix: fmt.Sprintf("cr-auth-%d", time.Now().UnixNano())}
	t.Cleanup(func() {
		for _, id := range f.botRows {
			db.ExecContext(ctx, "DELETE FROM group_bot_admins WHERE id=?", id)
		}
		for _, id := range f.logs {
			db.ExecContext(ctx, "DELETE FROM admin_logs WHERE id=?", id)
		}
		for _, id := range f.admins {
			for _, table := range []string{"admin_sessions", "admin_passkeys", "admin_passkey_challenges", "admin_group_permissions"} {
				db.ExecContext(ctx, "DELETE FROM "+table+" WHERE admin_id=?", id)
			}
			db.ExecContext(ctx, "DELETE FROM admins WHERE id=?", id)
		}
	})
	return f
}

func (f *crAuthFixture) exec(query string, args ...any) sql.Result {
	f.t.Helper()
	result, err := f.db.ExecContext(f.ctx, query, args...)
	if err != nil {
		f.t.Fatal(err)
	}
	return result
}

func (f *crAuthFixture) admin(role string, completed bool) auth.Admin {
	f.t.Helper()
	hash, err := auth.HashPassword("original-review-password-123")
	if err != nil {
		f.t.Fatal(err)
	}
	result := f.exec("INSERT INTO admins (username,password_hash,role,active,first_login_completed) VALUES (?,?,?,1,?)", fmt.Sprintf("%s-%d", f.prefix, len(f.admins)), hash, role, completed)
	id, _ := result.LastInsertId()
	f.admins = append(f.admins, id)
	admin, err := f.server.store.AdminByID(f.ctx, id)
	if err != nil || admin == nil {
		f.t.Fatalf("load fixture admin: %v", err)
	}
	return *admin
}

func (f *crAuthFixture) token(id int64) string {
	f.t.Helper()
	admin, err := f.server.store.AdminByID(f.ctx, id)
	if err != nil || admin == nil {
		f.t.Fatalf("load fixture admin: %v", err)
	}
	token, err := f.server.auth.CreateToken(*admin)
	if err != nil {
		f.t.Fatal(err)
	}
	return token
}

func (f *crAuthFixture) version(id int64) int64 {
	f.t.Helper()
	var version int64
	if err := f.db.QueryRowContext(f.ctx, "SELECT version FROM admins WHERE id=?", id).Scan(&version); err != nil {
		f.t.Fatal(err)
	}
	return version
}

func (f *crAuthFixture) call(token, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	raw := ""
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			f.t.Fatal(err)
		}
		raw = string(encoded)
	}
	return crRequest(f.server.Handler(), token, method, path, raw)
}

func crStatus(t *testing.T, out *httptest.ResponseRecorder, expected int) {
	t.Helper()
	if out.Code != expected {
		t.Fatalf("HTTP status=%d, want %d", out.Code, expected)
	}
}

func TestCR001MySQLFirstLoginAtomicAndSingleUse(t *testing.T) {
	f := newCRAuthFixture(t)
	admin := f.admin("group_admin", false)
	oldToken := f.token(admin.ID)
	beforeVersion := f.version(admin.ID)
	body := map[string]any{"username": admin.Username, "password": "new-review-password-123456"}
	out := f.call(oldToken, "POST", "/api/admin/complete-first-login", body)
	crStatus(t, out, 200)
	var login struct {
		Token string `json:"access_token"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &login); err != nil || login.Token == "" {
		t.Fatal("first login did not return a session")
	}
	crStatus(t, f.call(oldToken, "GET", "/api/admin/me", nil), 401)
	body["password"] = "repeat-review-password-123"
	crStatus(t, f.call(login.Token, "POST", "/api/admin/complete-first-login", body), 409)
	current, _ := f.server.store.AdminByID(f.ctx, admin.ID)
	if !current.FirstLoginCompleted || !auth.VerifyPassword("new-review-password-123456", current.PasswordHash) || f.version(admin.ID) <= beforeVersion {
		t.Fatal("first login did not atomically preserve its password and advance version")
	}

	// Both requests have already authenticated against the same pending account.
	pending := f.admin("group_admin", false)
	handler, token := crIdentityHandler(t, pending, http.HandlerFunc(f.server.completeFirstLogin))
	start := make(chan struct{})
	statuses := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			statuses <- crRequest(handler, token, "POST", "/api/admin/complete-first-login", fmt.Sprintf(`{"username":%q,"password":"parallel-review-password-123"}`, pending.Username)).Code
		}()
	}
	close(start)
	codes := []int{<-statuses, <-statuses}
	sort.Ints(codes)
	if codes[0] != 200 || codes[1] != 409 {
		t.Fatalf("concurrent first login statuses=%v", codes)
	}

	for _, mutation := range []string{"active=0", "password_hash='changed-after-authentication'"} {
		pending = f.admin("group_admin", false)
		handler, token = crIdentityHandler(t, pending, http.HandlerFunc(f.server.completeFirstLogin))
		f.exec("UPDATE admins SET "+mutation+" WHERE id=?", pending.ID)
		out = crRequest(handler, token, "POST", "/api/admin/complete-first-login", fmt.Sprintf(`{"username":%q,"password":"stale-review-password-1234"}`, pending.Username))
		crStatus(t, out, 409)
	}
}

func TestCR009MySQLLogsKeepAuthorizedScope(t *testing.T) {
	f := newCRAuthFixture(t)
	owner := f.admin("super_admin", true)
	zero := f.admin("group_admin", true)
	group := f.admin("group_admin", true)
	chatID := -group.ID - 9900000000
	f.exec("INSERT INTO admin_group_permissions (admin_id,chat_id) VALUES (?,0),(?,?)", zero.ID, group.ID, chatID)
	for _, id := range []int64{0, chatID, chatID - 1} {
		result := f.exec("INSERT INTO admin_logs (chat_id,category,event_type) VALUES (?,'verification',?)", id, f.prefix)
		logID, _ := result.LastInsertId()
		f.logs = append(f.logs, logID)
	}
	zeroToken, groupToken, ownerToken := f.token(zero.ID), f.token(group.ID), f.token(owner.ID)
	for _, tc := range []struct {
		token, scope string
		status, rows int
	}{
		{zeroToken, "0", 200, 1},
		{zeroToken, "invalid", 400, 0},
		{zeroToken, strconv.FormatInt(chatID, 10), 403, 0},
		{groupToken, strconv.FormatInt(chatID, 10), 200, 1},
		{groupToken, "0", 403, 0},
		{ownerToken, "", 200, 3},
	} {
		path := "/api/admin/logs?event_type=" + f.prefix
		if tc.scope != "" {
			path += "&chat_id=" + tc.scope
		}
		out := f.call(tc.token, "GET", path, nil)
		crStatus(t, out, tc.status)
		if tc.status == 200 {
			var data struct {
				Total int              `json:"total"`
				Items []map[string]any `json:"items"`
			}
			if err := json.Unmarshal(out.Body.Bytes(), &data); err != nil || data.Total != tc.rows || len(data.Items) != tc.rows {
				t.Fatalf("scope=%s returned incorrect log set", tc.scope)
			}
			if tc.scope != "" && fmt.Sprint(data.Items[0]["chat_id"]) != tc.scope {
				// JSON numbers need numeric comparison for large group IDs.
				if int64(data.Items[0]["chat_id"].(float64)) != telegramInt(tc.scope) {
					t.Fatal("log scope leaked another chat")
				}
			}
		}
	}
}

func crEditBody(admin auth.Admin, version int64, chats []int64) map[string]any {
	return map[string]any{"username": admin.Username, "role": "group_admin", "active": 1, "first_login_completed": 1, "display_name": "original", "chat_ids": chats, "expected_version": version, "telegram_user_id": admin.TelegramUserID}
}

func TestCR005MySQLAdminEditRejectsStaleAccountAndGrants(t *testing.T) {
	f := newCRAuthFixture(t)
	owner, target := f.admin("super_admin", true), f.admin("group_admin", true)
	ownerToken := f.token(owner.ID)
	chatID := -target.ID - 9901000000
	f.exec("INSERT INTO admin_group_permissions (admin_id,chat_id) VALUES (?,?)", target.ID, chatID)
	version := f.version(target.ID)
	path := fmt.Sprintf("/api/admin/admin-users/%d", target.ID)
	stale := crEditBody(target, version, []int64{chatID})
	revoke := crEditBody(target, version, []int64{})
	revoke["active"] = 0
	crStatus(t, f.call(ownerToken, "PUT", path, revoke), 200)
	crStatus(t, f.call(ownerToken, "PUT", path, stale), 409)
	var active, grants int
	if err := f.db.QueryRowContext(f.ctx, "SELECT active,(SELECT COUNT(*) FROM admin_group_permissions WHERE admin_id=admins.id) FROM admins WHERE id=?", target.ID).Scan(&active, &grants); err != nil || active != 0 || grants != 0 {
		t.Fatal("stale edit restored revoked account or grants", err)
	}

	// The listed version is the one the editor must submit, not a new version
	// fetched immediately before sending an old draft.
	out := f.call(ownerToken, "GET", "/api/admin/admin-users", nil)
	crStatus(t, out, 200)
	var list struct {
		Items []struct{ ID, Version int64 } `json:"items"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	listed := int64(0)
	for _, item := range list.Items {
		if item.ID == target.ID {
			listed = item.Version
		}
	}
	if listed != f.version(target.ID) || listed <= version {
		t.Fatal("list omitted the current account/grant version")
	}
	// Two valid writers based on the same revision cannot both commit.
	start, codes := make(chan struct{}), make(chan int, 2)
	for _, name := range []string{"first", "second"} {
		body := crEditBody(target, listed, []int64{})
		body["display_name"], body["active"] = name, 0
		raw, _ := json.Marshal(body)
		go func(raw string) {
			<-start
			codes <- crRequest(f.server.Handler(), ownerToken, "PUT", path, raw).Code
		}(string(raw))
	}
	close(start)
	results := []int{<-codes, <-codes}
	sort.Ints(results)
	if results[0] != 200 || results[1] != 409 {
		t.Fatalf("concurrent edits=%v", results)
	}

	// Direct grant writers, including the group-migration SQL shape, must also
	// invalidate the old editor even if the account row itself was not edited.
	for _, mutate := range []func(){
		func() {
			f.exec("INSERT INTO admin_group_permissions (admin_id,chat_id) VALUES (?,?)", target.ID, chatID)
		},
		func() {
			f.exec("INSERT IGNORE INTO admin_group_permissions (admin_id,chat_id) SELECT admin_id,? FROM admin_group_permissions WHERE chat_id=? AND admin_id=?", chatID-1, chatID, target.ID)
		},
		func() {
			f.exec("UPDATE admin_group_permissions SET chat_id=? WHERE admin_id=? AND chat_id=?", chatID-2, target.ID, chatID-1)
		},
		func() {
			f.exec("DELETE FROM admin_group_permissions WHERE admin_id=? AND chat_id=?", target.ID, chatID)
		},
		func() { f.exec("UPDATE admins SET password_hash='self-service-password-change' WHERE id=?", target.ID) },
	} {
		version = f.version(target.ID)
		mutate()
		if f.version(target.ID) <= version {
			t.Fatal("account/grant mutation did not advance version")
		}
		crStatus(t, f.call(ownerToken, "PUT", path, crEditBody(target, version, []int64{chatID})), 409)
	}
	version = f.version(target.ID)
	if err := f.db.InTx(f.ctx, func(tx *sql.Tx) error { return replacePermissions(f.ctx, tx, target.ID, []int64{chatID - 2}) }); err != nil {
		t.Fatal(err)
	}
	if f.version(target.ID) != version {
		t.Fatal("unchanged permission synchronization invalidated the editor")
	}
}

func TestCR005MySQLTelegramGrantRevocationAndManualSemantics(t *testing.T) {
	f := newCRAuthFixture(t)
	owner, target := f.admin("super_admin", true), f.admin("group_admin", true)
	ownerToken := f.token(owner.ID)
	telegramID := target.ID + 9902000000
	chatID := -telegramID
	f.exec("UPDATE admins SET authorization_source='telegram',telegram_user_id=? WHERE id=?", telegramID, target.ID)
	target.TelegramUserID = &telegramID
	f.exec("INSERT INTO admin_group_permissions (admin_id,chat_id) VALUES (?,?)", target.ID, chatID)
	result := f.exec("INSERT INTO group_bot_admins (chat_id,user_id,active,source,backend_authorized,telegram_present) VALUES (?,?,1,'telegram',1,1)", chatID, telegramID)
	botID, _ := result.LastInsertId()
	f.botRows = append(f.botRows, botID)
	version := f.version(target.ID)
	f.exec("UPDATE group_bot_admins SET backend_authorized=0 WHERE id=?", botID)
	path := fmt.Sprintf("/api/admin/admin-users/%d", target.ID)
	crStatus(t, f.call(ownerToken, "PUT", path, crEditBody(target, version, []int64{chatID})), 409)
	if f.version(target.ID) <= version {
		t.Fatal("backend revocation did not invalidate the account editor")
	}
	// CR023 is deliberately unchanged: an explicitly submitted current editor
	// still turns the account into manual authorization.
	crStatus(t, f.call(ownerToken, "PUT", path, crEditBody(target, f.version(target.ID), []int64{chatID})), 200)
	var source string
	if err := f.db.QueryRowContext(f.ctx, "SELECT authorization_source FROM admins WHERE id=?", target.ID).Scan(&source); err != nil || source != "manual" {
		t.Fatal("CR023 manual-conversion semantics changed", err)
	}
}

func TestCR005MySQLTelegramLoginDoesNotOverwriteConcurrentManualEdit(t *testing.T) {
	f := newCRAuthFixture(t)
	owner, target := f.admin("super_admin", true), f.admin("group_admin", true)
	telegramID, chatID := target.ID+9903000000, -target.ID-9903000000
	f.exec("UPDATE admins SET authorization_source='telegram',telegram_user_id=? WHERE id=?", telegramID, target.ID)
	target.TelegramUserID = &telegramID
	f.exec("INSERT INTO admin_group_permissions (admin_id,chat_id) VALUES (?,?)", target.ID, chatID)
	result := f.exec("INSERT INTO group_bot_admins (chat_id,user_id,active,source,backend_authorized,telegram_present) VALUES (?,?,1,'telegram',1,1)", chatID, telegramID)
	botID, _ := result.LastInsertId()
	f.botRows = append(f.botRows, botID)
	arrived, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		once.Do(func() { close(arrived) })
		<-proceed
		fmt.Fprint(w, `{"ok":true,"result":{"status":"administrator"}}`)
	}))
	defer upstream.Close()
	cfg := f.server.cfg
	cfg.TelegramAPIBaseURL = upstream.URL
	syncServer := New(cfg, f.server.store)
	done := make(chan error, 1)
	go func() {
		_, err := syncServer.ensureTelegramAdmin(f.ctx, map[string]any{"id": telegramID, "first_name": "Current", "last_name": "User"})
		done <- err
	}()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		close(proceed)
		t.Fatal("Telegram permission lookup did not start")
	}
	body := crEditBody(target, f.version(target.ID), []int64{})
	out := f.call(f.token(owner.ID), "PUT", fmt.Sprintf("/api/admin/admin-users/%d", target.ID), body)
	close(proceed)
	crStatus(t, out, 200)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.db.QueryRowContext(f.ctx, "SELECT COUNT(*) FROM admin_group_permissions WHERE admin_id=?", target.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("old Telegram login restored the removed manual grant", err)
	}
}
