package bot

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/matching"
	"telegram-verify/go-backend/internal/telegram"
)

var ignoredCommands = map[string]bool{"mute": true, "warn": true, "ban": true, "dban": true, "kick": true, "unmute": true, "unban": true, "unwarn": true, "report": true}

type contentContext struct {
	mu      sync.Mutex
	values  map[[2]int64][]map[string]any
	updated map[[2]int64]time.Time
}

var contexts = contentContext{values: map[[2]int64][]map[string]any{}, updated: map[[2]int64]time.Time{}}

type rateEvent struct {
	at     time.Time
	weight int
}

var rateState = struct {
	sync.Mutex
	events      map[[2]int64][]rateEvent
	mediaGroups map[string]time.Time
	lastPrune   time.Time
}{events: map[[2]int64][]rateEvent{}, mediaGroups: map[string]time.Time{}}

const (
	defaultLongTextReply  = "🗑 <b>已删除超长消息</b>\n用户：{username}\nID: {user_id}\n原因：<i>消息超过长度限制</i>"
	defaultRateLimitReply = "🔇 <b>已限制发言</b>\n用户：{username}\nID: {user_id}\n时长：<b>{duration}</b>\n原因：<i>发言频率过高</i>"
	// Fallbacks for the welcome settings; they match the database defaults.
	defaultWelcomeMessage        = "👋 <b>你好 {username}</b>\n请点击下方按钮，在 Mini App 中完成入群验证。"
	defaultGroupWelcomeMessage   = "👋 欢迎 {username} 加入 <b>{group_name}</b>\n请在 <b>{token_expires}</b> 内点击下方按钮，在私聊中完成身份验证。\n<blockquote>超时未完成验证将被封禁 {cooldown}</blockquote>"
	verificationLinkExpiredText  = "⚠️ <b>验证链接已失效</b>\n请重新提交入群申请。"
	verificationLinkMismatchText = "⚠️ <b>验证链接与当前账号不匹配</b>\n请使用提交入群申请的 Telegram 账号打开。"
)

func (r *Runtime) processContent(ctx context.Context, message *Message) error {
	if message == nil || message.From == nil {
		return nil
	}
	if err := r.recordGroupMessage(ctx, message); err != nil {
		return err
	}
	text := strings.TrimSpace(message.Content())
	if text == "" {
		return nil
	}
	if fromBot(message) {
		settings, _ := r.spamSettings(ctx, message.Chat.ID)
		if !truthy(settings["include_bots"]) {
			return nil
		}
		if handled, err := r.aiReview(ctx, message, text); err != nil || handled {
			return err
		}
		_, err := r.keywordReply(ctx, message, text)
		return err
	}
	if handled, err := r.observeContent(ctx, message); err != nil || handled {
		return err
	}
	if handled, err := r.keywordRule(ctx, message, text); err != nil || handled {
		return err
	}
	if handled, err := r.aiReview(ctx, message, text); err != nil || handled {
		return err
	}
	r.rememberContext(message)
	_, err := r.keywordReply(ctx, message, text)
	return err
}

func (r *Runtime) recordGroupMessage(ctx context.Context, message *Message) error {
	_, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO moderation_message_log (chat_id,user_id,message_id) VALUES (?,?,?)", message.Chat.ID, message.From.ID, message.MessageID)
	return err
}

func (r *Runtime) keywordReply(ctx context.Context, message *Message, text string) (bool, error) {
	rows, err := r.keywordReplyCache.Load(message.Chat.ID, func() ([]map[string]any, error) {
		return r.queryMaps(ctx, "SELECT * FROM keyword_replies WHERE chat_id=? AND active=1 ORDER BY priority DESC,id DESC", message.Chat.ID)
	})
	if err != nil {
		return false, err
	}
	if len(rows) == 0 {
		return false, nil
	}
	admin := isChatAdmin(ctx, r.tg, message.Chat.ID, message.From.ID)
	for _, row := range rows {
		if !topicMatches(row, message.MessageThreadID) {
			continue
		}
		if admin && boolValue(row["ignore_admins"]) {
			continue
		}
		matched := matchRule(text, row)
		if !matched && boolValue(row["ai_enabled"]) {
			matched, err = r.aiMatch(ctx, message, text, row)
			if err != nil {
				return false, err
			}
		}
		if !matched {
			continue
		}
		fresh, err := r.queryMaps(ctx, "SELECT * FROM keyword_replies WHERE id=? AND chat_id=? AND active=1", row["id"], message.Chat.ID)
		if err != nil {
			return false, err
		}
		if len(fresh) != 1 || mustJSON(fresh[0]) != mustJSON(row) {
			r.keywordReplyCache.Delete(message.Chat.ID)
			return false, nil
		}
		cooldown := intValue(row["cooldown_seconds"], 0)
		allowed, release, coolErr := r.claimReplyCooldown(ctx, message, telegram.Int64(row["id"]), cooldown)
		if coolErr != nil {
			return false, coolErr
		}
		if !allowed {
			continue
		}
		defer release()
		if err := r.checkMessageCurrent(ctx); err != nil {
			return false, err
		}
		mode := normalizedParseMode(stringValue(row["parse_mode"]))
		values := templateValuesForParseMode(*message.From, message.Chat.Title, nil, mode)
		reply := render(stringValue(row["reply_text"]), values)
		extra := map[string]any{"reply_to_message_id": message.MessageID, "parse_mode": mode}
		if markup := buttonMarkup(row["buttons_json"]); markup != nil {
			extra["reply_markup"] = markup
		}
		sent, sendErr := r.send(ctx, message.Chat.ID, reply, extra)
		if sendErr != nil {
			return true, fmt.Errorf("send keyword reply %d: %w", telegram.Int64(row["id"]), sendErr)
		}
		_ = r.enqueueBotMessage(ctx, message.Chat.ID, telegram.Int64(sent["message_id"]), nil)
		return true, nil
	}
	return false, nil
}

