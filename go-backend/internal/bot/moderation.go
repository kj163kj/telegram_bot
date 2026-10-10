package bot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/database"

	"telegram-verify/go-backend/internal/telegram"
)

var durationRE = regexp.MustCompile(`^(\d+)([smhd])$`)
var resultIDRE = regexp.MustCompile(`(?mi)^\s*ID\s*[:：]\s*(\d+)`)
var linkedResultIDRE = regexp.MustCompile(`(?mi)^\s*ID\s*[:：]\s*<a href="tg://user\?id=(\d+)">`)

type pendingCommand struct {
	Command               string
	ChatID                int64
	ConfirmationMessageID int64
	TargetID              int64
	TargetName            string
	Reason                string
	DurationSeconds       int
	CreatedAt             time.Time
}

func (r *Runtime) handleModerationCommand(ctx context.Context, message *Message, command string) error {
	r.moderationCache.Delete(message.Chat.ID)
	settings, err := r.moderationSettings(ctx, message.Chat.ID)
	if err != nil {
		return err
	}
	if !truthy(settings[command+"_enabled"]) {
		return r.commandReply(ctx, message, "/"+command+" 指令未启用")
	}
	role := "admin"
	if !anonymousAdmin(message) {
		role = r.operatorRole(ctx, message.Chat.ID, message)
	}
	if !roleAllowed(settings, command, role) {
		return r.commandReply(ctx, message, fmt.Sprintf("您暂无使用 /%s的权限", command))
	}
	if command == "report" {
		return r.report(ctx, message, settings, role)
	}
	message = r.trustedReplyTarget(ctx, message)
	targetID, targetName, reason, duration, parseErr := parseTarget(message, command)
	if parseErr != "" {
		return r.commandReply(ctx, message, parseErr)
	}
	if (command == "ban" || command == "dban" || command == "kick" || command == "mute" || command == "warn") && !r.mayPunish(ctx, message.Chat.ID, targetID) {
		return r.commandReply(ctx, message, "目标权限无法确认或目标是管理员，已暂停操作")
	}
	if anonymousAdmin(message) {
		return r.confirmCommand(ctx, message, command, targetID, targetName, reason, duration, settings)
	}
	return r.executeModeration(ctx, message, command, targetID, targetName, reason, duration, settings)
}

func (r *Runtime) confirmCommand(ctx context.Context, message *Message, command string, targetID int64, targetName, reason string, duration int, settings map[string]string) error {
	token, err := newToken()
	if err != nil {
		return err
	}
	token = token[:12]
	key := actions.Event(ctx)
	if key == "" {
		key = "command:" + token
	}
	pending := pendingCommand{Command: command, ChatID: message.Chat.ID, TargetID: targetID,
		TargetName: targetName, Reason: reason, DurationSeconds: duration, CreatedAt: time.Now()}
	if _, err := r.db.ExecContext(ctx, `INSERT IGNORE INTO command_confirmations
        (token,event_key,payload_json,expires_at) VALUES (?,?,?,UTC_TIMESTAMP()+INTERVAL 5 MINUTE)`, token, key, mustJSON(pending)); err != nil {
		return err
	}
	var saved []byte
	if err := r.db.QueryRowContext(ctx, "SELECT token,payload_json FROM command_confirmations WHERE event_key=?", key).Scan(&token, &saved); err != nil {
		return err
	}
	if err := json.Unmarshal(saved, &pending); err != nil {
		return err
	}
	text := fmt.Sprintf("确认执行 /%s\n操作：%s\n目标：%s\nID: %s", command, commandLabel(command), targetName, idHTML(targetID))
	if duration > 0 {
		text += "\n时长：" + formatDuration(duration)
	}
	if reason != "" {
		text += "\n原因：" + html.EscapeString(reason)
	}
	markup := map[string]any{"inline_keyboard": [][]map[string]string{{
		{"text": "确认执行", "callback_data": "mc:" + token + ":confirm"},
		{"text": "取消", "callback_data": "mc:" + token + ":cancel"},
	}}}
	sent, err := r.send(ctx, message.Chat.ID, text, map[string]any{"parse_mode": "HTML", "reply_markup": markup})
	if err != nil {
		return err
	}
	confirmationMessageID := telegram.Int64(sent["message_id"])
	if confirmationMessageID == 0 {
		return fmt.Errorf("Telegram did not return a confirmation message ID")
	}
	_, err = r.db.ExecContext(ctx, "UPDATE command_confirmations SET message_id=? WHERE token=?", confirmationMessageID, token)
	return err
}

func (r *Runtime) executeModeration(ctx context.Context, message *Message, command string, targetID int64, targetName, reason string, duration int, settings map[string]string) error {
	text, err := r.executeModerationText(ctx, message, command, targetID, targetName, reason, duration, settings)
	if err != nil {
		return err
	}
	return r.commandReply(ctx, message, text)
}

