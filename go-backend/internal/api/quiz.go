package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/verification"
	webutil "telegram-verify/go-backend/internal/web"
)

type quizToken struct {
	Token                      string
	UserID                     int64
	ChatID                     int64
	JoinRequestQueryID         string
	TGUserChatID               int64
	GroupMessageID             int64
	PrivateMessageID           int64
	TurnstileVerified          bool
	HumanVerificationCompleted bool
	ChannelJoinVerified        bool
	TelegramInitDataHash       string
	VerificationMode           string
	Username                   string
	FirstName                  string
	Used                       bool
	ExpiresAt                  time.Time
	Status                     string
}

func (s *Server) quizRoutes(router chi.Router) {
	router.Use(s.quizRateLimit)
	router.Get("/notice", s.quizNotice)
	router.Get("/appearance", s.appearance)
	router.Get("/config", s.quizConfig)
	router.Get("/status", s.quizStatus)
	router.Post("/validate-token", s.validateQuizToken)
	router.Post("/captcha-verify", s.captchaVerify)
	router.Post("/turnstile-verify", s.captchaVerify)
	router.Get("/questions", s.quizQuestions)
	router.Post("/submit", s.submitQuiz)
	router.Post("/channel-membership", s.channelMembership)
}

func (s *Server) quizNotice(w http.ResponseWriter, r *http.Request) {
	value, err := s.store.Setting(r.Context(), "notice_content", "")
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"notice_content": value})
}

func (s *Server) appearance(w http.ResponseWriter, r *http.Request) {
	values := map[string]string{}
	defaults := map[string]string{
		"site_name": "nmVerify", "site_logo_url": "", "site_font_url": "",
		"site_font_family": `"MiSans VF", MiSans, "PingFang SC", "Microsoft Yahei", HanHei SC, Arial, system-ui, sans-serif`,
	}
	for key, fallback := range defaults {
		value, err := s.store.Setting(r.Context(), key, fallback)
		if err != nil {
			internalError(w, err)
			return
		}
		values[key] = value
	}
	webutil.JSON(w, http.StatusOK, values)
}

func (s *Server) token(ctx context.Context, token string, allowUsed bool) (*quizToken, error) {
	row := s.store.DB().QueryRowContext(ctx, `
SELECT token,user_id,chat_id,COALESCE(join_request_query_id,''),COALESCE(tg_user_chat_id,0),COALESCE(group_message_id,0),COALESCE(private_message_id,0),
       COALESCE(turnstile_verified,0),COALESCE(human_verification_completed,0),COALESCE(channel_join_verified,0),
       COALESCE(telegram_init_data_hash,''),COALESCE(verification_mode,'full_quiz'),COALESCE(username,''),COALESCE(first_name,''),
       COALESCE(used,0),expires_at
FROM quiz_tokens WHERE token=?`, token)
	var item quizToken
	var turnstile, human, channel, used int
	err := row.Scan(&item.Token, &item.UserID, &item.ChatID, &item.JoinRequestQueryID, &item.TGUserChatID, &item.GroupMessageID, &item.PrivateMessageID, &turnstile, &human, &channel, &item.TelegramInitDataHash, &item.VerificationMode, &item.Username, &item.FirstName, &used, &item.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, webutil.Error{Status: http.StatusUnauthorized, Detail: "Invalid token"}
	}
	if err != nil {
		return nil, err
	}
	item.TurnstileVerified = turnstile != 0
	item.HumanVerificationCompleted = human != 0
	item.ChannelJoinVerified = channel != 0
	item.Used = used != 0
	if !allowUsed && item.Used {
		return nil, webutil.Error{Status: http.StatusConflict, Detail: "Token already used"}
	}
	if !allowUsed && !item.ExpiresAt.After(time.Now().UTC()) {
		return nil, webutil.Error{Status: http.StatusUnauthorized, Detail: "Token expired"}
	}
	if err := s.store.DB().QueryRowContext(ctx, "SELECT status FROM quiz_tokens WHERE token=?", token).Scan(&item.Status); err != nil {
		return nil, err
	}
	return &item, nil
}

func writeAPIError(w http.ResponseWriter, err error) {
	var apiErr webutil.Error
	if errors.As(err, &apiErr) {
		webutil.Detail(w, apiErr.Status, apiErr.Detail)
		return
	}
	internalError(w, err)
}

