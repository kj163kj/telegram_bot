package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/configuration"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
	webutil "telegram-verify/go-backend/internal/web"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var payload loginRequest
	if !decode(w, r, &payload) {
		return
	}
	if !s.allowPasswordLogin(r, payload.Username) {
		w.Header().Set("Retry-After", "60")
		webutil.Detail(w, http.StatusTooManyRequests, "Too many login attempts")
		return
	}
	if strings.EqualFold(strings.TrimSpace(payload.Username), "admin") && payload.Password == "123456" {
		s.recordPasswordResult(r, payload.Username, false)
		webutil.Detail(w, http.StatusUnauthorized, "Invalid username or password")
		return
	}
	admin, err := s.store.AdminByUsername(r.Context(), payload.Username)
	if err != nil {
		internalError(w, err)
		return
	}
	// An account that never completed first login has no password of its own,
	// whatever its role: it signs in through Telegram or a Passkey only.
	if admin == nil || !admin.Active || !admin.FirstLoginCompleted || !auth.VerifyPassword(payload.Password, admin.PasswordHash) {
		s.recordPasswordResult(r, payload.Username, false)
		webutil.Detail(w, http.StatusUnauthorized, "Invalid username or password")
		return
	}
	s.recordPasswordResult(r, payload.Username, true)
	s.writeLogin(w, r.Context(), *admin, false)
}

func (s *Server) writeLogin(w http.ResponseWriter, ctx context.Context, admin auth.Admin, requiresSetup bool) {
	token, err := s.auth.CreateToken(admin)
	if err != nil {
		internalError(w, err)
		return
	}
	chatIDs, err := s.authorizedChatIDs(ctx, admin)
	if err != nil {
		internalError(w, err)
		return
	}
	user := auth.PublicAdmin(admin)
	user["chat_ids"] = emptyInt64Slice(chatIDs)
	response := map[string]any{"access_token": token, "token_type": "bearer", "user": user}
	if requiresSetup {
		response["requires_setup"] = true
	} else {
		response["requires_setup"] = false
	}
	webutil.JSON(w, http.StatusOK, response)
}

func emptyInt64Slice(values []int64) []int64 {
	if values == nil {
		return []int64{}
	}
	return values
}

// adminTelegramLoginMaxAge bounds how long signed Telegram login data opens a
// back-office session. Widget data travels in the page URL (browser history,
// proxy logs), so a leaked copy must expire quickly.
const adminTelegramLoginMaxAge = time.Hour

type telegramLoginRequest struct {
	InitData  string         `json:"init_data"`
	LoginData map[string]any `json:"login_data"`
}

