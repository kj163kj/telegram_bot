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

// The local Bot API server is switched on only with an api_id and api_hash
// Telegram accepts; the hash is never sent back to the panel, and the API
// reports the transport the bot uses.
func TestMySQLLocalBotAPISettingsAreCheckedBeforeSaving(t *testing.T) {
	f := newCRAuthFixture(t)
	data := f.server.store
	keys := []string{"local_bot_api_enabled", "local_bot_api_id", "local_bot_api_hash"}
	original, err := data.Settings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, key := range keys {
			f.exec("INSERT INTO settings (`key`,value) VALUES (?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)", key, original[key])
		}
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
	f.exec("UPDATE settings SET value='' WHERE `key` IN ('local_bot_api_id','local_bot_api_hash')")
	f.exec("UPDATE settings SET value='0' WHERE `key`='local_bot_api_enabled'")

	// Switching on without the pair is refused.
	response := save(map[string]string{"local_bot_api_enabled": "1"})
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "api_id") {
		t.Fatalf("enable without a pair: %d %s", response.Code, response.Body.String())
	}
	// A malformed hash never reaches Telegram.
	response = save(map[string]string{"local_bot_api_enabled": "1", "local_bot_api_id": "12345", "local_bot_api_hash": "not-a-hash"})
	if response.Code != http.StatusBadRequest || len(checked) != 0 {
		t.Fatalf("malformed hash: %d %s checked=%d", response.Code, response.Body.String(), len(checked))
	}
	// A pair Telegram rejects is not saved.
	response = save(map[string]string{"local_bot_api_enabled": "1", "local_bot_api_id": "12345", "local_bot_api_hash": "ffffffffffffffffffffffffffffffff"})
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "Telegram 不认") || stored("local_bot_api_enabled") != "0" {
		t.Fatalf("rejected pair: %d %s enabled=%s", response.Code, response.Body.String(), stored("local_bot_api_enabled"))
	}
	// A good pair is saved and switched on.
	response = save(map[string]string{"local_bot_api_enabled": "1", "local_bot_api_id": "12345", "local_bot_api_hash": "0123456789abcdef0123456789abcdef"})
	crStatus(t, response, http.StatusOK)
	if stored("local_bot_api_enabled") != "1" || stored("local_bot_api_id") != "12345" || stored("local_bot_api_hash") != "0123456789abcdef0123456789abcdef" {
		t.Fatal("the accepted pair was not saved")
	}
	// The panel sees whether a hash is set, never the hash.
	read := call(http.MethodGet, "/api/admin/settings", "")
	crStatus(t, read, http.StatusOK)
	if strings.Contains(read.Body.String(), "0123456789abcdef0123456789abcdef") || !strings.Contains(read.Body.String(), `"local_bot_api_hash":true`) {
		t.Fatalf("settings expose the hash or hide that it is set: %s", read.Body.String())
	}
	// Switching off and on again with the stored pair needs no new check.
	before := len(checked)
	crStatus(t, save(map[string]string{"local_bot_api_enabled": "0"}), http.StatusOK)
	crStatus(t, save(map[string]string{"local_bot_api_enabled": "1"}), http.StatusOK)
	if len(checked) != before+1 {
		t.Fatalf("switching back on checked the pair %d times, want once", len(checked)-before)
	}
	server.validateAppCredentials = func(context.Context, int, string) error { return errors.New("network down") }
	response = save(map[string]string{"local_bot_api_id": "54321"})
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "无法连接 Telegram") {
		t.Fatalf("unchecked change: %d %s", response.Code, response.Body.String())
	}

	transport := call(http.MethodGet, "/api/admin/telegram-transport", "")
	crStatus(t, transport, http.StatusOK)
	if !strings.Contains(transport.Body.String(), `"transport":"cloud"`) {
		t.Fatalf("transport: %s", transport.Body.String())
	}
}
