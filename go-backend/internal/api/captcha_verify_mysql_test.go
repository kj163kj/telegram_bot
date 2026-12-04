package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

// hCaptcha tokens are bound to our sitekey, a "not-provided" hostname is
// accepted (hCaptcha documents it), and every rejection says why.
func TestMySQLCaptchaVerificationChecksAndReasons(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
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
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg := config.Load()
	cfg.HCaptchaVerifyURL = provider.URL
	cfg.TurnstileVerifyURL = provider.URL
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Millisecond)
	if err := data.UpdateSettings(ctx, map[string]string{"hcaptcha_secret": "test-hcaptcha-secret", "hcaptcha_site_key": "test-hcaptcha-sitekey", "cf_turnstile_secret": "test-secret", "site_url": "https://example.test"}); err != nil {
		t.Fatal(err)
	}
	server := New(cfg, data)
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	for _, tc := range []struct {
		name, provider string
		answer         map[string]any
		ok             bool
		reason         string
	}{
		{"hcaptcha passes", "hcaptcha", map[string]any{"success": true, "hostname": "example.test", "challenge_ts": now}, true, ""},
		{"hcaptcha hostname not provided", "hcaptcha", map[string]any{"success": true, "hostname": "not-provided", "challenge_ts": now}, true, ""},
		{"hcaptcha other hostname", "hcaptcha", map[string]any{"success": true, "hostname": "evil.example", "challenge_ts": now}, false, `hostname="evil.example"`},
		{"hcaptcha refuses token", "hcaptcha", map[string]any{"success": false, "error-codes": []string{"sitekey-secret-mismatch"}}, false, "sitekey-secret-mismatch"},
		{"hcaptcha old challenge", "hcaptcha", map[string]any{"success": true, "hostname": "example.test", "challenge_ts": time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)}, false, "challenge time"},
		{"turnstile still needs its hostname", "turnstile", map[string]any{"success": true, "hostname": "not-provided", "challenge_ts": now, "action": "telegram_join_verify"}, false, `hostname="not-provided"`},
	} {
		mu.Lock()
		answer = tc.answer
		mu.Unlock()
		ok, err := server.verifyCaptcha(ctx, tc.provider, "response-token", "203.0.113.7", "")
		if ok != tc.ok {
			t.Errorf("%s: ok=%v err=%v, want ok=%v", tc.name, ok, err, tc.ok)
			continue
		}
		if !tc.ok && (!errors.Is(err, errCaptchaRejected) || !strings.Contains(err.Error(), tc.reason)) {
			t.Errorf("%s: reason %v, want it to mention %q", tc.name, err, tc.reason)
		}
		if err != nil && strings.Contains(err.Error(), "test-hcaptcha-secret") {
			t.Errorf("%s: the reason leaks the secret", tc.name)
		}
		mu.Lock()
		sent := form
		mu.Unlock()
		if tc.provider == "hcaptcha" && (sent.Get("sitekey") != "test-hcaptcha-sitekey" || sent.Get("remoteip") != "203.0.113.7") {
			t.Errorf("%s: hCaptcha request sitekey=%q remoteip=%q", tc.name, sent.Get("sitekey"), sent.Get("remoteip"))
		}
		if tc.provider == "turnstile" && sent.Has("sitekey") {
			t.Errorf("%s: Turnstile request carries a sitekey", tc.name)
		}
	}
}