func (s *Server) quizConfig(w http.ResponseWriter, r *http.Request) {
	token, err := s.token(r.Context(), r.URL.Query().Get("token"), true)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	settings, err := s.store.GroupSettings(r.Context(), token.ChatID)
	if err != nil {
		internalError(w, err)
		return
	}
	mode := token.VerificationMode
	if mode == "" {
		mode = stringMapDefault(settings, "verification_mode", "full_quiz")
	}
	provider, _ := s.store.Setting(r.Context(), "captcha_provider", "turnstile")
	siteKey := ""
	switch provider {
	case "recaptcha_v3":
		siteKey, _ = s.store.Setting(r.Context(), "recaptcha_site_key", "")
	case "hcaptcha":
		siteKey, _ = s.store.Setting(r.Context(), "hcaptcha_site_key", "")
	default:
		provider = "turnstile"
		siteKey, _ = s.store.Setting(r.Context(), "cf_turnstile_site_key", "")
	}
	action, _ := s.store.Setting(r.Context(), "recaptcha_action", "telegram_join_verify")
	requiredID := strings.TrimSpace(stringMapDefault(settings, "required_channel_chat_id", ""))
	requiredURL := strings.TrimSpace(stringMapDefault(settings, "required_channel_url", ""))
	webutil.JSON(w, http.StatusOK, map[string]any{"notice_content": stringMapDefault(settings, "notice_content", ""), "verification_mode": mode, "captcha_provider": provider, "captcha_site_key": siteKey, "captcha_recaptcha_action": action, "turnstile_site_key": func() string {
		if provider == "turnstile" {
			return siteKey
		}
		return ""
	}(), "requires_questions": mode == "full_quiz", "requires_notice": mode == "full_quiz" || mode == "notice_turnstile", "requires_turnstile": mode == "full_quiz" || mode == "notice_turnstile" || mode == "turnstile_only", "requires_captcha": mode == "full_quiz" || mode == "notice_turnstile" || mode == "turnstile_only", "requires_channel_join": truthy(stringMapDefault(settings, "require_channel_join", "0")), "required_channel_url": requiredURL, "required_channel_label": channelLabel(requiredID, requiredURL)})
}

type tokenRequest struct {
	Token    string `json:"token"`
	InitData string `json:"init_data"`
}

func (s *Server) validateQuizToken(w http.ResponseWriter, r *http.Request) {
	var p tokenRequest
	if !decode(w, r, &p) {
		return
	}
	token, err := s.token(r.Context(), p.Token, true)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	user, hash, err := s.validateInitData(r.Context(), p.InitData, 24*time.Hour)
	if err != nil {
		webutil.Detail(w, http.StatusUnauthorized, err.Error())
		return
	}
	if telegramInt(user["id"]) != token.UserID {
		webutil.Detail(w, http.StatusForbidden, "This verification link belongs to another user")
		return
	}
	if _, err := s.store.DB().Exec(r.Context(), "UPDATE quiz_tokens SET telegram_init_data_hash=COALESCE(telegram_init_data_hash,?) WHERE token=?", hash, p.Token); err != nil {
		internalError(w, err)
		return
	}
	_ = s.logEvent(r.Context(), "verification", "mini_app_auth", token, map[string]any{"result": "success", "details_json": mustJSON(map[string]any{"verification_mode": token.VerificationMode})})
	group, _ := s.store.QueryMap(r.Context(), "SELECT COALESCE(title,'') AS title,COALESCE(username,'') AS username FROM `groups` WHERE chat_id=?", token.ChatID)
	webutil.JSON(w, http.StatusOK, map[string]any{"valid": true, "status": token.Status, "expired": !token.ExpiresAt.After(time.Now().UTC()), "approved": token.Status == "approved", "captcha_verified": token.TurnstileVerified, "first_name": nullableString(token.FirstName), "username": nullableString(token.Username), "group_name": fallbackString(stringValue(group["title"]), strconv.FormatInt(token.ChatID, 10)), "group_username": stringValue(group["username"]), "verification_mode": fallbackString(token.VerificationMode, "full_quiz"), "human_verification_completed": token.HumanVerificationCompleted, "channel_join_verified": token.ChannelJoinVerified})
}

type captchaRequest struct {
	Token         string `json:"token"`
	ResponseToken string `json:"response_token"`
	CFToken       string `json:"cf_token"`
	Provider      string `json:"provider"`
	Action        string `json:"action"`
}

func (s *Server) captchaVerify(w http.ResponseWriter, r *http.Request) {
	var p captchaRequest
	if !decode(w, r, &p) {
		return
	}
	release, ok := s.lockQuizToken(w, r, p.Token)
	if !ok {
		return
	}
	defer release()
	token, err := s.token(r.Context(), p.Token, false)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	if token.TelegramInitDataHash == "" {
		webutil.Detail(w, http.StatusUnauthorized, "Telegram Mini App authentication is required")
		return
	}
	if !s.requireQuizIdentity(w, r, token) {
		return
	}
	if token.HumanVerificationCompleted {
		webutil.Detail(w, http.StatusConflict, "Human verification is already completed")
		return
	}
	responseToken := p.ResponseToken
	if responseToken == "" {
		responseToken = p.CFToken
	}
	provider, err := s.store.Setting(r.Context(), "captcha_provider", "turnstile")
	if err != nil {
		internalError(w, err)
		return
	}
	if p.Provider != "" && p.Provider != provider {
		webutil.Detail(w, http.StatusBadRequest, "Captcha provider does not match server configuration")
		return
	}
	seenKey := fmt.Sprintf("%x", sha256.Sum256([]byte(provider+":"+responseToken)))
	if responseToken == "" {
		webutil.Detail(w, http.StatusBadRequest, "Captcha verification failed")
		return
	}
	if _, loaded := s.captchaSeen.Get(seenKey); loaded {
		webutil.Detail(w, http.StatusBadRequest, "Captcha verification failed")
		return
	}
	remoteIP := webutil.ClientIP(r, s.cfg.TrustedProxyCIDRs)
	captchaOK, err := s.verifyCaptcha(r.Context(), provider, responseToken, remoteIP, p.Action)
	if err != nil || !captchaOK {
		reason := "rejected"
		if err != nil {
			reason = truncate(err.Error(), 500)
		}
		_ = s.logEvent(r.Context(), "verification", "captcha_verify", token, map[string]any{"result": "failed", "reason": reason})
		webutil.Detail(w, http.StatusBadRequest, "Captcha verification failed")
		return
	}
	s.captchaSeen.Set(seenKey, true)
	if s.captchaChecks.Add(1)%1024 == 0 {
		s.captchaSeen.PruneExpired()
	}
	if err := s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), "INSERT IGNORE INTO captcha_consumed (token_hash,expires_at) VALUES (?,UTC_TIMESTAMP()+INTERVAL 10 MINUTE)", seenKey)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected != 1 {
			return webutil.Error{Status: http.StatusBadRequest, Detail: "Captcha already consumed"}
		}
		_, err = tx.ExecContext(r.Context(), "UPDATE quiz_tokens SET turnstile_verified=1 WHERE token=? AND used=0", p.Token)
		return err
	}); err != nil {
		internalError(w, err)
		return
	}
	_ = s.logEvent(r.Context(), "verification", "captcha_verify", token, map[string]any{"result": "success"})
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

