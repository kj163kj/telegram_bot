package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	mysql "github.com/go-sql-driver/mysql"

	"telegram-verify/go-backend/internal/auth"
)

// A Telegram-created account has no password of its own. Promoting it, or
// any other change of its flags, must not make the old fixed placeholder (or
// any password) usable before the owner sets one through first login.
func TestMySQLAccountWithoutOwnPasswordRefusesPasswordLogin(t *testing.T) {
	f := newCRAuthFixture(t)
	legacy, err := auth.HashPassword("telegram-login-pending")
	if err != nil {
		t.Fatal(err)
	}
	username := f.prefix + "-promoted"
	result := f.exec("INSERT INTO admins (username,password_hash,role,active,first_login_completed,authorization_source) VALUES (?,?,'super_admin',1,0,'manual')", username, legacy)
	id, _ := result.LastInsertId()
	f.admins = append(f.admins, id)

	out := f.call("", http.MethodPost, "/api/admin/login", map[string]string{"username": username, "password": "telegram-login-pending"})
	crStatus(t, out, http.StatusUnauthorized)
	out = f.call(f.token(id), http.MethodPost, "/api/admin/reauthenticate", map[string]string{"password": "telegram-login-pending"})
	crStatus(t, out, http.StatusUnauthorized)

	// After signing in through Telegram, the promoted account sets its own
	// password with the same first-login flow as a group admin.
	newName := f.prefix + "-owner"
	out = f.call(f.token(id), http.MethodPost, "/api/admin/complete-first-login", map[string]string{"username": newName, "password": "owner-chosen-password-123"})
	crStatus(t, out, http.StatusOK)
	out = f.call("", http.MethodPost, "/api/admin/login", map[string]string{"username": newName, "password": "owner-chosen-password-123"})
	crStatus(t, out, http.StatusOK)
}

func TestMySQLTelegramCreatedAccountHasNoKnownPassword(t *testing.T) {
	f := newCRAuthFixture(t)
	telegramID := int64(7_100_000_000) + int64(len(f.prefix))*1000 + int64(len(f.admins))
	chatID := -int64(1_009_000_000_000) - telegramID%1_000_000
	result := f.exec("INSERT INTO group_bot_admins (chat_id,user_id,label,active,source,backend_authorized) VALUES (?,?,'fixture',1,'manual',1)", chatID, telegramID)
	rowID, _ := result.LastInsertId()
	f.botRows = append(f.botRows, rowID)
	f.exec("DELETE FROM admins WHERE telegram_user_id=?", telegramID)

	admin, err := f.server.ensureTelegramAdmin(f.ctx, map[string]any{"id": telegramID, "first_name": "Fixture"})
	if err != nil || admin == nil {
		t.Fatalf("ensureTelegramAdmin: admin=%v err=%v", admin, err)
	}
	f.admins = append(f.admins, admin.ID)
	if admin.FirstLoginCompleted || admin.AuthorizationSource != "telegram" {
		t.Fatalf("created account flags: first_login=%v source=%q", admin.FirstLoginCompleted, admin.AuthorizationSource)
	}
	if auth.VerifyPassword("telegram-login-pending", admin.PasswordHash) {
		t.Fatal("a Telegram-created account still uses the published placeholder password")
	}
	out := f.call("", http.MethodPost, "/api/admin/login", map[string]string{"username": admin.Username, "password": "telegram-login-pending"})
	crStatus(t, out, http.StatusUnauthorized)
}

// Only a unique-key violation is reported as a taken username.
func TestMySQLAccountErrorsAreNotAllReportedAsDuplicates(t *testing.T) {
	f := newCRAuthFixture(t)
	super := f.admin("super_admin", true)
	first := f.admin("group_admin", true)
	second := f.admin("group_admin", true)

	out := f.call(f.token(super.ID), http.MethodPut, fmt.Sprintf("/api/admin/admin-users/%d", second.ID), map[string]any{
		"username": first.Username, "role": "group_admin", "active": 1, "first_login_completed": 1, "chat_ids": []int64{}, "expected_version": f.version(second.ID),
	})
	crStatus(t, out, http.StatusBadRequest)
	if !strings.Contains(out.Body.String(), "已存在") {
		t.Fatalf("duplicate username body=%s", out.Body.String())
	}

	out = f.call(f.token(second.ID), http.MethodPost, "/api/admin/change-username", map[string]string{"username": first.Username, "current_password": "original-review-password-123"})
	crStatus(t, out, http.StatusBadRequest)
	if !strings.Contains(out.Body.String(), "用户名已存在") {
		t.Fatalf("change-username duplicate body=%s", out.Body.String())
	}
	out = f.call(f.token(second.ID), http.MethodPost, "/api/admin/change-username", map[string]string{"username": f.prefix + "-renamed", "current_password": "original-review-password-123"})
	crStatus(t, out, http.StatusOK)
}

func TestDuplicateKeyOnlyMatchesUniqueViolations(t *testing.T) {
	if !duplicateKey(fmt.Errorf("wrapped: %w", &mysql.MySQLError{Number: 1062})) {
		t.Fatal("1062 is a duplicate key")
	}
	for _, err := range []error{&mysql.MySQLError{Number: 1213}, &mysql.MySQLError{Number: 1205}, errLastSuper, nil} {
		if duplicateKey(err) {
			t.Fatalf("%v is not a duplicate key", err)
		}
	}
}
