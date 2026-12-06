package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	webutil "telegram-verify/go-backend/internal/web"
)

// errCaptchaRejected marks a provider answer that did not pass our checks.
// Its message names the provider's error codes, hostname and challenge time
// (never the secret or the token) so failures can be told apart in the logs.
var errCaptchaRejected = errors.New("captcha rejected")

// hCaptcha returns this hostname when it does not know where the challenge
// was solved (documented: hostname comes from the browser, is not for
// authentication, and may be "not-provided" under high challenge traffic).
const hcaptchaHostnameNotProvided = "not-provided"

// captchaSettingKeys are the global settings that decide how join requests
// are verified.
var captchaSettingKeys = []string{
	"captcha_provider",
	"cf_turnstile_site_key", "cf_turnstile_secret",
	"recaptcha_site_key", "recaptcha_secret", "recaptcha_min_score", "recaptcha_action",
	"hcaptcha_site_key", "hcaptcha_secret",
}

// captchaConfig is everything a captcha answer is checked against.
type captchaConfig struct {
	Provider          string
	SiteKey           string
	Secret            string
	SiteURL           string
	RecaptchaAction   string
	RecaptchaMinScore string
}

// sameVerification reports whether two configurations verify join requests
// the same way. The public site address is a setting of its own.
func (c captchaConfig) sameVerification(other captchaConfig) bool {
	c.SiteURL, other.SiteURL = "", ""
	return c == other
}

func (c captchaConfig) usable() bool {
	return c.SiteKey != "" && c.Secret != ""
}

// loadCaptchaConfig reads the configuration of provider (Turnstile when the
// provider is unknown). get returns a setting, or fallback when the setting
// is not stored.
func loadCaptchaConfig(provider, siteURLFallback string, get func(key, fallback string) (string, error)) (captchaConfig, error) {
	cfg := captchaConfig{Provider: provider}
	siteKey, secret := "cf_turnstile_site_key", "cf_turnstile_secret"
	switch provider {
	case "recaptcha_v3":
		siteKey, secret = "recaptcha_site_key", "recaptcha_secret"
	case "hcaptcha":
		siteKey, secret = "hcaptcha_site_key", "hcaptcha_secret"
	default:
		cfg.Provider = "turnstile"
	}
	var firstErr error
	read := func(key, fallback string) string {
		value, err := get(key, fallback)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return value
	}
	cfg.SiteKey = read(siteKey, "")
	cfg.Secret = read(secret, "")
	cfg.SiteURL = read("site_url", siteURLFallback)
	if cfg.Provider == "recaptcha_v3" {
		cfg.RecaptchaAction = read("recaptcha_action", "telegram_join_verify")
		cfg.RecaptchaMinScore = read("recaptcha_min_score", "0.5")
	}
	return cfg, firstErr
}

func captchaConfigFromValues(values map[string]string, siteURLFallback string) captchaConfig {
	provider, ok := values["captcha_provider"]
	if !ok {
		provider = "turnstile"
	}
	cfg, _ := loadCaptchaConfig(provider, siteURLFallback, func(key, fallback string) (string, error) {
		if value, ok := values[key]; ok {
			return value, nil
		}
		return fallback, nil
	})
	return cfg
}

// captchaRejection is a provider answer that did not pass our checks. Error()
// is for the logs; hint explains the reason to an administrator.
type captchaRejection struct {
	provider, why, hostname, challengeTS, hint string
	codes                                      any
}

func (e *captchaRejection) Error() string {
	return fmt.Sprintf("%v: %s %s (error-codes=%v hostname=%q challenge_ts=%q)", errCaptchaRejected, e.provider, e.why, e.codes, e.hostname, e.challengeTS)
}

func (e *captchaRejection) Unwrap() error { return errCaptchaRejected }

// checkCaptcha asks the provider about one captcha answer and accepts it only
// when it was solved for site_url's hostname within the last five minutes
// (and, for Turnstile and reCAPTCHA, with the expected action and score).
func (s *Server) checkCaptcha(ctx context.Context, cfg captchaConfig, token, remoteIP string) (bool, error) {
	endpoint := s.cfg.TurnstileVerifyURL
	switch cfg.Provider {
	case "recaptcha_v3":
		endpoint = s.cfg.RecaptchaVerifyURL
	case "hcaptcha":
		endpoint = s.cfg.HCaptchaVerifyURL
	}
	if cfg.Secret == "" {
		return false, &captchaRejection{provider: cfg.Provider, why: "secret not configured", hint: "缺少 Secret"}
	}
	form := url.Values{"secret": {cfg.Secret}, "response": {token}}
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	if cfg.Provider == "hcaptcha" && cfg.SiteKey != "" {
		// hCaptcha's documented way to accept only tokens issued for our
		// sitekey (a mismatch reports sitekey-secret-mismatch).
		form.Set("sitekey", cfg.SiteKey)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.http.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		return false, fmt.Errorf("%s siteverify returned HTTP %d without JSON: %w", cfg.Provider, resp.StatusCode, err)
	}
	hostname := stringValue(result["hostname"])
	rejected := func(why, hint string) (bool, error) {
		return false, &captchaRejection{provider: cfg.Provider, why: why, codes: result["error-codes"], hostname: hostname, challengeTS: stringValue(result["challenge_ts"]), hint: hint}
	}
	if !boolMap(result, "success") {
		return rejected("success=false", providerCodesHint(result["error-codes"]))
	}
	parsed, err := url.Parse(cfg.SiteURL)
	if err != nil || parsed.Hostname() == "" {
		return rejected("site_url has no hostname", "公开站点地址未设置或无效")
	}
	if !captchaHostnameMatches(cfg.Provider, hostname, parsed.Hostname()) {
		hint := fmt.Sprintf("验证在 %s 完成，与公开站点地址的域名 %s 不一致，请通过公开站点地址打开后台再试", hostname, parsed.Hostname())
		if hostname == "" {
			hint = fmt.Sprintf("验证服务没有返回完成验证的域名，无法确认与公开站点地址的域名 %s 一致", parsed.Hostname())
		}
		return rejected("hostname differs from site_url "+parsed.Hostname(), hint)
	}
	issued, err := time.Parse(time.RFC3339, stringValue(result["challenge_ts"]))
	if err != nil || time.Since(issued) > 5*time.Minute || issued.After(time.Now().Add(30*time.Second)) {
		return rejected("challenge time missing or outside five minutes", "验证结果已过期，请重新验证")
	}
	if cfg.Provider == "turnstile" && stringValue(result["action"]) != "telegram_join_verify" {
		return rejected("action differs", "验证动作（action）与入群验证不一致")
	}
	if cfg.Provider == "recaptcha_v3" {
		if cfg.RecaptchaAction != "" && stringValue(result["action"]) != cfg.RecaptchaAction {
			return rejected("action differs", "验证动作（action）与 reCAPTCHA Action 设置不一致")
		}
		minimum, _ := strconv.ParseFloat(cfg.RecaptchaMinScore, 64)
		score, _ := strconv.ParseFloat(fmt.Sprint(result["score"]), 64)
		if score < minimum {
			return rejected(fmt.Sprintf("score %.2f below %.2f", score, minimum), fmt.Sprintf("reCAPTCHA 得分 %.2f 低于最低分 %.2f", score, minimum))
		}
	}
	return true, nil
}