// errCaptchaRejected marks a provider answer that did not pass our checks.
// Its message names the provider's error codes, hostname and challenge time
// (never the secret or the token) so failures can be told apart in the logs.
var errCaptchaRejected = errors.New("captcha rejected")

// hCaptcha returns this hostname when it does not know where the challenge
// was solved (documented: hostname comes from the browser, is not for
// authentication, and may be "not-provided" under high challenge traffic).
const hcaptchaHostnameNotProvided = "not-provided"

func (s *Server) verifyCaptcha(ctx context.Context, provider, token, remoteIP, action string) (bool, error) {
	endpoint := ""
	secretKey := ""
	switch provider {
	case "recaptcha_v3":
		endpoint = s.cfg.RecaptchaVerifyURL
		secretKey = "recaptcha_secret"
	case "hcaptcha":
		endpoint = s.cfg.HCaptchaVerifyURL
		secretKey = "hcaptcha_secret"
	default:
		provider = "turnstile"
		endpoint = s.cfg.TurnstileVerifyURL
		secretKey = "cf_turnstile_secret"
	}
	secret, err := s.store.Setting(ctx, secretKey, "")
	if err != nil || secret == "" {
		return false, err
	}
	form := url.Values{"secret": {secret}, "response": {token}}
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	if provider == "hcaptcha" {
		// hCaptcha's documented way to accept only tokens issued for our
		// sitekey (a mismatch reports sitekey-secret-mismatch).
		if siteKey, _ := s.store.Setting(ctx, "hcaptcha_site_key", ""); siteKey != "" {
			form.Set("sitekey", siteKey)
		}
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
		return false, fmt.Errorf("%s siteverify returned HTTP %d without JSON: %w", provider, resp.StatusCode, err)
	}
	hostname := stringValue(result["hostname"])
	rejected := func(why string) (bool, error) {
		return false, fmt.Errorf("%w: %s %s (error-codes=%v hostname=%q challenge_ts=%q)", errCaptchaRejected, provider, why, result["error-codes"], hostname, stringValue(result["challenge_ts"]))
	}
	if !boolMap(result, "success") {
		return rejected("success=false")
	}
	site, err := s.store.Setting(ctx, "site_url", s.cfg.FrontendOrigin)
	if err != nil {
		return false, err
	}
	parsed, err := url.Parse(site)
	if err != nil || parsed.Hostname() == "" {
		return rejected("site_url has no hostname")
	}
	hostnameKnown := !(provider == "hcaptcha" && hostname == hcaptchaHostnameNotProvided)
	if hostnameKnown && !strings.EqualFold(hostname, parsed.Hostname()) {
		return rejected("hostname differs from site_url " + parsed.Hostname())
	}
	issued, err := time.Parse(time.RFC3339, stringValue(result["challenge_ts"]))
	if err != nil || time.Since(issued) > 5*time.Minute || issued.After(time.Now().Add(30*time.Second)) {
		return rejected("challenge time missing or outside five minutes")
	}
	if provider == "turnstile" && stringValue(result["action"]) != "telegram_join_verify" {
		return rejected("action differs")
	}
	if provider == "recaptcha_v3" {
		expected, _ := s.store.Setting(ctx, "recaptcha_action", "telegram_join_verify")
		if expected != "" && stringValue(result["action"]) != expected {
			return rejected("action differs")
		}
		minimumText, _ := s.store.Setting(ctx, "recaptcha_min_score", "0.5")
		minimum, _ := strconv.ParseFloat(minimumText, 64)
		score, _ := strconv.ParseFloat(fmt.Sprint(result["score"]), 64)
		if score < minimum {
			return rejected(fmt.Sprintf("score %.2f below %.2f", score, minimum))
		}
		return true, nil
	}
	return true, nil
}