func (r *Runtime) executeModerationText(ctx context.Context, message *Message, command string, targetID int64, targetName, reason string, duration int, settings map[string]string) (string, error) {
	var err error
	result := "success"
	var warningCount int
	var cleanup *cleanupResult
	switch command {
	case "mute":
		err = r.restrict(ctx, message.Chat.ID, targetID, untilTime(duration))
	case "warn":
		warningCount, err = r.addWarning(ctx, message.Chat.ID, targetID, reason)
	case "ban":
		err = r.tg.BanChatMember(ctx, message.Chat.ID, targetID, false)
	case "dban":
		all := firstNonEmpty(settings["dban_delete_mode"], "all") == "all"
		if !all {
			value, cleanupErr := r.deleteUserMessagesDetailed(ctx, message.Chat.ID, targetID, settings)
			cleanup = &value
			if cleanupErr != nil && ctx.Err() != nil {
				return "", cleanupErr
			}
		}
		err = r.tg.BanChatMember(ctx, message.Chat.ID, targetID, all)
	case "kick":
		err = r.tg.BanChatMember(ctx, message.Chat.ID, targetID, false)
		if err == nil {
			err = r.tg.UnbanChatMember(ctx, message.Chat.ID, targetID)
		}
	case "unmute":
		err = r.unrestrict(ctx, message.Chat.ID, targetID)
	case "unban":
		err = r.tg.UnbanChatMember(ctx, message.Chat.ID, targetID)
	case "unwarn":
		var remaining *int
		remaining, err = r.removeWarning(ctx, message.Chat.ID, targetID)
		if err == nil && remaining == nil {
			return fmt.Sprintf("用户 %s 当前没有可解除的警告\nID: %s", targetName, idHTML(targetID)), nil
		}
	}
	if err != nil {
		result = "failed"
	}
	if err != nil {
		r.logCommand(ctx, message, command, targetID, reason, "failed", err.Error())
		return "", err
	}
	text := commandSuccess(command, targetName, targetID, reason, duration, warningCount, settings)
	if command == "dban" {
		if cleanup != nil {
			text += fmt.Sprintf("\n索引清理：成功 %d，失败 %d，跳过 %d\n仅覆盖系统最近 48 小时记录的消息", cleanup.Succeeded, cleanup.Failed, cleanup.Skipped)
		} else {
			text += "\n已请求 Telegram 原生清理；API 不返回删除数量，实际范围由 Telegram 决定"
		}
	}
	details := map[string]any{"error": "", "duration_seconds": duration}
	_ = r.logValues(ctx, "command", "command_used", message.Chat.ID, message.From, map[string]any{"actor_user_id": message.From.ID, "target_user_id": targetID, "command": "/" + command, "reason": reason, "result": result, "details": details})
	return text, nil
}

func (r *Runtime) report(ctx context.Context, message *Message, settings map[string]string, role string) error {
	if message.ReplyToMessage == nil || message.ReplyToMessage.From == nil {
		r.logCommand(ctx, message, "report", 0, "", "invalid_no_reply", "")
		return r.commandReply(ctx, message, "请回复需要举报的消息后使用 /report\n可在指令后填写原因，例如：/report ad")
	}
	target := message.ReplyToMessage.From
	reason := parseReportReason(message.Content())
	if reason == "" {
		reason = "未填写"
	}
	reported := reportState{
		ChatID: message.Chat.ID, MessageID: message.ReplyToMessage.MessageID,
		TargetID: target.ID, ReporterID: message.From.ID, Reason: reason,
		ChatTitle: message.Chat.Title, Reporter: *message.From, Target: *target,
	}
	text := fmt.Sprintf("已举报用户 %s\nID: %s\n原因：%s", mentionHTML(*target), idHTML(target.ID), html.EscapeString(reason))
	markup := map[string]any{"inline_keyboard": reportButtons(reported, role == "member", message.From.ID)}
	adminCount, err := r.notifyReport(ctx, reported, settings["report_notify_mode"])
	if err != nil {
		return err
	}
	_ = r.logValues(ctx, "command", "command_used", message.Chat.ID, message.From, map[string]any{
		"actor_user_id": message.From.ID, "target_user_id": target.ID, "command": "/report",
		"action": "report", "result": "success", "reason": reason,
		"details": map[string]any{"notify_mode": firstNonEmpty(settings["report_notify_mode"], "private"), "reported_message_id": reported.MessageID, "admin_count": adminCount},
	})
	return r.commandReplyWithMarkup(ctx, message, text, markup)
}

type reportState struct {
	ChatID, MessageID, TargetID, ReporterID int64
	Reason                                  string
	ChatTitle                               string
	Reporter, Target                        User
}

func parseReportReason(text string) string {
	parts := strings.Fields(strings.TrimSpace(text))
	if len(parts) <= 1 {
		return ""
	}
	return strings.TrimSpace(strings.Join(parts[1:], " "))
}

func reportButtons(state reportState, member bool, closeUser int64) [][]map[string]string {
	data := func(action int) string {
		return fmt.Sprintf("r:%d:%d:%d:%d", action, state.ChatID, state.MessageID, state.TargetID)
	}
	rows := [][]map[string]string{
		{{"text": "删除此消息并踢出", "callback_data": data(1)}},
		{{"text": "删除该用户的所有消息并踢出", "callback_data": data(2)}},
		{{"text": "仅删除此消息", "callback_data": data(3)}},
	}
	if member {
		rows = append(rows, []map[string]string{{"text": "我也要举报", "callback_data": data(4)}})
	}
	if closeUser != 0 {
		rows = append(rows, []map[string]string{{"text": "关闭消息", "callback_data": fmt.Sprintf("command_close:%d", closeUser)}})
	}
	return rows
}

