package bot

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/groupguard"

	"telegram-verify/go-backend/internal/telegram"
	"telegram-verify/go-backend/internal/verification"
)

var verifyStartRE = regexp.MustCompile(`(?i)^/start(?:@\w+)?\s+verify_([0-9a-f-]+)(?:\s|$)`)
var commandRE = regexp.MustCompile(`^/([a-zA-Z]+)(?:@([a-zA-Z0-9_]+))?(?:\s|$)`)

func (r *Runtime) handle(ctx context.Context, update Update) error {
	ctx = actions.WithEvent(ctx, r.db, fmt.Sprintf("update:%d", update.ID))
	ctx = context.WithValue(ctx, updateKey{}, update.ID)
	switch {
	case update.MyChatMember != nil:
		return r.handleBotMembership(ctx, update.MyChatMember)
	case update.ChatJoinRequest != nil:
		return r.handleJoinRequest(ctx, update.ChatJoinRequest)
	case update.ChatMember != nil:
		return r.handleChatMember(ctx, update.ChatMember)
	case update.CallbackQuery != nil:
		return r.handleCallback(ctx, update.CallbackQuery)
	case update.ChannelPost != nil:
		return r.handleChannelPost(ctx, update.ChannelPost)
	case update.Message != nil:
		return r.handleMessage(ctx, update.Message)
	case update.EditedMessage != nil:
		if update.EditedMessage.IsAutomaticForward && update.EditedMessage.Chat.Type == "supergroup" {
			return nil
		}
		return r.handleMessage(ctx, update.EditedMessage)
	default:
		return nil
	}
}

func (r *Runtime) handleMessage(ctx context.Context, message *Message) (err error) {
	if message != nil && message.Chat.Type != "private" {
		if message.MigrateToChatID != 0 {
			return r.migrateGroup(ctx, message.Chat.ID, message.MigrateToChatID)
		}
		if message.MigrateFromChatID != 0 {
			return r.migrateGroup(ctx, message.MigrateFromChatID, message.Chat.ID)
		}
	}
	if message == nil || message.Chat.Type == "private" {
		return r.handleMessageVersion(ctx, message)
	}
	id, _ := ctx.Value(updateKey{}).(int64)
	if err := saveMessageVersion(ctx, r.db, id, message); err != nil {
		return err
	}
	key := messageEventKey(message)
	ctx = actions.WithEvent(ctx, r.db, key)
	if message.LeftChatMember == nil && len(message.NewChatMembers) == 0 {
		ctx = context.WithValue(ctx, messageGuardKey{}, messageGuard{message.Chat.ID, message.MessageID, key})
		if err := r.checkMessageCurrent(ctx); err != nil {
			if err == errStaleMessage {
				return nil
			}
			return err
		}
	}
	var done int
	if err = r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM message_processing WHERE event_key=? AND status='done'", key).Scan(&done); err != nil {
		return err
	}
	if done > 0 {
		return nil
	}
	if _, err = r.db.ExecContext(ctx, "INSERT IGNORE INTO message_processing (event_key,chat_id,message_id) VALUES (?,?,?)", key, message.Chat.ID, message.MessageID); err != nil {
		return err
	}
	if err = r.handleMessageVersion(ctx, message); err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, "UPDATE message_processing SET status='done' WHERE event_key=?", key)
	return err
}

func (r *Runtime) handleMessageVersion(ctx context.Context, message *Message) error {
	if message == nil {
		return nil
	}
	// Only the discussion settings can remove the automatic forward.
	// Ordinary forwards and messages sent as a channel still go through moderation.
	if message.IsAutomaticForward && message.Chat.Type == "supergroup" {
		return r.handleDiscussionForward(ctx, message)
	}
	if message.EditDate > 0 {
		r.forgetContext(message.Chat.ID, message.MessageID)
	}
	if message.Chat.Type == "private" {
		return r.handlePrivateMessage(ctx, message)
	}
	if message.Chat.Type != "group" && message.Chat.Type != "supergroup" {
		return nil
	}
	if err := r.upsertGroup(ctx, message.Chat); err != nil {
		return err
	}
	if enabled, err := r.groupEnabled(ctx, message.Chat.ID); err != nil || !enabled {
		return err
	}
	ctx = withPrecheckMembers(ctx)
	for _, user := range message.NewChatMembers {
		if !user.IsBot {
			if err := r.noteJoined(ctx, message.Chat.ID, user.ID, message.Date); err != nil {
				return err
			}
		}
	}
	if message.LeftChatMember != nil && message.From != nil && message.From.ID == message.LeftChatMember.ID {
		return r.processLeave(ctx, message.Chat, *message.LeftChatMember, message.Date)
	}
	if message.From != nil {
		if handled, err := r.messageControl(ctx, message); err != nil || handled {
			return err
		}
	}
	if message.EditDate == 0 && r.recognizesCommand(ctx, message.Content()) {
		err := r.handleCommand(ctx, message)
		if err == nil {
			if message.From != nil {
				err = r.recordGroupMessage(ctx, message)
			}
		}
		if err == nil {
			r.deleteCommandMessage(ctx, message)
		}
		return err
	}
	return r.handleContent(ctx, message)
}

func (r *Runtime) handlePrivateMessage(ctx context.Context, message *Message) error {
	if message.From == nil {
		return nil
	}
	if handled, err := r.handleAppealMessage(ctx, message); handled {
		return err
	}
	match := verifyStartRE.FindStringSubmatch(strings.TrimSpace(message.Text))
	if len(match) != 2 {
		return nil
	}
	return r.sendVerificationStart(ctx, message, match[1])
}