func (s *Server) quizQuestions(w http.ResponseWriter, r *http.Request) {
	release, ok := s.lockQuizToken(w, r, r.URL.Query().Get("token"))
	if !ok {
		return
	}
	defer release()
	token, err := s.token(r.Context(), r.URL.Query().Get("token"), false)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	if token.TelegramInitDataHash == "" {
		webutil.Detail(w, http.StatusUnauthorized, "Telegram Mini App authentication is required")
		return
	}
	if !s.requireQuizIdentity(w, r, token) {
		return
	}
	if token.HumanVerificationCompleted {
		webutil.Detail(w, http.StatusConflict, "Human verification is already completed")
		return
	}
	if !token.TurnstileVerified {
		webutil.Detail(w, http.StatusForbidden, "Captcha verification is required")
		return
	}
	if token.VerificationMode != "" && token.VerificationMode != "full_quiz" {
		webutil.JSON(w, http.StatusOK, map[string]any{"questions": []any{}})
		return
	}
	items, _, err := s.createQuizSnapshot(r.Context(), token)
	if err != nil {
		internalError(w, err)
		return
	}
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		options := item.Options
		public := make([]map[string]string, 0, len(options))
		for i, text := range options {
			public = append(public, map[string]string{"key": strconv.Itoa(i), "label": optionLabel(i), "text": text})
		}
		result = append(result, map[string]any{"id": item.ID, "content": item.Content, "options": public})
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"questions": result})
}

type submitRequest struct {
	Token   string           `json:"token"`
	Answers map[int64]string `json:"answers"`
}

func (s *Server) submitQuiz(w http.ResponseWriter, r *http.Request) {
	var p submitRequest
	if !decode(w, r, &p) {
		return
	}
	release, ok := s.lockQuizToken(w, r, p.Token)
	if !ok {
		return
	}
	defer release()
	token, err := s.token(r.Context(), p.Token, true)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	if token.TelegramInitDataHash == "" {
		webutil.Detail(w, http.StatusUnauthorized, "Telegram Mini App authentication is required")
		return
	}
	if !s.requireQuizIdentity(w, r, token) {
		return
	}
	if token.Used {
		var raw []byte
		if err := s.store.DB().QueryRowContext(r.Context(), "SELECT outcome_json FROM quiz_tokens WHERE token=?", token.Token).Scan(&raw); err != nil {
			internalError(w, err)
			return
		}
		if len(raw) > 0 && (token.Status == "approved" || token.Status == "declined") {
			var outcome map[string]any
			if json.Unmarshal(raw, &outcome) == nil {
				outcome["approved"] = token.Status == "approved"
				webutil.JSON(w, http.StatusOK, outcome)
				return
			}
		}
		webutil.Detail(w, http.StatusConflict, "Verification is no longer active")
		return
	}
	if !token.ExpiresAt.After(time.Now().UTC()) {
		webutil.Detail(w, http.StatusUnauthorized, "Token expired")
		return
	}
	r = r.WithContext(actions.WithEvent(r.Context(), s.store.DB(), "verify:"+token.Token))
	if token.VerificationMode == "auto_approve" {
		webutil.Detail(w, http.StatusConflict, "Join request already handled")
		return
	}
	if !token.TurnstileVerified {
		webutil.Detail(w, http.StatusForbidden, "Captcha verification is required")
		return
	}
	if token.VerificationMode == "notice_turnstile" || token.VerificationMode == "turnstile_only" {
		result, err := s.passWithoutQuestions(r.Context(), token)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		webutil.JSON(w, http.StatusOK, result)
		return
	}
	if len(p.Answers) == 0 {
		webutil.Detail(w, http.StatusBadRequest, "No answers submitted")
		return
	}
	questions, _, err := s.loadQuizSnapshot(r.Context(), token)
	if err != nil {
		internalError(w, err)
		return
	}
	correct, err := validateQuizAnswers(questions, p.Answers)
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := s.grade(r.Context(), token, p.Answers, correct)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, result)
}