func (r *Runtime) handleReportCallback(ctx context.Context, callback *CallbackQuery) error {
	if strings.HasPrefix(callback.Data, "mc:") {
		return r.handleCommandConfirm(ctx, callback)
	}
	if !strings.HasPrefix(callback.Data, "r:") {
		return nil
	}
	parts := strings.Split(callback.Data, ":")
	if len(parts) != 5 {
		return r.tg.AnswerCallback(ctx, callback.ID, "无效举报操作", true)
	}
	action, _ := strconv.Atoi(parts[1])
	state := reportState{
		ChatID: parseInt64(parts[2]), MessageID: parseInt64(parts[3]), TargetID: parseInt64(parts[4]),
		ReporterID: callback.From.ID, Reason: "按钮举报", Reporter: callback.From,
		Target: User{ID: parseInt64(parts[4]), FirstName: "用户"},
	}
	if action < 1 || action > 4 || state.ChatID == 0 || state.MessageID <= 0 || state.TargetID <= 0 {
		return r.tg.AnswerCallback(ctx, callback.ID, "无效举报操作", true)
	}
	role := r.operatorRole(ctx, state.ChatID, &Message{Chat: Chat{ID: state.ChatID}, From: &callback.From})
	if action == 4 {
		if role != "member" {
			return r.tg.AnswerCallback(ctx, callback.ID, "仅普通成员可以再次举报", true)
		}
		if callback.Message == nil || callback.Message.Chat.ID != state.ChatID || (callback.Message.Chat.Type != "group" && callback.Message.Chat.Type != "supergroup") {
			return r.tg.AnswerCallback(ctx, callback.ID, "请在原群内使用此按钮", true)
		}
		settings, err := r.moderationSettings(ctx, state.ChatID)
		if err != nil {
			return err
		}
		if !truthy(settings["report_enabled"]) || !roleAllowed(settings, "report", "member") {
			return r.tg.AnswerCallback(ctx, callback.ID, "举报功能未对普通成员开放", true)
		}
		state.ChatTitle = callback.Message.Chat.Title
		if _, err := r.notifyReport(ctx, state, settings["report_notify_mode"]); err != nil {
			return err
		}
		_ = r.logReportAction(ctx, callback, state, "report_again", "success")
		return r.tg.AnswerCallback(ctx, callback.ID, "已举报，感谢你的反馈", false)
	}
	if role != "super_admin" && role != "admin" {
		return r.tg.AnswerCallback(ctx, callback.ID, "仅管理员可以处理举报", true)
	}
	if !r.mayPunish(ctx, state.ChatID, state.TargetID) {
		return r.tg.AnswerCallback(ctx, callback.ID, "目标权限无法确认或是管理员，已暂停操作", true)
	}
	var err error
	resultText := "已处理"
	actionName := map[int]string{1: "delete_kick", 2: "delete_all_kick", 3: "delete_only"}[action]
	switch action {
	case 3:
		err = r.deleteMessageErr(ctx, state.ChatID, state.MessageID)
		resultText = "已删除被举报消息"
	case 1:
		err = r.deleteMessageErr(ctx, state.ChatID, state.MessageID)
		if err == nil {
			err = r.tg.BanChatMember(ctx, state.ChatID, state.TargetID, false)
			if err == nil {
				err = r.tg.UnbanChatMember(ctx, state.ChatID, state.TargetID)
			}
		}
		resultText = "已删除消息并踢出用户"
	case 2:
		err = r.tg.BanChatMember(ctx, state.ChatID, state.TargetID, true)
		if err == nil {
			err = r.tg.UnbanChatMember(ctx, state.ChatID, state.TargetID)
		}
		resultText = "已删除该用户所有消息并踢出用户"
	}
	if err != nil {
		_ = r.logReportAction(ctx, callback, state, actionName, "failed")
		return err
	}
	_ = r.logReportAction(ctx, callback, state, actionName, "success")
	if callback.Message != nil {
		_ = r.tg.Call(ctx, "editMessageReplyMarkup", map[string]any{
			"chat_id": callback.Message.Chat.ID, "message_id": callback.Message.MessageID,
			"reply_markup": map[string]any{"inline_keyboard": [][]map[string]string{}},
		}, nil)
	}
	return r.tg.AnswerCallback(ctx, callback.ID, resultText, false)
}

func (r *Runtime) logReportAction(ctx context.Context, callback *CallbackQuery, state reportState, action, result string) error {
	return r.logValues(ctx, "command", "report_action_clicked", state.ChatID, &callback.From, map[string]any{
		"actor_user_id": callback.From.ID, "target_user_id": state.TargetID, "command": "/report",
		"action": action, "result": result,
		"details": map[string]any{"message_id": state.MessageID, "callback_user_id": callback.From.ID},
	})
}

