package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"telegram-verify/go-backend/internal/configuration"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/mtproto"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	values, _, version, err := s.store.VersionedSettings(r.Context(), nil)
	if err != nil {
		internalError(w, err)
		return
	}
	secretState := map[string]bool{}
	for _, key := range secretSettingKeys {
		secretState[key] = values[key] != ""
		delete(values, key)
	}
	response := map[string]any{}
	for key, value := range values {
		response[key] = value
	}
	response["has_secret"] = secretState
	response["_version"] = version
	webutil.JSON(w, http.StatusOK, response)
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var payload struct {
		Values          map[string]any `json:"values"`
		ExpectedVersion *int64         `json:"expected_version"`
		// A captcha answer made with the new configuration; required when
		// the patch changes how join requests are verified.
		CaptchaVerification struct {
			Token string `json:"token"`
		} `json:"captcha_verification"`
	}
	if !decode(w, r, &payload) {
		return
	}
	if payload.ExpectedVersion == nil {
		webutil.Detail(w, http.StatusBadRequest, "expected_version is required")
		return
	}
	values := store.StringMap(payload.Values)
	if !validateSettingTypes(w, payload.Values) {
		return
	}
	for _, key := range secretSettingKeys {
		if key != "telegram_proxy_url" && values[key] == "" {
			delete(values, key)
		}
	}
	if value, ok := values["telegram_proxy_url"]; ok {
		values["telegram_proxy_url"] = strings.TrimSpace(value)
	}
	delete(values, "has_secret")
	if err := configuration.ValidatePatch(values, false); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	if touchesChannel(values, nil) {
		release, ok := s.lockChannels(w, r)
		if !ok {
			return
		}
		defer release()
		if err := s.validateChannelPatch(r.Context(), nil, values, nil); err != nil {
			webutil.Detail(w, 400, err.Error())
			return
		}
	}
	appChange, message := s.checkTelegramAppPatch(r.Context(), values)
	if message != "" {
		webutil.Detail(w, http.StatusBadRequest, message)
		return
	}
	if touchesCaptchaSettings(values) {
		// The version check below rejects the write if these settings
		// change before it.
		stored, err := s.store.Settings(r.Context())
		if err != nil {
			internalError(w, err)
			return
		}
		if message := s.verifyCaptchaChange(r, stored, values, payload.CaptchaVerification.Token); message != "" {
			webutil.Detail(w, http.StatusBadRequest, message)
			return
		}
	}
	if appChange.newApp {
		// A login belongs to the app it was made with: end it, with the
		// old app, before the new one is saved.
		if message := s.retireCleanupLogin(r); message != "" {
			webutil.Detail(w, http.StatusConflict, message)
			return
		}
	}
	version, err := s.store.UpdateSettingsAtVersion(r.Context(), values, payload.ExpectedVersion)
	if err != nil {
		configurationError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true, "version": version})
}

func validateSettings(values map[string]string) error {
	if provider, ok := values["captcha_provider"]; ok && provider != "turnstile" && provider != "recaptcha_v3" && provider != "hcaptcha" {
		return errors.New("invalid captcha provider")
	}
	if value, ok := values["recaptcha_min_score"]; ok {
		score, err := strconv.ParseFloat(value, 64)
		if err != nil || score < 0 || score > 1 {
			return errors.New("recaptcha_min_score must be between 0 and 1")
		}
	}
	if mode, ok := values["group_guard_mode"]; ok && mode != "super_admin_only" && mode != "deny_all" && mode != "allow_all" {
		return errors.New("invalid group guard mode")
	}
	return nil
}

const groupStatusJoins = ` LEFT JOIN group_join_requests guard_request ON guard_request.chat_id = g.chat_id
 LEFT JOIN group_migrations migration_from ON migration_from.old_chat_id = g.chat_id
 LEFT JOIN group_migrations migration_to ON migration_to.new_chat_id = g.chat_id`

