package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telegram-verify/go-backend/internal/mtproto"
)

// The Telegram app in 系统配置 (telegram_api_id and telegram_api_hash) is
// shared by the cleanup account and the local Bot API server. A new pair is
// checked with Telegram before it is saved, the local Bot API server is
// switched on only with a pair Telegram accepts, the hash is never sent back
// to the panel, and the API reports the transport the bot uses.
func TestMySQLTelegramAppSettingsAreCheckedBeforeSaving(t *testing.T) {
	f := newCRAuthFixture(t)
	data := f.server.store
	keys := []string{"local_bot_api_enabled", "telegram_api_id", "telegram_api_hash"}
	original, err := data.Settings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, key := range keys {
			f.exec("INSERT INTO settings (`key`,value) VALUES (?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)", key, original[key])
		}
		f.exec("DELETE FROM mtproto_account")
	})
	server := New(f.server.cfg, data)
	var checked []string
	server.validateAppCredentials = func(_ context.Context, apiID int, apiHash string) error {
		checked = append(checked, apiHash)
		if apiHash != "0123456789abcdef0123456789abcdef" {
			return mtproto.ErrInvalidAppCredentials
		}
		return nil
	}
	token := f.token(f.admin("super_admin", true).ID)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		return crRequest(server.Handler(), token, method, path, body)
	}
	save := func(values map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		read := call(http.MethodGet, "/api/admin/settings", "")
		crStatus(t, read, http.StatusOK)
		var current map[string]any
		if err := json.Unmarshal(read.Body.Bytes(), &current); err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]any{"values": values, "expected_version": current["_version"]})
		return call(http.MethodPut, "/api/admin/settings", string(body))
	}
	stored := func(key string) string {
		t.Helper()
		values, err := data.Settings(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return values[key]
	}
	f.exec("UPDATE settings SET value='' WHERE `key` IN ('telegram_api_id','telegram_api_hash')")
	f.exec("UPDATE settings SET value='0' WHERE `key`='local_bot_api_enabled'")
	f.exec("DELETE FROM mtproto_account")

	// The old per-feature keys are gone.
	crStatus(t, save(map[string]string{"local_bot_api_id": "12345"}), http.StatusBadRequest)
	// Switching on without the pair is refused.
	response := save(map[string]string{"local_bot_api_enabled": "1"})
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "api_id") {
		t.Fatalf("enable without a pair: %d %s", response.Code, response.Body.String())
	}
	// Half a pair is saved as it is: nothing to check yet.
	crStatus(t, save(map[string]string{"telegram_api_id": "12345"}), http.StatusOK)
	// A malformed hash never reaches Telegram.
	response = save(map[string]string{"telegram_api_hash": "not-a-hash"})
	if response.Code != http.StatusBadRequest || len(checked) != 0 {
		t.Fatalf("malformed hash: %d %s checked=%d", response.Code, response.Body.String(), len(checked))
	}
	// A pair Telegram rejects is not saved, with the local server off too:
	// the cleanup account uses it.
	response = save(map[string]string{"telegram_api_id": "12345", "telegram_api_hash": "ffffffffffffffffffffffffffffffff"})
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "Telegram 不认") || stored("telegram_api_hash") != "" {
		t.Fatalf("rejected pair: %d %s", response.Code, response.Body.String())
	}
	// A good pair is saved.
	response = save(map[string]string{"telegram_api_id": "12345", "telegram_api_hash": "0123456789abcdef0123456789abcdef"})
	crStatus(t, response, http.StatusOK)
	if stored("telegram_api_id") != "12345" || stored("telegram_api_hash") != "0123456789abcdef0123456789abcdef" || len(checked) != 2 {
		t.Fatalf("the accepted pair was not saved: checked=%d", len(checked))
	}
	// The panel sees whether a hash is set, never the hash.
	read := call(http.MethodGet, "/api/admin/settings", "")
	crStatus(t, read, http.StatusOK)
	if strings.Contains(read.Body.String(), "0123456789abcdef0123456789abcdef") || !strings.Contains(read.Body.String(), `"telegram_api_hash":true`) {
		t.Fatalf("settings expose the hash or hide that it is set: %s", read.Body.String())
	}
	// Switching the local server on checks the stored pair again; switching
	// it off does not.
	crStatus(t, save(map[string]string{"local_bot_api_enabled": "1"}), http.StatusOK)
	crStatus(t, save(map[string]string{"local_bot_api_enabled": "0"}), http.StatusOK)
	if len(checked) != 3 || stored("local_bot_api_enabled") != "0" {
		t.Fatalf("switching on and off checked the pair %d times, want 3 in all", len(checked))
	}
	// The same pair saved again needs no check.
	crStatus(t, save(map[string]string{"telegram_api_id": "12345", "telegram_api_hash": "0123456789abcdef0123456789abcdef"}), http.StatusOK)
	if len(checked) != 3 {
		t.Fatalf("an unchanged pair was checked again: %d", len(checked))
	}
	server.validateAppCredentials = func(context.Context, int, string) error { return errors.New("network down") }
	response = save(map[string]string{"telegram_api_id": "54321"})
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "无法连接 Telegram") || stored("telegram_api_id") != "12345" {
		t.Fatalf("unchecked change: %d %s", response.Code, response.Body.String())
	}

	transport := call(http.MethodGet, "/api/admin/telegram-transport", "")
	crStatus(t, transport, http.StatusOK)
	if !strings.Contains(transport.Body.String(), `"transport":"cloud"`) {
		t.Fatalf("transport: %s", transport.Body.String())
	}
}

