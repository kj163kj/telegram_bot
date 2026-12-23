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
	ReplyMessageID        int64 `json:",omitempty"`
	TargetName            string
	Reason                string
	DurationSeconds       int
	CreatedAt             time.Time
	// /dban N and /dban all: also delete the target's latest N, or all,
	// messages in the group (see dban_history.go).
	DeleteCount int  `json:",omitempty"`
	DeleteAll   bool `json:",omitempty"`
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
		role = r.precheckOperatorRole(ctx, message.Chat.ID, message)
	}
	if !roleAllowed(settings, command, role) {
		return r.commandReply(ctx, message, fmt.Sprintf("您暂无使用 /%s的权限", command))
	}
	if command == "report" {
		return r.report(ctx, message, settings, role)
	}
	if command != "dban" {
		message = r.trustedReplyTarget(ctx, message)
	}
	targetID, targetName, reason, duration, parseErr := parseTarget(message, command)
	if parseErr != "" {
		return r.commandReply(ctx, message, parseErr)
	}
	pending := pendingCommand{
		Command: command, ChatID: message.Chat.ID, TargetID: targetID, TargetName: targetName,
		Reason: reason, DurationSeconds: duration, CreatedAt: time.Now(),
	}
	if command == "dban" {
		pending.ReplyMessageID = message.ReplyToMessage.MessageID
		count, all, rest, problem := dbanScope(reason)
		if problem != "" {
			return r.commandReply(ctx, message, problem)
		}
		pending.DeleteCount, pending.DeleteAll, pending.Reason = count, all, rest
	}
	if anonymousAdmin(message) {
		if destructiveCommand(command) {
			if refusal := targetRefusal(command, r.targetStanding(ctx, message.Chat.ID, targetID)); refusal != "" {
				return r.commandReply(ctx, message, refusal)
			}
		}
		return r.confirmCommand(ctx, pending)
	}
	// The target is checked once, afresh, inside the member lock.
	text, err := r.executeModerationText(ctx, message, pending)
	var refused targetRefused
	if errors.As(err, &refused) {
		return r.commandReply(ctx, message, refused.reply)
	}
	if err != nil {
		return err
	}
	return r.commandReply(ctx, message, text)
}

const protectedTargetReply = "目标权限无法确认或目标是管理员，已暂停操作"

// alreadyBannedReply answers a command other than /dban aimed at a member
// who is already banned.
const alreadyBannedReply = "该用户已被封禁，无需重复操作"

// errProtectedTarget reports a failed locked target check; the command was not
// executed. Other callers keep treating it as a retryable error.
var errProtectedTarget = errors.New("target permissions unknown or protected")

// targetRefused is a locked target check that stopped a command, with the
// reply to give. It matches errProtectedTarget.
type targetRefused struct{ reply string }

func (e targetRefused) Error() string        { return errProtectedTarget.Error() + ": " + e.reply }
func (e targetRefused) Is(target error) bool { return target == errProtectedTarget }

// targetRefusal is the reply that stops a destructive command on a target in
// this standing, or "" when the command may run. A member who is already
// banned takes only /dban, which then just deletes the replied message:
// banning again changes nothing, and a kick or a mute would lift the ban.
func targetRefusal(command string, standing memberStanding) string {
	switch standing {
	case standingPunishable:
		return ""
	case standingBanned:
		if command == "dban" {
			return ""
		}
		return alreadyBannedReply
	}
	return protectedTargetReply
}

// targetStanding looks the target up afresh; a failed lookup is unknown.
func (r *Runtime) targetStanding(ctx context.Context, chatID, userID int64) memberStanding {
	standing, _ := r.memberStanding(ctx, chatID, userID)
	return standing
}

func destructiveCommand(command string) bool {
	switch command {
	case "ban", "dban", "kick", "mute", "warn":
		return true
	default:
		return false
	}
}

