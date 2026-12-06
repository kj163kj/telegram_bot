package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"telegram-verify/go-backend/internal/matching"

	"github.com/go-chi/chi/v5"

	webutil "telegram-verify/go-backend/internal/web"
)

var permissionFields = []string{
	"can_send_messages", "can_send_audios", "can_send_documents", "can_send_photos", "can_send_videos",
	"can_send_video_notes", "can_send_voice_notes", "can_send_polls", "can_send_other_messages",
	"can_add_web_page_previews", "can_change_info", "can_invite_users", "can_pin_messages", "can_manage_topics",
}

var autoDeleteTypes = []string{
	"sender_chat", "service_join", "service_other", "long_text", "links", "custom_emoji", "photo", "animation",
	"sticker", "premium_sticker", "video", "video_note", "voice", "bot", "story", "external_reply", "contact",
	"document", "audio", "poll", "location",
}

var moderationCommands = []string{"mute", "warn", "ban", "dban", "kick", "unmute", "unban", "unwarn", "report"}

func (s *Server) registerManagementRoutes(router chi.Router) {
	router.Get("/admin-users", s.listAdminUsers)
	router.Post("/admin-users", s.createAdminUser)
	router.Put("/admin-users/{adminID}", s.updateAdminUser)
	router.Delete("/admin-users/{adminID}", s.deleteAdminUser)
	router.Get("/groups/{chatID}/spam-filter", s.getSpamFilter)
	router.Put("/groups/{chatID}/spam-filter/settings", s.saveSpamFilterSettings)
	router.Post("/groups/{chatID}/spam-filter/keyword-preview", s.spamKeywordPreview)
	router.Put("/spam-filter/rules/{ruleID}", s.saveSpamFilterRule)
	router.Get("/groups/{chatID}/bot-admins", s.listGroupBotAdmins)
	router.Post("/groups/{chatID}/bot-admins", s.createGroupBotAdmin)
	router.Put("/bot-admins/{botAdminID}", s.updateGroupBotAdmin)
	router.Delete("/bot-admins/{botAdminID}", s.deleteGroupBotAdmin)
	router.Get("/groups/{chatID}/moderation-commands", s.getModerationSettings)
	router.Put("/groups/{chatID}/moderation-commands", s.saveModerationSettings)
	router.Get("/groups/{chatID}/message-control", s.getMessageControl)
	router.Put("/groups/{chatID}/message-control", s.saveMessageControl)
	router.Get("/groups/{chatID}/scheduled-restrictions", s.listScheduledRestrictions)
	router.Post("/groups/{chatID}/scheduled-restrictions", s.createScheduledRestriction)
	router.Put("/scheduled-restrictions/{taskID}", s.updateScheduledRestriction)
	router.Patch("/scheduled-restrictions/{taskID}/toggle", s.toggleScheduledRestriction)
	router.Delete("/scheduled-restrictions/{taskID}", s.deleteScheduledRestriction)
}

type spamType struct {
	Key, Label, Prompt, Action string
	Minutes                    int
}

var defaultSpamTypes = []spamType{
	{"aff", "AFF", "推广返利、拉人头：用邀请码、推广链接或注册链接，配合返佣、返利、拉新奖励或佣金引导他人注册、下载或下单，例如“邀请码”“返佣”“拉新”“推广赚佣金”“扫码注册领奖励”。只是询问某个活动怎么参与不算。", "temp_mute", 60},
	{"ad", "广告", "商业广告与招揽：发送者推销或转售商品、服务、账号或资源，例如“代开”“代充”“代注册”、云服务器或国际站账号、接码、代理 IP、刷粉、软件破解，或发布价格、折扣、“招代理”“承接业务”，或引导私聊、加好友、进群或频道做生意。没有链接或联系方式也算。正常聊天中的个人推荐、对某个产品的提问不算。", "temp_mute", 60},
	{"csam", "儿童色情", "涉及未成年人的任何性内容，或索取、出售、交换、传播此类内容，包括暗语和代称。出现明确信号即违规。", "ban_delete_all", 60},
	{"fraud", "诈骗", "诈骗与欺骗：虚假投资或保本高收益、冒充官方、平台或客服、钓鱼链接、骗取验证码、密码、助记词或私钥、虚假空投或中奖、刷单返利、“兼职日结”“躺赚”、贷款诈骗、盗号。", "ban", 60},
	{"money_laundering", "洗钱", "洗钱与非法资金流转：跑分、洗白、承兑、U 商兑换来路不明的资金，收购或出租银行卡、账户、“四件套”，帮人提现或转移诈骗、盗取所得，绕过支付风控。", "ban", 60},
	{"lottery", "博彩", "彩票与号码类博彩推广：推荐彩票号码或“计划”，宣称“必中”“稳赢”，时时彩、六合彩、北京赛车（PK10）、快三等彩种的带单、拉群，推广彩票平台。", "temp_mute", 120},
	{"gambling", "赌博", "赌博推广与招揽：赌场、网投或博彩平台、体育投注推荐（如“连红/連紅”“出飞/出飛”“带单/帶單”“跟单”“五大联赛”“推波”“包中”、赔率），棋牌、加密货币竞猜，招募玩家或代理。单纯讨论比赛本身不算。", "ban", 60},
}