func (r *Runtime) handleBotMembership(ctx context.Context, event *ChatMemberEvent) error {
	if event == nil || (event.Chat.Type != "group" && event.Chat.Type != "supergroup") {
		return nil
	}
	oldActive := activeMemberStatus(event.OldChatMember.Status, event.OldChatMember.IsMember)
	newActive := activeMemberStatus(event.NewChatMember.Status, event.NewChatMember.IsMember)
	if oldActive && !newActive {
		_, err := r.db.ExecContext(ctx, "UPDATE `groups` SET enabled = 0 WHERE chat_id = ?", event.Chat.ID)
		return err
	}
	if oldActive || !newActive {
		return nil
	}
	mode, _ := r.store.Setting(ctx, "group_guard_mode", "super_admin_only")
	status := "pending"
	decision := ""
	if mode == "allow_all" {
		status, decision = "approved", "allow_all"
	}
	if mode == "deny_all" {
		status, decision = "denied", "deny_all"
	}
	if mode == "super_admin_only" {
		var isSuper int
		_ = r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admins WHERE role='super_admin' AND active=1 AND telegram_user_id=?", event.From.ID).Scan(&isSuper)
		if isSuper > 0 {
			status, decision = "approved", "super_admin_invite"
		} else {
			var previous string
			if r.db.QueryRowContext(ctx, "SELECT status FROM group_join_requests WHERE chat_id=?", event.Chat.ID).Scan(&previous) == nil && previous == "approved" {
				status, decision = "approved", "previous_approval"
			}
		}
	}
	version, status, err := groupguard.Register(ctx, r.db, groupguard.Request{ChatID: event.Chat.ID,
		Title: event.Chat.Title, Username: event.Chat.Username, InviterID: event.From.ID,
		InviterUsername: event.From.Username, InviterName: event.From.Name(), Status: status, Source: decision, EventKey: actions.Event(ctx)})
	if err != nil {
		return err
	}
	r.store.InvalidateGroup(event.Chat.ID)
	if status == "denied" {
		return groupguard.RecoverLeave(ctx, r.db, r.tg, event.Chat.ID)
	}
	if status == "pending" {
		return r.notifyGroupGuard(ctx, event, version)
	}
	return r.syncChatAdmins(ctx, event.Chat.ID)
}