func (r *Runtime) confirmCommand(ctx context.Context, pending pendingCommand) error {
	token, err := newToken()
	if err != nil {
		return err
	}
	token = token[:12]
	key := actions.Event(ctx)
	if key == "" {
		key = "command:" + token
	}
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
	text := fmt.Sprintf("❓ <b>确认执行 /%s？</b>\n操作：%s\n目标：%s\nID: %s", pending.Command, commandLabel(pending.Command), pending.TargetName, idHTML(pending.TargetID))
	if pending.DurationSeconds > 0 {
		text += "\n时长：<b>" + formatDuration(pending.DurationSeconds) + "</b>"
	}
	if pending.Reason != "" {
		text += "\n原因：<i>" + html.EscapeString(pending.Reason) + "</i>"
	}
	markup := map[string]any{"inline_keyboard": [][]map[string]string{{
		{"text": "确认执行", "callback_data": "mc:" + token + ":confirm"},
		{"text": "取消", "callback_data": "mc:" + token + ":cancel"},
	}}}
	sent, err := r.send(ctx, pending.ChatID, text, map[string]any{"parse_mode": "HTML", "reply_markup": markup})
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

func (r *Runtime) executeModerationText(ctx context.Context, message *Message, pending pendingCommand) (string, error) {
	command, targetID, reason := pending.Command, pending.TargetID, pending.Reason
	replyMessageID := pending.ReplyMessageID
	if command == "dban" && (replyMessageID <= 0 || replyMessageID == message.MessageID) {
		return "", fmt.Errorf("dban requires a replied-to message")
	}
	ctx, release, err := r.lockMemberOperation(ctx, message.Chat.ID, targetID)
	if err != nil {
		return "", err
	}
	defer release()
	if enabled, err := r.groupEnabled(ctx, message.Chat.ID); err != nil {
		return "", err
	} else if !enabled {
		return "", errStaleMessage
	}
	r.moderationCache.Delete(message.Chat.ID)
	settings, err := r.moderationSettings(ctx, message.Chat.ID)
	if err != nil {
		return "", err
	}
	if !truthy(settings[command+"_enabled"]) {
		return "", fmt.Errorf("command policy or operator authorization changed")
	}
	// Both rechecks query Telegram afresh inside the member lock. They are
	// independent reads, so they run together instead of back to back.
	var role string
	standing := standingPunishable
	recheck := []func(){func() { role = r.operatorRole(ctx, message.Chat.ID, message) }}
	if destructiveCommand(command) {
		recheck = append(recheck, func() { standing = r.targetStanding(ctx, message.Chat.ID, targetID) })
	}
	concurrently(recheck...)
	if !roleAllowed(settings, command, role) {
		return "", fmt.Errorf("command policy or operator authorization changed")
	}
	if refusal := targetRefusal(command, standing); refusal != "" {
		return "", targetRefused{refusal}
	}
	// /dban on a member banned earlier (often by an earlier /dban) only
	// deletes the replied message: the ban stands and was recorded then.
	alreadyBanned := command == "dban" && standing == standingBanned
	if command == "dban" {
		if err := r.checkMessageCurrent(ctx); err != nil {
			return "", err
		}
	}
	var warningCount int
	switch command {
	case "mute":
		err = r.restrict(ctx, message.Chat.ID, targetID, untilTime(pending.DurationSeconds))
	case "warn":
		warningCount, err = r.addWarning(ctx, message.Chat.ID, targetID, reason)
	case "ban", "dban":
		if !alreadyBanned {
			err = r.tg.BanChatMember(ctx, message.Chat.ID, targetID, false)
		}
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
			return fmt.Sprintf("用户 %s 当前没有可解除的警告\nID: %s", pending.TargetName, idHTML(targetID)), nil
		}
	}
	if err != nil {
		r.logCommand(ctx, message, command, targetID, reason, "failed", err.Error())
		return "", err
	}
	if !alreadyBanned && (command == "mute" || command == "ban" || command == "dban" || command == "kick" || command == "warn") {
		if err := r.recordPenalty(ctx, message.Chat.ID, targetID, command, reason); err != nil {
			return "", err
		}
	}
	text := commandSuccess(command, pending.TargetName, targetID, reason, pending.DurationSeconds, warningCount, settings)
	details := map[string]any{"error": "", "duration_seconds": pending.DurationSeconds}
	if alreadyBanned {
		text = fmt.Sprintf("🚫 <b>该用户已处于封禁状态</b>\n用户：%s\nID: %s", pending.TargetName, idHTML(targetID))
		details["already_banned"] = true
	}
	queued := false
	if command == "dban" && dbanHistoryWanted(pending) {
		var line string
		queued, line, err = r.queueDBanHistory(ctx, message, pending)
		if err != nil {
			return "", err
		}
		text += "\n" + line
		details["history_count"], details["history_all"], details["history_queued"] = pending.DeleteCount, pending.DeleteAll, queued
	}
	if command == "dban" && queued {
		// The job deletes the replied message with the rest: the account
		// needs it to identify the sender.
		details["target_message_id"] = replyMessageID
	} else if command == "dban" {
		details["target_message_id"] = replyMessageID
		deleteErr := r.deleteMessageErr(ctx, message.Chat.ID, replyMessageID)
		switch {
		case deleteErr == nil:
			r.forgetContext(message.Chat.ID, replyMessageID)
			text += "\n已删除被回复的消息"
		case messageAlreadyDeleted(deleteErr):
			r.forgetContext(message.Chat.ID, replyMessageID)
			text += "\n被回复的消息已不存在"
		case !errors.Is(deleteErr, errStaleMessage) && retryable(deleteErr):
			return "", deleteErr
		default:
			details["error"] = deleteErr.Error()
			text += "\n未能确认被回复的消息已删除"
		}
	}
	_ = r.logValues(ctx, "command", "command_used", message.Chat.ID, message.From, map[string]any{"actor_user_id": message.From.ID, "target_user_id": targetID, "command": "/" + command, "reason": reason, "result": "success", "details": details})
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
	caseID, err := r.persistReport(ctx, reported, message.ReplyToMessage.Content(), messageEventKey(message.ReplyToMessage))
	if err != nil {
		return err
	}
	reported.CaseID = caseID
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
	CaseID                                  int64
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
		return fmt.Sprintf("rc:%d:%d", state.CaseID, action)
	}
	// Three short buttons per row keep the card low in the group.
	rows := [][]map[string]string{{
		{"text": "删除并踢出", "callback_data": data(1)},
		{"text": "警告", "callback_data": data(2)},
		{"text": "仅删除", "callback_data": data(3)},
	}}
	more := []map[string]string{}
	if member {
		more = append(more, map[string]string{"text": "我也要举报", "callback_data": data(4)})
	}
	if closeUser != 0 {
		more = append(more, map[string]string{"text": "关闭", "callback_data": fmt.Sprintf("command_close:%d", closeUser)})
	}
	if len(more) > 0 {
		rows = append(rows, more)
	}
	return rows
}