func normalizedParseMode(value string) string {
	switch value {
	case "Markdown", "MarkdownV2":
		return value
	default:
		return "HTML"
	}
}

func (r *Runtime) keywordRule(ctx context.Context, message *Message, text string) (bool, error) {
	rows, err := r.keywordRuleCache.Load(message.Chat.ID, func() ([]map[string]any, error) {
		return r.queryMaps(ctx, "SELECT * FROM keyword_rules WHERE chat_id=? AND active=1 ORDER BY priority DESC,id DESC", message.Chat.ID)
	})
	if err != nil {
		return false, err
	}
	if len(rows) == 0 {
		return false, nil
	}
	admin := isChatAdmin(ctx, r.tg, message.Chat.ID, message.From.ID)
	for _, row := range rows {
		if !topicMatches(row, message.MessageThreadID) {
			continue
		}
		if admin && boolValue(row["ignore_admins"]) {
			continue
		}
		matched := matchRule(text, row)
		source := "direct"
		if !matched && boolValue(row["ai_enabled"]) {
			matched, err = r.aiMatch(ctx, message, text, row)
			if err != nil {
				return false, err
			}
			source = "ai"
		}
		if !matched {
			continue
		}
		fresh, err := r.queryMaps(ctx, "SELECT * FROM keyword_rules WHERE id=? AND chat_id=? AND active=1", row["id"], message.Chat.ID)
		if err != nil {
			return false, err
		}
		if len(fresh) != 1 || mustJSON(fresh[0]) != mustJSON(row) {
			r.keywordRuleCache.Delete(message.Chat.ID)
			return false, nil
		}
		if err := r.checkMessageCurrent(ctx); err != nil {
			return false, err
		}
		if !r.mayPunish(ctx, message.Chat.ID, message.From.ID) {
			return true, nil
		}
		deleted := false
		if boolValue(row["delete_message"]) {
			deleted, err = r.deleteModeratedMessage(ctx, message.Chat.ID, message.MessageID)
			if err != nil {
				return true, err
			}
		}
		details := map[string]any{"match_source": source, "message_id": message.MessageID, "message_deleted": deleted}
		action := stringValue(row["action"])
		details["action"] = action
		warnCount, applyErr := r.applyContentAction(ctx, message.Chat.ID, message.From.ID, action, intValue(row["duration_minutes"], 10), stringValue(row["pattern"]))
		if applyErr != nil {
			return true, applyErr
		}
		details["warn_count"] = warnCount
		r.sendDetectionReply(ctx, message, row, deleted, warnCount)
		_ = r.logValues(ctx, "keyword", "keyword_rule_triggered", message.Chat.ID, message.From, map[string]any{"user_id": message.From.ID, "target_user_id": message.From.ID, "keyword_rule_id": telegram.Int64(row["id"]), "keyword_pattern": stringValue(row["pattern"]), "action": action, "result": "applied", "message_text": text, "details": details})
		return true, nil
	}
	return false, nil
}

func (r *Runtime) messageControl(ctx context.Context, message *Message) (bool, error) {
	if message.SenderChat != nil && message.SenderChat.ID == message.Chat.ID {
		return false, nil
	}
	rows, err := r.messageControlCache.Load(message.Chat.ID, func() ([]map[string]any, error) {
		return r.queryMaps(ctx, "SELECT * FROM message_control_settings WHERE chat_id=?", message.Chat.ID)
	})
	if err != nil {
		return false, err
	}
	if len(rows) == 0 {
		return false, nil
	}
	settings := rows[0]
	// This gate only decides whether message control applies; its punishments
	// recheck the sender afresh inside their locks. The lookup is shared with
	// the command precheck of the same update.
	var sender map[string]any
	if message.From != nil {
		member, err := r.precheckMember(ctx, message.Chat.ID, message.From.ID)
		if !r.punishableMember(ctx, message.Chat.ID, message.From.ID, member, err) {
			return false, nil
		}
		sender = member
	}
	var enabledTypes map[string]bool
	_ = json.Unmarshal([]byte(stringValue(settings["auto_delete_types_json"])), &enabledTypes)
	controlledType := matchingControlledType(message, settings, enabledTypes)
	if controlledType != "" && (controlledType == "sender_chat" || controlledType == "long_text" || boolValue(settings["auto_delete_enabled"])) {
		if controlledType != "long_text" {
			return r.controlDelete(ctx, message, true, controlledType)
		}
		return r.handleLongTextLimit(ctx, message, settings)
	}
	if message.EditDate == 0 && boolValue(settings["rate_limit_enabled"]) && message.From != nil && !message.From.IsBot && !chatAdminStatus(sender) {
		return r.applyRateLimit(ctx, message, settings)
	}
	return false, nil
}

func (r *Runtime) handleLongTextLimit(ctx context.Context, message *Message, settings map[string]any) (bool, error) {
	if err := r.deleteMessageErr(ctx, message.Chat.ID, message.MessageID); err != nil {
		return true, err
	}
	action := firstNonEmpty(stringValue(settings["long_text_action"]), "none")
	durationSeconds := intValue(settings["long_text_action_duration_seconds"], 60)
	minutes := (durationSeconds + 59) / 60
	if minutes < 1 {
		minutes = 1
	}
	warnCount, err := r.applyContentAction(ctx, message.Chat.ID, message.From.ID, action, minutes, "消息超过长度限制")
	if err != nil {
		return true, err
	}
	reply := firstNonEmpty(stringValue(settings["long_text_reply"]), defaultLongTextReply)
	values := templateValues(*message.From, message.Chat.Title, map[string]any{
		"action":     action,
		"warn_count": warnCount,
		"duration":   formatDuration(durationSeconds),
	})
	if sent, sendErr := r.send(ctx, message.Chat.ID, render(reply, values), map[string]any{"parse_mode": "HTML"}); sendErr == nil {
		_ = r.enqueueBotMessage(ctx, message.Chat.ID, telegram.Int64(sent["message_id"]), nil)
	}
	return true, nil
}
func (r *Runtime) controlDelete(ctx context.Context, message *Message, enabled bool, reason string) (bool, error) {
	if !enabled {
		return false, nil
	}
	return true, r.deleteMessageErr(ctx, message.Chat.ID, message.MessageID)
}