func (s *Server) grade(ctx context.Context, token *quizToken, submitted map[int64]string, correct map[int64]string) (map[string]any, error) {
	total := len(correct)
	if total == 0 {
		return nil, webutil.Error{Status: http.StatusBadRequest, Detail: "No valid questions submitted"}
	}
	correctCount := 0
	for id, answer := range correct {
		if strings.EqualFold(strings.TrimSpace(submitted[id]), answer) {
			correctCount++
		}
	}
	_, required, err := s.loadQuizSnapshot(ctx, token)
	if err != nil {
		return nil, err
	}
	passed := correctCount >= required
	err = s.store.DB().InTx(ctx, func(tx *sql.Tx) error {
		var existing []byte
		if err := tx.QueryRowContext(ctx, "SELECT submitted_answers FROM quiz_tokens WHERE token=? FOR UPDATE", token.Token).Scan(&existing); err != nil {
			return err
		}
		if len(existing) > 0 {
			var prior map[int64]string
			if err := json.Unmarshal(existing, &prior); err != nil {
				return err
			}
			if mustJSON(prior) != mustJSON(submitted) {
				return webutil.Error{Status: http.StatusConflict, Detail: "Answers already submitted"}
			}
			return nil
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO quiz_logs (verification_token,user_id,chat_id,username,first_name,total,correct,passed) VALUES (?,?,?,?,?,?,?,?)", token.Token, token.UserID, token.ChatID, nullableString(token.Username), nullableString(token.FirstName), total, correctCount, boolInt(passed)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE quiz_tokens SET submitted_answers=?,human_verification_completed=?,status='graded' WHERE token=? AND used=0", mustJSON(submitted), boolInt(passed), token.Token)
		return err
	})
	if err != nil {
		return nil, err
	}
	approved := false
	channelRequired := false
	channelVerified := false
	cooldownSeconds := 0
	initialOutcome := map[string]any{"passed": passed, "approved": false, "human_verification_completed": passed, "correct": correctCount, "total": total, "required_correct_count": required, "score": math.Round(float64(correctCount)/float64(total)*10000) / 10000}
	if _, err := s.store.DB().Exec(ctx, "UPDATE quiz_tokens SET outcome_json=? WHERE token=?", mustJSON(initialOutcome), token.Token); err != nil {
		return nil, err
	}
	if passed {
		if _, err := s.store.DB().Exec(ctx, "UPDATE quiz_tokens SET human_verification_completed=1 WHERE token=? AND used=0", token.Token); err != nil {
			return nil, err
		}
		token.HumanVerificationCompleted = true
		completion, err := s.finalize(ctx, token)
		if err != nil {
			return nil, err
		}
		approved = completion.Approved
		channelRequired = completion.ChannelRequired
		channelVerified = completion.ChannelVerified
	} else {
		cooldownText, _ := s.store.GroupSetting(ctx, token.ChatID, "cooldown_minutes", "10")
		minutes, _ := strconv.Atoi(cooldownText)
		if minutes < 0 {
			minutes = 0
		}
		cooldownSeconds = minutes * 60
		if err := s.resolveJoin(verification.WithCompletion(ctx, "failure", cooldownSeconds), token, "decline"); err != nil {
			return nil, err
		}
	}
	score := math.Round(float64(correctCount)/float64(total)*10000) / 10000
	_ = s.logEvent(ctx, "verification", "quiz_submit", token, map[string]any{"result": func() string {
		if passed {
			return "passed"
		}
		return "failed"
	}(), "action": func() string {
		if approved {
			return "approve"
		}
		if passed {
			return "await_channel_join"
		}
		return "decline"
	}(), "details_json": mustJSON(map[string]any{"total": total, "correct": correctCount, "required_correct_count": required, "submitted": submitted, "correct_answers": correct})})
	outcome := map[string]any{"passed": passed, "approved": approved, "human_verification_completed": passed, "channel_join_required": channelRequired, "channel_join_verified": channelVerified, "correct": correctCount, "total": total, "score": score, "required_correct_count": required, "cooldown_seconds": cooldownSeconds}
	_, err = s.store.DB().Exec(ctx, "UPDATE quiz_tokens SET outcome_json=? WHERE token=?", mustJSON(outcome), token.Token)
	return outcome, err
}

func (s *Server) passWithoutQuestions(ctx context.Context, token *quizToken) (map[string]any, error) {
	if _, err := s.store.DB().Exec(ctx, "INSERT IGNORE INTO quiz_logs (verification_token,user_id,chat_id,username,first_name,total,correct,passed) VALUES (?,?,?,?,?,0,0,1)", token.Token, token.UserID, token.ChatID, nullableString(token.Username), nullableString(token.FirstName)); err != nil {
		return nil, err
	}
	if _, err := s.store.DB().Exec(ctx, "UPDATE quiz_tokens SET human_verification_completed=1 WHERE token=? AND used=0", token.Token); err != nil {
		return nil, err
	}
	token.HumanVerificationCompleted = true
	if _, err := s.store.DB().Exec(ctx, "UPDATE quiz_tokens SET outcome_json=? WHERE token=?", mustJSON(map[string]any{"passed": true, "approved": false, "human_verification_completed": true, "correct": 0, "total": 0, "score": 1, "cooldown_seconds": 0}), token.Token); err != nil {
		return nil, err
	}
	completion, err := s.finalize(ctx, token)
	if err != nil {
		return nil, err
	}
	return map[string]any{"passed": true, "approved": completion.Approved, "human_verification_completed": true, "channel_join_required": completion.ChannelRequired, "channel_join_verified": completion.ChannelVerified, "correct": 0, "total": 0, "score": 1, "cooldown_seconds": 0}, nil
}

type completion struct{ Approved, ChannelRequired, ChannelVerified, MessageDeleted bool }

func (s *Server) finalize(ctx context.Context, token *quizToken) (completion, error) {
	requiredText, err := s.store.GroupSetting(ctx, token.ChatID, "require_channel_join", "0")
	if err != nil {
		return completion{}, err
	}
	required := truthy(requiredText)
	verified := false
	if required {
		target, err := s.store.GroupSetting(ctx, token.ChatID, "required_channel_chat_id", "")
		if err != nil {
			return completion{}, err
		}
		if target != "" {
			var chat any = target
			if parsed, err := strconv.ParseInt(target, 10, 64); err == nil {
				chat = parsed
			}
			member, err := s.telegram.GetChatMember(ctx, chat, token.UserID)
			if err != nil {
				return completion{}, err
			}
			verified = activeMember(member)
		}
	}
	if _, err := s.store.DB().Exec(ctx, "UPDATE quiz_tokens SET channel_join_verified=? WHERE token=? AND used=0", verified, token.Token); err != nil {
		return completion{}, err
	}
	if !verificationReady(token.HumanVerificationCompleted, required, verified) {
		if token.HumanVerificationCompleted && required && !verified {
			if err := s.sendChannelJoinReminder(ctx, token); err != nil {
				slog.Warn("channel join reminder failed", "token", token.Token, "chat_id", token.ChatID, "user_id", token.UserID, "error", err)
			}
		}
		return completion{ChannelRequired: required, ChannelVerified: verified}, nil
	}
	if err := s.resolveJoin(ctx, token, "approve"); err != nil {
		return completion{}, err
	}
	return completion{Approved: true, ChannelRequired: required, ChannelVerified: verified}, nil
}

