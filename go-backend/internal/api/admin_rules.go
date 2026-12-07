package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"telegram-verify/go-backend/internal/safehttp"
	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) registerRuleRoutes(router chi.Router) {
	router.Get("/keyword-rules", s.listKeywordRules)
	router.Post("/keyword-preview", s.keywordPreview)
	router.Post("/keyword-rules", s.createKeywordRule)
	router.Put("/keyword-rules/{ruleID}", s.updateKeywordRule)
	router.Patch("/keyword-rules/{ruleID}/toggle", s.toggleKeywordRule)
	router.Delete("/keyword-rules/{ruleID}", s.deleteKeywordRule)
	router.Get("/keyword-replies", s.listKeywordReplies)
	router.Post("/keyword-replies", s.createKeywordReply)
	router.Put("/keyword-replies/{replyID}", s.updateKeywordReply)
	router.Patch("/keyword-replies/{replyID}/toggle", s.toggleKeywordReply)
	router.Delete("/keyword-replies/{replyID}", s.deleteKeywordReply)
	router.Get("/ai-models", s.listAIModels)
	router.Post("/ai-models", s.createAIModel)
	router.Put("/ai-models/{modelID}", s.updateAIModel)
	router.Patch("/ai-models/{modelID}/activate", s.activateAIModel)
	router.Patch("/ai-models/{modelID}/deactivate", s.deactivateAIModel)
	router.Patch("/ai-models/{modelID}/backup", s.setAIModelBackup)
	router.Patch("/ai-models/{modelID}/unbackup", s.clearAIModelBackup)
	router.Delete("/ai-models/{modelID}", s.deleteAIModel)
	router.Post("/ai-models/{modelID}/test", s.testAIModel)
}

type keywordRuleInput struct {
	TopicID         int64  `json:"topic_id"`
	ChatID          int64  `json:"chat_id"`
	Pattern         string `json:"pattern"`
	MatchType       string `json:"match_type"`
	MatchMode       string `json:"match_mode"`
	Action          string `json:"action"`
	DurationMinutes int    `json:"duration_minutes"`
	ReplyText       string `json:"reply_text"`
	DeleteMessage   int    `json:"delete_message"`
	AIEnabled       int    `json:"ai_enabled"`
	IgnoreAdmins    int    `json:"ignore_admins"`
	Active          int    `json:"active"`
	Priority        int    `json:"priority"`
}

func normalizeRule(payload *keywordRuleInput) error {
	if payload.TopicID < 0 || payload.TopicID > 2147483647 {
		return errors.New("invalid topic_id")
	}
	payload.Pattern = strings.TrimSpace(payload.Pattern)
	if payload.Pattern == "" {
		return errors.New("pattern cannot be empty")
	}
	if payload.MatchType == "" {
		payload.MatchType = "keyword"
	}
	if payload.MatchMode == "" {
		payload.MatchMode = "fuzzy"
	}
	if payload.Action == "" {
		payload.Action = "temp_mute"
	}
	if payload.Priority < -100000 || payload.Priority > 100000 {
		return errors.New("invalid priority")
	}
	if payload.DurationMinutes < 0 || payload.Action == "temp_mute" && (payload.DurationMinutes < 1 || payload.DurationMinutes > 43200) {
		return errors.New("temporary mute must last 60 seconds to 30 days")
	}
	if payload.MatchType != "keyword" && payload.MatchType != "regex" {
		return errors.New("invalid match_type")
	}
	if payload.MatchMode != "fuzzy" && payload.MatchMode != "exact" {
		return errors.New("invalid match_mode")
	}
	validActions := map[string]bool{"warn": true, "temp_mute": true, "kick": true, "perm_mute": true, "ban": true}
	if !validActions[payload.Action] {
		return errors.New("invalid action")
	}
	if payload.MatchType == "regex" {
		if _, err := regexp.Compile(payload.Pattern); err != nil {
			return err
		}
		payload.MatchMode = "fuzzy"
	}
	payload.ReplyText = truncate(strings.TrimSpace(payload.ReplyText), 4096)
	return nil
}

