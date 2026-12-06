package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
)

func TestCaptchaChangeOnlyCountsTheConfigurationJoinRequestsUse(t *testing.T) {
	server := &Server{cfg: config.Config{FrontendOrigin: "https://fallback.test"}}
	stored := map[string]string{
		"captcha_provider": "hcaptcha", "hcaptcha_site_key": "h-site", "hcaptcha_secret": "h-secret",
		"cf_turnstile_site_key": "t-site", "cf_turnstile_secret": "t-secret", "site_url": "https://example.test",
	}
	for _, tc := range []struct {
		name    string
		patch   map[string]string
		changed bool
	}{
		{"nothing", map[string]string{}, false},
		{"same values sent again", map[string]string{"captcha_provider": "hcaptcha", "hcaptcha_site_key": "h-site"}, false},
		{"another setting", map[string]string{"site_name": "Group"}, false},
		{"the public site address", map[string]string{"site_url": "https://other.test"}, false},
		{"keys of a provider that is not in use", map[string]string{"cf_turnstile_secret": "new"}, false},
		{"the secret in use", map[string]string{"hcaptcha_secret": "new"}, true},
		{"the site key in use", map[string]string{"hcaptcha_site_key": "new"}, true},
		{"the provider", map[string]string{"captcha_provider": "turnstile"}, true},
	} {
		_, candidate, changed := server.captchaChange(stored, tc.patch)
		if changed != tc.changed {
			t.Errorf("%s: changed=%v, want %v (candidate %+v)", tc.name, changed, tc.changed, candidate)
		}
	}

	_, candidate, _ := server.captchaChange(stored, map[string]string{"captcha_provider": "recaptcha_v3", "recaptcha_site_key": "r-site", "recaptcha_secret": "r-secret"})
	want := captchaConfig{Provider: "recaptcha_v3", SiteKey: "r-site", Secret: "r-secret", SiteURL: "https://example.test", RecaptchaAction: "telegram_join_verify", RecaptchaMinScore: "0.5"}
	if candidate != want {
		t.Fatalf("reCAPTCHA candidate = %+v, want defaults %+v", candidate, want)
	}
	recaptcha := map[string]string{"captcha_provider": "recaptcha_v3", "recaptcha_site_key": "r-site", "recaptcha_secret": "r-secret"}
	if _, _, changed := server.captchaChange(recaptcha, map[string]string{"recaptcha_min_score": "0.7"}); !changed {
		t.Fatal("a new minimum score changes how join requests are verified")
	}
	if cfg := captchaConfigFromValues(map[string]string{}, "https://fallback.test"); cfg.Provider != "turnstile" || cfg.SiteURL != "https://fallback.test" || cfg.usable() {
		t.Fatalf("empty settings = %+v, want an unusable Turnstile config on the fallback origin", cfg)
	}
}

