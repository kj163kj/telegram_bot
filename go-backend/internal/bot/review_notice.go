package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"

	"telegram-verify/go-backend/internal/reviewcase"
	"telegram-verify/go-backend/internal/telegram"
)

// Review notices are private messages to a group's notified admins. They name
// the group, link the message and carry one row of buttons, so a ticket can
// be handled in Telegram without opening the admin site. The buttons only
// carry the ticket ID and a choice; the decision is rebuilt from the ticket
// and the group's current rules when a button is pressed.

// Choices in callback data "rv:<review id>:<choice>".
const (
	reviewChoiceSuggested = "a" // AI ticket: delete the message and apply the rule's punishment
	reviewChoiceDelete    = "d" // delete the message only
	reviewChoiceClean     = "c" // nothing wrong (AI and safety tickets)
	reviewChoiceReverse   = "u" // appeal: reverse the penalty
	reviewChoiceKeep      = "k" // appeal: keep the penalty
)

// ruleActionText describes a rule's punishment after the message is deleted.
func ruleActionText(action string, minutes int) string {
	switch action {
	case "temp_mute":
		return fmt.Sprintf("禁言 %d 分钟", minutes)
	case "perm_mute":
		return "永久禁言"
	case "kick":
		return "踢出"
	case "ban":
		return "踢出并封禁"
	case "ban_delete_all":
		return "删除其全部消息并封禁"
	case "warn":
		return "警告"
	}
	return ""
}

// ruleActionButton is the short label that fits a third of a phone screen.
func ruleActionButton(action string) string {
	switch action {
	case "temp_mute", "perm_mute":
		return "删除并禁言"
	case "kick":
		return "删除并踢出"
	case "ban", "ban_delete_all":
		return "删除并封禁"
	case "warn":
		return "删除并警告"
	}
	return ""
}

// reviewSuggestion rebuilds the punishment an AI ticket suggests from the
// group's current rule for the detected type. ok is false when the rule is
// gone or its action cannot be applied from a ticket.
func (r *Runtime) reviewSuggestion(ctx context.Context, row map[string]any) (reviewcase.Decision, string, bool) {
	var result map[string]any
	if json.Unmarshal([]byte(stringValue(row["result_json"])), &result) != nil {
		return reviewcase.Decision{}, "", false
	}
	typeKey := stringValue(result["type_key"])
	if typeKey == "" {
		return reviewcase.Decision{}, "", false
	}
	rules, err := r.queryMaps(ctx, "SELECT action,duration_minutes,label FROM spam_filter_rules WHERE chat_id=? AND type_key=? AND active=1 ORDER BY id LIMIT 1", row["chat_id"], typeKey)
	if err != nil || len(rules) == 0 {
		return reviewcase.Decision{}, "", false
	}
	action, minutes := stringValue(rules[0]["action"]), intValue(rules[0]["duration_minutes"], 30)
	if ruleActionButton(action) == "" {
		return reviewcase.Decision{}, "", false
	}
	decision := reviewcase.Decision{Status: "resolved", Action: action, DeleteMessage: true}
	if action == "temp_mute" {
		if minutes < 1 {
			minutes = 30
		}
		decision.Minutes = minutes
	}
	if reviewcase.Validate(decision) != nil {
		return reviewcase.Decision{}, "", false
	}
	return decision, "删除消息并" + ruleActionText(action, minutes), true
}

// appealReversal maps the appealed penalty to the action that lifts it.
func appealReversal(row map[string]any) string {
	var data struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal([]byte(stringValue(row["result_json"])), &data)
	switch data.Action {
	case "mute", "temp_mute", "perm_mute":
		return "unmute"
	case "ban", "dban", "ban_delete_all":
		return "unban"
	case "warn":
		return "unwarn"
	}
	return ""
}

// messageLink opens the message for group members (supergroups only).
func messageLink(chatID, messageID int64) string {
	const supergroupPrefix = -1000000000000
	if chatID > supergroupPrefix || messageID <= 0 {
		return ""
	}
	return fmt.Sprintf("https://t.me/c/%d/%d", supergroupPrefix-chatID, messageID)
}