const groupStatusLocked = `(g.chat_id = 0 OR COALESCE(guard_request.status <> 'approved', 0)
 OR migration_from.old_chat_id IS NOT NULL OR COALESCE(migration_to.status <> 'done', 0))`

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) {
	admin := currentAdmin(r)
	allowed, err := s.authorizedChatIDs(r.Context(), admin)
	if err != nil {
		internalError(w, err)
		return
	}
	query := `SELECT g.chat_id, g.title, g.username, g.enabled, g.first_seen_at, g.last_seen_at, ` +
		groupStatusLocked + " AS status_locked FROM `groups` g" + groupStatusJoins +
		// Channels are not managed; older versions could have stored one.
		" WHERE COALESCE(g.chat_type, '') <> 'channel'"
	args := make([]any, 0)
	if allowed != nil {
		if len(allowed) == 0 {
			webutil.JSON(w, http.StatusOK, map[string]any{"items": []any{}})
			return
		}
		query += " AND g.chat_id IN (" + placeholders(len(allowed)) + ")"
		for _, chatID := range allowed {
			args = append(args, chatID)
		}
	}
	query += " ORDER BY CASE WHEN g.chat_id = 0 THEN 0 ELSE 1 END, g.last_seen_at DESC"
	items, err := s.store.QueryMaps(r.Context(), query, args...)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) getGroupSettings(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	values, overrides, version, err := s.store.VersionedSettings(r.Context(), &chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	response := map[string]any{"_version": version, "_overrides": overrides}
	for key, value := range values {
		response[key] = value
	}
	webutil.JSON(w, http.StatusOK, response)
}

func (s *Server) saveGroupSettings(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	var payload struct {
		Values          map[string]any `json:"values"`
		ExpectedVersion *int64         `json:"expected_version"`
		Inherit         []string       `json:"inherit"`
	}
	if !decode(w, r, &payload) {
		return
	}
	values := store.StringMap(payload.Values)
	if !validateSettingTypes(w, payload.Values) {
		return
	}
	if payload.ExpectedVersion == nil {
		webutil.Detail(w, http.StatusBadRequest, "expected_version is required")
		return
	}
	if err := configuration.ValidatePatch(values, true); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, key := range payload.Inherit {
		allowed := false
		for _, candidate := range database.GroupDefaultKeys() {
			allowed = allowed || candidate == key
		}
		if !allowed {
			webutil.Detail(w, http.StatusBadRequest, "invalid inherited key")
			return
		}
		if _, ok := values[key]; ok {
			webutil.Detail(w, http.StatusBadRequest, "cannot override and inherit the same key")
			return
		}
	}
	if touchesChannel(values, payload.Inherit) {
		release, ok := s.lockChannels(w, r)
		if !ok {
			return
		}
		defer release()
		if err := s.validateChannelPatch(r.Context(), &chatID, values, payload.Inherit); err != nil {
			webutil.Detail(w, 400, err.Error())
			return
		}
	}
	version, err := s.store.UpdateGroupSettingsAtVersion(r.Context(), chatID, values, payload.Inherit, payload.ExpectedVersion)
	if err != nil {
		configurationError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true, "version": version})
}

func configurationError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		webutil.Detail(w, 404, "configuration no longer exists")
		return
	}
	if errors.Is(err, configuration.ErrConflict) {
		webutil.Detail(w, http.StatusConflict, "配置已被修改，请刷新后重新提交")
		return
	}
	if errors.Is(err, configuration.ErrInvalid) {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	internalError(w, err)
}

// telegramAppChange describes what a settings patch does to the Telegram
// app shared by the cleanup account and the local Bot API server.
type telegramAppChange struct {
	// newApp: the patch saves a different api_id.
	newApp bool
}

// checkTelegramAppPatch checks the shared Telegram app (telegram_api_id and
// telegram_api_hash) before it is saved. A new pair, when both values are
// filled in, is checked with Telegram: the cleanup account and the local
// Bot API server both depend on it. The local Bot API server cannot be on
// without a pair, and switching it on checks the pair again, so a wrong
// pair never logs the bot out of the cloud server.
func (s *Server) checkTelegramAppPatch(ctx context.Context, values map[string]string) (telegramAppChange, string) {
	_, idChanged := values["telegram_api_id"]
	_, hashChanged := values["telegram_api_hash"]
	_, enabledChanged := values["local_bot_api_enabled"]
	if !idChanged && !hashChanged && !enabledChanged {
		return telegramAppChange{}, ""
	}
	stored, err := s.store.Settings(ctx)
	if err != nil {
		return telegramAppChange{}, "读取设置失败：" + err.Error()
	}
	merged := func(key string) string {
		if value, ok := values[key]; ok {
			return strings.TrimSpace(value)
		}
		return strings.TrimSpace(stored[key])
	}
	id, _ := strconv.Atoi(merged("telegram_api_id"))
	hash := merged("telegram_api_hash")
	change := telegramAppChange{newApp: idChanged && merged("telegram_api_id") != strings.TrimSpace(stored["telegram_api_id"])}
	pairChanged := change.newApp || hashChanged && hash != strings.TrimSpace(stored["telegram_api_hash"])
	enabled := merged("local_bot_api_enabled") == "1"
	if enabled && (id <= 0 || hash == "") {
		return change, "请先填写 Telegram API 的 api_id 和 api_hash"
	}
	switchingOn := enabled && strings.TrimSpace(stored["local_bot_api_enabled"]) != "1"
	if id <= 0 || hash == "" || !pairChanged && !switchingOn {
		return change, ""
	}
	if err := s.validateAppCredentials(ctx, id, hash); err != nil {
		if errors.Is(err, mtproto.ErrInvalidAppCredentials) {
			return change, "Telegram 不认这组 api_id 和 api_hash，请检查后重试"
		}
		return change, "无法连接 Telegram 校验 api_id 和 api_hash：" + err.Error()
	}
	return change, ""
}