func verificationReady(humanCompleted, channelRequired, channelVerified bool) bool {
	return humanCompleted && (!channelRequired || channelVerified)
}

func (s *Server) channelMembership(w http.ResponseWriter, r *http.Request) {
	var p tokenRequest
	if !decode(w, r, &p) {
		return
	}
	release, ok := s.lockQuizToken(w, r, p.Token)
	if !ok {
		return
	}
	defer release()
	record, err := s.token(r.Context(), p.Token, true)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	if record.TelegramInitDataHash == "" {
		webutil.Detail(w, http.StatusUnauthorized, "Telegram Mini App authentication is required")
		return
	}
	if !s.requireQuizIdentity(w, r, record) {
		return
	}
	if record.Used {
		if record.Status == "approved" {
			webutil.JSON(w, http.StatusOK, map[string]any{"joined": true, "approved": true, "human_verification_completed": true, "channel_join_required": true, "channel_join_verified": true, "group_message_deleted": true})
			return
		}
		webutil.Detail(w, http.StatusConflict, "Token already used")
		return
	}
	if !record.ExpiresAt.After(time.Now().UTC()) {
		webutil.Detail(w, http.StatusUnauthorized, "Token expired")
		return
	}
	requiredText, _ := s.store.GroupSetting(r.Context(), record.ChatID, "require_channel_join", "0")
	if !truthy(requiredText) {
		completion, err := s.finalize(r.Context(), record)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		webutil.JSON(w, http.StatusOK, map[string]any{"joined": true, "approved": completion.Approved, "human_verification_completed": record.HumanVerificationCompleted, "channel_join_required": false, "channel_join_verified": false, "group_message_deleted": completion.MessageDeleted})
		return
	}
	target, _ := s.store.GroupSetting(r.Context(), record.ChatID, "required_channel_chat_id", "")
	target = strings.TrimSpace(target)
	if target == "" {
		webutil.Detail(w, http.StatusServiceUnavailable, "管理员尚未配置需要加入的频道或群组")
		return
	}
	var chat any = target
	if parsed, err := strconv.ParseInt(target, 10, 64); err == nil {
		chat = parsed
	}
	member, err := s.telegram.GetChatMember(r.Context(), chat, record.UserID)
	if err != nil {
		webutil.Detail(w, http.StatusBadGateway, "机器人无法检查成员身份，请确认机器人已加入目标频道或群组并拥有管理员权限")
		return
	}
	joined := activeMember(member)
	if !joined {
		if _, err := s.store.DB().Exec(r.Context(), "UPDATE quiz_tokens SET channel_join_verified=0 WHERE token=? AND used=0", record.Token); err != nil {
			internalError(w, err)
			return
		}
		webutil.JSON(w, http.StatusOK, map[string]any{"joined": false, "approved": false, "human_verification_completed": record.HumanVerificationCompleted, "channel_join_required": true, "channel_join_verified": false, "group_message_deleted": false})
		return
	}
	if _, err := s.store.DB().Exec(r.Context(), "UPDATE quiz_tokens SET channel_join_verified=1 WHERE token=? AND used=0", record.Token); err != nil {
		internalError(w, err)
		return
	}
	record.ChannelJoinVerified = true
	completion, err := s.finalize(r.Context(), record)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"joined": true, "approved": completion.Approved, "human_verification_completed": record.HumanVerificationCompleted, "channel_join_required": true, "channel_join_verified": true, "group_message_deleted": completion.MessageDeleted})
}

func (s *Server) lockQuizToken(w http.ResponseWriter, r *http.Request, token string) (func(), bool) {
	if strings.TrimSpace(token) == "" {
		webutil.Detail(w, http.StatusUnauthorized, "Invalid token")
		return nil, false
	}
	record, err := s.token(r.Context(), token, true)
	if err != nil {
		writeAPIError(w, err)
		return nil, false
	}
	if !s.requireQuizIdentity(w, r, record) {
		return nil, false
	}
	if !s.allowVerificationUser(r, record) {
		w.Header().Set("Retry-After", "60")
		webutil.Detail(w, http.StatusTooManyRequests, "verification_rate_limited")
		return nil, false
	}
	release, err := verification.LockToken(r.Context(), s.store.DB(), token)
	if errors.Is(err, database.ErrLockUnavailable) {
		w.Header().Set("Retry-After", "4")
		webutil.JSON(w, http.StatusConflict, map[string]any{
			"detail":     "Verification is already being processed",
			"code":       "verification_busy",
			"request_id": w.Header().Get("X-Request-ID"),
		})
		return nil, false
	}
	if err != nil {
		internalError(w, err)
		return nil, false
	}
	return release, true
}

func (s *Server) resolveJoin(ctx context.Context, token *quizToken, result string) error {
	return verification.Decide(ctx, s.store.DB(), s.telegram, token.Token, result)
}

func (s *Server) banVerificationFailure(ctx context.Context, token *quizToken, cooldownSeconds int) error {
	if cooldownSeconds <= 0 {
		return nil
	}
	if cooldownSeconds < 60 || cooldownSeconds > 30*24*3600 {
		return fmt.Errorf("invalid verification cooldown")
	}
	_, err := s.store.DB().Exec(ctx, `INSERT INTO verification_cooldowns (chat_id,user_id,until_at) VALUES (?,?,UTC_TIMESTAMP()+INTERVAL ? SECOND) ON DUPLICATE KEY UPDATE until_at=VALUES(until_at)`, token.ChatID, token.UserID, cooldownSeconds)
	if err != nil {
		return err
	}
	member, err := s.telegram.GetChatMember(ctx, token.ChatID, token.UserID)
	if err != nil {
		return err
	}
	if activeMember(member) {
		return nil
	}
	until := time.Now().UTC().Add(time.Duration(cooldownSeconds) * time.Second)
	return s.telegram.BanChatMemberUntil(ctx, token.ChatID, token.UserID, &until, false)
}