func (s *Server) ensureSpamFilter(ctx context.Context, chatID int64) error {
	return s.store.DB().InTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO spam_filter_settings (chat_id, enabled, use_context, context_length, reply_text, include_bots, keyword_gate_mode, keyword_gate_keywords)
VALUES (?, 0, 1, 5, ?, 0, 'off', '') ON DUPLICATE KEY UPDATE chat_id = chat_id`, chatID, "已处理用户 {username}\nID: {user_id}\n处理：{action}\n原因：AI识别为 {type}")
		if err != nil {
			return err
		}
		for _, item := range defaultSpamTypes {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO spam_filter_rules (chat_id, type_key, label, prompt, action, duration_minutes, active)
VALUES (?, ?, ?, ?, ?, ?, 1) ON DUPLICATE KEY UPDATE chat_id = chat_id`, chatID, item.Key, item.Label, item.Prompt, item.Action, item.Minutes); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Server) getSpamFilter(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	if err := s.ensureSpamFilter(r.Context(), chatID); err != nil {
		internalError(w, err)
		return
	}
	settings, err := s.store.QueryMap(r.Context(), "SELECT version,chat_id, enabled, use_context, context_length, reply_text, include_bots, skip_admins, keyword_gate_mode, keyword_gate_keywords, keyword_gate_match_type, keyword_gate_match_mode FROM spam_filter_settings WHERE chat_id = ?", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	rules, err := s.store.QueryMaps(r.Context(), "SELECT version,id, chat_id, topic_id, type_key, label, prompt, action, duration_minutes, active FROM spam_filter_rules WHERE chat_id = ? ORDER BY id ASC", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	admins, err := s.store.QueryMaps(r.Context(), "SELECT id, chat_id, user_id, label, active, source, created_at FROM group_bot_admins WHERE chat_id = ? ORDER BY active DESC, id DESC", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	outages, err := s.store.QueryMaps(r.Context(), "SELECT id,chat_id,started_at,last_failed_at,failed_checks,last_error FROM ai_review_outages WHERE open_chat_id=?", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	var outage any
	if len(outages) > 0 {
		outage = outages[0]
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"settings": settings, "rules": rules, "admins": admins, "ai_outage": outage})
}

func (s *Server) saveSpamFilterSettings(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	var payload map[string]any
	if !decode(w, r, &payload) {
		return
	}
	if err := s.ensureSpamFilter(r.Context(), chatID); err != nil {
		internalError(w, err)
		return
	}
	mode := stringDefault(payload["keyword_gate_mode"], "off")
	current, err := s.store.QueryMap(r.Context(), "SELECT * FROM spam_filter_settings WHERE chat_id=?", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	payload, ok = mergeRowPayload(w, r, payload, current)
	if !ok {
		return
	}
	mode = stringDefault(payload["keyword_gate_mode"], "off")
	if mode != "off" && mode != "whitelist" && mode != "blacklist" {
		webutil.Detail(w, http.StatusBadRequest, "invalid keyword gate mode")
		return
	}
	// Matched as keyword replies are: keyword or regex, fuzzy or exact.
	matchType := stringDefault(payload["keyword_gate_match_type"], "keyword")
	matchMode := stringDefault(payload["keyword_gate_match_mode"], "fuzzy")
	if matchType != "keyword" && matchType != "regex" {
		webutil.Detail(w, http.StatusBadRequest, "invalid keyword gate match type")
		return
	}
	if matchMode != "fuzzy" && matchMode != "exact" {
		webutil.Detail(w, http.StatusBadRequest, "invalid keyword gate match mode")
		return
	}
	if matchType == "regex" {
		matchMode = "fuzzy"
	}
	keywords := stringValue(payload["keyword_gate_keywords"])
	if len(keywords) > 4096 {
		webutil.Detail(w, http.StatusBadRequest, "筛选关键词不能超过 4096 个字符")
		return
	}
	if err := matching.ValidatePatterns(keywords, matchType); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	_, err = s.rowExec(r, "spam_filter_settings", "chat_id", chatID, `
UPDATE spam_filter_settings SET enabled=?, use_context=?, context_length=?, reply_text=?, include_bots=?, skip_admins=?, keyword_gate_mode=?, keyword_gate_keywords=?, keyword_gate_match_type=?, keyword_gate_match_mode=? WHERE chat_id=?`,
		boolAny(payload["enabled"]), boolDefault(payload["use_context"], true), boundedAny(payload["context_length"], 5, 0, 30), truncate(stringValue(payload["reply_text"]), 4096), boolAny(payload["include_bots"]), boolDefault(payload["skip_admins"], true), mode, keywords, matchType, matchMode, chatID)
	if err != nil {
		configurationError(w, err)
		return
	}
	item, err := s.store.QueryMap(r.Context(), "SELECT * FROM spam_filter_settings WHERE chat_id=?", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, item)
}

func (s *Server) saveSpamFilterRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "ruleID")
	if !ok || !s.requireResource(w, r, "spam_filter_rules", id) {
		return
	}
	var payload map[string]any
	if !decode(w, r, &payload) {
		return
	}
	current, err := s.store.QueryMap(r.Context(), "SELECT * FROM spam_filter_rules WHERE id=?", id)
	if err != nil {
		configurationError(w, err)
		return
	}
	payload, ok = mergeRowPayload(w, r, payload, current)
	if !ok {
		return
	}
	action := stringDefault(payload["action"], "temp_mute")
	valid := map[string]bool{"temp_mute": true, "perm_mute": true, "kick": true, "ban": true, "ban_delete_all": true}
	if !valid[action] || stringValue(payload["label"]) == "" || stringValue(payload["prompt"]) == "" {
		webutil.Detail(w, http.StatusBadRequest, "invalid spam filter rule")
		return
	}
	if action == "temp_mute" && !validateDurationField(w, payload, "duration_minutes", 1, 43200) {
		return
	}
	if !validateDurationField(w, payload, "topic_id", 0, 2147483647) {
		return
	}
	result, err := s.rowExec(r, "spam_filter_rules", "id", id, "UPDATE spam_filter_rules SET label=?, prompt=?, action=?, duration_minutes=?, active=?,topic_id=? WHERE id=?", stringValue(payload["label"]), stringValue(payload["prompt"]), action, maxInt(intAny(payload["duration_minutes"], 1), 1), boolAny(payload["active"]), intAny(payload["topic_id"], 0), id)
	if err != nil {
		configurationError(w, err)
		return
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		webutil.Detail(w, http.StatusNotFound, "Spam filter rule not found")
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

type botAdminInput struct {
	UserID     int64  `json:"user_id"`
	Label      string `json:"label"`
	Active     int    `json:"active"`
	Notify     *int   `json:"notify_enabled"`
	Management *int   `json:"management_authorized"`
	Backend    *int   `json:"backend_authorized"`
}

func validateBotAdmin(payload botAdminInput) error {
	if payload.UserID <= 0 || payload.UserID > 9007199254740991 || len(payload.Label) > 255 {
		return errors.New("invalid Telegram user")
	}
	for _, flag := range []*int{&payload.Active, payload.Notify, payload.Management, payload.Backend} {
		if flag != nil && *flag != 0 && *flag != 1 {
			return errors.New("authorization flags must be 0 or 1")
		}
	}
	return nil
}

func (s *Server) listGroupBotAdmins(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	syncError := ""
	var members []map[string]any
	if chatID != 0 {
		if err := s.telegram.Call(r.Context(), "getChatAdministrators", map[string]any{"chat_id": chatID}, &members); err == nil {
			_ = s.syncTelegramAdmins(r.Context(), chatID, members)
		} else {
			syncError = "无法从 Telegram 同步群管理员，请确认 Bot 仍在群内且拥有管理员权限"
		}
	}
	items, err := s.store.QueryMaps(r.Context(), "SELECT version,id, chat_id, user_id, label, active, source,notify_enabled,management_authorized,backend_authorized,telegram_present, created_at FROM group_bot_admins WHERE chat_id=? ORDER BY active DESC, id DESC", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items, "sync_error": syncError})
}

func (s *Server) syncTelegramAdmins(ctx context.Context, chatID int64, members []map[string]any) error {
	values := make(map[int64]string)
	for _, member := range members {
		user, _ := member["user"].(map[string]any)
		id := telegramInt(user["id"])
		if id == 0 || boolAny(user["is_bot"]) != 0 {
			continue
		}
		label := strings.TrimSpace(stringValue(user["first_name"]) + " " + stringValue(user["last_name"]))
		if label == "" {
			label = stringValue(user["username"])
		}
		values[id] = truncate(label, 255)
	}
	return s.store.DB().InTx(ctx, func(tx *sql.Tx) error {
		for id, label := range values {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO group_bot_admins (chat_id,user_id,label,active,source,telegram_present,backend_authorized) VALUES (?,?,?,1,'telegram',1,0)
ON DUPLICATE KEY UPDATE label=IF(source='telegram',VALUES(label),label), telegram_present=1`, chatID, id, label); err != nil {
				return err
			}
		}
		if len(values) == 0 {
			_, err := tx.ExecContext(ctx, "UPDATE group_bot_admins SET telegram_present=0 WHERE chat_id=?", chatID)
			return err
		}
		ids := make([]int64, 0, len(values))
		for id := range values {
			ids = append(ids, id)
		}
		args := []any{chatID}
		for _, id := range ids {
			args = append(args, id)
		}
		_, err := tx.ExecContext(ctx, "UPDATE group_bot_admins SET telegram_present=0 WHERE chat_id=? AND user_id NOT IN ("+placeholders(len(ids))+")", args...)
		return err
	})
}

func (s *Server) createGroupBotAdmin(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	var payload botAdminInput
	if !decode(w, r, &payload) {
		return
	}
	if err := validateBotAdmin(payload); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := s.store.DB().Exec(r.Context(), `
INSERT INTO group_bot_admins (chat_id,user_id,label,active,source,notify_enabled,management_authorized,backend_authorized) VALUES (?,?,?,?,'manual',COALESCE(?,1),COALESCE(?,0),COALESCE(?,0))`, chatID, payload.UserID, strings.TrimSpace(payload.Label), boolInt(payload.Active != 0), payload.Notify, payload.Management, payload.Backend)
	if err != nil {
		internalError(w, err)
		return
	}
	id, _ := result.LastInsertId()
	webutil.JSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *Server) updateGroupBotAdmin(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "botAdminID")
	if !ok || !s.requireResource(w, r, "group_bot_admins", id) {
		return
	}
	var payload botAdminInput
	if !s.decodeRowUpdate(w, r, "group_bot_admins", id, &payload) {
		return
	}
	if err := validateBotAdmin(payload); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	err := s.rowTx(r, "group_bot_admins", "id", id, func(tx *sql.Tx) error {
		var priorID int64
		var source string
		if err := tx.QueryRowContext(r.Context(), "SELECT user_id,source FROM group_bot_admins WHERE id=? FOR UPDATE", id).Scan(&priorID, &source); err != nil {
			return err
		}
		if source == "telegram" && priorID != payload.UserID {
			return errors.New("Telegram identity cannot be edited")
		}
		if _, err := tx.ExecContext(r.Context(), "UPDATE group_bot_admins SET user_id=?,label=?,active=?,notify_enabled=COALESCE(?,notify_enabled),management_authorized=COALESCE(?,management_authorized),backend_authorized=COALESCE(?,backend_authorized) WHERE id=?", payload.UserID, strings.TrimSpace(payload.Label), payload.Active, payload.Notify, payload.Management, payload.Backend, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(r.Context(), "UPDATE admin_sessions s JOIN admins a ON a.id=s.admin_id SET s.revoked_at=UTC_TIMESTAMP() WHERE a.authorization_source='telegram' AND a.telegram_user_id IN (?,?)", priorID, payload.UserID)
		return err
	})
	if err != nil {
		configurationError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) deleteGroupBotAdmin(w http.ResponseWriter, r *http.Request) {
	s.deleteResource(w, r, "group_bot_admins", "botAdminID", "Group bot admin not found")
}

func (s *Server) ensureModerationSettings(ctx context.Context, chatID int64) error {
	columns := make([]string, 0, len(moderationCommands)*3)
	values := make([]string, 0, len(moderationCommands)*3)
	for _, command := range moderationCommands {
		columns = append(columns, command+"_enabled", command+"_allow_members", command+"_allowed_roles")
		roles := "super_admin,admin"
		allow := "0"
		if command == "report" {
			roles = "member"
			allow = "1"
		}
		values = append(values, "1", allow, "'"+roles+"'")
	}
	_, err := s.store.DB().Exec(ctx, "INSERT INTO moderation_command_settings (chat_id,"+strings.Join(columns, ",")+") VALUES (?,"+strings.Join(values, ",")+") ON DUPLICATE KEY UPDATE chat_id=chat_id", chatID)
	return err
}

func (s *Server) getModerationSettings(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	if err := s.ensureModerationSettings(r.Context(), chatID); err != nil {
		internalError(w, err)
		return
	}
	item, err := s.store.QueryMap(r.Context(), "SELECT * FROM moderation_command_settings WHERE chat_id=?", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, item)
}

func (s *Server) saveModerationSettings(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	var payload map[string]any
	if !decode(w, r, &payload) {
		return
	}
	if err := s.ensureModerationSettings(r.Context(), chatID); err != nil {
		internalError(w, err)
		return
	}
	assignments := make([]string, 0)
	current, err := s.store.QueryMap(r.Context(), "SELECT * FROM moderation_command_settings WHERE chat_id=?", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	payload, ok = mergeRowPayload(w, r, payload, current)
	if !ok {
		return
	}
	args := make([]any, 0)
	for _, command := range moderationCommands {
		roles := normalizeRoles(stringDefault(payload[command+"_allowed_roles"], defaultRoles(command)))
		assignments = append(assignments, command+"_enabled=?", command+"_allow_members=?", command+"_allowed_roles=?")
		args = append(args, boolDefault(payload[command+"_enabled"], true), boolInt(strings.Contains(","+roles+",", ",member,")), roles)
	}
	reportMode := stringDefault(payload["report_notify_mode"], "private")
	if reportMode != "private" && reportMode != "group_mention" && reportMode != "both" {
		webutil.Detail(w, http.StatusBadRequest, "invalid report_notify_mode")
		return
	}
	warnAction := stringDefault(payload["warn_action"], "temp_mute")
	if warnAction == "temp_mute" && !validateDurationField(w, payload, "warn_action_duration_minutes", 1, 43200) {
		return
	}
	if warnAction != "temp_mute" && warnAction != "perm_mute" && warnAction != "kick" && warnAction != "ban" {
		webutil.Detail(w, http.StatusBadRequest, "invalid warn_action")
		return
	}
	extra := []struct {
		key   string
		value any
	}{
		{"report_allow_admins", boolInt(strings.Contains(","+normalizeRoles(stringDefault(payload["report_allowed_roles"], "member"))+",", ",admin,"))},
		{"report_notify_mode", reportMode},
		{"warn_threshold", maxInt(intAny(payload["warn_threshold"], 3), 1)}, {"warn_action", warnAction},
		{"warn_action_duration_minutes", maxInt(intAny(payload["warn_action_duration_minutes"], 10), 1)},
	}
	for _, item := range extra {
		assignments = append(assignments, item.key+"=?")
		args = append(args, item.value)
	}
	args = append(args, chatID)
	if _, err := s.rowExec(r, "moderation_command_settings", "chat_id", chatID, "UPDATE moderation_command_settings SET "+strings.Join(assignments, ",")+" WHERE chat_id=?", args...); err != nil {
		configurationError(w, err)
		return
	}
	item, _ := s.store.QueryMap(r.Context(), "SELECT * FROM moderation_command_settings WHERE chat_id=?", chatID)
	webutil.JSON(w, http.StatusOK, item)
}

func normalizeRoles(value string) string {
	valid := map[string]bool{"super_admin": true, "admin": true, "member": true}
	found := map[string]bool{}
	for _, role := range strings.Split(value, ",") {
		role = strings.TrimSpace(role)
		if valid[role] {
			found[role] = true
		}
	}
	ordered := []string{}
	for _, role := range []string{"super_admin", "admin", "member"} {
		if found[role] {
			ordered = append(ordered, role)
		}
	}
	return strings.Join(ordered, ",")
}

func defaultRoles(command string) string {
	if command == "report" {
		return "member"
	}
	return "super_admin,admin"
}

func defaultAutoDeleteTypes() map[string]bool {
	result := map[string]bool{}
	for _, key := range autoDeleteTypes {
		result[key] = false
	}
	return result
}
func defaultRateWeights() map[string]int {
	return map[string]int{"text": 1, "media": 1, "file": 1, "voice": 1, "sticker": 1}
}

const (
	defaultLongTextReply  = "🗑 <b>已删除超长消息</b>\n用户：{username}\nID: {user_id}\n原因：<i>消息超过长度限制</i>"
	defaultRateLimitReply = "🔇 <b>已限制发言</b>\n用户：{username}\nID: {user_id}\n时长：<b>{duration}</b>\n原因：<i>发言频率过高</i>"
)

var contentActionValues = map[string]bool{
	"none":      true,
	"warn":      true,
	"temp_mute": true,
	"kick":      true,
	"perm_mute": true,
	"ban":       true,
}

func (s *Server) ensureMessageControl(ctx context.Context, chatID int64) error {
	types, _ := json.Marshal(defaultAutoDeleteTypes())
	weights, _ := json.Marshal(defaultRateWeights())
	_, err := s.store.DB().Exec(ctx, "INSERT INTO message_control_settings (chat_id,auto_delete_types_json,channel_whitelist_json,rate_weights_json,long_text_reply,rate_limit_reply) VALUES (?,?,'[]',?,'','') ON DUPLICATE KEY UPDATE chat_id=chat_id", chatID, string(types), string(weights))
	return err
}

func (s *Server) messageControl(ctx context.Context, chatID int64) (map[string]any, error) {
	if err := s.ensureMessageControl(ctx, chatID); err != nil {
		return nil, err
	}
	item, err := s.store.QueryMap(ctx, "SELECT * FROM message_control_settings WHERE chat_id=?", chatID)
	if err != nil {
		return nil, err
	}
	types := defaultAutoDeleteTypes()
	_ = json.Unmarshal([]byte(stringValue(item["auto_delete_types_json"])), &types)
	weights := defaultRateWeights()
	_ = json.Unmarshal([]byte(stringValue(item["rate_weights_json"])), &weights)
	whitelist := []int64{}
	_ = json.Unmarshal([]byte(stringValue(item["channel_whitelist_json"])), &whitelist)
	item["auto_delete_types"] = types
	item["rate_weights"] = weights
	item["channel_whitelist"] = whitelist
	delete(item, "auto_delete_types_json")
	delete(item, "rate_weights_json")
	delete(item, "channel_whitelist_json")
	return item, nil
}

func (s *Server) getMessageControl(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	item, err := s.messageControl(r.Context(), chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, item)
}

func (s *Server) saveMessageControl(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	var payload map[string]any
	if !decode(w, r, &payload) {
		return
	}
	if err := s.ensureMessageControl(r.Context(), chatID); err != nil {
		internalError(w, err)
		return
	}
	mode := stringDefault(payload["command_delete_mode"], "off")
	current, err := s.messageControl(r.Context(), chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	payload, ok = mergeRowPayload(w, r, payload, current)
	if !ok {
		return
	}
	mode = stringDefault(payload["command_delete_mode"], "off")
	if !map[string]bool{"off": true, "managed": true, "managed_and_unaddressed": true, "all": true}[mode] {
		webutil.Detail(w, http.StatusBadRequest, "无效的指令消息删除模式")
		return
	}
	types := defaultAutoDeleteTypes()
	if raw, ok := payload["auto_delete_types"].(map[string]any); ok {
		for key := range types {
			types[key] = boolAny(raw[key]) != 0
		}
	}
	weights := defaultRateWeights()
	if raw, ok := payload["rate_weights"].(map[string]any); ok {
		for key := range weights {
			weights[key] = boundedAny(raw[key], 1, 1, 10)
		}
	}
	longTextAction := stringDefault(payload["long_text_action"], "none")
	if !contentActionValues[longTextAction] {
		webutil.Detail(w, http.StatusBadRequest, "无效的长消息处罚动作")
		return
	}
	if !validateDurationField(w, payload, "long_text_action_duration_seconds", 60, 2592000) || !validateDurationField(w, payload, "rate_limit_restrict_seconds", 60, 2592000) {
		return
	}
	longTextActionDuration := intAny(payload["long_text_action_duration_seconds"], 60)
	longTextReply := truncate(stringDefault(payload["long_text_reply"], defaultLongTextReply), 4096)
	rateLimitReply := truncate(stringDefault(payload["rate_limit_reply"], defaultRateLimitReply), 4096)
	whitelist := []int64{}
	if raw, ok := payload["channel_whitelist"].([]any); ok {
		seen := map[int64]bool{}
		for _, value := range raw {
			id := telegramInt(value)
			if !seen[id] {
				seen[id] = true
				whitelist = append(whitelist, id)
			}
		}
	}
	if len(whitelist) > 100 {
		webutil.Detail(w, http.StatusBadRequest, "频道白名单最多保存 100 个频道")
		return
	}
	typesJSON, _ := json.Marshal(types)
	weightsJSON, _ := json.Marshal(weights)
	whitelistJSON, _ := json.Marshal(whitelist)
	_, err = s.rowExec(r, "message_control_settings", "chat_id", chatID, `UPDATE message_control_settings SET auto_delete_enabled=?,auto_delete_types_json=?,auto_delete_long_text_length=?,long_text_action=?,long_text_action_duration_seconds=?,long_text_reply=?,channel_whitelist_json=?,command_delete_mode=?,rate_limit_enabled=?,rate_limit_notify=?,rate_limit_media_group_as_one=?,rate_limit_window_seconds=?,rate_limit_max_weight=?,rate_limit_restrict_seconds=?,rate_limit_reply=?,rate_weights_json=? WHERE chat_id=?`, boolAny(payload["auto_delete_enabled"]), string(typesJSON), boundedAny(payload["auto_delete_long_text_length"], 1000, 100, 10000), longTextAction, longTextActionDuration, longTextReply, string(whitelistJSON), mode, boolAny(payload["rate_limit_enabled"]), boolDefault(payload["rate_limit_notify"], true), boolAny(payload["rate_limit_media_group_as_one"]), boundedAny(payload["rate_limit_window_seconds"], 60, 10, 3600), boundedAny(payload["rate_limit_max_weight"], 10, 1, 1000), intAny(payload["rate_limit_restrict_seconds"], 60), rateLimitReply, string(weightsJSON), chatID)
	if err != nil {
		configurationError(w, err)
		return
	}
	item, _ := s.messageControl(r.Context(), chatID)
	webutil.JSON(w, http.StatusOK, item)
}

type scheduledInput struct {
	Name           string          `json:"name"`
	Active         int             `json:"active"`
	StartTime      string          `json:"start_time"`
	EndTime        string          `json:"end_time"`
	Weekdays       []int           `json:"weekdays"`
	Permissions    map[string]bool `json:"permissions"`
	TimezoneOffset int             `json:"timezone_offset_minutes"`
	TriggerMessage string          `json:"trigger_message"`
	ReleaseMessage string          `json:"release_message"`
	Note           string          `json:"note"`
}

func normalizeScheduled(p *scheduledInput) error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return errors.New("name cannot be empty")
	}
	if p.StartTime == "" {
		p.StartTime = "00:00"
	}
	if p.EndTime == "" {
		p.EndTime = "23:59"
	}
	if !regexp.MustCompile(`^(?:[01]\d|2[0-3]):[0-5]\d$`).MatchString(p.StartTime) || !regexp.MustCompile(`^(?:[01]\d|2[0-3]):[0-5]\d$`).MatchString(p.EndTime) {
		return errors.New("time must be HH:MM")
	}
	seen := map[int]bool{}
	days := []int{}
	for _, d := range p.Weekdays {
		if d >= 1 && d <= 7 && !seen[d] {
			seen[d] = true
			days = append(days, d)
		}
	}
	if len(days) == 0 {
		days = []int{1, 2, 3, 4, 5, 6, 7}
	}
	sort.Ints(days)
	p.Weekdays = days
	if p.TimezoneOffset == 0 {
		p.TimezoneOffset = 480
	}
	if p.TimezoneOffset < -720 || p.TimezoneOffset > 840 {
		return errors.New("invalid timezone offset")
	}
	defaults := defaultPermissions()
	if p.Permissions == nil {
		p.Permissions = map[string]bool{}
	}
	for _, key := range permissionFields {
		if _, ok := p.Permissions[key]; !ok {
			p.Permissions[key] = defaults[key]
		}
	}
	p.TriggerMessage = truncate(strings.TrimSpace(p.TriggerMessage), 4096)
	p.ReleaseMessage = truncate(strings.TrimSpace(p.ReleaseMessage), 4096)
	return nil
}
func defaultPermissions() map[string]bool {
	return map[string]bool{"can_send_messages": true, "can_send_audios": true, "can_send_documents": true, "can_send_photos": true, "can_send_videos": true, "can_send_video_notes": true, "can_send_voice_notes": true, "can_send_polls": true, "can_send_other_messages": true, "can_add_web_page_previews": true, "can_change_info": false, "can_invite_users": true, "can_pin_messages": false, "can_manage_topics": false}
}

func (s *Server) scheduledItem(ctx context.Context, id int64) (map[string]any, error) {
	item, err := s.store.QueryMap(ctx, "SELECT * FROM scheduled_restriction_tasks WHERE id=?", id)
	if err != nil {
		return nil, err
	}
	weekdays := []int{}
	permissions := defaultPermissions()
	_ = json.Unmarshal([]byte(stringValue(item["weekdays_json"])), &weekdays)
	_ = json.Unmarshal([]byte(stringValue(item["permissions_json"])), &permissions)
	item["weekdays"] = weekdays
	item["permissions"] = permissions
	delete(item, "weekdays_json")
	delete(item, "permissions_json")
	return item, nil
}
func (s *Server) listScheduledRestrictions(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	items, err := s.store.QueryMaps(r.Context(), "SELECT * FROM scheduled_restriction_tasks WHERE chat_id=? ORDER BY active DESC,start_time ASC,id DESC", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	for _, item := range items {
		weekdays := []int{}
		permissions := defaultPermissions()
		_ = json.Unmarshal([]byte(stringValue(item["weekdays_json"])), &weekdays)
		_ = json.Unmarshal([]byte(stringValue(item["permissions_json"])), &permissions)
		item["weekdays"] = weekdays
		item["permissions"] = permissions
		delete(item, "weekdays_json")
		delete(item, "permissions_json")
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items, "permission_fields": permissionFields})
}
func (s *Server) createScheduledRestriction(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	var p scheduledInput
	if !decode(w, r, &p) {
		return
	}
	if err := normalizeScheduled(&p); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	weekdays, _ := json.Marshal(p.Weekdays)
	permissions, _ := json.Marshal(p.Permissions)
	result, err := s.store.DB().Exec(r.Context(), "INSERT INTO scheduled_restriction_tasks (chat_id,name,active,start_time,end_time,weekdays_json,permissions_json,timezone_offset_minutes,trigger_message,release_message,note) VALUES (?,?,?,?,?,?,?,?,?,?,?)", chatID, p.Name, boolInt(p.Active != 0), p.StartTime, p.EndTime, string(weekdays), string(permissions), p.TimezoneOffset, p.TriggerMessage, p.ReleaseMessage, strings.TrimSpace(p.Note))
	if err != nil {
		internalError(w, err)
		return
	}
	id, _ := result.LastInsertId()
	webutil.JSON(w, http.StatusOK, map[string]any{"id": id})
}
func (s *Server) updateScheduledRestriction(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "taskID")
	if !ok || !s.requireResource(w, r, "scheduled_restriction_tasks", id) {
		return
	}
	var p scheduledInput
	if !s.decodeRowUpdate(w, r, "scheduled_restriction_tasks", id, &p) {
		return
	}
	if err := normalizeScheduled(&p); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	weekdays, _ := json.Marshal(p.Weekdays)
	permissions, _ := json.Marshal(p.Permissions)
	result, err := s.rowExec(r, "scheduled_restriction_tasks", "id", id, "UPDATE scheduled_restriction_tasks SET name=?,active=?,start_time=?,end_time=?,weekdays_json=?,permissions_json=?,timezone_offset_minutes=?,trigger_message=?,release_message=?,note=? WHERE id=?", p.Name, boolInt(p.Active != 0), p.StartTime, p.EndTime, string(weekdays), string(permissions), p.TimezoneOffset, p.TriggerMessage, p.ReleaseMessage, strings.TrimSpace(p.Note), id)
	if err != nil {
		configurationError(w, err)
		return
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		webutil.Detail(w, http.StatusNotFound, "Scheduled restriction task not found")
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}
func (s *Server) toggleScheduledRestriction(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "taskID")
	if !ok || !s.requireResource(w, r, "scheduled_restriction_tasks", id) {
		return
	}
	var p struct {
		Active *bool `json:"active"`
	}
	if !decode(w, r, &p) {
		return
	}
	var err error
	if p.Active == nil {
		_, err = s.rowExec(r, "scheduled_restriction_tasks", "id", id, "UPDATE scheduled_restriction_tasks SET active=CASE active WHEN 1 THEN 0 ELSE 1 END WHERE id=?", id)
	} else {
		_, err = s.rowExec(r, "scheduled_restriction_tasks", "id", id, "UPDATE scheduled_restriction_tasks SET active=? WHERE id=?", boolInt(*p.Active), id)
	}
	if err != nil {
		configurationError(w, err)
		return
	}
	item, err := s.scheduledItem(r.Context(), id)
	if err != nil {
		webutil.Detail(w, http.StatusNotFound, "Scheduled restriction task not found")
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true, "item": item})
}
func (s *Server) deleteScheduledRestriction(w http.ResponseWriter, r *http.Request) {
	s.deleteResource(w, r, "scheduled_restriction_tasks", "taskID", "Scheduled restriction task not found")
}

func intAny(value any, fallback int) int {
	switch v := value.(type) {
	case json.Number:
		n, e := strconv.Atoi(v.String())
		if e == nil {
			return n
		}
	case float64:
		return int(v)
	case int:
		return v
	case string:
		n, e := strconv.Atoi(v)
		if e == nil {
			return n
		}
	}
	return fallback
}
func boundedAny(value any, fallback, min, max int) int {
	n := intAny(value, fallback)
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}
func boolAny(value any) int {
	switch v := value.(type) {
	case bool:
		return boolInt(v)
	case json.Number:
		return boolInt(v.String() != "0")
	case float64:
		return boolInt(v != 0)
	case string:
		return boolInt(truthy(v))
	case int:
		return boolInt(v != 0)
	}
	return 0
}
func boolDefault(value any, fallback bool) int {
	if value == nil {
		return boolInt(fallback)
	}
	return boolAny(value)
}
func stringDefault(value any, fallback string) string {
	result := stringValue(value)
	if result == "" {
		return fallback
	}
	return result
}