func (r *Runtime) notifyGroupGuard(ctx context.Context, event *ChatMemberEvent, version int64) error {
	rows, err := r.db.QueryContext(ctx, "SELECT telegram_user_id FROM admins WHERE role='super_admin' AND active=1 AND telegram_user_id IS NOT NULL")
	if err != nil {
		return err
	}
	defer rows.Close()
	text := fmt.Sprintf("🛡 <b>Bot 被拉进新群，等待审批</b>\n群组：<b>%s</b>\nChat ID：<code>%d</code>\n邀请人：%s\n用户 ID：%s", html.EscapeString(firstNonEmpty(event.Chat.Title, strconv.FormatInt(event.Chat.ID, 10))), event.Chat.ID, mentionHTML(event.From), idHTML(event.From.ID))
	markup := map[string]any{"inline_keyboard": [][]map[string]string{{
		{"text": "通过", "callback_data": fmt.Sprintf("group_guard:approve:%d:%d", event.Chat.ID, version)},
		{"text": "拒绝", "callback_data": fmt.Sprintf("group_guard:deny:%d:%d", event.Chat.ID, version)},
	}}}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			payload := map[string]any{"chat_id": id, "text": text, "parse_mode": "HTML", "reply_markup": markup}
			key := fmt.Sprintf("guard-notice:%d:%d:%d", event.Chat.ID, version, id)
			if _, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO notification_outbox (event_key,chat_id,payload_json) VALUES (?,?,?)", key, event.Chat.ID, mustJSON(payload)); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

func (r *Runtime) handleJoinRequest(ctx context.Context, event *ChatJoinRequest) error {
	// Channels can take join requests too; the bot only manages groups.
	if event == nil || !managedChatType(event.Chat.Type) {
		return nil
	}
	release, err := verification.Lock(ctx, r.db, event.Chat.ID, event.From.ID)
	if err != nil {
		return err
	}
	defer release()
	if err := r.upsertGroup(ctx, event.Chat); err != nil {
		return err
	}
	if err := r.log(ctx, "verification", "join_request", event.Chat.ID, event.From, map[string]any{"result": "received"}); err != nil {
		return err
	}
	if enabled, err := r.groupEnabled(ctx, event.Chat.ID); err != nil || !enabled {
		return err
	}
	settings, _, _, err := r.store.VersionedSettings(ctx, &event.Chat.ID)
	if err != nil {
		return err
	}
	if err := r.observeJoinRequest(ctx, event, settings); err != nil {
		return err
	}
	cooldownMinutes := intSetting(settings, "cooldown_minutes", 10)
	var cooldownSeconds int
	var cooldownUntil time.Time
	err = r.db.QueryRowContext(ctx, "SELECT until_at FROM verification_cooldowns WHERE user_id=? AND chat_id=?", event.From.ID, event.Chat.ID).Scan(&cooldownUntil)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		cooldownSeconds = int(time.Until(cooldownUntil.UTC()).Seconds())
		if cooldownSeconds < 1 {
			cooldownSeconds = 0
		}
	}
	if cooldownSeconds > 0 {
		if err := r.resolveJoin(ctx, event.Chat.ID, event.From.ID, "decline"); err != nil {
			return err
		}
		text := render(settings["group_cooldown_message"], templateValues(event.From, event.Chat.Title, map[string]any{"remaining": int(math.Ceil(float64(cooldownSeconds) / 60))}))
		_, _ = r.send(ctx, firstNonZero(event.UserChatID, event.From.ID), text, map[string]any{"parse_mode": "HTML"})
		return nil
	}
	mode := firstNonEmpty(settings["verification_mode"], "full_quiz")
	requireChannel := truthy(settings["require_channel_join"])
	if mode == "auto_approve" && !requireChannel {
		return r.resolveJoin(ctx, event.Chat.ID, event.From.ID, "approve")
	}
	if mode == "auto_approve" {
		mode = "turnstile_only"
	}
	// A queued repeat may arrive after this user's approval completed. Only a
	// genuine new request from a user who has left should start another attempt.
	var previousToken string
	err = r.db.QueryRowContext(ctx, `SELECT q.token FROM quiz_tokens q JOIN verification_current c ON c.token=q.token WHERE c.chat_id=? AND c.user_id=? AND q.used=1`, event.Chat.ID, event.From.ID).Scan(&previousToken)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if previousToken != "" {
		member, err := r.tg.GetChatMember(ctx, event.Chat.ID, event.From.ID)
		if err != nil {
			return err
		}
		if activeMemberStatus(stringValue(member["status"]), boolValue(member["is_member"])) {
			return verification.QueueMessageCleanup(ctx, r.db, previousToken)
		}
	}
	expires := intSetting(settings, "quiz_expires_minutes", 15)
	token, err := newToken()
	if err != nil {
		return err
	}
	err = r.db.InTx(ctx, func(tx *sql.Tx) error {
		var existing string
		lookupErr := tx.QueryRowContext(ctx, "SELECT token FROM quiz_tokens WHERE request_event_key=?", actions.Event(ctx)).Scan(&existing)
		if lookupErr == nil {
			token = existing
			return nil
		}
		if lookupErr != sql.ErrNoRows {
			return lookupErr
		}
		// A fresh Telegram update is not a fresh verification attempt. Keep the
		// current challenge and deadline, including any in-flight decision.
		lookupErr = tx.QueryRowContext(ctx, `SELECT q.token FROM quiz_tokens q JOIN verification_current c ON c.token=q.token WHERE c.chat_id=? AND c.user_id=? AND q.used=0 AND (q.expires_at>UTC_TIMESTAMP() OR COALESCE(q.decision,'')<>'') FOR UPDATE`, event.Chat.ID, event.From.ID).Scan(&existing)
		if lookupErr == nil {
			token = existing
			return nil
		}
		if lookupErr != sql.ErrNoRows {
			return lookupErr
		}
		if _, err := tx.ExecContext(ctx, "UPDATE quiz_tokens SET used=1,status='superseded' WHERE chat_id=? AND user_id=? AND used=0", event.Chat.ID, event.From.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO quiz_tokens (token,user_id,chat_id,tg_user_chat_id,username,first_name,verification_mode,expires_at,request_event_key) VALUES (?,?,?,?,?,?,?,UTC_TIMESTAMP()+INTERVAL ? MINUTE,?)`, token, event.From.ID, event.Chat.ID, firstNonZero(event.UserChatID, event.From.ID), nullString(event.From.Username), nullString(event.From.FirstName), mode, expires, nullString(actions.Event(ctx))); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO verification_current (chat_id,user_id,token) VALUES (?,?,?) ON DUPLICATE KEY UPDATE token=VALUES(token)`, event.Chat.ID, event.From.ID, token)
		return err
	})
	if err != nil {
		return err
	}
	return r.sendVerificationInvites(ctx, token, event.Chat, event.From, firstNonZero(event.UserChatID, event.From.ID), settings, expires, cooldownMinutes)
}

// sendVerificationInvites posts the verification links for a current, still
// undecided token: privately when privateChatID is set, and in the group.
func (r *Runtime) sendVerificationInvites(ctx context.Context, token string, chat Chat, from User, privateChatID int64, settings map[string]string, expires, cooldownMinutes int) error {
	var currentToken string
	var tokenUsed bool
	var privateMessageID, groupMessageID int64
	var decision string
	if err := r.db.QueryRowContext(ctx, "SELECT q.used,c.token,COALESCE(q.private_message_id,0),COALESCE(q.group_message_id,0),COALESCE(q.decision,'') FROM quiz_tokens q JOIN verification_current c ON c.chat_id=q.chat_id AND c.user_id=q.user_id WHERE q.token=?", token).Scan(&tokenUsed, &currentToken, &privateMessageID, &groupMessageID, &decision); err != nil {
		return err
	}
	if tokenUsed || currentToken != token || decision != "" {
		return nil
	}
	// Sending is keyed to the verification, not to each incoming join update.
	// A successful send whose database write failed can be recovered from the
	// action ledger without sending a second copy.
	ctx = actions.WithEvent(ctx, r.db, "verify:"+token+":welcome")
	if privateMessageID == 0 && privateChatID != 0 {
		site, _ := r.store.Setting(ctx, "site_url", "")
		verifyURL := strings.TrimRight(site, "/") + "/quiz?token=" + token
		privateText := render(firstNonEmpty(settings["welcome_message"], defaultWelcomeMessage), templateValues(from, chat.Title, nil))
		privateSent, privateErr := r.tg.SendMessage(ctx, privateChatID, privateText, map[string]any{"parse_mode": "HTML", "reply_markup": verificationMarkup(verifyURL)})
		if privateErr == nil {
			if err := verification.RecordMessage(ctx, r.db, token, "private", privateChatID, telegram.Int64(privateSent["message_id"])); err != nil {
				return err
			}
		}
	}
	if groupMessageID > 0 {
		return nil
	}
	groupText := render(firstNonEmpty(settings["group_welcome_message"], defaultGroupWelcomeMessage), templateValues(from, chat.Title, map[string]any{"token_expires": fmt.Sprintf("%d 分钟", expires), "cooldown": fmt.Sprintf("%d 分钟", cooldownMinutes)}))
	username, _ := r.botUsername(ctx)
	markup := groupVerificationMarkup(username, token, from.ID, chat.ID)
	sent, sendErr := r.tg.SendMessage(ctx, chat.ID, groupText, map[string]any{"parse_mode": "HTML", "reply_markup": markup})
	if sendErr == nil {
		return verification.RecordMessage(ctx, r.db, token, "group", chat.ID, telegram.Int64(sent["message_id"]))
	}
	return sendErr
}