// reviewNotice builds the HTML text and buttons of a review notice from the
// ticket alone, so a handled notice can be rebuilt with its formatting.
func (r *Runtime) reviewNotice(ctx context.Context, row map[string]any) (string, map[string]any) {
	id, chatID, messageID := telegram.Int64(row["id"]), telegram.Int64(row["chat_id"]), telegram.Int64(row["message_id"])
	source := stringValue(row["source"])
	lines := []string{
		fmt.Sprintf("%s <b>%s #%d</b>", reviewNoticeIcon(source), reviewNoticeTitle(source), id),
		"群：<b>" + html.EscapeString(firstNonEmpty(r.chatTitle(ctx, chatID), strconv.FormatInt(chatID, 10))) + "</b>",
	}
	if link := messageLink(chatID, messageID); link != "" {
		lines = append(lines, `消息：<a href="`+link+`">查看原消息</a>`)
	}
	data := func(choice string) string { return fmt.Sprintf("rv:%d:%s", id, choice) }
	buttons := []map[string]any{}
	hasMessage := messageID > 0 && stringValue(row["evidence_version"]) != ""
	switch {
	case source == "ai":
		if decision, label, ok := r.reviewSuggestion(ctx, row); ok && hasMessage {
			lines = append(lines, "建议：<b>"+html.EscapeString(label)+"</b>")
			buttons = append(buttons, map[string]any{"text": ruleActionButton(decision.Action), "callback_data": data(reviewChoiceSuggested)})
		} else if hasMessage {
			buttons = append(buttons, map[string]any{"text": "删除消息", "callback_data": data(reviewChoiceDelete)})
		}
		buttons = append(buttons, map[string]any{"text": "判为正常", "callback_data": data(reviewChoiceClean)})
	case source == "appeal":
		if appealReversal(row) != "" {
			buttons = append(buttons, map[string]any{"text": "撤销处罚", "callback_data": data(reviewChoiceReverse)})
		}
		buttons = append(buttons, map[string]any{"text": "维持处罚", "callback_data": data(reviewChoiceKeep)})
	case source == "observation" || source == "system":
		if hasMessage {
			buttons = append(buttons, map[string]any{"text": "删除消息", "callback_data": data(reviewChoiceDelete)})
		}
		buttons = append(buttons, map[string]any{"text": "判为正常", "callback_data": data(reviewChoiceClean)})
	}
	if site, _ := r.store.Setting(ctx, "site_url", ""); strings.TrimSpace(site) != "" {
		buttons = append(buttons, map[string]any{"text": "打开后台", "url": strings.TrimRight(strings.TrimSpace(site), "/") + "/admin"})
	}
	text := strings.Join(append(lines, r.reviewNoticeBody(ctx, row)...), "\n")
	if len(buttons) == 0 {
		return text, nil
	}
	return text, map[string]any{"inline_keyboard": [][]map[string]any{buttons}}
}

func reviewNoticeTitle(source string) string {
	switch source {
	case "ai":
		return "AI 审核待复核"
	case "appeal":
		return "处罚申诉"
	}
	return "群安全观察"
}

func reviewNoticeIcon(source string) string {
	switch source {
	case "ai":
		return "🤖"
	case "appeal":
		return "📨"
	}
	return "🔔"
}

// reviewNoticeBody holds what the admin judges: the AI verdict and the quoted
// message, the appeal reason, or the observation.
func (r *Runtime) reviewNoticeBody(ctx context.Context, row map[string]any) []string {
	evidence := stringValue(row["evidence"])
	switch stringValue(row["source"]) {
	case "ai":
		var result map[string]any
		_ = json.Unmarshal([]byte(stringValue(row["result_json"])), &result)
		lines := []string{
			"原因：" + html.EscapeString(reviewReasonLabel(stringValue(result["review_reason"]))),
			"AI 结论：" + html.EscapeString(aiVerdictLabel(result)),
			"用户：" + idHTML(telegram.Int64(row["user_id"])),
		}
		return appendQuote(lines, evidence, true)
	case "appeal":
		var reason string
		_ = r.db.QueryRowContext(ctx, "SELECT reason FROM review_reporters WHERE review_id=? AND user_id=?", row["id"], row["user_id"]).Scan(&reason)
		return appendQuote([]string{"申诉理由："}, firstNonEmpty(reason, evidence), false)
	}
	return appendQuote([]string{"情况："}, evidence, false)
}

// appendQuote adds text as a quote; long text is cut to 2000 characters, and
// an expandable quote shows only its first lines until opened.
func appendQuote(lines []string, text string, expandable bool) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return lines
	}
	open := "<blockquote>"
	if expandable {
		open = "<blockquote expandable>"
	}
	return append(lines, open+html.EscapeString(truncate(text, 2000))+"</blockquote>")
}