func (s *Server) telegramLogin(w http.ResponseWriter, r *http.Request) {
	if !s.allowTelegramLogin(r) {
		w.Header().Set("Retry-After", "60")
		webutil.Detail(w, http.StatusTooManyRequests, "Too many login attempts")
		return
	}
	var payload telegramLoginRequest
	if !decode(w, r, &payload) {
		return
	}
	var user map[string]any
	var err error
	if payload.InitData != "" {
		user, _, err = s.validateInitData(r.Context(), payload.InitData, adminTelegramLoginMaxAge)
	} else if len(payload.LoginData) > 0 {
		user, err = s.validateLoginWidget(r.Context(), payload.LoginData, adminTelegramLoginMaxAge)
	} else {
		webutil.Detail(w, http.StatusUnauthorized, "Telegram login data is required")
		return
	}
	if err != nil {
		webutil.Detail(w, http.StatusUnauthorized, err.Error())
		return
	}
	admin, err := s.ensureTelegramAdmin(r.Context(), user)
	if err != nil {
		internalError(w, err)
		return
	}
	if admin == nil || !admin.Active {
		webutil.Detail(w, http.StatusForbidden, "该 Telegram 用户未被配置为群组管理员")
		return
	}
	s.writeLogin(w, r.Context(), *admin, !admin.FirstLoginCompleted)
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	values, err := s.store.Settings(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	provider := values["captcha_provider"]
	if provider == "" {
		provider = "turnstile"
	}
	keys := map[string][2]string{
		"turnstile":    {values["cf_turnstile_site_key"], values["cf_turnstile_secret"]},
		"recaptcha_v3": {values["recaptcha_site_key"], values["recaptcha_secret"]},
		"hcaptcha":     {values["hcaptcha_site_key"], values["hcaptcha_secret"]},
	}
	pair, validProvider := keys[provider]
	hasCaptcha := validProvider && pair[0] != "" && pair[1] != ""
	hasBotToken := strings.TrimSpace(values["bot_token"]) != ""
	hasSiteURL := strings.TrimSpace(values["site_url"]) != ""
	setupKeys := []string{"bot_token", "site_url", "captcha_provider", "cf_turnstile_site_key", "cf_turnstile_secret", "recaptcha_site_key", "recaptcha_secret", "recaptcha_min_score", "recaptcha_action", "hcaptcha_site_key", "hcaptcha_secret"}
	setupValues := make(map[string]string, len(setupKeys))
	for _, key := range setupKeys {
		setupValues[key] = values[key]
	}
	secretState := map[string]bool{}
	for _, key := range secretSettingKeys {
		secretState[key] = values[key] != ""
		delete(setupValues, key)
	}
	webutil.JSON(w, http.StatusOK, map[string]any{
		"setup_required": values["setup_completed"] != "1" || !hasBotToken || !hasSiteURL || !hasCaptcha,
		"has_bot_token":  hasBotToken,
		"has_site_url":   hasSiteURL,
		"has_captcha":    hasCaptcha,
		"values":         setupValues,
		"has_secret":     secretState,
	})
}

type initialSetupRequest struct {
	BotToken          string `json:"bot_token"`
	SiteURL           string `json:"site_url"`
	CaptchaProvider   string `json:"captcha_provider"`
	TurnstileSiteKey  string `json:"cf_turnstile_site_key"`
	TurnstileSecret   string `json:"cf_turnstile_secret"`
	RecaptchaSiteKey  string `json:"recaptcha_site_key"`
	RecaptchaSecret   string `json:"recaptcha_secret"`
	RecaptchaMinScore string `json:"recaptcha_min_score"`
	RecaptchaAction   string `json:"recaptcha_action"`
	HCaptchaSiteKey   string `json:"hcaptcha_site_key"`
	HCaptchaSecret    string `json:"hcaptcha_secret"`
	Username          string `json:"username"`
	CurrentPassword   string `json:"current_password"`
	NewPassword       string `json:"new_password"`
}

func (s *Server) initialSetup(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var payload initialSetupRequest
	if !decode(w, r, &payload) {
		return
	}
	admin := currentAdmin(r)
	existing, err := s.store.AdminByID(r.Context(), admin.ID)
	if err != nil || existing == nil {
		internalError(w, err)
		return
	}
	if len(strings.TrimSpace(payload.Username)) < 2 || len(payload.NewPassword) < 16 || len(payload.NewPassword) > 72 {
		webutil.Detail(w, http.StatusBadRequest, "用户名至少需要 2 个字符，密码需要 16-72 字节")
		return
	}
	if !auth.VerifyPassword(payload.CurrentPassword, existing.PasswordHash) {
		webutil.Detail(w, http.StatusBadRequest, "当前密码不正确")
		return
	}
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(payload.SiteURL), "/"))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		webutil.Detail(w, http.StatusBadRequest, "站点地址必须是完整的 http 或 https 地址")
		return
	}
	providerKeys := map[string][2]string{
		"turnstile":    {strings.TrimSpace(payload.TurnstileSiteKey), strings.TrimSpace(payload.TurnstileSecret)},
		"recaptcha_v3": {strings.TrimSpace(payload.RecaptchaSiteKey), strings.TrimSpace(payload.RecaptchaSecret)},
		"hcaptcha":     {strings.TrimSpace(payload.HCaptchaSiteKey), strings.TrimSpace(payload.HCaptchaSecret)},
	}
	selected, ok := providerKeys[payload.CaptchaProvider]
	settings, err := s.store.Settings(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	secretKey := map[string]string{"turnstile": "cf_turnstile_secret", "recaptcha_v3": "recaptcha_secret", "hcaptcha": "hcaptcha_secret"}[payload.CaptchaProvider]
	if selected[1] == "" {
		selected[1] = settings[secretKey]
	}
	if !ok || selected[0] == "" || selected[1] == "" {
		webutil.Detail(w, http.StatusBadRequest, "请填写当前验证码供应商的 Site Key 和 Secret")
		return
	}
	hash, err := auth.HashPassword(payload.NewPassword)
	if err != nil {
		internalError(w, err)
		return
	}
	values := map[string]string{
		"bot_token": strings.TrimSpace(payload.BotToken), "site_url": strings.TrimRight(strings.TrimSpace(payload.SiteURL), "/"),
		"captcha_provider": payload.CaptchaProvider, "cf_turnstile_site_key": strings.TrimSpace(payload.TurnstileSiteKey),
		"cf_turnstile_secret": strings.TrimSpace(payload.TurnstileSecret), "recaptcha_site_key": strings.TrimSpace(payload.RecaptchaSiteKey),
		"recaptcha_secret": strings.TrimSpace(payload.RecaptchaSecret), "recaptcha_min_score": strings.TrimSpace(payload.RecaptchaMinScore),
		"recaptcha_action": strings.TrimSpace(payload.RecaptchaAction), "hcaptcha_site_key": strings.TrimSpace(payload.HCaptchaSiteKey),
		"hcaptcha_secret": strings.TrimSpace(payload.HCaptchaSecret),
	}
	for _, key := range secretSettingKeys {
		if values[key] == "" {
			delete(values, key)
		}
	}
	if settings["setup_completed"] == "1" {
		// Once set up, a working captcha configuration only changes in the
		// settings page, which proves the new one with a real captcha answer.
		if current, _, changed := s.captchaChange(settings, values); changed && current.usable() {
			webutil.Detail(w, http.StatusBadRequest, "初始化已完成，请在「总设置 → 人机验证」中修改人机验证配置，保存前需要用新配置完成一次验证")
			return
		}
	}
	if values["bot_token"] == "" && settings["bot_token"] == "" {
		webutil.Detail(w, http.StatusBadRequest, "Bot Token is required")
		return
	}
	if err := configuration.ValidatePatch(values, false); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	values["setup_completed"] = "1"
	_, err = configuration.Write(r.Context(), s.store.DB(), "settings", false, nil, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), "UPDATE admins SET username = ?, password_hash = ?, first_login_completed = 1 WHERE id = ? AND role = 'super_admin' AND active = 1 AND password_hash=?", strings.TrimSpace(payload.Username), hash, admin.ID, existing.PasswordHash)
		if err != nil {
			return err
		}
		changed, _ := result.RowsAffected()
		if changed != 1 {
			return store.ErrNotFound
		}
		for key, value := range values {
			if _, err := tx.ExecContext(r.Context(), "INSERT INTO settings (`key`,value) VALUES (?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)", key, value); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(r.Context(), "UPDATE admin_sessions SET revoked_at=UTC_TIMESTAMP() WHERE admin_id=?", admin.ID)
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			webutil.Detail(w, http.StatusNotFound, "管理员不存在")
		} else {
			internalError(w, err)
		}
		return
	}
	s.store.InvalidateAll()
	updated, err := s.store.AdminByID(r.Context(), admin.ID)
	if err != nil || updated == nil {
		internalError(w, err)
		return
	}
	s.writeLogin(w, r.Context(), *updated, false)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	admin := currentAdmin(r)
	chatIDs, err := s.authorizedChatIDs(r.Context(), admin)
	if err != nil {
		internalError(w, err)
		return
	}
	user := auth.PublicAdmin(admin)
	user["chat_ids"] = emptyInt64Slice(chatIDs)
	webutil.JSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !decode(w, r, &payload) {
		return
	}
	admin, err := s.store.AdminByID(r.Context(), currentAdmin(r).ID)
	if err != nil || admin == nil {
		internalError(w, err)
		return
	}
	if !auth.VerifyPassword(payload.Current, admin.PasswordHash) {
		webutil.Detail(w, http.StatusBadRequest, "当前密码不正确")
		return
	}
	if len(payload.New) < 16 || len(payload.New) > 72 || auth.VerifyPassword(payload.New, admin.PasswordHash) {
		webutil.Detail(w, http.StatusBadRequest, "新密码需要 16 至 72 字节且不能与当前密码相同")
		return
	}
	hash, err := auth.HashPassword(payload.New)
	if err != nil {
		internalError(w, err)
		return
	}
	if err := s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), "UPDATE admins SET password_hash=? WHERE id=? AND active=1 AND password_hash=?", hash, admin.ID, admin.PasswordHash)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed != 1 {
			return errors.New("account changed; reload before changing password")
		}
		_, err = tx.ExecContext(r.Context(), "UPDATE admin_sessions SET revoked_at=UTC_TIMESTAMP() WHERE admin_id=?", admin.ID)
		return err
	}); err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.store.RevokeSession(r.Context(), auth.SessionID(r.Context())); err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) reauthenticate(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &p) {
		return
	}
	admin := currentAdmin(r)
	if !s.allowPasswordLogin(r, admin.Username) {
		w.Header().Set("Retry-After", "60")
		webutil.Detail(w, http.StatusTooManyRequests, "Too many attempts")
		return
	}
	if !admin.FirstLoginCompleted || !auth.VerifyPassword(p.Password, admin.PasswordHash) {
		s.recordPasswordResult(r, admin.Username, false)
		webutil.Detail(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}
	s.recordPasswordResult(r, admin.Username, true)
	s.writeLogin(w, r.Context(), admin, false)
}