// retireCleanupLogin logs the cleanup account out before another app
// replaces the one it logged in with. Telegram is told when it can be
// reached; the saved login is forgotten either way.
func (s *Server) retireCleanupLogin(r *http.Request) string {
	if s.mtproto == nil {
		return ""
	}
	account, err := s.mtproto.Account(r.Context())
	if err != nil {
		return "读取清理账号失败：" + err.Error()
	}
	if account.Status == mtproto.StatusLoggedOut {
		return ""
	}
	err = s.mtproto.Logout(r.Context())
	s.auditMTProto(r, "mtproto_logout_app_changed", err)
	if errors.Is(err, mtproto.ErrBusy) {
		return "清理账号正在执行其他操作，请稍后再保存"
	}
	if err != nil {
		return "退出清理账号失败：" + err.Error()
	}
	return ""
}

func validateSettingTypes(w http.ResponseWriter, values map[string]any) bool {
	for _, value := range values {
		switch value.(type) {
		case string, json.Number, float64, bool:
		default:
			webutil.Detail(w, http.StatusBadRequest, "setting values must be scalar")
			return false
		}
	}
	return true
}

func (s *Server) setGroupStatus(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	if chatID == 0 {
		webutil.Detail(w, http.StatusBadRequest, "默认题库不支持启用或停用")
		return
	}
	var payload struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, &payload) {
		return
	}
	if payload.Enabled == nil {
		webutil.Detail(w, http.StatusBadRequest, "enabled is required")
		return
	}
	ctx := r.Context()
	var locked bool
	err := s.store.DB().InTx(ctx, func(tx *sql.Tx) error {
		query := "SELECT " + groupStatusLocked + " FROM `groups` g" + groupStatusJoins + " WHERE g.chat_id = ? FOR UPDATE"
		if err := tx.QueryRowContext(ctx, query, chatID).Scan(&locked); err != nil {
			return err
		}
		if *payload.Enabled && locked {
			return webutil.Error{Status: http.StatusConflict, Detail: "此群组暂不能启用，请检查防拉群审批或群迁移状态"}
		}
		_, err := tx.ExecContext(ctx, "UPDATE `groups` SET enabled = ? WHERE chat_id = ?", boolInt(*payload.Enabled), chatID)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		webutil.Detail(w, http.StatusNotFound, "群组不存在")
		return
	}
	if err != nil {
		writeAPIError(w, err)
		return
	}
	s.store.InvalidateGroup(chatID)
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true, "enabled": *payload.Enabled, "status_locked": locked})
}

func (s *Server) registerQuestionRoutes(router chi.Router) {
	router.Get("/questions", s.listQuestions)
	router.Post("/questions", s.createQuestion)
	router.Put("/questions/{questionID}", s.updateQuestion)
	router.Delete("/questions/{questionID}", s.deleteQuestion)
	router.Patch("/questions/{questionID}/toggle", s.toggleQuestion)
	router.Get("/questions/export", s.exportQuestions)
	router.Post("/questions/import", s.importQuestions)
}

type questionInput struct {
	ChatID      int64    `json:"chat_id"`
	Content     string   `json:"content"`
	Options     []string `json:"options"`
	AnswerIndex int      `json:"answer_index"`
	Active      int      `json:"active"`
}

func (s *Server) listQuestions(w http.ResponseWriter, r *http.Request) {
	chatID := queryInt64(r, "chat_id", 0)
	if !s.requireChat(w, r, chatID) {
		return
	}
	page := maxInt(queryInt(r, "page", 1), 1)
	page = minInt(page, 100000)
	pageSize := minInt(maxInt(queryInt(r, "page_size", 20), 1), 100)
	var total int
	search := strings.NewReplacer("$", "$$", "%", "$%", "_", "$_").Replace(truncate(r.URL.Query().Get("q"), 256))
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM questions WHERE chat_id = ? AND content LIKE ? ESCAPE '$'", chatID, "%"+search+"%").Scan(&total); err != nil {
		internalError(w, err)
		return
	}
	items, err := s.store.QueryMaps(r.Context(), "SELECT * FROM questions WHERE chat_id = ? AND content LIKE ? ESCAPE '$' ORDER BY id DESC LIMIT ? OFFSET ?", chatID, "%"+search+"%", pageSize, (page-1)*pageSize)
	if err != nil {
		internalError(w, err)
		return
	}
	for _, item := range items {
		serializeQuestion(item)
	}
	pages := 1
	if total > 0 {
		pages = int(math.Ceil(float64(total) / float64(pageSize)))
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items, "page": page, "page_size": pageSize, "total": total, "pages": pages})
}