func (s *Server) sendChannelJoinReminder(ctx context.Context, token *quizToken) error {
	channelID, _ := s.store.GroupSetting(ctx, token.ChatID, "required_channel_chat_id", "")
	channelURL, _ := s.store.GroupSetting(ctx, token.ChatID, "required_channel_url", "")
	label := channelLabel(strings.TrimSpace(channelID), strings.TrimSpace(channelURL))
	if label == "" {
		label = "指定频道或群组"
	}
	text := fmt.Sprintf("%s，身份验证已完成。\n\n请加入 <b>%s</b>，确认成员身份后入群申请将自动批准。", htmlMention(token.UserID, token.Username, token.FirstName), htmlEscape(label))
	extra := map[string]any{"parse_mode": "HTML"}
	if strings.TrimSpace(channelURL) != "" {
		extra["reply_markup"] = map[string]any{"inline_keyboard": [][]map[string]string{{{"text": "加入指定频道/群组", "url": channelURL}}}}
	}
	targets := []int64{}
	if token.TGUserChatID != 0 {
		targets = append(targets, token.TGUserChatID)
	}
	if token.UserID != token.TGUserChatID {
		targets = append(targets, token.UserID)
	}
	var lastErr error
	for _, target := range targets {
		message, err := s.telegram.SendMessage(ctx, target, truncate(text, 4096), extra)
		if err != nil {
			lastErr = err
			continue
		}
		messageID := telegramInt(message["message_id"])
		if messageID <= 0 {
			lastErr = errors.New("Telegram reminder response has no message_id")
			continue
		}
		oldMessageID, oldTarget := token.PrivateMessageID, token.TGUserChatID
		if oldTarget == 0 {
			oldTarget = token.UserID
		}
		if err := verification.RecordMessage(ctx, s.store.DB(), token.Token, "private", target, messageID); err != nil {
			return err
		}
		token.PrivateMessageID = messageID
		token.TGUserChatID = target
		if oldMessageID > 0 && (oldTarget != target || oldMessageID != messageID) {
			s.deleteVerificationMessageTarget(ctx, oldTarget, oldMessageID, "private")
		}
		return nil
	}
	if lastErr != nil {
		return lastErr
	}
	return errors.New("verification user has no private chat target")
}

func (s *Server) deleteVerificationMessage(ctx context.Context, token *quizToken) bool {
	groupDeleted := false
	if token.GroupMessageID > 0 {
		groupDeleted = s.deleteVerificationMessageTarget(ctx, token.ChatID, token.GroupMessageID, "group")
	}
	if token.PrivateMessageID > 0 {
		privateChatID := token.TGUserChatID
		if privateChatID == 0 {
			privateChatID = token.UserID
		}
		s.deleteVerificationMessageTarget(ctx, privateChatID, token.PrivateMessageID, "private")
	}
	return groupDeleted
}

func (s *Server) deleteVerificationMessageTarget(ctx context.Context, chatID, messageID int64, scope string) bool {
	if err := s.telegram.DeleteMessage(ctx, chatID, messageID); err == nil {
		_, _ = s.store.DB().Exec(ctx, "DELETE FROM bot_message_delete_queue WHERE chat_id=? AND message_id=?", chatID, messageID)
		return true
	} else {
		_, queueErr := s.store.DB().Exec(ctx, `INSERT INTO bot_message_delete_queue (chat_id,message_id,delete_at,attempts,last_error) VALUES (?,?,UTC_TIMESTAMP(),0,?) ON DUPLICATE KEY UPDATE delete_at=UTC_TIMESTAMP(),attempts=0,last_error=VALUES(last_error)`, chatID, messageID, truncate(err.Error(), 1000))
		slog.Warn("verification message delete failed; queued for retry", "scope", scope, "chat_id", chatID, "message_id", messageID, "error", err, "queue_error", queueErr)
		return false
	}
}