func (r *Runtime) handleCommandConfirm(ctx context.Context, callback *CallbackQuery) error {
	parts := strings.Split(callback.Data, ":")
	if len(parts) != 3 {
		return nil
	}
	if parts[2] != "confirm" && parts[2] != "cancel" {
		return r.tg.AnswerCallback(ctx, callback.ID, "无效操作", true)
	}
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("confirm", parts[1]), 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	var pending pendingCommand
	var raw []byte
	var status, resultText string
	var expires time.Time
	err = r.db.QueryRowContext(ctx, "SELECT payload_json,message_id,status,COALESCE(result_text,''),expires_at FROM command_confirmations WHERE token=?", parts[1]).Scan(&raw, &pending.ConfirmationMessageID, &status, &resultText, &expires)
	if err == sql.ErrNoRows || err == nil && status == "pending" && time.Now().After(expires) {
		if callback.Message != nil {
			_ = r.clearCommandConfirmationButtons(ctx, callback.Message.Chat.ID, callback.Message.MessageID)
		}
		return r.tg.AnswerCallback(ctx, callback.ID, "该操作已失效，请重新发送指令", true)
	}
	if err != nil {
		return err
	}
	messageID := pending.ConfirmationMessageID
	if err := json.Unmarshal(raw, &pending); err != nil {
		return err
	}
	pending.ConfirmationMessageID = messageID
	if callback.Message == nil || callback.Message.Chat.ID != pending.ChatID || callback.Message.MessageID != pending.ConfirmationMessageID {
		return r.tg.AnswerCallback(ctx, callback.ID, "无效的确认消息", true)
	}
	if !isChatAdmin(ctx, r.tg, pending.ChatID, callback.From.ID) {
		return r.tg.AnswerCallback(ctx, callback.ID, "仅群管理员可以确认匿名管理指令", true)
	}
	ctx = actions.WithEvent(ctx, r.db, "confirmation:"+parts[1])
	if status == "done" || status == "cancelled" {
		if err := r.editCommandConfirmation(ctx, pending, resultText); err != nil {
			return err
		}
		return r.tg.AnswerCallback(ctx, callback.ID, "该操作已处理", false)
	}
	if parts[2] == "cancel" {
		if status != "pending" {
			return r.tg.AnswerCallback(ctx, callback.ID, "操作已开始，不能取消", true)
		}
		text := fmt.Sprintf("已取消执行 /%s\n操作：%s\n目标：%s\nID: %s", pending.Command, commandLabel(pending.Command), pending.TargetName, idHTML(pending.TargetID))
		if _, err := r.db.ExecContext(ctx, "UPDATE command_confirmations SET status='cancelled',result_text=? WHERE token=?", text, parts[1]); err != nil {
			return err
		}
		if err := r.editCommandConfirmation(ctx, pending, text); err != nil {
			return err
		}
		return r.tg.AnswerCallback(ctx, callback.ID, "已取消", false)
	}
	message := &Message{MessageID: pending.ConfirmationMessageID, Chat: Chat{ID: pending.ChatID}, From: &callback.From}
	r.moderationCache.Delete(pending.ChatID)
	settings, err := r.moderationSettings(ctx, pending.ChatID)
	if err != nil {
		return err
	}
	enabled, err := r.groupEnabled(ctx, pending.ChatID)
	if err != nil {
		return err
	}
	destructive := pending.Command == "ban" || pending.Command == "dban" || pending.Command == "kick" || pending.Command == "mute" || pending.Command == "warn"
	if !enabled || !truthy(settings[pending.Command+"_enabled"]) || !roleAllowed(settings, pending.Command, r.operatorRole(ctx, pending.ChatID, message)) || destructive && !r.mayPunish(ctx, pending.ChatID, pending.TargetID) {
		return r.tg.AnswerCallback(ctx, callback.ID, "当前策略或目标权限已变化，操作暂停", true)
	}
	if _, err := r.db.ExecContext(ctx, "UPDATE command_confirmations SET status='running' WHERE token=?", parts[1]); err != nil {
		return err
	}
	resultText, err = r.executeModerationText(ctx, message, pending.Command, pending.TargetID, pending.TargetName, pending.Reason, pending.DurationSeconds, settings)
	if err != nil {
		return err
	}
	if err := r.db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE command_confirmations SET status='done',result_text=? WHERE token=?", resultText, parts[1]); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT IGNORE INTO bot_result_messages (chat_id,message_id,target_user_id) VALUES (?,?,?)", pending.ChatID, pending.ConfirmationMessageID, pending.TargetID)
		return err
	}); err != nil {
		return err
	}
	if err := r.editCommandConfirmation(ctx, pending, resultText); err != nil {
		return err
	}
	return r.tg.AnswerCallback(ctx, callback.ID, "已执行", false)
}

func (r *Runtime) editCommandConfirmation(ctx context.Context, pending pendingCommand, text string) error {
	return r.call(ctx, "editMessageText", map[string]any{
		"chat_id": pending.ChatID, "message_id": pending.ConfirmationMessageID,
		"text": text, "parse_mode": "HTML",
		"reply_markup": map[string]any{"inline_keyboard": [][]map[string]string{}},
	})
}

func (r *Runtime) clearCommandConfirmationButtons(ctx context.Context, chatID, messageID int64) error {
	return r.call(ctx, "editMessageReplyMarkup", map[string]any{
		"chat_id": chatID, "message_id": messageID,
		"reply_markup": map[string]any{"inline_keyboard": [][]map[string]string{}},
	})
}

