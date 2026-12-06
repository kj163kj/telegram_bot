package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// A captcha configuration change is only saved, and so only used for join
// requests, after a captcha answer made with the new configuration passes.
func TestMySQLCaptchaSettingsChangeOnlyAfterAVerifiedAnswer(t *testing.T) {
	f := newCRAuthFixture(t)
	data := f.server.store
	keys := append([]string{"site_url", "site_name", "setup_completed"}, captchaSettingKeys...)
	original, err := data.Settings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, key := range keys {
			if value, exists := original[key]; exists {
				f.exec("INSERT INTO settings (`key`,value) VALUES (?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)", key, value)
			} else {
				f.exec("DELETE FROM settings WHERE `key`=?", key)
			}
		}
	})

	var mu sync.Mutex
	var answer map[string]any
	var forms []url.Values
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		forms = append(forms, r.PostForm)
		body := answer
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(provider.Close)
	cfg := f.server.cfg
	cfg.TurnstileVerifyURL = provider.URL
	cfg.HCaptchaVerifyURL = provider.URL
	server := New(cfg, data)

	if err := data.UpdateSettings(f.ctx, map[string]string{
		"captcha_provider": "hcaptcha", "hcaptcha_site_key": "old-site", "hcaptcha_secret": "old-hcaptcha-77",
		"cf_turnstile_site_key": "t-site", "cf_turnstile_secret": "turnstile-secret-77",
		"site_url": "https://example.test", "setup_completed": "1",
	}); err != nil {
		t.Fatal(err)
	}
	token := f.token(f.admin("super_admin", true).ID)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		raw := ""
		if body != nil {
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			raw = string(encoded)
		}
		return crRequest(server.Handler(), token, method, path, raw)
	}
	save := func(values map[string]string, captchaAnswer string) *httptest.ResponseRecorder {
		t.Helper()
		read := call(http.MethodGet, "/api/admin/settings", nil)
		crStatus(t, read, http.StatusOK)
		var current struct {
			Version int64 `json:"_version"`
		}
		if err := json.Unmarshal(read.Body.Bytes(), &current); err != nil {
			t.Fatal(err)
		}
		body := map[string]any{"values": values, "expected_version": current.Version}
		if captchaAnswer != "" {
			body["captcha_verification"] = map[string]string{"token": captchaAnswer}
		}
		return call(http.MethodPut, "/api/admin/settings", body)
	}
	expectDetail := func(out *httptest.ResponseRecorder, status int, want string) {
		t.Helper()
		crStatus(t, out, status)
		var body struct {
			Detail string `json:"detail"`
		}
		_ = json.Unmarshal(out.Body.Bytes(), &body)
		if !strings.Contains(body.Detail, want) {
			t.Fatalf("detail=%q, want it to contain %q", body.Detail, want)
		}
	}
	stored := func(key string) string {
		t.Helper()
		values, err := data.Settings(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return values[key]
	}
	setAnswer := func(value map[string]any) {
		mu.Lock()
		answer = value
		mu.Unlock()
	}
	checked := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(forms)
	}
	lastForm := func() url.Values {
		mu.Lock()
		defer mu.Unlock()
		if len(forms) == 0 {
			return nil
		}
		return forms[len(forms)-1]
	}

	crStatus(t, save(map[string]string{"site_name": "Captcha fixture"}, ""), http.StatusOK)

	expectDetail(save(map[string]string{"hcaptcha_secret": "new-hcaptcha-77"}, ""), http.StatusBadRequest, "需要先用新配置完成一次人机验证")
	if stored("hcaptcha_secret") != "old-hcaptcha-77" || lastForm() != nil {
		t.Fatal("a change without a captcha answer must not be saved or checked")
	}

	setAnswer(map[string]any{"success": false, "error-codes": []string{"invalid-input-response"}})
	expectDetail(save(map[string]string{"captcha_provider": "turnstile"}, "rejected-answer"), http.StatusBadRequest, "新配置未通过验证，没有保存：验证结果无效、已过期或已使用")
	if stored("captcha_provider") != "hcaptcha" {
		t.Fatal("a rejected answer must leave join requests on the old configuration")
	}
	if sent := lastForm(); sent.Get("secret") != "turnstile-secret-77" || sent.Get("response") != "rejected-answer" {
		t.Fatalf("the answer was checked with secret=%q response=%q, want the new provider's stored secret", sent.Get("secret"), sent.Get("response"))
	}

	setAnswer(map[string]any{"success": true, "hostname": "admin.other.test", "challenge_ts": time.Now().UTC().Format(time.RFC3339), "action": "telegram_join_verify"})
	expectDetail(save(map[string]string{"captcha_provider": "turnstile"}, "other-host-answer"), http.StatusBadRequest, "与公开站点地址的域名 example.test 不一致")

	setAnswer(map[string]any{"success": true, "hostname": "example.test", "challenge_ts": time.Now().UTC().Format(time.RFC3339), "action": "telegram_join_verify"})
	crStatus(t, save(map[string]string{"captcha_provider": "turnstile"}, "good-answer"), http.StatusOK)
	if stored("captcha_provider") != "turnstile" {
		t.Fatal("a verified configuration must be saved")
	}

	crStatus(t, save(map[string]string{"captcha_provider": "turnstile", "cf_turnstile_site_key": "t-site"}, ""), http.StatusOK)
	crStatus(t, save(map[string]string{"hcaptcha_site_key": "parked-site"}, ""), http.StatusOK)
	if stored("hcaptcha_site_key") != "parked-site" {
		t.Fatal("keys of a provider that is not in use are saved without an answer")
	}

	checks := checked()
	setup := call(http.MethodPost, "/api/admin/initial-setup", map[string]string{
		"username": "captcha-owner", "current_password": "original-review-password-123", "new_password": "another-long-password-123456",
		"site_url": "https://example.test", "captcha_provider": "turnstile", "cf_turnstile_site_key": "replaced-site",
	})
	expectDetail(setup, http.StatusBadRequest, "初始化已完成")
	if stored("cf_turnstile_site_key") != "t-site" || checked() != checks {
		t.Fatal("initial setup must not change a working captcha configuration after setup")
	}
}