func (s *Server) sendVerificationNotifications(ctx context.Context, token *quizToken, kind string, cooldown int) (map[string]bool, error) {
	result := map[string]bool{"group": false, "private": false}
	group, _ := s.store.QueryMap(ctx, "SELECT COALESCE(title,'') AS title FROM `groups` WHERE chat_id=?", token.ChatID)
	values := map[string]string{"username": htmlMention(token.UserID, token.Username, token.FirstName), "user_id": htmlID(token.UserID), "group_name": htmlEscape(stringValue(group["title"])), "cooldown": formatDuration(cooldown)}
	for _, scope := range []string{"group", "private"} {
		enabled, _ := s.store.GroupSetting(ctx, token.ChatID, "verification_"+kind+"_"+scope+"_enabled", "1")
		if !truthy(enabled) {
			continue
		}
		template, _ := s.store.GroupSetting(ctx, token.ChatID, "verification_"+kind+"_"+scope+"_message", "")
		if strings.TrimSpace(template) == "" {
			continue
		}
		text := renderTemplate(template, values)
		buttonsText, _ := s.store.GroupSetting(ctx, token.ChatID, "verification_"+kind+"_"+scope+"_buttons", "[]")
		var buttons []map[string]string
		_ = json.Unmarshal([]byte(buttonsText), &buttons)
		rows := [][]map[string]string{}
		for i := 0; i < len(buttons) && i < 8; i += 2 {
			end := minInt(i+2, len(buttons))
			rows = append(rows, buttons[i:end])
		}
		extra := map[string]any{"parse_mode": "HTML"}
		if len(rows) > 0 {
			extra["reply_markup"] = map[string]any{"inline_keyboard": rows}
		}
		targets := []int64{token.ChatID}
		if scope == "private" {
			targets = []int64{}
			if token.TGUserChatID != 0 {
				targets = append(targets, token.TGUserChatID)
			}
			if token.UserID != token.TGUserChatID {
				targets = append(targets, token.UserID)
			}
		}
		for _, target := range targets {
			message, err := s.telegram.SendMessage(ctx, target, truncate(text, 4096), extra)
			if err != nil {
				continue
			}
			messageID := telegramInt(message["message_id"])
			_ = s.enqueueDelete(ctx, target, messageID, 30*time.Second)
			result[scope] = true
			break
		}
	}
	return result, nil
}

func (s *Server) enqueueDelete(ctx context.Context, chatID, messageID int64, policy time.Duration) error {
	enabled, _ := s.store.Setting(ctx, "self_delete_enabled", "0")
	delay := policy
	if truthy(enabled) {
		minutesText, _ := s.store.Setting(ctx, "self_delete_minutes", "5")
		minutes, _ := strconv.Atoi(minutesText)
		if minutes < 1 {
			minutes = 1
		}
		delay = time.Duration(minutes) * time.Minute
	}
	_, err := s.store.DB().Exec(ctx, `INSERT INTO bot_message_delete_queue (chat_id,message_id,delete_at,attempts,last_error) VALUES (?,?,?,0,NULL) ON DUPLICATE KEY UPDATE delete_at=VALUES(delete_at),attempts=0,last_error=NULL`, chatID, messageID, time.Now().UTC().Add(delay))
	return err
}

func (s *Server) logEvent(ctx context.Context, category, event string, token *quizToken, fields map[string]any) error {
	_, err := s.store.DB().Exec(ctx, `INSERT INTO admin_logs (category,event_type,chat_id,user_id,username,first_name,action,result,reason,details_json) VALUES (?,?,?,?,?,?,?,?,?,?)`, category, event, token.ChatID, token.UserID, nullableString(token.Username), nullableString(token.FirstName), fields["action"], fields["result"], fields["reason"], fields["details_json"])
	return err
}

func activeMember(member map[string]any) bool {
	status := stringValue(member["status"])
	return status == "creator" || status == "administrator" || status == "member" || (status == "restricted" && boolAny(member["is_member"]) != 0)
}
func questionOptions(item map[string]any) []string {
	var options []string
	if raw := stringValue(item["options_json"]); raw != "" {
		_ = json.Unmarshal([]byte(raw), &options)
	}
	if len(options) == 0 {
		for _, key := range []string{"option_a", "option_b", "option_c", "option_d"} {
			if value := stringValue(item[key]); value != "" {
				options = append(options, value)
			}
		}
	}
	return options
}
func stringMapDefault(values map[string]string, key, fallback string) string {
	if value := values[key]; value != "" {
		return value
	}
	return fallback
}
func boolMap(values map[string]any, key string) bool { return boolAny(values[key]) != 0 }
func channelLabel(id, rawURL string) string {
	if strings.HasPrefix(id, "@") {
		return id
	}
	if parsed, err := url.Parse(rawURL); err == nil && strings.Contains(parsed.Host, "t.me") {
		part := strings.Trim(strings.TrimSpace(parsed.Path), "/")
		if part != "" && !strings.HasPrefix(part, "+") {
			return "@" + part
		}
	}
	return "指定频道或群组"
}
func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
func fallbackString(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
func mustJSON(value any) string { body, _ := json.Marshal(value); return string(body) }
func renderTemplate(template string, values map[string]string) string {
	result := template
	for key, value := range values {
		result = strings.ReplaceAll(result, "{"+key+"}", value)
	}
	return result
}
func htmlMention(id int64, username, name string) string {
	label := strings.TrimSpace(name)
	if username != "" {
		label = "@" + strings.TrimPrefix(username, "@")
	} else if label == "" {
		label = strconv.FormatInt(id, 10)
	}
	return `<a href="tg://user?id=` + strconv.FormatInt(id, 10) + `">` + htmlEscape(label) + `</a>`
}
func htmlID(id int64) string {
	value := strconv.FormatInt(id, 10)
	return `<a href="tg://user?id=` + value + `">` + value + `</a>`
}
func htmlEscape(value string) string {
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return replacer.Replace(value)
}
func formatDuration(seconds int) string {
	if seconds <= 0 {
		return "冷却时间结束"
	}
	if seconds%3600 == 0 {
		return fmt.Sprintf("%d 小时", seconds/3600)
	}
	if seconds%60 == 0 {
		return fmt.Sprintf("%d 分钟", seconds/60)
	}
	return fmt.Sprintf("%d 秒", seconds)
}