func validateQuestion(payload questionInput) ([]string, error) {
	payload.Content = strings.TrimSpace(payload.Content)
	if payload.Content == "" || len(payload.Content) > 8000 || len(payload.Options) < 2 || len(payload.Options) > 26 {
		return nil, errors.New("question content and 2-26 options are required")
	}
	options := make([]string, len(payload.Options))
	for index, option := range payload.Options {
		options[index] = strings.TrimSpace(option)
		if options[index] == "" || len(options[index]) > 2000 {
			return nil, errors.New("question options cannot be empty")
		}
	}
	if payload.AnswerIndex < 0 || payload.AnswerIndex >= len(options) {
		return nil, errors.New("answer_index is out of range")
	}
	return options, nil
}

func (s *Server) createQuestion(w http.ResponseWriter, r *http.Request) {
	var payload questionInput
	if !decode(w, r, &payload) || !s.requireChat(w, r, payload.ChatID) {
		return
	}
	options, err := validateQuestion(payload)
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	legacy := legacyOptions(options)
	encoded, _ := json.Marshal(options)
	result, err := s.store.DB().Exec(r.Context(), `
INSERT INTO questions (chat_id, content, option_a, option_b, option_c, option_d, answer, options_json, answer_index, active)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, payload.ChatID, strings.TrimSpace(payload.Content), legacy[0], legacy[1], legacy[2], legacy[3], optionLabel(payload.AnswerIndex), string(encoded), payload.AnswerIndex, boolInt(payload.Active != 0))
	if err != nil {
		internalError(w, err)
		return
	}
	id, _ := result.LastInsertId()
	webutil.JSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *Server) updateQuestion(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "questionID")
	if !ok {
		return
	}
	var payload questionInput
	if !s.requireResource(w, r, "questions", id) || !s.decodeRowUpdate(w, r, "questions", id, &payload) || !s.requireChat(w, r, payload.ChatID) {
		return
	}
	options, err := validateQuestion(payload)
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	legacy := legacyOptions(options)
	encoded, _ := json.Marshal(options)
	result, err := s.rowExec(r, "questions", "id", id, `
UPDATE questions SET chat_id=?, content=?, option_a=?, option_b=?, option_c=?, option_d=?, answer=?, options_json=?, answer_index=?, active=? WHERE id=?`,
		payload.ChatID, strings.TrimSpace(payload.Content), legacy[0], legacy[1], legacy[2], legacy[3], optionLabel(payload.AnswerIndex), string(encoded), payload.AnswerIndex, boolInt(payload.Active != 0), id)
	if err != nil {
		configurationError(w, err)
		return
	}
	changed, _ := result.RowsAffected()
	if changed == 0 {
		var exists int
		_ = s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM questions WHERE id = ?", id).Scan(&exists)
		if exists == 0 {
			webutil.Detail(w, http.StatusNotFound, "Question not found")
			return
		}
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) deleteQuestion(w http.ResponseWriter, r *http.Request) {
	s.deleteResource(w, r, "questions", "questionID", "Question not found")
}

func (s *Server) toggleQuestion(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "questionID")
	if !ok || !s.requireResource(w, r, "questions", id) {
		return
	}
	result, err := s.rowExec(r, "questions", "id", id, "UPDATE questions SET active = CASE active WHEN 1 THEN 0 ELSE 1 END WHERE id = ?", id)
	if err != nil {
		configurationError(w, err)
		return
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		webutil.Detail(w, http.StatusNotFound, "Question not found")
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func serializeQuestion(item map[string]any) {
	options := make([]string, 0)
	if raw := fmt.Sprint(item["options_json"]); raw != "" && raw != "<nil>" {
		_ = json.Unmarshal([]byte(raw), &options)
	}
	if len(options) == 0 {
		for _, key := range []string{"option_a", "option_b", "option_c", "option_d"} {
			if value := fmt.Sprint(item[key]); value != "" && value != "<nil>" {
				options = append(options, value)
			}
		}
	}
	item["options"] = options
	item["answer_index"] = int(telegramInt(item["answer_index"]))
}

func legacyOptions(options []string) [4]string {
	var result [4]string
	for index := range result {
		if index < len(options) {
			result[index] = options[index]
		}
	}
	return result
}

func optionLabel(index int) string {
	if index >= 0 && index < 26 {
		return string(rune('A' + index))
	}
	return "A"
}

func (s *Server) requireResource(w http.ResponseWriter, r *http.Request, table string, id int64) bool {
	allowedTables := map[string]bool{"questions": true, "keyword_rules": true, "keyword_replies": true, "spam_filter_rules": true, "group_bot_admins": true, "scheduled_restriction_tasks": true}
	if !allowedTables[table] {
		webutil.Detail(w, http.StatusBadRequest, "Invalid resource")
		return false
	}
	var chatID int64
	err := s.store.DB().QueryRowContext(r.Context(), "SELECT chat_id FROM "+table+" WHERE id = ?", id).Scan(&chatID)
	if errors.Is(err, sql.ErrNoRows) {
		webutil.Detail(w, http.StatusNotFound, "Resource not found")
		return false
	}
	if err != nil {
		internalError(w, err)
		return false
	}
	return s.requireChat(w, r, chatID)
}

func (s *Server) deleteResource(w http.ResponseWriter, r *http.Request, table, pathName, notFound string) {
	id, ok := pathInt64(w, r, pathName)
	if !ok || !s.requireResource(w, r, table, id) {
		return
	}
	result, err := s.rowExec(r, table, "id", id, "DELETE FROM "+table+" WHERE id = ?", id)
	if err != nil {
		configurationError(w, err)
		return
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		webutil.Detail(w, http.StatusNotFound, notFound)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) uploadAppearance(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 21<<20)
	if err := r.ParseMultipartForm(20 << 20); err != nil {
		webutil.Detail(w, http.StatusBadRequest, "Invalid upload")
		return
	}
	defer r.MultipartForm.RemoveAll()
	assetType := strings.ToLower(strings.TrimSpace(r.FormValue("asset_type")))
	file, header, err := r.FormFile("file")
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, "File is required")
		return
	}
	defer file.Close()
	rules := map[string]struct {
		extensions map[string]bool
		maxSize    int64
	}{
		"logo": {map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true}, 5 << 20},
		"font": {map[string]bool{".woff2": true, ".woff": true, ".ttf": true, ".otf": true}, 20 << 20},
	}
	rule, ok := rules[assetType]
	if !ok {
		webutil.Detail(w, http.StatusBadRequest, "Invalid upload type")
		return
	}
	extension := strings.ToLower(filepath.Ext(header.Filename))
	if !rule.extensions[extension] {
		webutil.Detail(w, http.StatusBadRequest, "Unsupported file type")
		return
	}
	content, err := io.ReadAll(io.LimitReader(file, rule.maxSize+1))
	if err != nil || len(content) == 0 || int64(len(content)) > rule.maxSize {
		webutil.Detail(w, http.StatusBadRequest, "File is empty or too large")
		return
	}
	if err := validateAppearanceAsset(assetType, extension, content); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	targetDir := filepath.Join(s.cfg.UploadDir, "appearance", assetType)
	if err := ensureUploadDir(targetDir); err != nil {
		internalError(w, err)
		return
	}
	random := make([]byte, 12)
	if _, err := rand.Read(random); err != nil {
		internalError(w, err)
		return
	}
	filename := assetType + "-" + hex.EncodeToString(random) + extension
	if err := os.WriteFile(filepath.Join(targetDir, filename), content, 0o644); err != nil {
		internalError(w, err)
		return
	}
	response := map[string]any{"url": "/api/uploads/appearance/" + assetType + "/" + filename, "filename": header.Filename, "size": len(content)}
	if assetType == "font" {
		response["font_family"] = `"UploadedSiteFont", "MiSans VF", MiSans, "PingFang SC", "Microsoft Yahei", HanHei SC, Arial, system-ui, sans-serif`
	}
	webutil.JSON(w, http.StatusOK, response)
}

func (s *Server) invalidateCache(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		ChatID int64 `json:"chat_id"`
	}
	if !decode(w, r, &payload) {
		return
	}
	s.store.InvalidateGroup(payload.ChatID)
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func queryInt(r *http.Request, name string, fallback int) int {
	value, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return fallback
	}
	return value
}

func placeholders(count int) string {
	return strings.TrimRight(strings.Repeat("?,", count), ",")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func telegramInt(value any) int64 { return telegram.Int64(value) }