func (s *Server) changeUsername(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Username string `json:"username"`
		Password string `json:"current_password"`
	}
	if !decode(w, r, &payload) {
		return
	}
	payload.Username = strings.TrimSpace(payload.Username)
	if len(payload.Username) < 2 || len(payload.Username) > 64 || strings.ContainsAny(payload.Username, " \t\r\n") {
		webutil.Detail(w, http.StatusBadRequest, "用户名需要 2 至 64 个非空白字符")
		return
	}
	admin, err := s.store.AdminByID(r.Context(), currentAdmin(r).ID)
	if err != nil || admin == nil {
		internalError(w, err)
		return
	}
	if !auth.VerifyPassword(payload.Password, admin.PasswordHash) {
		webutil.Detail(w, http.StatusBadRequest, "当前密码不正确")
		return
	}
	if _, err := s.store.DB().Exec(r.Context(), "UPDATE admins SET username = ? WHERE id = ?", payload.Username, admin.ID); err != nil {
		if duplicateKey(err) {
			webutil.Detail(w, http.StatusBadRequest, "用户名已存在")
		} else {
			internalError(w, err)
		}
		return
	}
	updated, err := s.store.AdminByID(r.Context(), admin.ID)
	if err != nil || updated == nil {
		internalError(w, err)
		return
	}
	s.writeLogin(w, r.Context(), *updated, false)
}

