package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/store"
)

func TestMySQLTelegramProxySettings(t *testing.T) {
	const (
		key           = "telegram_proxy_url"
		settingsPath  = "/api/admin/settings"
		setupPath     = "/api/admin/setup-status"
		proxyUser     = "proxy-fixture-user"
		proxyPassword = "proxy-fixture-pass"
		proxyHost     = "proxy.fixture.invalid"
		botToken      = "telegram-proxy-fixture-token"
		botAPIHost    = "127.0.0.1:1"
	)

	f := newCRAuthFixture(t)
	storeA := f.server.store
	storeB := store.New(f.db, time.Hour)
	original, _, _, err := storeA.VersionedSettings(f.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, field := range []string{key, "site_name", "bot_token"} {
			if value, exists := original[field]; exists {
				f.exec("INSERT INTO settings (`key`,value) VALUES (?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)", field, value)
			} else {
				f.exec("DELETE FROM settings WHERE `key`=?", field)
			}
		}
	})
	superToken := f.token(f.admin("super_admin", true).ID)
	groupToken := f.token(f.admin("group_admin", true).ID)

	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(proxyUser+":"+proxyPassword))
		if r.URL.Host != botAPIHost || r.URL.Path != "/bot"+botToken+"/getMe" || r.Header.Get("Proxy-Authorization") != auth {
			http.Error(w, "unexpected proxy request", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]string{"first_name": "Proxy fixture"}})
	}))
	t.Cleanup(proxyServer.Close)
	cfg := f.server.cfg
	cfg.TelegramAPIBaseURL = "http://" + botAPIHost
	telegramServer := New(cfg, storeB)

	assertRedacted := func(body string) {
		t.Helper()
		for _, value := range []string{proxyUser, proxyPassword, proxyHost} {
			if strings.Contains(body, value) {
				t.Fatal("response exposed the proxy URL")
			}
		}
	}
	read := func(path string, wantSecret bool) int64 {
		t.Helper()
		out := f.call(superToken, http.MethodGet, path, nil)
		crStatus(t, out, http.StatusOK)
		assertRedacted(out.Body.String())
		var result struct {
			Version   int64                      `json:"_version"`
			HasSecret map[string]bool            `json:"has_secret"`
			ProxyURL  json.RawMessage            `json:"telegram_proxy_url"`
			Values    map[string]json.RawMessage `json:"values"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if got, exists := result.HasSecret[key]; !exists || got != wantSecret {
			t.Fatalf("%s proxy status = %v (present=%v), want %v", path, got, exists, wantSecret)
		}
		if result.ProxyURL != nil || result.Values[key] != nil {
			t.Fatalf("%s returns proxy data outside has_secret", path)
		}
		return result.Version
	}
	save := func(token string, patch map[string]string, version int64, wantStatus int) {
		t.Helper()
		out := f.call(token, http.MethodPut, settingsPath, map[string]any{"values": patch, "expected_version": version})
		crStatus(t, out, wantStatus)
		assertRedacted(out.Body.String())
	}
	assertOtherStore := func(want string) {
		t.Helper()
		proxy, err := storeB.TelegramProxyURL(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if proxy != want {
			t.Fatal("another store did not load the current proxy URL")
		}
	}

	version := read(settingsPath, original[key] != "")
	assertOtherStore(original[key])
	crStatus(t, f.call(groupToken, http.MethodGet, settingsPath, nil), http.StatusForbidden)
	save(groupToken, map[string]string{key: ""}, version, http.StatusForbidden)

	httpProxy := "http://" + proxyUser + ":" + proxyPassword + "@" + strings.TrimPrefix(proxyServer.URL, "http://")
	save(superToken, map[string]string{key: httpProxy, "bot_token": botToken}, version, http.StatusOK)
	assertOtherStore(httpProxy)
	if me, err := telegramServer.telegram.GetMe(f.ctx); err != nil || me["first_name"] != "Proxy fixture" {
		t.Fatalf("Telegram GetMe did not use the saved proxy: %v", err)
	}
	read(setupPath, true)
	current := read(settingsPath, true)
	if current <= version {
		t.Fatal("saving the proxy did not advance the settings version")
	}

	socksProxy := "socks5://" + proxyUser + ":" + proxyPassword + "@" + proxyHost + ":1080"
	save(superToken, map[string]string{key: socksProxy}, version, http.StatusConflict)
	assertOtherStore(httpProxy)
	save(superToken, map[string]string{key: strings.Replace(httpProxy, "http://", "ftp://", 1)}, current, http.StatusBadRequest)
	assertOtherStore(httpProxy)
	save(superToken, map[string]string{key: socksProxy}, current, http.StatusOK)
	assertOtherStore(socksProxy)
	current = read(settingsPath, true)

	save(superToken, map[string]string{"site_name": "Proxy settings fixture"}, current, http.StatusOK)
	assertOtherStore(socksProxy)
	current = read(settingsPath, true)
	save(superToken, map[string]string{key: ""}, current, http.StatusOK)
	assertOtherStore("")
	read(settingsPath, false)
	read(setupPath, false)
}