func (r *Runtime) moderationSettings(ctx context.Context, chatID int64) (map[string]string, error) {
	return r.moderationCache.Load(chatID, func() (map[string]string, error) {
		_, err := r.db.ExecContext(ctx, `
INSERT IGNORE INTO moderation_command_settings (chat_id)
VALUES (?)`, chatID)
		if err != nil {
			return nil, err
		}
		rows, err := r.queryMaps(ctx, "SELECT * FROM moderation_command_settings WHERE chat_id=?", chatID)
		if err != nil {
			return nil, err
		}
		result := map[string]string{}
		if len(rows) == 0 {
			return result, nil
		}
		for k, v := range rows[0] {
			result[k] = stringValue(v)
		}
		return result, nil
	})
}
func (r *Runtime) operatorRole(ctx context.Context, chatID int64, message *Message) string {
	if message.From == nil {
		return "member"
	}
	var role string
	lookupErr := r.db.QueryRowContext(ctx, "SELECT role FROM admins WHERE telegram_user_id=? AND active=1 LIMIT 1", message.From.ID).Scan(&role)
	if lookupErr != nil && lookupErr != sql.ErrNoRows {
		return "unknown"
	}
	if lookupErr == nil {
		if role == "super_admin" {
			return "super_admin"
		}
	}
	var count int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM group_bot_admins WHERE chat_id=? AND user_id=? AND active=1 AND management_authorized=1 AND source='manual'", chatID, message.From.ID).Scan(&count); err != nil {
		return "unknown"
	}
	if count > 0 {
		return "admin"
	}
	member, err := r.tg.GetChatMember(ctx, chatID, message.From.ID)
	if err != nil {
		return "unknown"
	}
	if status := stringValue(member["status"]); status == "creator" || status == "administrator" {
		return "admin"
	}
	return "member"
}
func roleAllowed(settings map[string]string, command, role string) bool {
	roles := strings.Split(settings[command+"_allowed_roles"], ",")
	for _, item := range roles {
		if strings.TrimSpace(item) == role {
			return true
		}
	}
	return false
}
func anonymousAdmin(message *Message) bool {
	return message.SenderChat != nil && message.SenderChat.ID == message.Chat.ID
}
func parseTarget(message *Message, command string) (int64, string, string, int, string) {
	args := strings.Fields(message.Content())
	args = args[1:]
	var target *User
	if message.ReplyToMessage != nil {
		target = message.ReplyToMessage.From
		if target != nil && target.IsBot {
			target = nil
		}
	}
	if target == nil && len(args) > 0 {
		if id, err := strconv.ParseInt(args[0], 10, 64); err == nil {
			target = &User{ID: id, FirstName: strconv.FormatInt(id, 10)}
			args = args[1:]
		} else {
			return 0, "", "", 0, "用户 ID 格式不正确"
		}
	}
	if target == nil {
		return 0, "", "", 0, fmt.Sprintf("请回复一条消息使用 /%s，或使用 /%s 用户ID 原因", command, command)
	}
	duration := 0
	if command == "mute" {
		if len(args) == 0 {
			return 0, "", "", 0, "请明确指定 60s 至 30d，或 permanent"
		}
		if args[0] != "permanent" {
			seconds, _ := parseDuration(args[0])
			if seconds < 60 || seconds > 30*86400 {
				return 0, "", "", 0, "禁言时长必须为 60 秒至 30 天"
			}
			duration = seconds
		}
		args = args[1:]
	}
	reason := strings.TrimSpace(strings.Join(args, " "))
	name := mentionHTML(*target)
	return target.ID, name, reason, duration, ""
}
func parseDuration(value string) (int, string) {
	match := durationRE.FindStringSubmatch(strings.TrimSpace(value))
	if len(match) != 3 {
		return 0, ""
	}
	amount, err := strconv.Atoi(match[1])
	multipliers := map[string]int{"s": 1, "m": 60, "h": 3600, "d": 86400}
	if err != nil || amount < 1 || amount > 30*86400/multipliers[match[2]] {
		return 0, ""
	}
	return amount * multipliers[match[2]], match[1] + match[2]
}
func untilTime(seconds int) *time.Time {
	if seconds <= 0 {
		return nil
	}
	value := time.Now().UTC().Add(time.Duration(seconds) * time.Second)
	return &value
}
func formatDuration(seconds int) string {
	if seconds <= 0 {
		return ""
	}
	if seconds%86400 == 0 {
		return fmt.Sprintf("%d天", seconds/86400)
	}
	if seconds%3600 == 0 {
		return fmt.Sprintf("%d小时", seconds/3600)
	}
	if seconds%60 == 0 {
		return fmt.Sprintf("%d分钟", seconds/60)
	}
	return fmt.Sprintf("%d秒", seconds)
}
func commandLabel(command string) string {
	labels := map[string]string{"mute": "禁言用户", "warn": "警告用户", "ban": "封禁用户", "dban": "封禁并删除消息", "kick": "踢出用户", "unmute": "解除禁言", "unban": "解除封禁", "unwarn": "解除最近一次警告"}
	return labels[command]
}
func commandFailure(command string) string {
	return map[string]string{"mute": "禁言失败", "warn": "警告记录失败", "ban": "封禁失败", "dban": "封禁并删除消息失败", "kick": "踢出失败", "unmute": "解除禁言失败", "unban": "解除封禁失败", "unwarn": "解除警告失败"}[command]
}
func commandSuccess(command, name string, id int64, reason string, duration, warnCount int, settings map[string]string) string {
	reason = html.EscapeString(firstNonEmpty(reason, "无"))
	linkedID := idHTML(id)
	switch command {
	case "mute":
		return fmt.Sprintf("已禁言用户 %s\nID: %s\n时长：%s\n原因：%s", name, linkedID, firstNonEmpty(formatDuration(duration), "永久"), reason)
	case "warn":
		return fmt.Sprintf("已警告用户 %s\nID: %s\n次数：%d/%d\n原因：%s", name, linkedID, warnCount, intSetting(settings, "warn_threshold", 3), reason)
	case "ban":
		return fmt.Sprintf("已封禁用户 %s\nID: %s\n原因：%s", name, linkedID, reason)
	case "dban":
		return fmt.Sprintf("已封禁并删除用户 %s 的消息\nID: %s\n原因：%s", name, linkedID, reason)
	case "kick":
		return fmt.Sprintf("已踢出用户 %s\nID: %s\n原因：%s", name, linkedID, reason)
	case "unmute":
		return fmt.Sprintf("已解除用户 %s 的禁言\nID: %s", name, linkedID)
	case "unban":
		return fmt.Sprintf("已解除用户 %s 的封禁\nID: %s", name, linkedID)
	case "unwarn":
		return fmt.Sprintf("已解除用户 %s 最近一次警告\nID: %s", name, linkedID)
	}
	return "操作已完成"
}
func mentionPlain(user User) string {
	if user.Username != "" {
		return "@" + user.Username
	}
	return firstNonEmpty(user.Name(), strconv.FormatInt(user.ID, 10))
}
func (r *Runtime) commandReply(ctx context.Context, message *Message, text string) error {
	sent, err := r.send(ctx, message.Chat.ID, text, map[string]any{"parse_mode": "HTML", "reply_to_message_id": message.MessageID, "reply_markup": map[string]any{"inline_keyboard": [][]map[string]string{{{"text": "关闭消息", "callback_data": fmt.Sprintf("command_close:%d", firstNonZero(message.From.ID))}}}}})
	if err == nil {
		if match := linkedResultIDRE.FindStringSubmatch(text); len(match) == 2 {
			_, err = r.db.ExecContext(ctx, "INSERT IGNORE INTO bot_result_messages (chat_id,message_id,target_user_id) VALUES (?,?,?)", message.Chat.ID, telegram.Int64(sent["message_id"]), parseInt64(match[1]))
		}
	}
	return err
}