func (r *Runtime) sendVerificationStart(ctx context.Context, message *Message, token string) error {
	release, err := verification.LockToken(ctx, r.db, token)
	if err == sql.ErrNoRows {
		_, _ = r.send(ctx, message.Chat.ID, verificationLinkExpiredText, map[string]any{"parse_mode": "HTML"})
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	var record map[string]any
	items, err := r.queryMaps(ctx, "SELECT * FROM quiz_tokens WHERE token=? AND used=0 AND expires_at>UTC_TIMESTAMP()", token)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		_, _ = r.send(ctx, message.Chat.ID, verificationLinkExpiredText, map[string]any{"parse_mode": "HTML"})
		return nil
	}
	record = items[0]
	if telegram.Int64(record["user_id"]) != message.From.ID {
		_, _ = r.send(ctx, message.Chat.ID, verificationLinkMismatchText, map[string]any{"parse_mode": "HTML"})
		return nil
	}
	settings, err := r.groupSettings(ctx, telegram.Int64(record["chat_id"]))
	if err != nil {
		return err
	}
	site, _ := r.store.Setting(ctx, "site_url", "")
	verifyURL := strings.TrimRight(site, "/") + "/quiz?token=" + token
	text := render(firstNonEmpty(settings["welcome_message"], defaultWelcomeMessage), templateValues(*message.From, settings["group_name"], nil))
	sent, err := r.tg.SendMessage(ctx, message.Chat.ID, text, map[string]any{"parse_mode": "HTML", "reply_markup": verificationMarkup(verifyURL)})
	if err != nil {
		return err
	}
	return verification.RecordMessage(ctx, r.db, token, "private", message.Chat.ID, telegram.Int64(sent["message_id"]))
}

func (r *Runtime) handleChatMember(ctx context.Context, event *ChatMemberEvent) error {
	if event == nil {
		return nil
	}
	if event.NewChatMember.Status == "left" || event.NewChatMember.Status == "kicked" {
		if _, err := r.db.ExecContext(ctx, `UPDATE quiz_tokens q
			JOIN group_settings target ON target.chat_id=q.chat_id AND target.key='required_channel_chat_id'
			JOIN settings d ON d.key=target.key
			SET q.channel_join_verified=0
			WHERE q.user_id=? AND q.used=0 AND IF(target.is_override,target.value,d.value) IN (?,?)`,
			event.NewChatMember.User.ID, strconv.FormatInt(event.Chat.ID, 10), "@"+strings.TrimPrefix(event.Chat.Username, "@")); err != nil {
			return err
		}
		if !activeMemberStatus(event.OldChatMember.Status, event.OldChatMember.IsMember) || event.NewChatMember.Status != "left" || event.OldChatMember.User.IsBot || event.From.ID != event.OldChatMember.User.ID {
			return nil
		}
		return r.processLeave(ctx, event.Chat, event.OldChatMember.User, event.Date)
	}
	if activeMemberStatus(event.NewChatMember.Status, event.NewChatMember.IsMember) && event.NewChatMember.User.ID != 0 {
		if !activeMemberStatus(event.OldChatMember.Status, event.OldChatMember.IsMember) && (event.Chat.Type == "group" || event.Chat.Type == "supergroup") {
			if err := r.noteJoined(ctx, event.Chat.ID, event.NewChatMember.User.ID, event.Date); err != nil {
				return err
			}
			if err := r.handleDirectJoin(ctx, event); err != nil {
				return err
			}
		}
		return r.markChannelMembership(ctx, event.NewChatMember.User.ID, event.Chat.ID, event.Chat.Username)
	}
	return nil
}