func (r *Runtime) deleteCommandMessage(ctx context.Context, message *Message) {
	command, target := parseCommand(message.Content())
	if command == "dban" {
		return
	}
	rows, err := r.messageControlCache.Load(message.Chat.ID, func() ([]map[string]any, error) {
		return r.queryMaps(ctx, "SELECT * FROM message_control_settings WHERE chat_id=?", message.Chat.ID)
	})
	if err != nil || len(rows) == 0 {
		return
	}
	mode := stringValue(rows[0]["command_delete_mode"])
	managed := ignoredCommands[command]
	deleteIt := mode == "all" || mode == "managed" && managed || mode == "managed_and_unaddressed" && (managed || target == "")
	if deleteIt {
		_ = r.tg.DeleteMessage(ctx, message.Chat.ID, message.MessageID)
	}
}

func matchingControlledType(message *Message, settings map[string]any, enabled map[string]bool) string {
	if enabled["sender_chat"] && message.SenderChat != nil && message.SenderChat.ID != message.Chat.ID {
		var whitelist []int64
		_ = json.Unmarshal([]byte(stringValue(settings["channel_whitelist_json"])), &whitelist)
		for _, id := range whitelist {
			if id == message.SenderChat.ID {
				return ""
			}
		}
		return "sender_chat"
	}
	if enabled["service_join"] && len(message.NewChatMembers) > 0 {
		return "service_join"
	}
	if enabled["service_other"] && (message.LeftChatMember != nil || message.NewChatTitle != "" || rawPresent(message.NewChatPhoto) || message.DeleteChatPhoto || message.PinnedMessage != nil) {
		return "service_other"
	}
	text := message.Content()
	if enabled["long_text"] && len([]rune(text)) >= intValue(settings["auto_delete_long_text_length"], 1000) {
		return "long_text"
	}
	entityTypes := map[string]bool{}
	for _, entity := range append(message.Entities, message.CaptionEntities...) {
		entityTypes[entity.Type] = true
	}
	if enabled["links"] && (entityTypes["url"] || entityTypes["text_link"]) {
		return "links"
	}
	if enabled["custom_emoji"] && onlyCustomEmoji(message) {
		return "custom_emoji"
	}
	if enabled["photo"] && rawPresent(message.Photo) {
		return "photo"
	}
	if enabled["animation"] && rawPresent(message.Animation) {
		return "animation"
	}
	if enabled["premium_sticker"] && message.Sticker != nil && rawPresent(message.Sticker.PremiumAnimation) {
		return "premium_sticker"
	}
	if enabled["sticker"] && message.Sticker != nil {
		return "sticker"
	}
	if enabled["video"] && rawPresent(message.Video) {
		return "video"
	}
	if enabled["video_note"] && rawPresent(message.VideoNote) {
		return "video_note"
	}
	if enabled["voice"] && rawPresent(message.Voice) {
		return "voice"
	}
	// Sent through an inline bot by a member. Telegram also names a bot as
	// the sender of a channel's message, which has its own setting.
	if enabled["bot"] && message.ViaBot != nil {
		return "bot"
	}
	if enabled["story"] && rawPresent(message.Story) {
		return "story"
	}
	if enabled["external_reply"] && rawPresent(message.ExternalReply) {
		return "external_reply"
	}
	if enabled["contact"] && rawPresent(message.Contact) {
		return "contact"
	}
	if enabled["document"] && rawPresent(message.Document) {
		return "document"
	}
	if enabled["audio"] && rawPresent(message.Audio) {
		return "audio"
	}
	if enabled["poll"] && rawPresent(message.Poll) {
		return "poll"
	}
	if enabled["location"] && (rawPresent(message.Location) || rawPresent(message.Venue)) {
		return "location"
	}
	return ""
}

// onlyCustomEmoji reports a text message that is nothing but custom emoji.
// Spaces, line breaks and invisible characters between them do not count as
// content; words, ordinary emoji and media do. Entity positions are in
// UTF-16 units.
func onlyCustomEmoji(message *Message) bool {
	text := utf16.Encode([]rune(message.Text))
	covered := false
	for _, entity := range message.Entities {
		if entity.Type != "custom_emoji" {
			continue
		}
		for i := max(entity.Offset, 0); i < min(entity.Offset+entity.Length, len(text)); i++ {
			text[i] = ' '
			covered = true
		}
	}
	return covered && strings.TrimFunc(string(utf16.Decode(text)), showsNothing) == ""
}