func (r *Runtime) queueReviewNotice(ctx context.Context, exec func(context.Context, string, ...any) error, row map[string]any, keyPrefix string) error {
	chatID := telegram.Int64(row["chat_id"])
	admins, err := r.reportAdmins(ctx, chatID)
	if err != nil {
		return err
	}
	text, markup := r.reviewNotice(ctx, row)
	for _, admin := range admins {
		payload := map[string]any{"chat_id": admin.ID, "text": text, "parse_mode": "HTML", "disable_web_page_preview": true}
		if markup != nil {
			payload["reply_markup"] = markup
		}
		if err := exec(ctx, "INSERT IGNORE INTO notification_outbox (event_key,chat_id,payload_json) VALUES (?,?,?)", fmt.Sprintf("%s:%d", keyPrefix, admin.ID), chatID, mustJSON(payload)); err != nil {
			return err
		}
	}
	return nil
}

// handleReviewNoticeCallback turns a notice button into a ticket decision by
// the pressing admin, then marks the notice as handled.
func (r *Runtime) handleReviewNoticeCallback(ctx context.Context, callback *CallbackQuery, rawID, choice string) error {
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		return nil
	}
	rows, err := r.queryMaps(ctx, "SELECT * FROM moderation_reviews WHERE id=?", id)
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return r.tg.AnswerCallback(ctx, callback.ID, "工单已不存在", true)
	}
	row := rows[0]
	chatID := telegram.Int64(row["chat_id"])
	if enabled, err := r.groupEnabled(ctx, chatID); err != nil || !enabled {
		return r.tg.AnswerCallback(ctx, callback.ID, "群功能已停用，请在后台处理", true)
	}
	role := r.operatorRole(ctx, chatID, &Message{Chat: Chat{ID: chatID}, From: &callback.From})
	if role != "admin" && role != "super_admin" {
		return r.tg.AnswerCallback(ctx, callback.ID, "仅该群管理员可处理", true)
	}
	source := stringValue(row["source"])
	var decision reviewcase.Decision
	var done string
	switch {
	case choice == reviewChoiceSuggested && source == "ai":
		var ok bool
		decision, done, ok = r.reviewSuggestion(ctx, row)
		if !ok {
			return r.tg.AnswerCallback(ctx, callback.ID, "规则已变化，请在后台处理", true)
		}
	case choice == reviewChoiceDelete && (source == "ai" || source == "observation" || source == "system"):
		decision, done = reviewcase.Decision{Status: "resolved", Action: "delete"}, "删除消息"
	case choice == reviewChoiceClean && (source == "ai" || source == "observation" || source == "system"):
		decision, done = reviewcase.Decision{Status: "rejected", Action: "none"}, "判为正常"
	case choice == reviewChoiceReverse && source == "appeal":
		action := appealReversal(row)
		if action == "" {
			return r.tg.AnswerCallback(ctx, callback.ID, "无法确定要撤销的处罚，请在后台处理", true)
		}
		decision, done = reviewcase.Decision{Status: "resolved", Action: action}, "撤销处罚"
	case choice == reviewChoiceKeep && source == "appeal":
		decision, done = reviewcase.Decision{Status: "rejected", Action: "none"}, "维持处罚"
	default:
		return r.tg.AnswerCallback(ctx, callback.ID, "该按钮已失效，请在后台处理", true)
	}
	name := firstNonEmpty(strings.TrimSpace(callback.From.FirstName+" "+callback.From.LastName), callback.From.Username, strconv.FormatInt(callback.From.ID, 10))
	decision.Resolution = "Telegram 管理员 " + name + "：" + done
	err = reviewcase.Submit(ctx, r.db, id, reviewcase.Actor{Kind: "telegram", ID: callback.From.ID}, decision)
	if errors.Is(err, reviewcase.ErrConflict) {
		return r.tg.AnswerCallback(ctx, callback.ID, "该工单已被其他管理员处理", true)
	}
	if err != nil {
		return err
	}
	if callback.Message != nil {
		// Rebuilt from the ticket: the received message text has lost its formatting.
		text, _ := r.reviewNotice(ctx, row)
		_ = r.tg.Send(ctx, "editMessageText", map[string]any{
			"chat_id": callback.Message.Chat.ID, "message_id": callback.Message.MessageID,
			"text": text + "\n\n✅ <b>" + html.EscapeString(name+" 已处理："+done) + "</b>", "parse_mode": "HTML", "disable_web_page_preview": true,
		}, nil)
	}
	answer := "已处理"
	if decision.Action != "none" {
		answer = "已提交，正在执行"
	}
	return r.tg.AnswerCallback(ctx, callback.ID, answer, false)
}