func TestCheckCaptchaUsesTheGivenConfigurationAndExplainsRejections(t *testing.T) {
	var mu sync.Mutex
	var answer map[string]any
	var form url.Values
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		form = r.PostForm
		body := answer
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(body)
	}))
	defer provider.Close()
	server := &Server{http: provider.Client(), cfg: config.Config{TurnstileVerifyURL: provider.URL, HCaptchaVerifyURL: provider.URL, RecaptchaVerifyURL: provider.URL}}

	now := time.Now().UTC().Format(time.RFC3339)
	hcaptcha := captchaConfig{Provider: "hcaptcha", SiteKey: "new-site", Secret: "hc-s3cr3t-9", SiteURL: "https://example.test"}
	turnstile := captchaConfig{Provider: "turnstile", SiteKey: "t-site", Secret: "ts-s3cr3t-9", SiteURL: "https://example.test"}
	hcaptchaSubdomain := captchaConfig{Provider: "hcaptcha", SiteKey: "new-site", Secret: "hc-s3cr3t-9", SiteURL: "https://tgbot.091014.xyz"}
	turnstileSubdomain := captchaConfig{Provider: "turnstile", SiteKey: "t-site", Secret: "ts-s3cr3t-9", SiteURL: "https://tgbot.091014.xyz"}
	recaptcha := captchaConfig{Provider: "recaptcha_v3", SiteKey: "r-site", Secret: "rc-s3cr3t-9", SiteURL: "https://example.test", RecaptchaAction: "admin_check", RecaptchaMinScore: "0.7"}
	for _, tc := range []struct {
		name   string
		cfg    captchaConfig
		answer map[string]any
		hint   string
	}{
		{"hCaptcha passes", hcaptcha, map[string]any{"success": true, "hostname": "example.test", "challenge_ts": now}, ""},
		{"key pair mismatch", hcaptcha, map[string]any{"success": false, "error-codes": []string{"sitekey-secret-mismatch"}}, "Site Key 与 Secret 不是同一组"},
		{"wrong secret", turnstile, map[string]any{"success": false, "error-codes": []string{"invalid-input-secret"}}, "Secret 无效"},
		{"unknown code", turnstile, map[string]any{"success": false, "error-codes": []string{"internal-error"}}, "错误码：internal-error"},
		{"other hostname", hcaptcha, map[string]any{"success": true, "hostname": "admin.other.test", "challenge_ts": now}, "验证在 admin.other.test 完成，与公开站点地址的域名 example.test 不一致"},
		{"hCaptcha reports the registered parent domain", hcaptchaSubdomain, map[string]any{"success": true, "hostname": "091014.xyz", "challenge_ts": now}, ""},
		{"hCaptcha hostname not provided", hcaptchaSubdomain, map[string]any{"success": true, "hostname": "not-provided", "challenge_ts": now}, ""},
		{"hCaptcha unrelated domain", hcaptchaSubdomain, map[string]any{"success": true, "hostname": "evil-091014.xyz", "challenge_ts": now}, "验证在 evil-091014.xyz 完成"},
		{"hCaptcha top-level domain only", hcaptchaSubdomain, map[string]any{"success": true, "hostname": "xyz", "challenge_ts": now}, "验证在 xyz 完成"},
		{"hCaptcha a sibling subdomain", hcaptchaSubdomain, map[string]any{"success": true, "hostname": "other.091014.xyz", "challenge_ts": now}, "验证在 other.091014.xyz 完成"},
		{"Turnstile parent domain stays rejected", turnstileSubdomain, map[string]any{"success": true, "hostname": "091014.xyz", "challenge_ts": now, "action": "telegram_join_verify"}, "验证在 091014.xyz 完成"},
		{"no hostname", turnstile, map[string]any{"success": true, "challenge_ts": now, "action": "telegram_join_verify"}, "没有返回完成验证的域名"},
		{"old answer", hcaptcha, map[string]any{"success": true, "hostname": "example.test", "challenge_ts": time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)}, "已过期"},
		{"Turnstile action", turnstile, map[string]any{"success": true, "hostname": "example.test", "challenge_ts": now, "action": "other"}, "action"},
		{"reCAPTCHA action", recaptcha, map[string]any{"success": true, "hostname": "example.test", "challenge_ts": now, "action": "telegram_join_verify", "score": 0.9}, "reCAPTCHA Action"},
		{"reCAPTCHA score", recaptcha, map[string]any{"success": true, "hostname": "example.test", "challenge_ts": now, "action": "admin_check", "score": 0.3}, "reCAPTCHA 得分 0.30 低于最低分 0.70"},
		{"reCAPTCHA passes", recaptcha, map[string]any{"success": true, "hostname": "example.test", "challenge_ts": now, "action": "admin_check", "score": 0.9}, ""},
	} {
		mu.Lock()
		answer = tc.answer
		mu.Unlock()
		ok, err := server.checkCaptcha(context.Background(), tc.cfg, "answer", "203.0.113.9")
		if tc.hint == "" {
			if !ok || err != nil {
				t.Errorf("%s: ok=%v err=%v, want accepted", tc.name, ok, err)
			}
		} else {
			var rejection *captchaRejection
			if ok || !errors.As(err, &rejection) || !errors.Is(err, errCaptchaRejected) || !strings.Contains(rejection.hint, tc.hint) {
				t.Errorf("%s: ok=%v err=%v, want a rejection explaining %q", tc.name, ok, err, tc.hint)
			} else if strings.Contains(err.Error(), tc.cfg.Secret) || strings.Contains(rejection.hint, tc.cfg.Secret) {
				t.Errorf("%s: the reason leaks the secret", tc.name)
			}
		}
		mu.Lock()
		sent := form
		mu.Unlock()
		if sent.Get("secret") != tc.cfg.Secret || sent.Get("response") != "answer" || sent.Get("remoteip") != "203.0.113.9" {
			t.Errorf("%s: provider got secret=%q response=%q remoteip=%q", tc.name, sent.Get("secret"), sent.Get("response"), sent.Get("remoteip"))
		}
		if wantSiteKey := map[string]string{"hcaptcha": tc.cfg.SiteKey}[tc.cfg.Provider]; sent.Get("sitekey") != wantSiteKey {
			t.Errorf("%s: sitekey=%q, want %q", tc.name, sent.Get("sitekey"), wantSiteKey)
		}
	}

	ok, err := server.checkCaptcha(context.Background(), captchaConfig{Provider: "hcaptcha", SiteKey: "x", SiteURL: "https://example.test"}, "answer", "")
	var rejection *captchaRejection
	if ok || !errors.As(err, &rejection) || rejection.hint != "缺少 Secret" {
		t.Fatalf("missing secret: ok=%v err=%v", ok, err)
	}
}