func (s *Server) listKeywordRules(w http.ResponseWriter, r *http.Request) {
	chatID := queryInt64(r, "chat_id", 0)
	if !s.requireChat(w, r, chatID) {
		return
	}
	items, err := s.store.QueryMaps(r.Context(), `
	SELECT version,id, chat_id, topic_id, pattern, match_type, match_mode, action, duration_minutes, reply_text, priority,
       delete_message, ai_enabled, ignore_admins, active, created_at, updated_at
FROM keyword_rules WHERE chat_id = ? ORDER BY active DESC, id DESC`, chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createKeywordRule(w http.ResponseWriter, r *http.Request) {
	payload := keywordRuleInput{DurationMinutes: 10}
	if !decode(w, r, &payload) || !s.requireChat(w, r, payload.ChatID) {
		return
	}
	if err := normalizeRule(&payload); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := s.store.DB().Exec(r.Context(), `
INSERT INTO keyword_rules (chat_id, pattern, match_type, match_mode, action, duration_minutes, reply_text, delete_message, ai_enabled, ignore_admins, active,priority,topic_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,?,?)`, payload.ChatID, payload.Pattern, payload.MatchType, payload.MatchMode, payload.Action, payload.DurationMinutes, payload.ReplyText, boolInt(payload.DeleteMessage != 0), boolInt(payload.AIEnabled != 0), boolInt(payload.IgnoreAdmins != 0), boolInt(payload.Active != 0), payload.Priority, payload.TopicID)
	if err != nil {
		internalError(w, err)
		return
	}
	id, _ := result.LastInsertId()
	webutil.JSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *Server) updateKeywordRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "ruleID")
	if !ok {
		return
	}
	var payload keywordRuleInput
	if !s.requireResource(w, r, "keyword_rules", id) || !s.decodeRowUpdate(w, r, "keyword_rules", id, &payload) || !s.requireChat(w, r, payload.ChatID) {
		return
	}
	if err := normalizeRule(&payload); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := s.rowExec(r, "keyword_rules", "id", id, `
UPDATE keyword_rules SET chat_id=?, pattern=?, match_type=?, match_mode=?, action=?, duration_minutes=?, reply_text=?, delete_message=?, ai_enabled=?, ignore_admins=?, active=?,priority=?,topic_id=? WHERE id=?`,
		payload.ChatID, payload.Pattern, payload.MatchType, payload.MatchMode, payload.Action, payload.DurationMinutes, payload.ReplyText, boolInt(payload.DeleteMessage != 0), boolInt(payload.AIEnabled != 0), boolInt(payload.IgnoreAdmins != 0), boolInt(payload.Active != 0), payload.Priority, payload.TopicID, id)
	if err != nil {
		configurationError(w, err)
		return
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		webutil.Detail(w, http.StatusNotFound, "Keyword rule not found")
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) toggleKeywordRule(w http.ResponseWriter, r *http.Request) {
	s.toggleResource(w, r, "keyword_rules", "ruleID", "Keyword rule not found")
}

func (s *Server) deleteKeywordRule(w http.ResponseWriter, r *http.Request) {
	s.deleteResource(w, r, "keyword_rules", "ruleID", "Keyword rule not found")
}

type keywordButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

type keywordReplyInput struct {
	TopicID         int64           `json:"topic_id"`
	ChatID          int64           `json:"chat_id"`
	Pattern         string          `json:"pattern"`
	MatchType       string          `json:"match_type"`
	MatchMode       string          `json:"match_mode"`
	ParseMode       string          `json:"parse_mode"`
	ReplyText       string          `json:"reply_text"`
	Buttons         []keywordButton `json:"buttons"`
	AIEnabled       int             `json:"ai_enabled"`
	IgnoreAdmins    int             `json:"ignore_admins"`
	Active          int             `json:"active"`
	Priority        int             `json:"priority"`
	CooldownSeconds int             `json:"cooldown_seconds"`
}

func normalizeReply(payload *keywordReplyInput) error {
	if payload.TopicID < 0 || payload.TopicID > 2147483647 {
		return errors.New("invalid topic_id")
	}
	payload.Pattern = strings.TrimSpace(payload.Pattern)
	payload.ReplyText = strings.TrimSpace(payload.ReplyText)
	if payload.Pattern == "" || payload.ReplyText == "" {
		return errors.New("pattern and reply_text are required")
	}
	if payload.MatchType == "" {
		payload.MatchType = "keyword"
	}
	if payload.MatchMode == "" {
		payload.MatchMode = "fuzzy"
	}
	if payload.Priority < -100000 || payload.Priority > 100000 || payload.CooldownSeconds < 0 || payload.CooldownSeconds > 86400 {
		return errors.New("invalid priority or cooldown")
	}
	if payload.ParseMode == "" || payload.ParseMode == "none" {
		payload.ParseMode = "HTML"
	}
	if payload.MatchType != "keyword" && payload.MatchType != "regex" {
		return errors.New("invalid match_type")
	}
	if payload.MatchMode != "fuzzy" && payload.MatchMode != "exact" {
		return errors.New("invalid match_mode")
	}
	validModes := map[string]bool{"HTML": true, "Markdown": true, "MarkdownV2": true}
	if !validModes[payload.ParseMode] {
		return errors.New("invalid parse_mode")
	}
	if payload.MatchType == "regex" {
		if _, err := regexp.Compile(payload.Pattern); err != nil {
			return err
		}
		payload.MatchMode = "fuzzy"
	}
	if len(payload.Buttons) > 8 {
		payload.Buttons = payload.Buttons[:8]
	}
	for index := range payload.Buttons {
		payload.Buttons[index].Text = truncate(strings.TrimSpace(payload.Buttons[index].Text), 64)
		payload.Buttons[index].URL = strings.TrimSpace(payload.Buttons[index].URL)
		parsed, err := url.Parse(payload.Buttons[index].URL)
		if payload.Buttons[index].Text == "" || err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https" && parsed.Scheme != "tg") {
			return errors.New("button text and a valid URL are required")
		}
	}
	return nil
}