func (r *Runtime) markChannelMembership(ctx context.Context, userID, joinedChatID int64, joinedUsername string) error {
	// Inherited rows keep their original seed values. Match the effective
	// settings, just like the quiz and the final approval check.
	rows, err := r.queryMaps(ctx, `SELECT qt.token FROM quiz_tokens qt
		JOIN group_settings req ON req.chat_id=qt.chat_id AND req.key='require_channel_join'
		JOIN settings enabled ON enabled.key=req.key
		JOIN group_settings target ON target.chat_id=qt.chat_id AND target.key='required_channel_chat_id'
		JOIN settings d ON d.key=target.key
		WHERE qt.user_id=? AND qt.used=0 AND qt.expires_at>UTC_TIMESTAMP()
		AND LOWER(IF(req.is_override,req.value,enabled.value)) IN ('1','true','yes','on')
		AND IF(target.is_override,target.value,d.value) IN (?,?)`,
		userID, strconv.FormatInt(joinedChatID, 10), "@"+strings.TrimPrefix(joinedUsername, "@"))
	if err != nil {
		return err
	}
	for _, row := range rows {
		token := stringValue(row["token"])
		if _, err := r.db.ExecContext(ctx, "UPDATE quiz_tokens SET channel_join_verified=1 WHERE token=? AND used=0", token); err != nil {
			return err
		}
		if err := r.finalizeChannelToken(ctx, token); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) handleCallback(ctx context.Context, callback *CallbackQuery) error {
	if callback == nil {
		return nil
	}
	if callback.ID != "" {
		defer func() { _ = r.tg.AnswerCallback(context.Background(), callback.ID, "", false) }()
	}
	parts := strings.Split(callback.Data, ":")
	switch {
	case len(parts) == 3 && parts[0] == "skip_verify":
		if callback.Message == nil {
			return nil
		}
		chatID := parseInt64(parts[2])
		userID := parseInt64(parts[1])
		if callback.Message.Chat.ID != chatID || !isChatAdmin(ctx, r.tg, chatID, callback.From.ID) {
			_ = r.tg.AnswerCallback(ctx, callback.ID, "你没有权限执行此操作", true)
			return nil
		}
		var privateChatID, privateMessageID int64
		release, err := verification.Lock(ctx, r.db, chatID, userID)
		if err != nil {
			return err
		}
		defer release()
		var token string
		if err := r.db.QueryRowContext(ctx, "SELECT token,COALESCE(tg_user_chat_id,user_id),COALESCE(private_message_id,0) FROM quiz_tokens WHERE user_id=? AND chat_id=? AND used=0 AND group_message_id=? ORDER BY created_at DESC LIMIT 1", userID, chatID, callback.Message.MessageID).Scan(&token, &privateChatID, &privateMessageID); err != nil {
			return nil
		}
		if err := verification.Decide(verification.WithManualApproval(ctx), r.db, r.tg, token, "approve"); err != nil {
			return err
		}
		_ = r.tg.AnswerCallback(ctx, callback.ID, "已通过该用户的入群申请", false)
		return r.logValues(ctx, "verification", "skip_verify", chatID, &callback.From, map[string]any{
			"actor_user_id": callback.From.ID, "target_user_id": userID, "action": "approve", "result": "approved",
		})
	case len(parts) == 2 && parts[0] == "reject_verify":
		return r.handleVerificationReject(ctx, callback, parts[1], false)
	case len(parts) == 2 && parts[0] == "ban_verify":
		return r.handleVerificationReject(ctx, callback, parts[1], true)
	case len(parts) == 4 && parts[0] == "group_guard":
		return r.handleGroupGuardCallback(ctx, callback, parts[1], parts[2], parts[3])
	case len(parts) == 3 && parts[0] == "rv":
		return r.handleReviewNoticeCallback(ctx, callback, parts[1], parts[2])
	case len(parts) >= 2 && parts[0] == "command_close":
		if callback.Message != nil && r.mayCloseReply(ctx, callback, parseInt64(parts[1])) {
			_ = r.tg.DeleteMessage(ctx, callback.Message.Chat.ID, callback.Message.MessageID)
		}
		return nil
	default:
		return r.handleReportCallback(ctx, callback)
	}
}

// mayCloseReply reports whether the one pressing 关闭消息 may close the reply
// to a command: whoever sent the command or, when it was sent anonymously,
// any administrator of the group.
func (r *Runtime) mayCloseReply(ctx context.Context, callback *CallbackQuery, sender int64) bool {
	if sender == groupAnonymousBotID {
		return isChatAdmin(ctx, r.tg, callback.Message.Chat.ID, callback.From.ID)
	}
	return callback.From.ID == sender
}

// handleVerificationReject declines a verification from its group message.
// 拒绝入群 removes the user for the group's cooldown; 拒绝并封禁
// (permanent) bans them for good.
func (r *Runtime) handleVerificationReject(ctx context.Context, callback *CallbackQuery, token string, permanent bool) error {
	if callback.Message == nil || token == "" {
		return nil
	}
	release, err := verification.LockToken(ctx, r.db, token)
	if err != nil {
		return err
	}
	defer release()
	var userID, chatID, privateChatID, groupMessageID, privateMessageID int64
	var username, firstName string
	err = r.db.QueryRowContext(ctx, `
SELECT user_id,chat_id,COALESCE(tg_user_chat_id,user_id),
	       COALESCE(group_message_id,0),COALESCE(private_message_id,0),COALESCE(username,''),COALESCE(first_name,'')
FROM quiz_tokens WHERE token=? AND used=0`, token).Scan(&userID, &chatID, &privateChatID, &groupMessageID, &privateMessageID, &username, &firstName)
	if err == sql.ErrNoRows {
		_ = r.tg.AnswerCallback(ctx, callback.ID, "该入群申请已处理或已失效", true)
		return nil
	}
	if err != nil {
		return err
	}
	if callback.Message.Chat.ID != chatID || !isChatAdmin(ctx, r.tg, chatID, callback.From.ID) {
		_ = r.tg.AnswerCallback(ctx, callback.ID, "你没有权限执行此操作", true)
		return nil
	}
	decideCtx, action, result, answer := verification.WithPermanentBan(ctx), "decline_ban", "declined_banned", "已拒绝并永久封禁该用户"
	if !permanent {
		settings, err := r.groupSettings(ctx, chatID)
		if err != nil {
			return err
		}
		decideCtx, action, result, answer = verification.WithCompletion(ctx, "", groupCooldownMinutes(settings)*60), "decline", "declined", "已拒绝该用户的入群申请"
	}
	if err := verification.Decide(decideCtx, r.db, r.tg, token, "decline"); err != nil {
		return err
	}
	_ = r.tg.AnswerCallback(ctx, callback.ID, answer, false)
	return r.logValues(ctx, "verification", "manual_decline", chatID, &callback.From, map[string]any{
		"actor_user_id":  callback.From.ID,
		"target_user_id": userID,
		"action":         action,
		"result":         result,
		"details":        map[string]any{"token": token, "target_username": username, "target_first_name": firstName, "source": "group_button", "permanent_ban": permanent},
	})
}

func (r *Runtime) handleGroupGuardCallback(ctx context.Context, callback *CallbackQuery, action, rawChat, rawVersion string) error {
	if action != "approve" && action != "deny" {
		return nil
	}
	var adminID int64
	if err := r.db.QueryRowContext(ctx, "SELECT id FROM admins WHERE role='super_admin' AND active=1 AND telegram_user_id=?", callback.From.ID).Scan(&adminID); err != nil {
		_ = r.tg.AnswerCallback(ctx, callback.ID, "仅超级管理员可处理", true)
		return nil
	}
	chatID := parseInt64(rawChat)
	status := "approved"
	if action == "deny" {
		status = "denied"
	}
	if err := groupguard.Decide(ctx, r.db, chatID, parseInt64(rawVersion), adminID, status == "approved", "telegram"); err != nil {
		return r.tg.AnswerCallback(ctx, callback.ID, "申请已处理、已替换或当前策略禁止此操作", true)
	}
	r.store.InvalidateGroup(chatID)
	if callback.Message != nil {
		label := "已拒绝"
		if status == "approved" {
			label = "已通过"
		}
		markup := map[string]any{
			"inline_keyboard": [][]map[string]string{{
				{"text": label, "callback_data": "group_guard:done:" + rawChat},
			}},
		}
		_ = r.tg.Call(ctx, "editMessageReplyMarkup", map[string]any{
			"chat_id":      callback.Message.Chat.ID,
			"message_id":   callback.Message.MessageID,
			"reply_markup": markup,
		}, nil)
	}
	return nil
}

func (r *Runtime) handleCommand(ctx context.Context, message *Message) error {
	command, target := parseCommand(message.Content())
	if command == "" {
		return nil
	}
	if target != "" {
		username, _ := r.botUsername(ctx)
		if !strings.EqualFold(target, username) {
			return nil
		}
	}
	if command == "start" {
		return nil
	}
	if isManagedCommand(command) {
		return r.handleModerationCommand(ctx, message, command)
	}
	return nil
}

func (r *Runtime) recognizesCommand(ctx context.Context, text string) bool {
	command, target := parseCommand(text)
	if !isManagedCommand(command) {
		return false
	}
	if target == "" {
		return true
	}
	username, err := r.botUsername(ctx)
	return err == nil && strings.EqualFold(target, username)
}

func parseCommand(text string) (string, string) {
	match := commandRE.FindStringSubmatch(strings.TrimSpace(text))
	if len(match) != 3 {
		return "", ""
	}
	return strings.ToLower(match[1]), strings.ToLower(match[2])
}
func isManagedCommand(command string) bool {
	switch command {
	case "mute", "warn", "ban", "dban", "kick", "unmute", "unban", "unwarn", "report":
		return true
	default:
		return false
	}
}

func (r *Runtime) resolveJoin(ctx context.Context, chatID, userID int64, result string) error {
	if result == "approve" {
		return r.tg.ApproveChatJoinRequest(ctx, chatID, userID)
	}
	return r.tg.DeclineChatJoinRequest(ctx, chatID, userID)
}

func (r *Runtime) call(ctx context.Context, method string, payload map[string]any) error {
	return r.tg.Call(ctx, method, payload, nil)
}
func (r *Runtime) send(ctx context.Context, chatID int64, text string, extra map[string]any) (map[string]any, error) {
	message, err := r.tg.SendMessage(ctx, chatID, truncate(text, 4096), extra)
	if err == nil {
		_ = r.enqueueBotMessage(ctx, chatID, telegram.Int64(message["message_id"]), nil)
	}
	return message, err
}
func (r *Runtime) log(ctx context.Context, category, event string, chatID int64, user User, fields map[string]any) error {
	return r.logValues(ctx, category, event, chatID, &user, fields)
}
func (r *Runtime) logValues(ctx context.Context, category, event string, chatID int64, user *User, fields map[string]any) error {
	var uid any
	var username, first string
	if user != nil {
		uid = user.ID
		username = user.Username
		first = user.FirstName
	}
	var auditKey any
	if key := actions.Event(ctx); key != "" {
		auditKey = fmt.Sprintf("%x", sha256.Sum256([]byte(mustJSON([]any{key, category, event, chatID, uid, fields["target_user_id"], fields["action"], fields["result"]}))))
	}
	_, err := r.db.ExecContext(ctx, `INSERT IGNORE INTO admin_logs (category,event_type,chat_id,user_id,username,first_name,actor_user_id,target_user_id,command,action,result,reason,message_text,details_json,keyword_rule_id,keyword_pattern,audit_key) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, category, event, chatID, uid, nullString(username), nullString(first), fields["actor_user_id"], fields["target_user_id"], fields["command"], fields["action"], fields["result"], fields["reason"], fields["message_text"], mustJSON(fields), fields["keyword_rule_id"], fields["keyword_pattern"], auditKey)
	return err
}

func (r *Runtime) groupSettings(ctx context.Context, chatID int64) (map[string]string, error) {
	return r.store.GroupSettings(ctx, chatID)
}
func (r *Runtime) settingsFallback(ctx context.Context) (map[string]string, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT `key`,value FROM settings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		result[k] = v
	}
	return result, rows.Err()
}
func (r *Runtime) groupEnabled(ctx context.Context, chatID int64) (bool, error) {
	var enabled bool
	err := r.db.QueryRowContext(ctx, "SELECT enabled FROM `groups` WHERE chat_id=?", chatID).Scan(&enabled)
	if err == sql.ErrNoRows {
		return true, nil
	}
	return enabled, err
}

// groupCooldownMinutes is the group's cooldown after a failed or declined
// verification, kept within the range the settings allow.
func groupCooldownMinutes(settings map[string]string) int {
	minutes := intSetting(settings, "cooldown_minutes", 10)
	if minutes < 1 {
		minutes = 1
	}
	if minutes > 43200 {
		minutes = 43200
	}
	return minutes
}

// managedChatType reports a chat the bot manages: groups, never channels.
func managedChatType(chatType string) bool {
	return chatType == "group" || chatType == "supergroup"
}

func (r *Runtime) upsertGroup(ctx context.Context, chat Chat) error {
	if !managedChatType(chat.Type) {
		return nil
	}
	r.groupTouchMu.Lock()
	lastTouch := r.groupTouches[chat.ID]
	if !lastTouch.IsZero() && time.Since(lastTouch) < time.Minute {
		r.groupTouchMu.Unlock()
		return nil
	}
	r.groupTouchMu.Unlock()
	_, err := r.db.ExecContext(ctx, `INSERT INTO `+"`groups`"+` (chat_id,title,username,enabled,chat_type) VALUES (?,?,?,1,?) ON DUPLICATE KEY UPDATE title=COALESCE(VALUES(title),title),username=VALUES(username),chat_type=COALESCE(VALUES(chat_type),chat_type),last_seen_at=UTC_TIMESTAMP()`, chat.ID, nullString(chat.Title), nullString(chat.Username), nullString(chat.Type))
	if err != nil {
		return err
	}
	if err := r.store.SeedGroupSettings(ctx, chat.ID); err != nil {
		return err
	}
	r.groupTouchMu.Lock()
	r.groupTouches[chat.ID] = time.Now()
	r.groupTouchMu.Unlock()
	return nil
}
func (r *Runtime) queryMaps(ctx context.Context, query string, args ...any) ([]map[string]any, error) {
	return queryMapsWith(ctx, r.db, query, args...)
}

type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// queryTxMaps reads rows inside a transaction.
func queryTxMaps(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]map[string]any, error) {
	return queryMapsWith(ctx, tx, query, args...)
}

// txExec adapts a transaction to the exec callback used by notice queueing.
func txExec(tx *sql.Tx) func(context.Context, string, ...any) error {
	return func(ctx context.Context, query string, args ...any) error {
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	}
}

func queryMapsWith(ctx context.Context, db rowQuerier, query string, args ...any) ([]map[string]any, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	result := []map[string]any{}
	for rows.Next() {
		values := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range values {
			ptr[i] = &values[i]
		}
		if err := rows.Scan(ptr...); err != nil {
			return nil, err
		}
		item := map[string]any{}
		for i, c := range cols {
			if b, ok := values[i].([]byte); ok {
				item[c] = string(b)
			} else {
				item[c] = values[i]
			}
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func verificationMarkup(url string) map[string]any {
	return map[string]any{"inline_keyboard": [][]map[string]any{{{"text": "开始人机验证", "web_app": map[string]string{"url": url}}}}}
}

func groupVerificationMarkup(botUsername, token string, userID, chatID int64) map[string]any {
	rows := [][]map[string]string{
		{{"text": "在私聊中验证", "url": fmt.Sprintf("https://t.me/%s?start=verify_%s", botUsername, token)}},
		{
			{"text": "跳过验证", "callback_data": fmt.Sprintf("skip_verify:%d:%d", userID, chatID)},
			{"text": "拒绝入群", "callback_data": "reject_verify:" + token},
			{"text": "拒绝并封禁", "callback_data": "ban_verify:" + token},
		},
	}
	return map[string]any{"inline_keyboard": rows}
}
func templateValues(user User, group string, extra map[string]any) map[string]string {
	values := map[string]string{"username": mentionHTML(user), "user_id": idHTML(user.ID), "group_name": html.EscapeString(firstNonEmpty(group, "群组"))}
	for k, v := range extra {
		values[k] = html.EscapeString(fmt.Sprint(v))
	}
	return values
}
func templateValuesForParseMode(user User, group string, extra map[string]any, parseMode string) map[string]string {
	if parseMode != "Markdown" && parseMode != "MarkdownV2" {
		return templateValues(user, group, extra)
	}
	values := map[string]string{
		"username":   mentionMarkdown(user, parseMode),
		"user_id":    idMarkdown(user.ID, parseMode),
		"group_name": markdownEscape(firstNonEmpty(group, "群组"), parseMode),
	}
	for key, value := range extra {
		values[key] = markdownEscape(fmt.Sprint(value), parseMode)
	}
	return values
}
func render(text string, values map[string]string) string {
	for k, v := range values {
		text = strings.ReplaceAll(text, "{"+k+"}", v)
	}
	return text
}
func mentionHTML(user User) string {
	name := user.Username
	if name == "" {
		name = firstNonEmpty(strings.TrimSpace(user.FirstName+" "+user.LastName), strconv.FormatInt(user.ID, 10))
	}
	return fmt.Sprintf(`<a href="tg://user?id=%d">@%s</a>`, user.ID, html.EscapeString(strings.TrimPrefix(name, "@")))
}
func idHTML(id int64) string { return fmt.Sprintf(`<a href="tg://user?id=%d">%d</a>`, id, id) }
func mentionMarkdown(user User, parseMode string) string {
	label := user.Username
	if label == "" {
		label = firstNonEmpty(strings.TrimSpace(user.FirstName+" "+user.LastName), strconv.FormatInt(user.ID, 10))
	}
	return fmt.Sprintf("[%s](tg://user?id=%d)", markdownEscape("@"+strings.TrimPrefix(label, "@"), parseMode), user.ID)
}
func idMarkdown(id int64, parseMode string) string {
	value := strconv.FormatInt(id, 10)
	return fmt.Sprintf("[%s](tg://user?id=%s)", markdownEscape(value, parseMode), value)
}
func markdownEscape(value, parseMode string) string {
	if parseMode == "MarkdownV2" {
		var builder strings.Builder
		for _, char := range value {
			switch char {
			case '\\', '_', '*', '[', ']', '(', ')', '~', '`', '>', '#', '+', '-', '=', '|', '{', '}', '.', '!':
				builder.WriteByte('\\')
			}
			builder.WriteRune(char)
		}
		return builder.String()
	}
	return strings.NewReplacer("\\", "\\\\", "_", "\\_", "*", "\\*", "[", "\\[", "]", "\\]", "`", "\\`").Replace(value)
}
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
func firstNonZero(values ...int64) int64 {
	for _, v := range values {
		if v != 0 {
			return v
		}
	}
	return 0
}
func nullString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}
func stringValue(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case []byte:
		return string(v)
	default:
		return fmt.Sprint(v)
	}
}
func parseInt64(value string) int64 { v, _ := strconv.ParseInt(value, 10, 64); return v }
func intSetting(settings map[string]string, key string, fallback int) int {
	v, _ := strconv.Atoi(settings[key])
	if v <= 0 {
		return fallback
	}
	return v
}
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
func activeMemberStatus(status string, isMember bool) bool {
	return status == "creator" || status == "administrator" || status == "member" || (status == "restricted" && isMember)
}
func newToken() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}
func mustJSON(value any) string { data, _ := json.Marshal(value); return string(data) }
func (r *Runtime) syncChatAdmins(ctx context.Context, chatID int64) error {
	admins, err := r.tg.GetChatAdministrators(ctx, chatID)
	if err != nil {
		return err
	}
	activeIDs := make([]int64, 0, len(admins))
	for _, admin := range admins {
		user, ok := admin["user"].(map[string]any)
		if !ok || boolValue(user["is_bot"]) {
			continue
		}
		id := telegram.Int64(user["id"])
		activeIDs = append(activeIDs, id)
		label := firstNonEmpty(stringValue(user["username"]), stringValue(user["first_name"]), strconv.FormatInt(id, 10))
		_, _ = r.db.ExecContext(ctx, `INSERT INTO group_bot_admins (chat_id,user_id,label,active,source,telegram_present,backend_authorized) VALUES (?,?,?,1,'telegram',1,0) ON DUPLICATE KEY UPDATE label=IF(source='telegram',VALUES(label),label),telegram_present=1`, chatID, id, label)
	}
	if len(activeIDs) == 0 {
		_, _ = r.db.ExecContext(ctx, "UPDATE group_bot_admins SET telegram_present=0 WHERE chat_id=?", chatID)
		return nil
	}
	arguments := make([]any, 0, len(activeIDs)+1)
	arguments = append(arguments, chatID)
	placeholders := make([]string, len(activeIDs))
	for index, id := range activeIDs {
		placeholders[index] = "?"
		arguments = append(arguments, id)
	}
	_, _ = r.db.ExecContext(ctx, "UPDATE group_bot_admins SET telegram_present=0 WHERE chat_id=? AND user_id NOT IN ("+strings.Join(placeholders, ",")+")", arguments...)
	return nil
}
func boolValue(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case int64:
		return v != 0
	case int:
		return v != 0
	case []byte:
		return truthy(string(v))
	case string:
		return truthy(v)
	default:
		return false
	}
}

func isChatAdmin(ctx context.Context, tg *telegram.Client, chatID, userID int64) bool {
	if userID == groupAnonymousBotID {
		return true
	}
	member, err := tg.GetChatMember(ctx, chatID, userID)
	if err != nil {
		return false
	}
	status := stringValue(member["status"])
	return status == "creator" || status == "administrator"
}