func (s *Server) completeFirstLogin(w http.ResponseWriter, r *http.Request) {
	var payload loginRequest
	if !decode(w, r, &payload) {
		return
	}
	// Any account without a password of its own (a Telegram-created account,
	// possibly promoted since) sets one here after signing in via Telegram.
	admin := currentAdmin(r)
	if admin.FirstLoginCompleted {
		webutil.Detail(w, http.StatusConflict, "First login setup is already completed")
		return
	}
	if len(strings.TrimSpace(payload.Username)) < 2 || len(payload.Password) < 16 || len(payload.Password) > 72 {
		webutil.Detail(w, http.StatusUnprocessableEntity, "Invalid username or password")
		return
	}
	hash, err := auth.HashPassword(payload.Password)
	if err != nil {
		internalError(w, err)
		return
	}
	conflict := errors.New("first login setup is no longer available")
	err = s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), "UPDATE admins SET username=?,password_hash=?,first_login_completed=1 WHERE id=? AND active=1 AND first_login_completed=0 AND password_hash=?", strings.TrimSpace(payload.Username), hash, admin.ID, admin.PasswordHash)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed != 1 {
			return conflict
		}
		_, err = tx.ExecContext(r.Context(), "UPDATE admin_sessions SET revoked_at=UTC_TIMESTAMP() WHERE admin_id=?", admin.ID)
		return err
	})
	if err != nil {
		switch {
		case errors.Is(err, conflict):
			webutil.Detail(w, http.StatusConflict, "First login setup is no longer available")
		case duplicateKey(err):
			webutil.Detail(w, http.StatusBadRequest, "用户名已存在")
		default:
			internalError(w, err)
		}
		return
	}
	updated, err := s.store.AdminByID(r.Context(), admin.ID)
	if err != nil || updated == nil {
		internalError(w, err)
		return
	}
	s.writeLogin(w, r.Context(), *updated, false)
}