// showsNothing reports a character a reader cannot see: white space, the
// blank Braille pattern, joiners, fillers and variation selectors.
func showsNothing(r rune) bool {
	return unicode.IsSpace(r) || r == '\u2800' || unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

func (r *Runtime) applyRateLimit(ctx context.Context, message *Message, settings map[string]any) (bool, error) {
	keyText := messageEventKey(message)
	var triggered bool
	var frozen []byte
	err := r.db.QueryRowContext(ctx, "SELECT triggered,settings_json FROM rate_limit_decisions WHERE event_key=?", keyText).Scan(&triggered, &frozen)
	if err == nil {
		if err := json.Unmarshal(frozen, &settings); err != nil {
			return true, err
		}
		return r.executeRateDecision(ctx, message, settings, triggered)
	}
	if err != sql.ErrNoRows {
		return false, err
	}
	// Persist the decision before changing counters or calling Telegram. Retried
	// updates use the frozen decision and never count the same message twice.
	save := func(hit bool) error {
		_, err := r.db.ExecContext(ctx, "INSERT INTO rate_limit_decisions (event_key,chat_id,user_id,triggered,settings_json) VALUES (?,?,?,?,?)", keyText, message.Chat.ID, message.From.ID, hit, mustJSON(settings))
		return err
	}
	window := time.Duration(intValue(settings["rate_limit_window_seconds"], 60)) * time.Second
	now := time.Now()
	eventAt, fresh := rateMessageTime(message, now, window)
	if !fresh {
		// A backlog is evidence for content review, not a reason to impose a new
		// rate punishment. Persist the skip so replay still remains idempotent.
		return false, save(false)
	}
	key := [2]int64{message.Chat.ID, message.From.ID}
	rateState.Lock()
	if rateState.lastPrune.IsZero() || now.Sub(rateState.lastPrune) >= time.Minute {
		for eventKey, history := range rateState.events {
			kept := history[:0]
			for _, event := range history {
				if now.Sub(event.at) < window {
					kept = append(kept, event)
				}
			}
			if len(kept) == 0 {
				delete(rateState.events, eventKey)
			} else {
				rateState.events[eventKey] = kept
			}
		}
		for mediaKey, seen := range rateState.mediaGroups {
			if now.Sub(seen) >= window {
				delete(rateState.mediaGroups, mediaKey)
			}
		}
		rateState.lastPrune = now
	}
	events := rateState.events[key][:0]
	for _, event := range rateState.events[key] {
		if now.Sub(event.at) < window {
			events = append(events, event)
		}
	}
	if boolValue(settings["rate_limit_media_group_as_one"]) && message.MediaGroupID != "" {
		mediaKey := fmt.Sprintf("%d:%d:%s", message.Chat.ID, message.From.ID, message.MediaGroupID)
		if seen, ok := rateState.mediaGroups[mediaKey]; ok && now.Sub(seen) < window {
			err := save(false)
			rateState.Unlock()
			return false, err
		}
	}
	weights := map[string]int{"text": 1, "media": 1, "sticker": 1, "voice": 1, "file": 1}
	_ = json.Unmarshal([]byte(stringValue(settings["rate_weights_json"])), &weights)
	weight := weights[messageWeightType(message)]
	if weight < 1 {
		weight = 1
	}
	total := weight
	outOfOrder := false
	for _, event := range events {
		if event.at.After(eventAt) {
			outOfOrder = true
		} else if eventAt.Sub(event.at) < window {
			total += event.weight
		}
	}
	// Keep a late event for subsequent live messages, but do not punish it using
	// newer events that had not happened at its send time.
	if outOfOrder || total <= intValue(settings["rate_limit_max_weight"], 10) {
		if err := save(false); err != nil {
			rateState.Unlock()
			return false, err
		}
		if boolValue(settings["rate_limit_media_group_as_one"]) && message.MediaGroupID != "" {
			rateState.mediaGroups[fmt.Sprintf("%d:%d:%s", message.Chat.ID, message.From.ID, message.MediaGroupID)] = eventAt
		}
		rateState.events[key] = append(events, rateEvent{at: eventAt, weight: weight})
		rateState.Unlock()
		return false, nil
	}
	if err := save(true); err != nil {
		rateState.Unlock()
		return true, err
	}
	delete(rateState.events, key)
	rateState.Unlock()
	return r.executeRateDecision(ctx, message, settings, true)
}

func rateMessageTime(message *Message, now time.Time, window time.Duration) (time.Time, bool) {
	// Undated internal/legacy messages keep their previous behavior. Telegram
	// messages carry Date, which must not be replaced with their processing time.
	if message.Date <= 0 {
		return now, true
	}
	at := time.Unix(message.Date, 0)
	if at.After(now.Add(5 * time.Second)) {
		return at, false
	}
	if at.After(now) {
		at = now
	}
	maxAge := window
	if maxAge > time.Minute {
		maxAge = time.Minute
	}
	return at, now.Sub(at) < maxAge
}

func (r *Runtime) executeRateDecision(ctx context.Context, message *Message, settings map[string]any, triggered bool) (bool, error) {
	if !triggered {
		return false, nil
	}
	window := time.Duration(intValue(settings["rate_limit_window_seconds"], 60)) * time.Second
	if _, fresh := rateMessageTime(message, time.Now(), window); !fresh {
		// A persisted positive decision can also be replayed after downtime.
		// Finish it without starting or extending an obsolete rate punishment.
		return true, nil
	}
	ctx = actions.WithEvent(ctx, r.db, messageEventKey(message))
	if _, err := r.deleteModeratedMessage(ctx, message.Chat.ID, message.MessageID); err != nil {
		return true, err
	}
	seconds := intValue(settings["rate_limit_restrict_seconds"], 60)
	until := time.Now().UTC().Add(time.Duration(seconds) * time.Second)
	var priorStatus string
	var priorPayload []byte
	err := r.db.QueryRowContext(ctx, "SELECT status,payload_json FROM action_ledger WHERE event_key=? AND method='restrictChatMember' LIMIT 1", messageEventKey(message)).Scan(&priorStatus, &priorPayload)
	if err != nil && err != sql.ErrNoRows {
		return true, err
	}
	if priorStatus == "failed" {
		var payload map[string]any
		if err := json.Unmarshal(priorPayload, &payload); err != nil {
			return true, err
		}
		if deadline := telegram.Int64(payload["until_date"]); deadline > 0 && deadline <= time.Now().Unix()+30 {
			return true, r.createSafetyReview(ctx, "rate-expired:"+messageEventKey(message), message.Chat.ID, message.From.ID, message.MessageID, "system", "防刷临时处罚重试时已超过安全执行窗口，请人工复核", messageEventKey(message))
		}
	}
	if err := r.restrict(ctx, message.Chat.ID, message.From.ID, &until); err != nil {
		return true, err
	}
	if boolValue(settings["rate_limit_notify"]) {
		reply := firstNonEmpty(stringValue(settings["rate_limit_reply"]), defaultRateLimitReply)
		values := templateValues(*message.From, message.Chat.Title, map[string]any{"duration": formatDuration(seconds), "action": "临时禁言"})
		if sent, sendErr := r.send(ctx, message.Chat.ID, render(reply, values), map[string]any{"parse_mode": "HTML"}); sendErr == nil {
			_ = r.enqueueBotMessage(ctx, message.Chat.ID, telegram.Int64(sent["message_id"]), nil)
		}
	}
	return true, nil
}

func messageWeightType(message *Message) string {
	if message.Sticker != nil {
		return "sticker"
	}
	if rawPresent(message.Voice) || rawPresent(message.VideoNote) {
		return "voice"
	}
	if rawPresent(message.Document) || rawPresent(message.Audio) {
		return "file"
	}
	if rawPresent(message.Photo) || rawPresent(message.Video) || rawPresent(message.Animation) {
		return "media"
	}
	return "text"
}

func rawPresent(value json.RawMessage) bool {
	return len(value) > 0 && string(value) != "null" && string(value) != "[]"
}

func (r *Runtime) aiReview(ctx context.Context, message *Message, text string) (bool, error) {
	settings, err := r.spamSettings(ctx, message.Chat.ID)
	if err != nil {
		return false, err
	}
	if !truthy(settings["enabled"]) {
		return false, nil
	}
	if fromBot(message) && !truthy(settings["include_bots"]) {
		return false, nil
	}
	gate := settings["keyword_gate_mode"]
	matched := keywordGateMatched(settings, text)
	if gate == "whitelist" && matched {
		return false, nil
	}
	if gate == "blacklist" && !matched {
		return false, nil
	}
	// Group admins are skipped unless the group opts in. A reviewed admin is
	// still never punished automatically: mayPunish below routes a violation to
	// manual review instead.
	if skipAdminsInAIReview(settings) && !fromBot(message) && isChatAdmin(ctx, r.tg, message.Chat.ID, message.From.ID) {
		return false, nil
	}
	bundle, err := r.spamRules(ctx, message.Chat.ID)
	if err != nil {
		return false, err
	}
	bundle = topicRules(bundle, message.MessageThreadID)
	if len(bundle) == 0 {
		return false, nil
	}
	contextKey := [2]int64{message.Chat.ID, message.MessageThreadID}
	contexts.mu.Lock()
	if time.Since(contexts.updated[contextKey]) > 5*time.Minute {
		delete(contexts.values, contextKey)
	}
	contextMessages := make([]map[string]any, 0)
	for _, item := range contexts.values[contextKey] {
		if telegram.Int64(item["message_id"]) != message.MessageID {
			contextMessages = append(contextMessages, item)
		}
	}
	contexts.mu.Unlock()
	limit := intSetting(settings, "context_length", 5)
	if limit < len(contextMessages) {
		contextMessages = contextMessages[len(contextMessages)-limit:]
	}
	aiInput := map[string]any{"rules": aiReviewRules(bundle)}
	if truthy(settings["use_context"]) {
		aiInput["context"] = contextMessages
	}
	result, err := r.callAIReusing(ctx, message.Chat.ID, "review", text, aiInput["rules"], aiInput, validReviewVerdict)
	if errors.Is(err, errStaleMessage) {
		return true, err // The edited version is checked next.
	}
	if err != nil {
		// The message passes unreviewed. Record an outage, not a manual review.
		r.noteAIUnavailable(ctx, message, text, err)
		return false, nil
	}
	status := stringValue(result["status"])
	if err := r.checkMessageCurrent(ctx); err != nil {
		return true, err
	}
	if status == "clean" {
		_ = r.logAI(ctx, message, text, result)
		return false, nil
	}
	rule := bundleRule(bundle, stringValue(result["type_key"]))
	confidence, valid := result["confidence"].(float64)
	if !valid || math.IsNaN(confidence) || confidence < 0 || confidence > 1 || (status != "violation" && status != "uncertain") {
		result["status"] = "uncertain"
		result["reason"] = "invalid model result"
		result["review_reason"] = reviewInvalidResult
		return true, r.createAIReview(ctx, message, text, result)
	}
	if status == "violation" && rule != nil && confidence >= 0.90 {
		r.spamSettingsCache.Delete(message.Chat.ID)
		r.spamRulesCache.Delete(message.Chat.ID)
		freshSettings, err := r.spamSettings(ctx, message.Chat.ID)
		if err != nil {
			return true, err
		}
		freshRules, err := r.spamRules(ctx, message.Chat.ID)
		if err != nil {
			return true, err
		}
		freshRules = topicRules(freshRules, message.MessageThreadID)
		if mustJSON(freshSettings) != mustJSON(settings) || mustJSON(freshRules) != mustJSON(bundle) {
			result["reason"] = "审核期间策略已变化"
			result["review_reason"] = reviewPolicyChanged
			return true, r.createAIReview(ctx, message, text, result)
		}
		if enabled, err := r.groupEnabled(ctx, message.Chat.ID); err != nil || !enabled {
			return true, err
		}
		standing, lookupErr := r.memberStanding(ctx, message.Chat.ID, message.From.ID)
		switch standing {
		case standingBanned:
			deleted, deleteErr := r.deleteModeratedMessage(ctx, message.Chat.ID, message.MessageID)
			if deleteErr != nil {
				return true, deleteErr
			}
			_ = r.logAI(ctx, message, text, map[string]any{"status": status, "message_deleted": deleted, "sender_already_banned": true, "type_key": result["type_key"], "confidence": result["confidence"], "model_name": result["model_name"], "model_fallback": result["model_fallback"], "verdict_reused": result["verdict_reused"]})
			return true, nil
		case standingAdmin:
			result["review_reason"] = reviewSenderAdmin
			return true, r.createAIReview(ctx, message, text, result)
		case standingUnknown:
			result["review_reason"] = reviewMemberUnknown
			if lookupErr != nil {
				result["member_lookup_error"] = truncate(lookupErr.Error(), 300)
			}
			return true, r.createAIReview(ctx, message, text, result)
		}
		deleted, deleteErr := r.deleteModeratedMessage(ctx, message.Chat.ID, message.MessageID)
		if deleteErr != nil {
			return true, deleteErr
		}
		_, actionErr := r.applyContentAction(ctx, message.Chat.ID, message.From.ID, stringValue(rule["action"]), intValue(rule["duration_minutes"], 30), "AI识别")
		if actionErr != nil {
			result["action_error"] = actionErr.Error()
			_ = r.logAI(ctx, message, text, result)
			return true, actionErr
		}
		r.sendAIReply(ctx, message, settings, rule, result)
		_ = r.logAI(ctx, message, text, map[string]any{"status": status, "message_deleted": deleted, "action": rule["action"], "type_key": result["type_key"], "confidence": result["confidence"], "model_name": result["model_name"], "model_fallback": result["model_fallback"], "verdict_reused": result["verdict_reused"]})
		return true, nil
	}
	switch {
	case status == "uncertain":
		result["review_reason"] = reviewUncertain
	case rule == nil:
		result["review_reason"] = reviewUnknownType
	default:
		result["review_reason"] = reviewLowConfidence
	}
	return true, r.createAIReview(ctx, message, text, result)
}

func (r *Runtime) spamSettings(ctx context.Context, chatID int64) (map[string]string, error) {
	return r.spamSettingsCache.Load(chatID, func() (map[string]string, error) {
		rows, err := r.queryMaps(ctx, "SELECT * FROM spam_filter_settings WHERE chat_id=?", chatID)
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
func (r *Runtime) spamRules(ctx context.Context, chatID int64) ([]map[string]any, error) {
	return r.spamRulesCache.Load(chatID, func() ([]map[string]any, error) {
		return r.queryMaps(ctx, "SELECT * FROM spam_filter_rules WHERE chat_id=? AND active=1 ORDER BY id", chatID)
	})
}
func (r *Runtime) aiMatch(ctx context.Context, message *Message, text string, row map[string]any) (bool, error) {
	matcher := aiMatcherRule(row)
	result, err := r.callAIReusing(ctx, message.Chat.ID, "match", text, matcher, []map[string]any{matcher}, validMatchVerdict)
	if errors.Is(err, errStaleMessage) {
		return false, err
	}
	if err != nil {
		r.noteAIUnavailable(ctx, message, text, err)
		return false, nil
	}
	if err := r.checkMessageCurrent(ctx); err != nil {
		return false, err
	}
	matched, valid := result["match"].(bool)
	confidence, confident := result["confidence"].(float64)
	if !valid || matched && (!confident || math.IsNaN(confidence) || confidence < 0.90 || confidence > 1) {
		result["status"] = "uncertain"
		result["review_reason"] = reviewInvalidResult
		if valid && confident && !math.IsNaN(confidence) && confidence >= 0 && confidence < 0.90 {
			result["review_reason"] = reviewLowConfidence
		}
		return false, r.createAIReview(ctx, message, text, result)
	}
	return matched, nil
}
func (r *Runtime) performAI(ctx context.Context, text string, rules any, item map[string]any) (map[string]any, error) {
	format := stringValue(item["api_format"])
	base := strings.TrimRight(stringValue(item["base_url"]), "/")
	if base == "" {
		if format == "anthropic" {
			base = "https://api.anthropic.com"
		} else {
			base = "https://api.openai.com/v1"
		}
	}
	matcher := false
	if items, ok := rules.([]map[string]any); ok && len(items) == 1 && stringValue(items[0]["pattern"]) != "" {
		matcher = true
	}
	systemPrompt := aiReviewSystemPrompt
	if matcher {
		systemPrompt = aiMatcherSystemPrompt
	}
	stream := boolValue(item["stream_enabled"])
	prompt := mustJSON(aiPromptInput(text, rules, matcher))
	effort := stringValue(item["reasoning_effort"])
	const compactReplyTokens = 160
	const reasoningAndReplyTokens = 8192
	tokenLimit := compactReplyTokens
	if effort != "" && effort != "none" {
		tokenLimit = reasoningAndReplyTokens
	}
	payload := map[string]any{"model": item["model"], "stream": stream}
	if effort == "" {
		payload["temperature"] = 0
	}
	userMessage := map[string]string{"role": "user", "content": prompt}
	instruction := map[string]string{"role": "system", "content": systemPrompt}
	headers := map[string]string{"content-type": "application/json", "authorization": "Bearer " + stringValue(item["api_key"])}
	var endpoint string
	switch format {
	case "openai_responses":
		endpoint = base + "/responses"
		payload["input"] = []map[string]string{instruction, userMessage}
		payload["max_output_tokens"] = tokenLimit
		if effort != "" {
			payload["reasoning"] = map[string]string{"effort": effort}
		}
	case "anthropic":
		endpoint = base + "/v1/messages"
		headers = map[string]string{"content-type": "application/json", "x-api-key": stringValue(item["api_key"]), "anthropic-version": "2023-06-01"}
		payload["system"] = systemPrompt
		payload["messages"] = []map[string]string{userMessage}
		payload["max_tokens"] = tokenLimit
		if effort != "" {
			payload["thinking"] = map[string]string{"type": "adaptive"}
			payload["output_config"] = map[string]string{"effort": effort}
		}
	default:
		endpoint = base + "/chat/completions"
		if effort == "" {
			payload["max_tokens"] = tokenLimit
		} else {
			payload["reasoning_effort"] = effort
			payload["max_completion_tokens"] = tokenLimit
			if target, err := url.Parse(endpoint); err == nil && strings.EqualFold(target.Hostname(), "api.openai.com") {
				instruction["role"] = "developer"
			}
		}
		payload["messages"] = []map[string]string{instruction, userMessage}
	}
	body := mustJSON(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("invalid AI endpoint: %w", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := r.aiHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Relays usually explain an error in the body; keep a redacted excerpt.
		body := string(raw)
		if key := stringValue(item["api_key"]); key != "" {
			body = strings.ReplaceAll(body, key, "[redacted]")
		}
		if detail := aiSnippet(body, 300); detail != "" {
			return nil, fmt.Errorf("AI returned %s: %s", resp.Status, detail)
		}
		return nil, fmt.Errorf("AI returned %s", resp.Status)
	}
	if readErr != nil {
		return nil, readErr
	}
	content, err := aiReplyContent(raw, stream)
	if err != nil {
		return nil, err
	}
	required := "status"
	if matcher {
		required = "match"
	}
	return extractAIJSON(content, required)
}

// aiReplyContent reads the model text from an SSE stream or a JSON envelope.
// Some relays ignore the requested mode, so either form is accepted.
func aiReplyContent(raw []byte, stream bool) (string, error) {
	sse := bytes.Contains(raw, []byte("data:"))
	if stream && sse {
		if content, err := parseAIStream(bytes.NewReader(raw)); err != nil || strings.TrimSpace(content) != "" {
			return content, err
		}
	}
	if content, err := parseAIEnvelope(raw); err == nil && strings.TrimSpace(content) != "" {
		return content, nil
	}
	if !stream && sse {
		if content, err := parseAIStream(bytes.NewReader(raw)); err == nil && strings.TrimSpace(content) != "" {
			return content, nil
		}
	}
	if detail := aiSnippet(string(raw), 200); detail != "" {
		return "", fmt.Errorf("AI 回复中没有可读内容：%s", detail)
	}
	return "", fmt.Errorf("AI 回复为空")
}

var aiThinkingRE = regexp.MustCompile(`(?is)<think(?:ing)?>.*?</think(?:ing)?>`)

// extractAIJSON returns the model's JSON object even when it is wrapped in
// prose, reasoning tags or code fences. The last object carrying the required
// key is the answer; earlier ones may be quoted examples.
func extractAIJSON(content, required string) (map[string]any, error) {
	text := strings.TrimSpace(aiThinkingRE.ReplaceAllString(content, ""))
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(text, "```json"), "```"))
	var result map[string]any
	if json.Unmarshal([]byte(text), &result) == nil && result != nil {
		if _, ok := result[required]; ok {
			return result, nil
		}
	}
	for end := len(text); end > 0; {
		start := strings.LastIndex(text[:end], "{")
		if start < 0 {
			break
		}
		var candidate map[string]any
		if json.NewDecoder(strings.NewReader(text[start:])).Decode(&candidate) == nil {
			if _, ok := candidate[required]; ok {
				return candidate, nil
			}
		}
		end = start
	}
	if detail := aiSnippet(content, 200); detail != "" {
		return nil, fmt.Errorf("AI 回复不是有效 JSON：%s", detail)
	}
	return nil, fmt.Errorf("AI 回复为空")
}

func aiSnippet(value string, limit int) string {
	return truncate(strings.Join(strings.Fields(value), " "), limit)
}

func parseAIEnvelope(raw []byte) (string, error) {
	var envelope map[string]any
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return "", err
	}
	content := stringValue(envelope["output_text"])
	if content == "" {
		if choices, ok := envelope["choices"].([]any); ok && len(choices) > 0 {
			if item, ok := choices[0].(map[string]any); ok {
				if msg, ok := item["message"].(map[string]any); ok {
					content = stringValue(msg["content"])
				}
			}
		}
	}
	if content == "" {
		if items, ok := envelope["content"].([]any); ok && len(items) > 0 {
			for _, value := range items {
				if item, ok := value.(map[string]any); ok {
					content += stringValue(item["text"])
				}
			}
		}
	}
	if content == "" {
		if output, ok := envelope["output"].([]any); ok {
			for _, outputItem := range output {
				item, _ := outputItem.(map[string]any)
				parts, _ := item["content"].([]any)
				for _, partValue := range parts {
					part, _ := partValue.(map[string]any)
					content += stringValue(part["text"])
				}
			}
		}
	}
	return content, nil
}

func parseAIStream(reader io.Reader) (string, error) {
	scanner := bufio.NewScanner(io.LimitReader(reader, 4<<20))
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	var content strings.Builder
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			continue
		}
		switch stringValue(event["type"]) {
		case "response.output_text.delta":
			content.WriteString(stringValue(event["delta"]))
		case "content_block_delta":
			if delta, ok := event["delta"].(map[string]any); ok {
				content.WriteString(stringValue(delta["text"]))
			}
		default:
			if choices, ok := event["choices"].([]any); ok {
				for _, value := range choices {
					choice, _ := value.(map[string]any)
					delta, _ := choice["delta"].(map[string]any)
					content.WriteString(stringValue(delta["content"]))
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return content.String(), nil
}

func (r *Runtime) sendDetectionReply(ctx context.Context, message *Message, row map[string]any, deleted bool, warnCount int) {
	text := stringValue(row["reply_text"])
	if text == "" {
		return
	}
	values := templateValues(*message.From, message.Chat.Title, map[string]any{"action": stringValue(row["action"]), "warn_count": warnCount})
	extra := map[string]any{"parse_mode": "HTML"}
	if !deleted {
		extra["reply_to_message_id"] = message.MessageID
	}
	if sent, err := r.send(ctx, message.Chat.ID, render(text, values), extra); err == nil {
		_ = r.enqueueBotMessage(ctx, message.Chat.ID, telegram.Int64(sent["message_id"]), nil)
	}
}
func (r *Runtime) sendAIReply(ctx context.Context, message *Message, settings map[string]string, rule map[string]any, result map[string]any) {
	text := stringValue(settings["reply_text"])
	if text == "" {
		return
	}
	values := templateValues(*message.From, message.Chat.Title, map[string]any{"type": stringValue(rule["label"]), "confidence": stringValue(result["confidence"]), "action": stringValue(rule["action"])})
	if sent, err := r.send(ctx, message.Chat.ID, render(text, values), map[string]any{"parse_mode": "HTML"}); err == nil {
		_ = r.enqueueBotMessage(ctx, message.Chat.ID, telegram.Int64(sent["message_id"]), nil)
	}
}
func (r *Runtime) logAI(ctx context.Context, message *Message, text string, details map[string]any) error {
	details["message_id"] = message.MessageID
	details["sender_is_bot"] = fromBot(message)
	return r.logValues(ctx, "ai_review", "ai_review_completed", message.Chat.ID, message.From, map[string]any{"result": details["status"], "action": details["action"], "reason": details["error"], "message_text": text, "details": details})
}
func (r *Runtime) rememberContext(message *Message) {
	contexts.mu.Lock()
	defer contexts.mu.Unlock()
	now := time.Now()
	for id, at := range contexts.updated {
		if now.Sub(at) > 5*time.Minute {
			delete(contexts.values, id)
			delete(contexts.updated, id)
		}
	}
	if len(contexts.values) >= 10000 {
		var oldestID [2]int64
		oldest := now
		for id, at := range contexts.updated {
			if at.Before(oldest) {
				oldestID, oldest = id, at
			}
		}
		delete(contexts.values, oldestID)
		delete(contexts.updated, oldestID)
	}
	key := [2]int64{message.Chat.ID, message.MessageThreadID}
	items := make([]map[string]any, 0, 30)
	for _, item := range contexts.values[key] {
		if telegram.Int64(item["message_id"]) != message.MessageID {
			items = append(items, item)
		}
	}
	items = append(items, map[string]any{"message_id": message.MessageID, "user_id": message.From.ID, "name": message.From.Name(), "text": message.Content()})
	if len(items) > 30 {
		items = items[len(items)-30:]
	}
	contexts.values[key] = items
	contexts.updated[key] = now
}
func (r *Runtime) forgetContext(chatID, messageID int64) {
	contexts.mu.Lock()
	defer contexts.mu.Unlock()
	for key, items := range contexts.values {
		if key[0] != chatID {
			continue
		}
		kept := items[:0]
		for _, item := range items {
			if telegram.Int64(item["message_id"]) != messageID {
				kept = append(kept, item)
			}
		}
		contexts.values[key] = kept
	}
}

func matchRule(text string, row map[string]any) bool {
	pattern := stringValue(row["pattern"])
	if pattern == "" {
		return false
	}
	matched, _ := matching.Match(text, pattern, stringValue(row["match_type"]), stringValue(row["match_mode"]))
	return matched
}
func buttonMarkup(value any) map[string]any {
	var buttons []map[string]string
	if json.Unmarshal([]byte(stringValue(value)), &buttons) != nil || len(buttons) == 0 {
		return nil
	}
	rows := [][]map[string]string{}
	for i := 0; i < len(buttons) && i < 8; i += 2 {
		end := i + 2
		if end > len(buttons) {
			end = len(buttons)
		}
		rows = append(rows, buttons[i:end])
	}
	return map[string]any{"inline_keyboard": rows}
}
func jsonSettingBool(value, key string) bool {
	var data map[string]any
	if json.Unmarshal([]byte(value), &data) != nil {
		return false
	}
	return boolValue(data[key])
}

// skipAdminsInAIReview reports whether group admins bypass AI review. Missing
// values keep the historical default of skipping them.
func skipAdminsInAIReview(settings map[string]string) bool {
	value, ok := settings["skip_admins"]
	return !ok || strings.TrimSpace(value) == "" || truthy(value)
}

// aiPromptInput is the user message sent to the model: the text under review
// beside the rules (and context) it is judged against, as one flat object.
func aiPromptInput(text string, rules any, matcher bool) map[string]any {
	input := map[string]any{"message": text}
	switch value := rules.(type) {
	case nil:
	case map[string]any:
		for key, item := range value {
			input[key] = item
		}
	case []map[string]any:
		if matcher && len(value) == 1 {
			input["rule"] = value[0]
		} else {
			input["rules"] = value
		}
	default:
		input["rules"] = rules
	}
	return input
}

// keywordGateMatched reports whether a message matches the AI review keyword
// gate, matched as keyword replies are: keywords (fuzzy or exact) or
// regular expressions. A list saved before it could be checked may hold a
// bad expression; that one never matches.
func keywordGateMatched(settings map[string]string, text string) bool {
	kind := firstNonEmpty(settings["keyword_gate_match_type"], "keyword")
	mode := firstNonEmpty(settings["keyword_gate_match_mode"], "fuzzy")
	for _, pattern := range matching.Patterns(settings["keyword_gate_keywords"], kind) {
		matched, err := matching.Match(text, pattern, kind, mode)
		if err != nil {
			slog.Warn("AI review keyword gate pattern invalid", "pattern", pattern, "error", err)
			continue
		}
		if matched {
			return true
		}
	}
	return false
}