func (r *Runtime) handleReportCallback(ctx context.Context, callback *CallbackQuery) error {
	if strings.HasPrefix(callback.Data, "rc:") {
		return r.handlePersistentReportCallback(ctx, callback)
	}
	if strings.HasPrefix(callback.Data, "r:") {
		return r.tg.AnswerCallback(ctx, callback.ID, "旧举报按钮已失效，请重新举报", true)
	}
	if strings.HasPrefix(callback.Data, "mc:") {
		return r.handleCommandConfirm(ctx, callback)
	}
	return nil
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
	// The admin gate and the operator precheck below share one lookup of the
	// clicking user; executeModerationText authorizes it again inside the lock.
	ctx = withPrecheckMembers(ctx)
	if clicker, err := r.precheckMember(ctx, pending.ChatID, callback.From.ID); err != nil || !chatAdminStatus(clicker) {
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
	if pending.Command == "dban" && (pending.ReplyMessageID <= 0 || pending.ReplyMessageID == pending.ConfirmationMessageID) {
		return r.tg.AnswerCallback(ctx, callback.ID, "该操作缺少原消息，请回复要处理的消息后重新使用 /dban", true)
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
	if !enabled || !truthy(settings[pending.Command+"_enabled"]) || !roleAllowed(settings, pending.Command, r.precheckOperatorRole(ctx, pending.ChatID, message)) {
		return r.tg.AnswerCallback(ctx, callback.ID, "当前策略或目标权限已变化，操作暂停", true)
	}
	if destructiveCommand(pending.Command) {
		switch targetRefusal(pending.Command, r.targetStanding(ctx, pending.ChatID, pending.TargetID)) {
		case "":
		case alreadyBannedReply:
			return r.tg.AnswerCallback(ctx, callback.ID, alreadyBannedReply, true)
		default:
			return r.tg.AnswerCallback(ctx, callback.ID, "当前策略或目标权限已变化，操作暂停", true)
		}
	}
	if _, err := r.db.ExecContext(ctx, "UPDATE command_confirmations SET status='running' WHERE token=?", parts[1]); err != nil {
		return err
	}
	resultText, err = r.executeModerationText(ctx, message, pending)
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
	return r.resolveOperatorRole(ctx, chatID, message, r.freshMember)
}

// precheckOperatorRole decides whether to start a command before any lock is
// taken. It may reuse this update's earlier lookup of the operator; the
// command is authorized again with operatorRole inside the member lock.
func (r *Runtime) precheckOperatorRole(ctx context.Context, chatID int64, message *Message) string {
	return r.resolveOperatorRole(ctx, chatID, message, r.precheckMember)
}

func (r *Runtime) resolveOperatorRole(ctx context.Context, chatID int64, message *Message, lookup func(context.Context, int64, int64) (map[string]any, error)) string {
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
	member, err := lookup(ctx, chatID, message.From.ID)
	if err != nil {
		return "unknown"
	}
	if chatAdminStatus(member) {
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

// groupAnonymousBotID is the account Telegram names as the sender of an
// anonymous administrator's messages and as the one behind their member
// changes. It always stands for an administrator, although a member lookup
// says that account is not in the group.
const groupAnonymousBotID int64 = 1087968824

func anonymousAdmin(message *Message) bool {
	return message.SenderChat != nil && message.SenderChat.ID == message.Chat.ID
}

// fromBot reports a message whose sender is a bot. An anonymous
// administrator's messages name one as well, but a person wrote them.
func fromBot(message *Message) bool {
	return message.From.IsBot && !anonymousAdmin(message)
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
	// A reply to an anonymous administrator has a target, though Telegram
	// names a bot as the sender: say that it is protected instead of asking
	// for one. A user ID given with the command still counts.
	anonymousTarget := message.ReplyToMessage != nil && anonymousAdmin(message.ReplyToMessage)
	if command == "dban" {
		if anonymousTarget {
			return 0, "", "", 0, protectedTargetReply
		}
		reply := message.ReplyToMessage
		if target == nil || target.ID <= 0 || reply.SenderChat != nil || reply.Chat.ID != message.Chat.ID || reply.MessageID <= 0 || reply.MessageID == message.MessageID {
			return 0, "", "", 0, "请回复要处理的用户消息后使用 /dban，可在指令后填写原因"
		}
	}
	if target == nil && len(args) > 0 {
		if id, err := strconv.ParseInt(args[0], 10, 64); err == nil {
			target = &User{ID: id, FirstName: strconv.FormatInt(id, 10)}
			args = args[1:]
		} else if !anonymousTarget {
			return 0, "", "", 0, "用户 ID 格式不正确"
		}
	}
	if target == nil && anonymousTarget {
		return 0, "", "", 0, protectedTargetReply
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
	labels := map[string]string{"mute": "禁言用户", "warn": "警告用户", "ban": "封禁用户", "dban": "封禁并删除被回复的消息", "kick": "踢出用户", "unmute": "解除禁言", "unban": "解除封禁", "unwarn": "解除最近一次警告"}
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
		return fmt.Sprintf("🔇 <b>已禁言</b>\n用户：%s\nID: %s\n时长：<b>%s</b>\n原因：<i>%s</i>", name, linkedID, firstNonEmpty(formatDuration(duration), "永久"), reason)
	case "warn":
		return fmt.Sprintf("⚠️ <b>已警告</b>\n用户：%s\nID: %s\n次数：<b>%d/%d</b>\n原因：<i>%s</i>", name, linkedID, warnCount, intSetting(settings, "warn_threshold", 3), reason)
	case "ban", "dban":
		return fmt.Sprintf("🚫 <b>已封禁</b>\n用户：%s\nID: %s\n原因：<i>%s</i>", name, linkedID, reason)
	case "kick":
		return fmt.Sprintf("👢 <b>已踢出</b>\n用户：%s\nID: %s\n原因：<i>%s</i>", name, linkedID, reason)
	case "unmute":
		return fmt.Sprintf("🔊 <b>已解除禁言</b>\n用户：%s\nID: %s", name, linkedID)
	case "unban":
		return fmt.Sprintf("🔓 <b>已解除封禁</b>\n用户：%s\nID: %s", name, linkedID)
	case "unwarn":
		return fmt.Sprintf("↩️ <b>已撤销最近一次警告</b>\n用户：%s\nID: %s", name, linkedID)
	}
	return "✅ <b>操作已完成</b>"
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
	ctx, memberRelease, err := r.lockMemberOperation(ctx, chatID, userID)
	if err != nil {
		return 0, err
	}
	defer memberRelease()
	if enabled, err := r.groupEnabled(ctx, chatID); err != nil {
		return 0, err
	} else if !enabled {
		return 0, errStaleMessage
	}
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
	return r.removeSpecificWarning(ctx, chatID, userID, "")
}

func (r *Runtime) removeSpecificWarning(ctx context.Context, chatID, userID int64, originalEvent string) (*int, error) {
	ctx, memberRelease, err := r.lockMemberOperation(ctx, chatID, userID)
	if err != nil {
		return nil, err
	}
	defer memberRelease()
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
		if originalEvent != "" {
			var active int
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM warning_events WHERE chat_id=? AND user_id=? AND event_key=? AND revoked_at IS NULL AND consumed_at IS NULL", chatID, userID, originalEvent).Scan(&active); err != nil {
				return err
			}
			if active != 1 {
				return fmt.Errorf("原警告已撤销或已用于累计处置")
			}
		}
		found = true
		count--
		if _, err := tx.ExecContext(ctx, "UPDATE moderation_warnings SET warn_count=? WHERE chat_id=? AND user_id=?", count, chatID, userID); err != nil {
			return err
		}
		query := "UPDATE warning_events SET revoked_at=UTC_TIMESTAMP() WHERE chat_id=? AND user_id=? AND revoked_at IS NULL AND consumed_at IS NULL"
		args := []any{chatID, userID}
		if originalEvent != "" {
			query += " AND event_key=?"
			args = append(args, originalEvent)
		}
		if _, err := tx.ExecContext(ctx, query+" ORDER BY id DESC LIMIT 1", args...); err != nil {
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
	ctx, memberRelease, err := r.lockMemberOperation(ctx, chatID, userID)
	if err != nil {
		return err
	}
	defer memberRelease()
	if enabled, err := r.groupEnabled(ctx, chatID); err != nil {
		return err
	} else if !enabled {
		return errStaleMessage
	}
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("restriction", fmt.Sprintf("%d:%d", chatID, userID)), 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	// One fresh lookup inside the restriction lock serves both the
	// destructive-action check and the snapshot of prior permissions. The
	// group defaults are an independent read, so they are fetched alongside.
	var member, chat map[string]any
	var memberErr, chatErr error
	concurrently(
		func() { member, memberErr = r.tg.GetChatMember(ctx, chatID, userID) },
		func() { chat, chatErr = r.tg.GetChat(ctx, chatID) },
	)
	if !r.punishableMember(ctx, chatID, userID, member, memberErr) {
		return fmt.Errorf("target permissions unknown or protected")
	}
	if until != nil && (time.Until(*until) < 59*time.Second || time.Until(*until) > 30*24*time.Hour) {
		return fmt.Errorf("temporary restriction must last 60 seconds to 30 days")
	}
	if chatErr != nil {
		return chatErr
	}
	prior, ok := chat["permissions"].(map[string]any)
	if !ok {
		return fmt.Errorf("group permissions unavailable")
	}
	if stringValue(member["status"]) == "restricted" {
		prior = member
	}
	permissions := fullPermissions(false)
	// An existing snapshot keeps the earliest prior state. Taking it over from
	// a pending verification stops that verification's approval from lifting
	// this mute.
	_, err = r.db.ExecContext(ctx, `INSERT INTO member_restriction_snapshots (chat_id,user_id,permissions_json,applied_permissions_json,prior_until,source) VALUES (?,?,?,?,?,'moderation') ON DUPLICATE KEY UPDATE source='moderation'`, chatID, userID, mustJSON(prior), mustJSON(permissions), telegram.Int64(member["until_date"]))
	if err != nil {
		return err
	}
	return r.tg.RestrictChatMember(ctx, chatID, userID, permissions, until)
}
func (r *Runtime) unrestrict(ctx context.Context, chatID, userID int64) error {
	ctx, memberRelease, err := r.lockMemberOperation(ctx, chatID, userID)
	if err != nil {
		return err
	}
	defer memberRelease()
	if enabled, err := r.groupEnabled(ctx, chatID); err != nil {
		return err
	} else if !enabled {
		return errStaleMessage
	}
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("restriction", fmt.Sprintf("%d:%d", chatID, userID)), 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	// The member and group defaults are independent fresh reads.
	var member, chat map[string]any
	var memberErr, chatErr error
	concurrently(
		func() { member, memberErr = r.tg.GetChatMember(ctx, chatID, userID) },
		func() { chat, chatErr = r.tg.GetChat(ctx, chatID) },
	)
	if memberErr != nil {
		return memberErr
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
	if chatErr != nil {
		return chatErr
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
func (r *Runtime) deleteUserMessages(ctx context.Context, chatID, userID int64) error {
	rows, err := r.db.QueryContext(ctx, "SELECT message_id FROM moderation_message_log WHERE chat_id=? AND user_id=? ORDER BY id DESC", chatID, userID)
	if err != nil {
		return err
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
		return err
	}
	rows.Close()
	var failures []error
	for _, id := range ids {
		if err := r.checkMessageCurrent(ctx); err != nil {
			return err
		}
		err := r.tg.DeleteMessage(ctx, chatID, id)
		if err != nil && !messageAlreadyDeleted(err) {
			failures = append(failures, err)
		}
		if ctx.Err() != nil {
			break
		}
	}
	return errors.Join(failures...)
}

func messageAlreadyDeleted(err error) bool {
	var apiErr *telegram.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode == 400 && strings.Contains(strings.ToLower(apiErr.Description), "message to delete not found")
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
			payload := map[string]any{"chat_id": admin.ID, "text": text, "parse_mode": "HTML", "reply_markup": markup}
			if _, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO notification_outbox (event_key,chat_id,payload_json) VALUES (?,?,?)", fmt.Sprintf("report-notice:%d:%d", state.CaseID, admin.ID), state.ChatID, mustJSON(payload)); err != nil {
				return 0, err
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
		payload := map[string]any{"chat_id": state.ChatID, "text": strings.Join(mentions, " ") + "\n" + text,
			"parse_mode": "HTML", "reply_parameters": map[string]any{"message_id": state.MessageID, "allow_sending_without_reply": true}, "reply_markup": markup}
		if _, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO notification_outbox (event_key,chat_id,payload_json) VALUES (?,?,?)", fmt.Sprintf("report-notice:%d:group", state.CaseID), state.ChatID, mustJSON(payload)); err != nil {
			return 0, err
		}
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
		"🚩 <b>收到用户举报</b>",
		"群：<b>" + html.EscapeString(firstNonEmpty(state.ChatTitle, strconv.FormatInt(state.ChatID, 10))) + "</b>",
		"举报人：" + mentionHTML(reporter),
		"被举报用户：" + mentionHTML(target),
		"ID: " + idHTML(state.TargetID),
		"举报理由：",
		"<blockquote>" + html.EscapeString(firstNonEmpty(state.Reason, "未填写")) + "</blockquote>",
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