func (s *Server) validateInitData(ctx context.Context, raw string, maxAge time.Duration) (map[string]any, string, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, "", errors.New("Telegram initData is invalid")
	}
	receivedHash := values.Get("hash")
	values.Del("hash")
	if receivedHash == "" {
		return nil, "", errors.New("Telegram initData hash is missing")
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+values.Get(key))
	}
	token, err := s.store.BotToken(ctx)
	if err != nil {
		return nil, "", err
	}
	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	_, _ = secretMAC.Write([]byte(token))
	checkMAC := hmac.New(sha256.New, secretMAC.Sum(nil))
	_, _ = checkMAC.Write([]byte(strings.Join(parts, "\n")))
	expected := hex.EncodeToString(checkMAC.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(receivedHash)) {
		return nil, "", errors.New("Telegram initData is invalid")
	}
	if err := validateAuthDate(values.Get("auth_date"), maxAge); err != nil {
		return nil, "", err
	}
	var user map[string]any
	if err := json.Unmarshal([]byte(values.Get("user")), &user); err != nil || telegram.Int64(user["id"]) == 0 {
		return nil, "", errors.New("Telegram user payload is invalid")
	}
	return user, receivedHash, nil
}

func (s *Server) validateLoginWidget(ctx context.Context, raw map[string]any, maxAge time.Duration) (map[string]any, error) {
	values := make(map[string]string)
	for key, value := range raw {
		if value != nil && fmt.Sprint(value) != "" {
			values[key] = fmt.Sprint(value)
		}
	}
	receivedHash := values["hash"]
	delete(values, "hash")
	if receivedHash == "" || values["id"] == "" {
		return nil, errors.New("Telegram login data is invalid")
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+values[key])
	}
	token, err := s.store.BotToken(ctx)
	if err != nil {
		return nil, err
	}
	secret := sha256.Sum256([]byte(token))
	mac := hmac.New(sha256.New, secret[:])
	_, _ = mac.Write([]byte(strings.Join(parts, "\n")))
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(receivedHash)) {
		return nil, errors.New("Telegram login data is invalid")
	}
	if err := validateAuthDate(values["auth_date"], maxAge); err != nil {
		return nil, err
	}
	result := make(map[string]any, len(values)+1)
	for key, value := range values {
		result[key] = value
	}
	result["id"] = telegram.Int64(values["id"])
	result["hash"] = receivedHash
	return result, nil
}

func validateAuthDate(value string, maxAge time.Duration) error {
	authDate, err := strconv.ParseInt(value, 10, 64)
	timestamp := time.Unix(authDate, 0)
	now := time.Now()
	if err != nil || authDate <= 0 || timestamp.After(now.Add(30*time.Second)) || now.Sub(timestamp) > maxAge {
		return errors.New("Telegram login data is expired")
	}
	return nil
}