func (r *Runtime) trustedReplyTarget(ctx context.Context, message *Message) *Message {
	if message.ReplyToMessage == nil || message.ReplyToMessage.From == nil || !message.ReplyToMessage.From.IsBot {
		return message
	}
	var targetID int64
	if err := r.db.QueryRowContext(ctx, "SELECT target_user_id FROM bot_result_messages WHERE chat_id=? AND message_id=?", message.Chat.ID, message.ReplyToMessage.MessageID).Scan(&targetID); err != nil {
		return message
	}
	copyMessage, copyReply := *message, *message.ReplyToMessage
	copyReply.From = &User{ID: targetID, FirstName: strconv.FormatInt(targetID, 10)}
	copyMessage.ReplyToMessage = &copyReply
	return &copyMessage
}
func (r *Runtime) commandReplyWithMarkup(ctx context.Context, message *Message, text string, markup map[string]any) error {
	_, err := r.send(ctx, message.Chat.ID, text, map[string]any{"parse_mode": "HTML", "reply_to_message_id": message.MessageID, "reply_markup": markup})
	return err
}
func (r *Runtime) addWarning(ctx context.Context, chatID, userID int64, reason string) (int, error) {
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("warning", fmt.Sprintf("%d:%d", chatID, userID)), 5*time.Second)
	if err != nil {
		return 0, err
	}
	defer release()
	key := actions.Event(ctx)
	if key == "" {
		key, err = newToken()
		if err != nil {
			return 0, err
		}
	}
	var pending int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM warning_events WHERE chat_id=? AND user_id=? AND status='pending' AND revoked_at IS NULL AND event_key<>? AND decision_json IS NOT NULL", chatID, userID, key).Scan(&pending); err != nil {
		return 0, err
	}
	if pending > 0 {
		return 0, fmt.Errorf("previous warning decision is pending recovery")
	}
	var count int
	var status string
	var eventID int64
	var raw []byte
	var revoked sql.NullTime
	r.moderationCache.Delete(chatID)
	settings, err := r.moderationSettings(ctx, chatID)
	if err != nil {
		return 0, err
	}
	err = r.db.InTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT id,warning_count,status,decision_json,revoked_at FROM warning_events WHERE event_key=? AND chat_id=? AND user_id=?", key, chatID, userID).Scan(&eventID, &count, &status, &raw, &revoked)
		if err == nil {
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		if !r.mayPunish(ctx, chatID, userID) {
			return fmt.Errorf("target permissions unknown or protected")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO moderation_warnings (chat_id,user_id,warn_count,last_reason) VALUES (?,?,1,?) ON DUPLICATE KEY UPDATE warn_count=warn_count+1,last_reason=VALUES(last_reason)`, chatID, userID, reason); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT warn_count FROM moderation_warnings WHERE chat_id=? AND user_id=?", chatID, userID).Scan(&count); err != nil {
			return err
		}
		raw, err = json.Marshal(map[string]any{"escalate": count >= intSetting(settings, "warn_threshold", 3), "action": settings["warn_action"], "minutes": intSetting(settings, "warn_action_duration_minutes", 10)})
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO warning_events (event_key,chat_id,user_id,reason,warning_count,decision_json) VALUES (?,?,?,?,?,?)", key, chatID, userID, reason, count, string(raw))
		if err == nil {
			eventID, err = result.LastInsertId()
		}
		return err
	})
	if err != nil || status == "done" {
		return count, err
	}
	var decision struct {
		Escalate bool   `json:"escalate"`
		Action   string `json:"action"`
		Minutes  int    `json:"minutes"`
	}
	if len(raw) == 0 {
		// Legacy pending warnings require a fresh explicit decision before recovery.
		return count, fmt.Errorf("warning decision unavailable; manual review required")
	}
	if err := json.Unmarshal(raw, &decision); err != nil {
		return count, err
	}
	if decision.Escalate && !revoked.Valid {
		ctx = actions.WithEvent(ctx, r.db, fmt.Sprintf("warning:%d", eventID))
		if !r.mayPunish(ctx, chatID, userID) {
			return count, fmt.Errorf("target permissions unknown or protected")
		}
		if _, err := r.applyContentAction(ctx, chatID, userID, decision.Action, decision.Minutes, "累计警告达到门槛"); err != nil {
			return count, err
		}
	}
	err = r.db.InTx(ctx, func(tx *sql.Tx) error {
		if decision.Escalate && !revoked.Valid {
			var consumed int
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM warning_events WHERE chat_id=? AND user_id=? AND id<=? AND consumed_at IS NULL AND revoked_at IS NULL", chatID, userID, eventID).Scan(&consumed); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE moderation_warnings SET warn_count=GREATEST(0,warn_count-?) WHERE chat_id=? AND user_id=?", consumed, chatID, userID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE warning_events SET consumed_at=UTC_TIMESTAMP() WHERE chat_id=? AND user_id=? AND id<=? AND consumed_at IS NULL AND revoked_at IS NULL", chatID, userID, eventID); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "UPDATE warning_events SET status='done' WHERE event_key=? AND chat_id=? AND user_id=?", key, chatID, userID)
		return err
	})
	return count, err
}
func (r *Runtime) removeWarning(ctx context.Context, chatID, userID int64) (*int, error) {
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("warning", fmt.Sprintf("%d:%d", chatID, userID)), 5*time.Second)
	if err != nil {
		return nil, err
	}
	defer release()
	key := actions.Event(ctx)
	if key == "" {
		key, err = newToken()
		if err != nil {
			return nil, err
		}
	}
	var count int
	var found bool
	err = r.db.InTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT remaining_count FROM warning_revocations WHERE event_key=?", key).Scan(&count)
		if err == nil {
			found = true
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		err = tx.QueryRowContext(ctx, "SELECT warn_count FROM moderation_warnings WHERE chat_id=? AND user_id=? FOR UPDATE", chatID, userID).Scan(&count)
		if err == sql.ErrNoRows || err == nil && count <= 0 {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		count--
		if _, err := tx.ExecContext(ctx, "UPDATE moderation_warnings SET warn_count=? WHERE chat_id=? AND user_id=?", count, chatID, userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE warning_events SET revoked_at=UTC_TIMESTAMP() WHERE chat_id=? AND user_id=? AND revoked_at IS NULL AND consumed_at IS NULL ORDER BY id DESC LIMIT 1", chatID, userID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO warning_revocations (event_key,chat_id,user_id,remaining_count) VALUES (?,?,?,?)", key, chatID, userID, count)
		return err
	})
	if !found {
		return nil, err
	}
	return &count, err
}
func (r *Runtime) applyWarnAction(ctx context.Context, chatID, userID int64, settings map[string]string) error {
	action := settings["warn_action"]
	_, err := r.applyContentAction(ctx, chatID, userID, action, intSetting(settings, "warn_action_duration_minutes", 10), "累计警告达到门槛")
	return err
}
func (r *Runtime) restrict(ctx context.Context, chatID, userID int64, until *time.Time) error {
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("restriction", fmt.Sprintf("%d:%d", chatID, userID)), 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	if !r.mayPunish(ctx, chatID, userID) {
		return fmt.Errorf("target permissions unknown or protected")
	}
	if until != nil && (time.Until(*until) < 59*time.Second || time.Until(*until) > 30*24*time.Hour) {
		return fmt.Errorf("temporary restriction must last 60 seconds to 30 days")
	}
	member, err := r.tg.GetChatMember(ctx, chatID, userID)
	if err != nil {
		return err
	}
	chat, err := r.tg.GetChat(ctx, chatID)
	if err != nil {
		return err
	}
	prior, ok := chat["permissions"].(map[string]any)
	if !ok {
		return fmt.Errorf("group permissions unavailable")
	}
	if stringValue(member["status"]) == "restricted" {
		prior = member
	}
	permissions := fullPermissions(false)
	_, err = r.db.ExecContext(ctx, `INSERT IGNORE INTO member_restriction_snapshots (chat_id,user_id,permissions_json,applied_permissions_json,prior_until) VALUES (?,?,?,?,?)`, chatID, userID, mustJSON(prior), mustJSON(permissions), telegram.Int64(member["until_date"]))
	if err != nil {
		return err
	}
	return r.tg.RestrictChatMember(ctx, chatID, userID, permissions, until)
}
func (r *Runtime) unrestrict(ctx context.Context, chatID, userID int64) error {
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("restriction", fmt.Sprintf("%d:%d", chatID, userID)), 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	member, err := r.tg.GetChatMember(ctx, chatID, userID)
	if err != nil {
		return err
	}
	if stringValue(member["status"]) != "restricted" {
		if stringValue(member["status"]) == "member" || stringValue(member["status"]) == "left" {
			_, err := r.db.ExecContext(ctx, "DELETE FROM member_restriction_snapshots WHERE chat_id=? AND user_id=?", chatID, userID)
			return err
		}
		return fmt.Errorf("member state does not permit restoration")
	}
	var raw, appliedRaw string
	var priorUntil int64
	if err := r.db.QueryRowContext(ctx, "SELECT permissions_json,applied_permissions_json,prior_until FROM member_restriction_snapshots WHERE chat_id=? AND user_id=?", chatID, userID).Scan(&raw, &appliedRaw, &priorUntil); err != nil {
		return fmt.Errorf("restriction snapshot unavailable: %w", err)
	}
	chat, err := r.tg.GetChat(ctx, chatID)
	if err != nil {
		return err
	}
	baseline, ok := chat["permissions"].(map[string]any)
	if !ok {
		return fmt.Errorf("group permissions unavailable")
	}
	var prior, applied map[string]any
	if json.Unmarshal([]byte(raw), &prior) != nil || json.Unmarshal([]byte(appliedRaw), &applied) != nil {
		return fmt.Errorf("invalid restriction snapshot")
	}
	if priorUntil > 0 && priorUntil <= time.Now().Unix() {
		prior = baseline
		priorUntil = 0
	}
	if priorUntil > time.Now().Unix() && priorUntil < time.Now().Unix()+60 {
		return fmt.Errorf("previous restriction expires shortly; restoration deferred")
	}
	permissions := fullPermissions(false)
	for _, field := range permissionFields {
		permissions[field] = boolValue(prior[field]) && boolValue(baseline[field])
	}
	if !permissionsEqual(member, applied) {
		if permissionsEqual(member, permissions) && telegram.Int64(member["until_date"]) == priorUntil {
			_, err := r.db.ExecContext(ctx, "DELETE FROM member_restriction_snapshots WHERE chat_id=? AND user_id=?", chatID, userID)
			return err
		}
		return fmt.Errorf("member restrictions changed; manual review required")
	}
	var until *time.Time
	if priorUntil > time.Now().Unix()+60 {
		value := time.Unix(priorUntil, 0)
		until = &value
	}
	if err := r.tg.RestrictChatMember(ctx, chatID, userID, permissions, until); err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, "DELETE FROM member_restriction_snapshots WHERE chat_id=? AND user_id=?", chatID, userID)
	return err
}
func (r *Runtime) deleteUserMessages(ctx context.Context, chatID, userID int64, settings map[string]string) (int, error) {
	result, err := r.deleteUserMessagesDetailed(ctx, chatID, userID, settings)
	return result.Succeeded, err
}

type cleanupResult struct{ Succeeded, Failed, Skipped int }

func (r *Runtime) deleteUserMessagesDetailed(ctx context.Context, chatID, userID int64, settings map[string]string) (cleanupResult, error) {
	mode := firstNonEmpty(settings["dban_delete_mode"], "all")
	query := "SELECT message_id FROM moderation_message_log WHERE chat_id=? AND user_id=? ORDER BY id DESC"
	args := []any{chatID, userID}
	if mode == "days" {
		query = "SELECT message_id FROM moderation_message_log WHERE chat_id=? AND user_id=? AND created_at>=UTC_TIMESTAMP()-INTERVAL ? DAY ORDER BY id DESC"
		args = append(args, intSetting(settings, "dban_delete_days", 1))
	}
	if mode == "count" {
		query += " LIMIT ?"
		args = append(args, intSetting(settings, "dban_delete_count", 20))
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return cleanupResult{}, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return cleanupResult{}, err
	}
	rows.Close()
	result := cleanupResult{}
	var failures []error
	for _, id := range ids {
		if err := r.checkMessageCurrent(ctx); err != nil {
			return result, err
		}
		err := r.tg.DeleteMessage(ctx, chatID, id)
		var apiErr *telegram.APIError
		if err == nil {
			result.Succeeded++
		} else if errors.As(err, &apiErr) && apiErr.ErrorCode == 400 && strings.Contains(strings.ToLower(apiErr.Description), "message to delete not found") {
			result.Skipped++
		} else {
			result.Failed++
			failures = append(failures, err)
		}
		if ctx.Err() != nil {
			break
		}
	}
	return result, errors.Join(failures...)
}
func (r *Runtime) logCommand(ctx context.Context, message *Message, command string, targetID int64, reason, result, errText string) {
	_ = r.logValues(ctx, "command", "command_used", message.Chat.ID, message.From, map[string]any{"actor_user_id": firstNonZero(message.From.ID), "target_user_id": targetID, "command": "/" + command, "reason": reason, "result": result, "details": map[string]any{"error": errText}})
}

type reportAdmin struct {
	ID    int64
	Label string
}

func (r *Runtime) notifyReport(ctx context.Context, state reportState, mode string) (int, error) {
	if mode != "private" && mode != "group_mention" && mode != "both" {
		mode = "private"
	}
	admins, err := r.reportAdmins(ctx, state.ChatID)
	if err != nil {
		return 0, err
	}
	if state.ChatTitle == "" {
		_ = r.db.QueryRowContext(ctx, "SELECT COALESCE(title,'') FROM `groups` WHERE chat_id=?", state.ChatID).Scan(&state.ChatTitle)
	}
	text := reportNoticeText(state)
	if mode == "private" || mode == "both" {
		markup := map[string]any{"inline_keyboard": reportButtons(state, false, 0)}
		for _, admin := range admins {
			if _, sendErr := r.send(ctx, admin.ID, text, map[string]any{"parse_mode": "HTML", "reply_markup": markup}); sendErr != nil {
				continue
			}
		}
	}
	if mode == "group_mention" || mode == "both" {
		mentions := make([]string, 0, len(admins))
		for _, admin := range admins {
			mentions = append(mentions, mentionByID(admin.ID, firstNonEmpty(admin.Label, "管理员")))
		}
		if len(mentions) == 0 {
			mentions = append(mentions, "未配置群组管理员")
		}
		markup := map[string]any{"inline_keyboard": reportButtons(state, true, 0)}
		_, _ = r.send(ctx, state.ChatID, strings.Join(mentions, " ")+"\n"+text, map[string]any{
			"parse_mode": "HTML", "reply_to_message_id": state.MessageID, "reply_markup": markup,
		})
	}
	return len(admins), nil
}

func (r *Runtime) reportAdmins(ctx context.Context, chatID int64) ([]reportAdmin, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT user_id,COALESCE(label,'管理员') FROM group_bot_admins WHERE chat_id=? AND active=1 AND notify_enabled=1 ORDER BY id", chatID)
	if err != nil {
		return nil, err
	}
	items := make([]reportAdmin, 0)
	seen := make(map[int64]bool)
	for rows.Next() {
		var item reportAdmin
		if rows.Scan(&item.ID, &item.Label) == nil && item.ID != 0 && !seen[item.ID] {
			seen[item.ID] = true
			items = append(items, item)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(items) > 0 {
		return items, rows.Err()
	}
	rows, err = r.db.QueryContext(ctx, "SELECT telegram_user_id,COALESCE(NULLIF(display_name,''),username,'超级管理员') FROM admins WHERE role='super_admin' AND active=1 AND telegram_user_id IS NOT NULL ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item reportAdmin
		if rows.Scan(&item.ID, &item.Label) == nil && item.ID != 0 && !seen[item.ID] {
			seen[item.ID] = true
			items = append(items, item)
		}
	}
	return items, rows.Err()
}

func reportNoticeText(state reportState) string {
	reporter := state.Reporter
	if reporter.ID == 0 {
		reporter = User{ID: state.ReporterID, FirstName: "用户"}
	}
	target := state.Target
	if target.ID == 0 {
		target = User{ID: state.TargetID, FirstName: "用户"}
	}
	lines := []string{
		"<b>收到用户举报</b>",
		"<b>群：</b>" + html.EscapeString(firstNonEmpty(state.ChatTitle, strconv.FormatInt(state.ChatID, 10))),
		"<b>举报人：</b>" + mentionHTML(reporter),
		"<b>被举报用户：</b>" + mentionHTML(target),
		"<b>被举报用户 ID：</b>" + idHTML(state.TargetID),
		"<b>原因：</b>" + html.EscapeString(firstNonEmpty(state.Reason, "未填写")),
	}
	if link := reportMessageLink(state.ChatID, state.MessageID); link != "" {
		lines = append(lines, `<a href="`+html.EscapeString(link)+`">查看被举报消息</a>`)
	}
	return strings.Join(lines, "\n")
}

func reportMessageLink(chatID, messageID int64) string {
	chat := strconv.FormatInt(chatID, 10)
	if !strings.HasPrefix(chat, "-100") || messageID <= 0 {
		return ""
	}
	return fmt.Sprintf("https://t.me/c/%s/%d", strings.TrimPrefix(chat, "-100"), messageID)
}

func mentionByID(id int64, label string) string {
	return fmt.Sprintf(`<a href="tg://user?id=%d">@%s</a>`, id, html.EscapeString(strings.TrimPrefix(strings.TrimSpace(label), "@")))
}