func (s *Server) listKeywordReplies(w http.ResponseWriter, r *http.Request) {
	chatID := queryInt64(r, "chat_id", 0)
	if !s.requireChat(w, r, chatID) {
		return
	}
	items, err := s.store.QueryMaps(r.Context(), `
	SELECT version,id, chat_id, topic_id, pattern, match_type, match_mode, parse_mode, reply_text, buttons_json, ai_enabled, ignore_admins, active,priority,cooldown_seconds, created_at, updated_at
FROM keyword_replies WHERE chat_id = ? ORDER BY active DESC, id DESC`, chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	for _, item := range items {
		buttons := []keywordButton{}
		_ = json.Unmarshal([]byte(stringValue(item["buttons_json"])), &buttons)
		item["buttons"] = buttons
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createKeywordReply(w http.ResponseWriter, r *http.Request) {
	var payload keywordReplyInput
	if !decode(w, r, &payload) || !s.requireChat(w, r, payload.ChatID) {
		return
	}
	if err := normalizeReply(&payload); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	buttons, _ := json.Marshal(payload.Buttons)
	result, err := s.store.DB().Exec(r.Context(), `
INSERT INTO keyword_replies (chat_id, pattern, match_type, match_mode, parse_mode, reply_text, buttons_json, ai_enabled, ignore_admins, active,priority,cooldown_seconds,topic_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?,?,?,?)`, payload.ChatID, payload.Pattern, payload.MatchType, payload.MatchMode, payload.ParseMode, payload.ReplyText, string(buttons), boolInt(payload.AIEnabled != 0), boolInt(payload.IgnoreAdmins != 0), boolInt(payload.Active != 0), payload.Priority, payload.CooldownSeconds, payload.TopicID)
	if err != nil {
		internalError(w, err)
		return
	}
	id, _ := result.LastInsertId()
	webutil.JSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *Server) updateKeywordReply(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "replyID")
	if !ok {
		return
	}
	var payload keywordReplyInput
	if !s.requireResource(w, r, "keyword_replies", id) || !s.decodeRowUpdate(w, r, "keyword_replies", id, &payload) || !s.requireChat(w, r, payload.ChatID) {
		return
	}
	if err := normalizeReply(&payload); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	buttons, _ := json.Marshal(payload.Buttons)
	result, err := s.rowExec(r, "keyword_replies", "id", id, `
UPDATE keyword_replies SET chat_id=?, pattern=?, match_type=?, match_mode=?, parse_mode=?, reply_text=?, buttons_json=?, ai_enabled=?, ignore_admins=?, active=?,priority=?,cooldown_seconds=?,topic_id=? WHERE id=?`,
		payload.ChatID, payload.Pattern, payload.MatchType, payload.MatchMode, payload.ParseMode, payload.ReplyText, string(buttons), boolInt(payload.AIEnabled != 0), boolInt(payload.IgnoreAdmins != 0), boolInt(payload.Active != 0), payload.Priority, payload.CooldownSeconds, payload.TopicID, id)
	if err != nil {
		configurationError(w, err)
		return
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		webutil.Detail(w, http.StatusNotFound, "Keyword reply not found")
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) toggleKeywordReply(w http.ResponseWriter, r *http.Request) {
	s.toggleResource(w, r, "keyword_replies", "replyID", "Keyword reply not found")
}

func (s *Server) deleteKeywordReply(w http.ResponseWriter, r *http.Request) {
	s.deleteResource(w, r, "keyword_replies", "replyID", "Keyword reply not found")
}

func (s *Server) toggleResource(w http.ResponseWriter, r *http.Request, table, pathName, notFound string) {
	id, ok := pathInt64(w, r, pathName)
	if !ok || !s.requireResource(w, r, table, id) {
		return
	}
	result, err := s.rowExec(r, table, "id", id, "UPDATE "+table+" SET active = CASE active WHEN 1 THEN 0 ELSE 1 END WHERE id = ?", id)
	if err != nil {
		configurationError(w, err)
		return
	}
	if changed, _ := result.RowsAffected(); changed != 1 {
		webutil.Detail(w, http.StatusNotFound, notFound)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

type aiModelInput struct {
	Name            string `json:"name"`
	APIFormat       string `json:"api_format"`
	Model           string `json:"model"`
	BaseURL         string `json:"base_url"`
	APIKey          string `json:"api_key"`
	ReasoningEffort string `json:"reasoning_effort"`
	StreamEnabled   int    `json:"stream_enabled"`
	Active          int    `json:"active"`
	Backup          int    `json:"backup"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	DailyCallLimit  int    `json:"daily_call_limit"`
}

func normalizeAIModel(payload *aiModelInput, hosts string) error {
	if payload.TimeoutSeconds == 0 {
		payload.TimeoutSeconds = 15
	}
	if payload.DailyCallLimit == 0 {
		payload.DailyCallLimit = 10000
	}
	if payload.TimeoutSeconds < 1 || payload.TimeoutSeconds > 30 || payload.DailyCallLimit < 1 || payload.DailyCallLimit > 1000000 {
		return errors.New("invalid model timeout or daily call limit")
	}
	payload.Name = strings.TrimSpace(payload.Name)
	payload.Model = strings.TrimSpace(payload.Model)
	payload.BaseURL = strings.TrimRight(strings.TrimSpace(payload.BaseURL), "/")
	payload.APIKey = strings.TrimSpace(payload.APIKey)
	if payload.APIFormat == "" {
		payload.APIFormat = "openai_responses"
	}
	if payload.Name == "" || payload.Model == "" {
		return errors.New("name and model are required")
	}
	if payload.Active != 0 && payload.Backup != 0 {
		return errors.New("主用模型不能同时设为备用")
	}
	if payload.APIFormat != "openai_responses" && payload.APIFormat != "openai_chat_completions" && payload.APIFormat != "anthropic" {
		return errors.New("invalid api_format")
	}
	payload.ReasoningEffort = strings.TrimSpace(payload.ReasoningEffort)
	switch payload.ReasoningEffort {
	case "", "low", "medium", "high", "xhigh", "max":
	case "none", "minimal":
		if payload.APIFormat == "anthropic" {
			return errors.New("reasoning_effort is not supported by the Anthropic API format")
		}
	default:
		return errors.New("invalid reasoning_effort")
	}
	if payload.BaseURL != "" {
		return safehttp.ValidateURL(payload.BaseURL, hosts)
	}
	return nil
}

func (s *Server) listAIModels(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	items, err := s.store.QueryMaps(r.Context(), `SELECT m.version, m.id, m.name, m.api_format, m.model, m.base_url,
		(m.api_key <> '') AS has_secret, m.reasoning_effort, m.stream_enabled, m.active, m.backup,
		m.timeout_seconds, m.daily_call_limit, m.created_at, m.updated_at,
		COALESCE(u.call_count, 0) AS calls_today, COALESCE(u.failure_count, 0) AS failures_today,
		h.down_since, IF(h.down_since IS NULL, NULL, h.last_error) AS health_error, h.last_probe_at
		FROM ai_models m
		LEFT JOIN ai_model_usage u ON u.model_id = m.id AND u.usage_day = UTC_DATE()
		LEFT JOIN ai_model_health h ON h.model_id = m.id
		ORDER BY m.active DESC, m.backup DESC, m.id DESC`)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createAIModel(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var payload aiModelInput
	if !decode(w, r, &payload) {
		return
	}
	if err := normalizeAIModel(&payload, s.cfg.AIAllowedHosts); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	var id int64
	err := s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		if payload.Active != 0 {
			if _, err := tx.ExecContext(r.Context(), "UPDATE ai_models SET active = 0,version=version+1 WHERE active=1"); err != nil {
				return err
			}
		}
		if payload.Backup != 0 {
			if _, err := tx.ExecContext(r.Context(), "UPDATE ai_models SET backup = 0,version=version+1 WHERE backup=1"); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(r.Context(), `INSERT INTO ai_models
			(name, api_format, model, base_url, api_key, reasoning_effort, stream_enabled, active, backup, timeout_seconds, daily_call_limit)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			payload.Name, payload.APIFormat, payload.Model, payload.BaseURL, payload.APIKey,
			payload.ReasoningEffort, boolInt(payload.StreamEnabled != 0), boolInt(payload.Active != 0), boolInt(payload.Backup != 0),
			payload.TimeoutSeconds, payload.DailyCallLimit)
		if err == nil {
			id, err = result.LastInsertId()
		}
		return err
	})
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *Server) updateAIModel(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	id, ok := pathInt64(w, r, "modelID")
	if !ok {
		return
	}
	var payload aiModelInput
	if !s.decodeRowUpdate(w, r, "ai_models", id, &payload) {
		return
	}
	if err := normalizeAIModel(&payload, s.cfg.AIAllowedHosts); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	var changed int64
	err := s.rowTx(r, "ai_models", "id", id, func(tx *sql.Tx) error {
		if payload.Active != 0 {
			if _, err := tx.ExecContext(r.Context(), "UPDATE ai_models SET active = 0,version=version+1 WHERE id <> ? AND active=1", id); err != nil {
				return err
			}
		}
		if payload.Backup != 0 {
			if _, err := tx.ExecContext(r.Context(), "UPDATE ai_models SET backup = 0,version=version+1 WHERE id <> ? AND backup=1", id); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(r.Context(), `UPDATE ai_models SET
			name=?, api_format=?, model=?, base_url=?, api_key=COALESCE(NULLIF(?,''),api_key),
			reasoning_effort=?, stream_enabled=?, active=?, backup=?, timeout_seconds=?, daily_call_limit=?
			WHERE id=?`,
			payload.Name, payload.APIFormat, payload.Model, payload.BaseURL, payload.APIKey,
			payload.ReasoningEffort, boolInt(payload.StreamEnabled != 0), boolInt(payload.Active != 0), boolInt(payload.Backup != 0),
			payload.TimeoutSeconds, payload.DailyCallLimit, id)
		if err == nil {
			_, _ = result.RowsAffected()
			changed = 1
		}
		return err
	})
	if err != nil {
		configurationError(w, err)
		return
	}
	if changed == 0 {
		webutil.Detail(w, http.StatusNotFound, "AI model not found")
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) activateAIModel(w http.ResponseWriter, r *http.Request) {
	s.setAIModelActive(w, r, true)
}
func (s *Server) deactivateAIModel(w http.ResponseWriter, r *http.Request) {
	s.setAIModelActive(w, r, false)
}

func (s *Server) setAIModelActive(w http.ResponseWriter, r *http.Request, active bool) {
	if !requireSuper(w, r) {
		return
	}
	id, ok := pathInt64(w, r, "modelID")
	if !ok {
		return
	}
	var exists int
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM ai_models WHERE id = ?", id).Scan(&exists); err != nil {
		internalError(w, err)
		return
	}
	if exists == 0 {
		webutil.Detail(w, http.StatusNotFound, "AI model not found")
		return
	}
	err := s.rowTx(r, "ai_models", "id", id, func(tx *sql.Tx) error {
		if active {
			if _, err := tx.ExecContext(r.Context(), "UPDATE ai_models SET active = 0,version=version+1 WHERE active=1 AND id<>?", id); err != nil {
				return err
			}
		}
		// A model promoted to primary stops being the backup.
		_, err := tx.ExecContext(r.Context(), "UPDATE ai_models SET active = ?, backup = IF(?, 0, backup) WHERE id = ?", boolInt(active), active, id)
		return err
	})
	if err != nil {
		configurationError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) setAIModelBackup(w http.ResponseWriter, r *http.Request) {
	s.updateAIModelBackup(w, r, true)
}
func (s *Server) clearAIModelBackup(w http.ResponseWriter, r *http.Request) {
	s.updateAIModelBackup(w, r, false)
}

// updateAIModelBackup marks one model as the backup (clearing any other) or
// clears the mark. The primary cannot be the backup of itself: switch another
// model to primary first.
func (s *Server) updateAIModelBackup(w http.ResponseWriter, r *http.Request, backup bool) {
	if !requireSuper(w, r) {
		return
	}
	id, ok := pathInt64(w, r, "modelID")
	if !ok {
		return
	}
	var active int
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT active FROM ai_models WHERE id = ?", id).Scan(&active); err != nil {
		if err == sql.ErrNoRows {
			webutil.Detail(w, http.StatusNotFound, "AI model not found")
		} else {
			internalError(w, err)
		}
		return
	}
	if backup && active != 0 {
		webutil.Detail(w, http.StatusConflict, "主用模型不能同时设为备用")
		return
	}
	err := s.rowTx(r, "ai_models", "id", id, func(tx *sql.Tx) error {
		if backup {
			if _, err := tx.ExecContext(r.Context(), "UPDATE ai_models SET backup = 0,version=version+1 WHERE backup=1 AND id<>?", id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(r.Context(), "UPDATE ai_models SET backup = ? WHERE id = ? AND active = 0", boolInt(backup), id)
		return err
	})
	if err != nil {
		configurationError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) deleteAIModel(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	id, ok := pathInt64(w, r, "modelID")
	if !ok {
		return
	}
	result, err := s.rowExec(r, "ai_models", "id", id, "DELETE FROM ai_models WHERE id = ?", id)
	if err != nil {
		configurationError(w, err)
		return
	}
	if changed, _ := result.RowsAffected(); changed != 1 {
		webutil.Detail(w, http.StatusNotFound, "AI model not found")
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) testAIModel(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	id, ok := pathInt64(w, r, "modelID")
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.BotInternalURL+"/internal/ai/test", strings.NewReader(fmt.Sprintf(`{"model_id":%d}`, id)))
	if err != nil {
		internalError(w, err)
		return
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.InternalToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		webutil.Detail(w, http.StatusBadGateway, "Bot 模型测试暂不可用")
		return
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if err != nil {
		internalError(w, err)
		return
	}
	var result map[string]any
	if json.Unmarshal(raw, &result) != nil {
		webutil.Detail(w, http.StatusBadGateway, "Bot 模型测试暂不可用")
		return
	}
	webutil.JSON(w, resp.StatusCode, result)
}

func truncate(value string, size int) string {
	runes := []rune(value)
	if len(runes) <= size {
		return value
	}
	return string(runes[:size])
}

func stringValue(value any) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}