func (s *Server) ensureTelegramAdmin(ctx context.Context, user map[string]any) (*auth.Admin, error) {
	telegramID := telegram.Int64(user["id"])
	displayName := strings.TrimSpace(strings.TrimSpace(fmt.Sprint(user["first_name"])) + " " + strings.TrimSpace(fmt.Sprint(user["last_name"])))
	existing, err := s.store.AdminByTelegramID(ctx, telegramID)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.QueryMaps(ctx, "SELECT DISTINCT chat_id,source FROM group_bot_admins WHERE user_id = ? AND active = 1 AND backend_authorized=1 AND (source!='telegram' OR telegram_present=1)", telegramID)
	if err != nil {
		return nil, err
	}
	chatIDs := make([]int64, 0, len(rows))
	for _, row := range rows {
		if stringValue(row["source"]) == "telegram" {
			member, err := s.telegram.GetChatMember(ctx, telegram.Int64(row["chat_id"]), telegramID)
			if err != nil {
				return nil, err
			}
			status := stringValue(member["status"])
			if status != "administrator" && status != "creator" {
				continue
			}
		}
		chatIDs = append(chatIDs, telegram.Int64(row["chat_id"]))
	}
	if existing != nil {
		if !existing.Active {
			return nil, nil
		}
		if existing.Role == "group_admin" && existing.AuthorizationSource == "telegram" && len(chatIDs) == 0 {
			return nil, nil
		}
		err = s.store.DB().InTx(ctx, func(tx *sql.Tx) error {
			var role, source string
			var active bool
			if err := tx.QueryRowContext(ctx, "SELECT role,authorization_source,active FROM admins WHERE id=? FOR UPDATE", existing.ID).Scan(&role, &source, &active); err != nil {
				return err
			}
			if !active {
				return auth.ErrInvalidCredentials
			}
			if _, err := tx.ExecContext(ctx, "UPDATE admins SET display_name = COALESCE(NULLIF(?, ''), display_name) WHERE id = ? AND active=1", displayName, existing.ID); err != nil {
				return err
			}
			if role == "group_admin" && source == "telegram" {
				return replacePermissions(ctx, tx, existing.ID, chatIDs)
			}
			return nil
		})
		if errors.Is(err, auth.ErrInvalidCredentials) || errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return s.store.AdminByID(ctx, existing.ID)
	}
	if len(chatIDs) == 0 {
		return nil, nil
	}
	// The account has no password until first login; a random hash nobody
	// knows keeps it that way even if its flags are later changed.
	placeholder, hashErr := auth.UnusablePasswordHash()
	if hashErr != nil {
		return nil, hashErr
	}
	var adminID int64
	err = s.store.DB().InTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
INSERT INTO admins (username, password_hash, role, telegram_user_id, display_name, active, first_login_completed,authorization_source)
VALUES (?, ?, 'group_admin', ?, ?, 1, 0,'telegram')`, fmt.Sprintf("tg_%d", telegramID), placeholder, telegramID, displayName)
		if err != nil {
			return err
		}
		adminID, err = result.LastInsertId()
		if err != nil {
			return err
		}
		return replacePermissions(ctx, tx, adminID, chatIDs)
	})
	if err != nil {
		return nil, err
	}
	return s.store.AdminByID(ctx, adminID)
}

func replacePermissions(ctx context.Context, tx *sql.Tx, adminID int64, chatIDs []int64) error {
	// Serialize the account and grant set as one entity. Avoid changing its
	// version on an unchanged Telegram login by only applying grant differences.
	var lockedID int64
	if err := tx.QueryRowContext(ctx, "SELECT id FROM admins WHERE id=? FOR UPDATE", adminID).Scan(&lockedID); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT chat_id FROM admin_group_permissions WHERE admin_id=? ORDER BY chat_id FOR UPDATE", adminID)
	if err != nil {
		return err
	}
	current := map[int64]bool{}
	for rows.Next() {
		var chatID int64
		if err := rows.Scan(&chatID); err != nil {
			rows.Close()
			return err
		}
		current[chatID] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	wanted := map[int64]bool{}
	for _, chatID := range chatIDs {
		wanted[chatID] = true
	}
	for chatID := range current {
		if !wanted[chatID] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM admin_group_permissions WHERE admin_id=? AND chat_id=?", adminID, chatID); err != nil {
				return err
			}
		}
	}
	for chatID := range wanted {
		if current[chatID] {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO admin_group_permissions (admin_id, chat_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE chat_id = chat_id", adminID, chatID); err != nil {
			return err
		}
	}
	return nil
}