// The cleanup account's login belongs to the app it was made with: saving
// another api_id logs it out, and the same app saved again keeps it.
func TestMySQLNewTelegramAppLogsOutTheCleanupAccount(t *testing.T) {
	f := newCRAuthFixture(t)
	data := f.server.store
	original, err := data.Settings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, key := range []string{"telegram_api_id", "telegram_api_hash"} {
			f.exec("UPDATE settings SET value=? WHERE `key`=?", original[key], key)
		}
		f.exec("DELETE FROM mtproto_account")
		f.exec("DELETE FROM admin_logs WHERE event_type='mtproto_logout_app_changed'")
	})
	server := New(f.server.cfg, data)
	server.validateAppCredentials = func(context.Context, int, string) error { return nil }
	token := f.token(f.admin("super_admin", true).ID)
	save := func(values map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		read := crRequest(server.Handler(), token, http.MethodGet, "/api/admin/settings", "")
		crStatus(t, read, http.StatusOK)
		var current map[string]any
		if err := json.Unmarshal(read.Body.Bytes(), &current); err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]any{"values": values, "expected_version": current["_version"]})
		return crRequest(server.Handler(), token, http.MethodPut, "/api/admin/settings", string(body))
	}
	status := func() string {
		t.Helper()
		var value string
		if err := f.server.store.DB().QueryRowContext(f.ctx, "SELECT status FROM mtproto_account WHERE id=1").Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	f.exec("UPDATE settings SET value='12345' WHERE `key`='telegram_api_id'")
	f.exec("UPDATE settings SET value='0123456789abcdef0123456789abcdef' WHERE `key`='telegram_api_hash'")
	f.exec("DELETE FROM mtproto_account")
	f.exec("INSERT INTO mtproto_account (id,api_id,phone,status,account_user_id,account_name) VALUES (1,12345,'+8613800000000','active',42,'Cleaner')")

	crStatus(t, save(map[string]string{"telegram_api_id": "12345", "telegram_api_hash": "0123456789abcdef0123456789abcdef"}), http.StatusOK)
	if status() != mtproto.StatusActive {
		t.Fatal("the same app logged the account out")
	}
	crStatus(t, save(map[string]string{"telegram_api_id": "54321", "telegram_api_hash": "fedcba9876543210fedcba9876543210"}), http.StatusOK)
	if status() != mtproto.StatusLoggedOut {
		t.Fatal("a new app kept the old login")
	}
	var logged int
	if err := f.server.store.DB().QueryRowContext(f.ctx, "SELECT COUNT(*) FROM admin_logs WHERE event_type='mtproto_logout_app_changed'").Scan(&logged); err != nil || logged != 1 {
		t.Fatalf("logout not recorded: %d %v", logged, err)
	}
}