// captchaHostnameMatches reports whether the hostname a provider returned
// stands for the site at siteHost. Turnstile and reCAPTCHA return the page's
// own hostname. hCaptcha returns the domain registered for the sitekey: in
// production "091014.xyz" for pages on "tgbot.091014.xyz" (163 of 163
// answers after 2026-12-04), or "not-provided". Its hostname is accepted when
// it is the site's hostname or a parent domain of it (at least two labels,
// so a bare top-level domain never matches).
func captchaHostnameMatches(provider, reported, siteHost string) bool {
	if strings.EqualFold(reported, siteHost) {
		return true
	}
	if provider != "hcaptcha" {
		return false
	}
	if reported == hcaptchaHostnameNotProvided {
		return true
	}
	domain := strings.ToLower(strings.TrimSuffix(reported, "."))
	site := strings.ToLower(strings.TrimSuffix(siteHost, "."))
	return strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && strings.HasSuffix(site, "."+domain)
}

// providerCodesHint explains a provider's error codes to an administrator.
func providerCodesHint(codes any) string {
	var list []string
	if items, ok := codes.([]any); ok {
		for _, item := range items {
			list = append(list, fmt.Sprint(item))
		}
	}
	for _, code := range list {
		switch code {
		case "missing-input-secret", "invalid-input-secret":
			return "Secret 无效"
		case "sitekey-secret-mismatch":
			return "Site Key 与 Secret 不是同一组"
		case "invalid-sitekey":
			return "Site Key 无效"
		case "timeout-or-duplicate", "invalid-or-already-seen-response", "already-seen-response", "expired-input-response", "invalid-input-response", "missing-input-response":
			return "验证结果无效、已过期或已使用，请重新验证"
		}
	}
	if len(list) > 0 {
		return "验证服务拒绝了这次验证（错误码：" + strings.Join(list, ", ") + "）"
	}
	return "验证服务拒绝了这次验证"
}

func touchesCaptchaSettings(patch map[string]string) bool {
	for _, key := range captchaSettingKeys {
		if _, ok := patch[key]; ok {
			return true
		}
	}
	return false
}

// captchaChange compares the verification configuration before and after a
// settings patch is applied to the stored settings.
func (s *Server) captchaChange(stored, patch map[string]string) (current, candidate captchaConfig, changed bool) {
	merged := maps.Clone(stored)
	if merged == nil {
		merged = map[string]string{}
	}
	maps.Copy(merged, patch)
	current = captchaConfigFromValues(stored, s.cfg.FrontendOrigin)
	candidate = captchaConfigFromValues(merged, s.cfg.FrontendOrigin)
	return current, candidate, !current.sameVerification(candidate)
}

// verifyCaptchaChange allows a settings patch that changes how join requests
// are verified (provider, keys, reCAPTCHA action or minimum score) only when
// responseToken is a captcha answer made with the new configuration that
// passes the same checks as a join request. It returns the reason to show
// the administrator, or "" when the patch may be saved.
func (s *Server) verifyCaptchaChange(r *http.Request, stored, patch map[string]string, responseToken string) string {
	_, candidate, changed := s.captchaChange(stored, patch)
	if !changed {
		return ""
	}
	responseToken = strings.TrimSpace(responseToken)
	if responseToken == "" {
		return "修改人机验证配置前，需要先用新配置完成一次人机验证"
	}
	ok, err := s.checkCaptcha(r.Context(), candidate, responseToken, webutil.ClientIP(r, s.cfg.TrustedProxyCIDRs))
	if ok {
		return ""
	}
	var rejection *captchaRejection
	if errors.As(err, &rejection) {
		slog.Info("captcha settings change rejected", "admin_id", currentAdmin(r).ID, "reason", err.Error())
		return "新配置未通过验证，没有保存：" + rejection.hint
	}
	slog.Warn("captcha settings change could not be verified", "admin_id", currentAdmin(r).ID, "error", err)
	return "暂时无法连接人机验证服务，新配置没有保存，请稍后再试"
}
