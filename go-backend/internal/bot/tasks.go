package bot

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/telegram"
	"telegram-verify/go-backend/internal/verification"
)

var permissionFields = []string{
	"can_send_messages", "can_send_audios", "can_send_documents", "can_send_photos",
	"can_send_videos", "can_send_video_notes", "can_send_voice_notes", "can_send_polls",
	"can_send_other_messages", "can_add_web_page_previews", "can_change_info",
	"can_invite_users", "can_pin_messages", "can_manage_topics",
}

func (r *Runtime) processLeave(ctx context.Context, chat Chat, user User, date int64) error {
	if user.IsBot {
		return nil
	}
	enabled, err := r.groupEnabled(ctx, chat.ID)
	if err != nil || !enabled {
		return err
	}
	if date <= 0 {
		return nil
	}
	key := fmt.Sprintf("leave:%d:%d:%d", chat.ID, user.ID, date)
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("leave", key), 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	ctx = actions.WithEvent(ctx, r.db, key)
	if _, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO member_leave_events (event_key,chat_id,user_id) VALUES (?,?,?)", key, chat.ID, user.ID); err != nil {
		return err
	}
	var status string
	if err := r.db.QueryRowContext(ctx, "SELECT status FROM member_leave_events WHERE event_key=?", key).Scan(&status); err != nil || status == "done" {
		return err
	}
	settings, err := r.groupSettings(ctx, chat.ID)
	if err != nil {
		return err
	}
	if truthy(settings["leave_notice_enabled"]) {
		values := templateValues(user, chat.Title, nil)
		values["nickname"] = values["username"]
		text := render(settings["leave_notice_template"], values)
		if text != "" {
			if _, sendErr := r.send(ctx, chat.ID, text, map[string]any{"parse_mode": "HTML"}); sendErr != nil {
				return sendErr
			}
		}
	}
	if truthy(settings["leave_ban_enabled"]) {
		member, err := r.tg.GetChatMember(ctx, chat.ID, user.ID)
		if err != nil {
			return err
		}
		if stringValue(member["status"]) != "left" {
			_, err = r.db.ExecContext(ctx, "UPDATE member_leave_events SET status='done' WHERE event_key=?", key)
			return err
		}
		minutes, _ := strconv.Atoi(settings["leave_ban_duration_minutes"])
		payload := map[string]any{"chat_id": chat.ID, "user_id": user.ID}
		if minutes > 0 {
			if minutes > 30*24*60 {
				return fmt.Errorf("invalid temporary leave ban duration")
			}
			payload["until_date"] = time.Now().UTC().Add(time.Duration(minutes) * time.Minute).Unix()
		}
		if err := r.call(ctx, "banChatMember", payload); err != nil {
			return err
		}
	}
	_, err = r.db.ExecContext(ctx, "UPDATE member_leave_events SET status='done' WHERE event_key=?", key)
	return err
}

func (r *Runtime) processMessageDeletes(ctx context.Context) error {
	for i := 0; i < 25; i++ {
		var id, chatID, messageID int64
		var attempts int
		var evidence sql.NullString
		err := r.db.InTx(ctx, func(tx *sql.Tx) error {
			if err := tx.QueryRowContext(ctx, `SELECT id,chat_id,message_id,attempts,evidence_event_key FROM bot_message_delete_queue WHERE status='pending' AND delete_at<=UTC_TIMESTAMP() AND (lease_until IS NULL OR lease_until<UTC_TIMESTAMP()) ORDER BY delete_at LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &chatID, &messageID, &attempts, &evidence); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "UPDATE bot_message_delete_queue SET lease_owner=?,lease_until=UTC_TIMESTAMP()+INTERVAL 90 SECOND WHERE id=?", r.queue.owner, id)
			return err
		})
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if evidence.Valid {
			err = r.deleteMessageErr(context.WithValue(ctx, messageGuardKey{}, messageGuard{chatID, messageID, evidence.String}), chatID, messageID)
		} else {
			err = r.tg.DeleteMessage(ctx, chatID, messageID)
		}
		var apiErr *telegram.APIError
		known := errors.As(err, &apiErr)
		if err == nil || errors.Is(err, errStaleMessage) || messageAlreadyDeleted(err) {
			if _, err := r.db.ExecContext(ctx, "DELETE FROM bot_message_delete_queue WHERE id=? AND lease_owner=?", id, r.queue.owner); err != nil {
				return err
			}
			continue
		}
		attempts++
		delay := time.Duration(1<<minInt(attempts, 10)) * time.Second
		if known && apiErr.RetryAfter > 0 {
			delay = apiErr.RetryAfter
		}
		status := "pending"
		if known && apiErr.ErrorCode >= 400 && apiErr.ErrorCode < 500 && apiErr.ErrorCode != 429 {
			status = "failed"
		}
		if _, err := r.db.ExecContext(ctx, "UPDATE bot_message_delete_queue SET status=?,attempts=?,last_error=?,delete_at=UTC_TIMESTAMP()+INTERVAL ? SECOND,lease_owner=NULL,lease_until=NULL WHERE id=? AND lease_owner=?", status, attempts, truncate(err.Error(), 1000), int64(delay.Seconds())+1, id, r.queue.owner); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) processExpiredTokens(ctx context.Context) error {
	// Includes historical superseded requests, manual approvals and expired
	// requests whose Telegram decision or result notification is still failing.
	cleanup, err := r.queryMaps(ctx, `SELECT token FROM quiz_tokens WHERE messages_cleanup_queued=0 AND (used=1 OR expires_at<=UTC_TIMESTAMP()) ORDER BY expires_at LIMIT 100`)
	if err != nil {
		return err
	}
	for _, item := range cleanup {
		if err := verification.QueueMessageCleanup(ctx, r.db, stringValue(item["token"])); err != nil {
			return err
		}
	}
	if err := r.processVerificationCompletions(ctx); err != nil {
		return err
	}
	items, err := r.queryMaps(ctx, "SELECT q.token FROM quiz_tokens q WHERE q.used=0 AND q.expires_at<=UTC_TIMESTAMP() AND (q.retry_at IS NULL OR q.retry_at<=UTC_TIMESTAMP())"+
		" AND NOT EXISTS (SELECT 1 FROM `groups` g WHERE g.chat_id=q.chat_id AND g.enabled=0) ORDER BY q.expires_at LIMIT 100")
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := r.expireToken(ctx, stringValue(item["token"])); err != nil {
			slog.Warn("verification timeout pending retry", "token", item["token"], "error", err)
		}
	}
	return nil
}

func (r *Runtime) expireToken(ctx context.Context, token string) error {
	release, err := verification.LockToken(ctx, r.db, token)
	if err != nil {
		return err
	}
	defer release()
	items, err := r.queryMaps(ctx, "SELECT * FROM quiz_tokens WHERE token=? AND used=0 AND expires_at<=UTC_TIMESTAMP()", token)
	if err != nil || len(items) == 0 {
		return err
	}
	item := items[0]
	chatID, userID := telegram.Int64(item["chat_id"]), telegram.Int64(item["user_id"])
	enabled, err := r.groupEnabled(ctx, chatID)
	if err != nil || !enabled {
		return err
	}
	member, err := r.tg.GetChatMember(ctx, chatID, userID)
	if err != nil {
		// Wait before the next try, as a refused decision does, instead of
		// asking again on every pass.
		if _, saveErr := r.db.ExecContext(ctx, "UPDATE quiz_tokens SET status='retry',last_error=?,retry_at=UTC_TIMESTAMP()+INTERVAL 30 SECOND WHERE token=? AND used=0", err.Error(), token); saveErr != nil {
			return fmt.Errorf("persist timeout retry: %w (lookup: %v)", saveErr, err)
		}
		return err
	}
	// A muted member is in the group by design; the timeout still removes them.
	if stringValue(item["join_method"]) != verification.JoinMethodMute && activeMemberStatus(stringValue(member["status"]), boolValue(member["is_member"])) && stringValue(item["decision"]) != "approve" {
		_, err = r.db.ExecContext(ctx, "UPDATE quiz_tokens SET used=1,status='already_member' WHERE token=?", token)
		if err != nil {
			return err
		}
		return verification.QueueMessageCleanup(ctx, r.db, token)
	}
	decision := firstNonEmpty(stringValue(item["decision"]), "decline")
	settings, err := r.groupSettings(ctx, chatID)
	if err != nil {
		return err
	}
	if err := verification.Decide(verification.WithCompletion(ctx, "timeout", intSetting(settings, "cooldown_minutes", 10)*60), r.db, r.tg, token, decision); err != nil {
		return err
	}
	if decision == "decline" {
		_, err = r.db.ExecContext(ctx, "INSERT IGNORE INTO quiz_logs (verification_token,user_id,chat_id,username,first_name,total,correct,passed) VALUES (?,?,?,?,?,0,0,0)", token, userID, chatID, item["username"], item["first_name"])
		if err != nil {
			return err
		}
	}
	user := User{ID: userID, Username: stringValue(item["username"]), FirstName: stringValue(item["first_name"])}
	return r.log(ctx, "verification", "verification_timeout", chatID, user, map[string]any{"result": decision + "d", "action": decision})
}

func (r *Runtime) initializeVerificationExpiry(ctx context.Context) error {
	return nil
}

func (r *Runtime) processScheduledRestrictions(ctx context.Context) error {
	release, err := r.db.AcquireLock(ctx, "nmverify_scheduled_restrictions", 0)
	if err != nil {
		if errors.Is(err, database.ErrLockUnavailable) {
			return nil
		}
		return err
	}
	defer release()
	rows, err := r.queryMaps(ctx, `SELECT DISTINCT chat_id FROM scheduled_restriction_tasks WHERE chat_id<>0 AND active=1 UNION SELECT chat_id FROM scheduled_restriction_states WHERE COALESCE(active_signature,'')<>'' OR intent_json IS NOT NULL`)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := r.applyScheduledChat(ctx, telegram.Int64(row["chat_id"])); err != nil {
			slog.Warn("scheduled restriction failed", "chat_id", row["chat_id"], "error", err)
		}
	}
	return nil
}

func (r *Runtime) applyScheduledChat(ctx context.Context, chatID int64) error {
	ctx, release, err := r.lockGroupOperation(ctx, chatID)
	if err != nil {
		return err
	}
	defer release()
	if enabled, err := r.groupEnabled(ctx, chatID); err != nil || !enabled {
		return err
	}
	if err := r.recoverScheduledIntent(ctx, chatID); err != nil {
		return err
	}
	tasks, err := r.queryMaps(ctx, "SELECT * FROM scheduled_restriction_tasks WHERE chat_id=? ORDER BY id", chatID)
	if err != nil {
		return err
	}
	active := []map[string]any{}
	now := time.Now().UTC()
	for _, task := range tasks {
		if boolValue(task["active"]) && scheduledActive(task, now) {
			active = append(active, task)
		}
	}
	var signature string
	var merged map[string]any
	if len(active) > 0 {
		merged = fullPermissions(true)
		ids := []string{}
		for _, task := range active {
			ids = append(ids, fmt.Sprintf("%s:%x", stringValue(task["id"]), sha256.Sum256([]byte(mustJSON(map[string]any{"permissions": task["permissions_json"], "start": task["start_time"], "end": task["end_time"], "weekdays": task["weekdays_json"], "offset": task["timezone_offset_minutes"]})))))
			var permissions map[string]any
			_ = json.Unmarshal([]byte(stringValue(task["permissions_json"])), &permissions)
			for _, field := range permissionFields {
				if value, ok := permissions[field]; ok && !boolValue(value) {
					merged[field] = false
				}
			}
		}
		sort.Strings(ids)
		signature = strings.Join(ids, "|")
	}
	var previous string
	var restore, applied sql.NullString
	err = r.db.QueryRowContext(ctx, "SELECT COALESCE(active_signature,''),restore_permissions_json,applied_permissions_json FROM scheduled_restriction_states WHERE chat_id=?", chatID).Scan(&previous, &restore, &applied)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if signature == previous {
		return nil
	}
	previousIDs := scheduledIDs(previous)
	currentIDs := scheduledIDs(signature)
	startedIDs := scheduledDifference(currentIDs, previousIDs)
	endedIDs := scheduledDifference(previousIDs, currentIDs)
	chat, err := r.tg.GetChat(ctx, chatID)
	if err != nil {
		return err
	}
	current, ok := chat["permissions"].(map[string]any)
	if !ok {
		return fmt.Errorf("scheduled restriction requires a permissions snapshot")
	}
	baseline := current
	if previous != "" {
		if !restore.Valid || json.Unmarshal([]byte(restore.String), &baseline) != nil || baseline == nil {
			return fmt.Errorf("scheduled restoration snapshot unavailable")
		}
		var expected map[string]any
		if !applied.Valid || json.Unmarshal([]byte(applied.String), &expected) != nil || expected == nil {
			return fmt.Errorf("scheduled applied permissions unavailable; manual review required")
		}
		for _, field := range permissionFields {
			if boolValue(current[field]) != boolValue(expected[field]) {
				_, _ = r.db.ExecContext(ctx, "UPDATE scheduled_restriction_states SET last_error='permissions changed; restoration paused' WHERE chat_id=?", chatID)
				return fmt.Errorf("group permissions changed; restoration paused")
			}
		}
	}

	if signature != "" {
		for _, field := range permissionFields {
			merged[field] = boolValue(merged[field]) && boolValue(baseline[field])
		}
	} else if previous != "" {
		merged = baseline
	}
	intentID, err := newToken()
	if err != nil {
		return err
	}
	intent := scheduledIntent{ID: intentID, Signature: signature, Before: current, After: merged, Baseline: baseline}
	for _, task := range tasks {
		kind := ""
		id := stringValue(task["id"])
		if startedIDs[id] {
			kind = "trigger_message"
		}
		if endedIDs[id] {
			kind = "release_message"
		}
		if kind != "" {
			if text := scheduledMessage(task, kind); text != "" {
				intent.Notices = append(intent.Notices, scheduledNotice{Key: "schedule:" + intentID + ":" + id + ":" + kind, Text: text})
			}
		}
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO scheduled_restriction_states (chat_id,active_signature,restore_permissions_json,applied_permissions_json,intent_json) VALUES (?,?,?,?,?) ON DUPLICATE KEY UPDATE intent_json=VALUES(intent_json)`, chatID, previous, mustJSON(baseline), mustJSON(current), mustJSON(intent)); err != nil {
		return err
	}
	if err := r.recoverScheduledIntent(ctx, chatID); err != nil {
		return err
	}
	for _, task := range tasks {
		id := stringValue(task["id"])
		if startedIDs[id] {
			_, _ = r.db.ExecContext(ctx, "UPDATE scheduled_restriction_tasks SET last_state='active',last_applied_at=UTC_TIMESTAMP(),last_error=NULL WHERE id=?", task["id"])
		}
		if endedIDs[id] {
			_, _ = r.db.ExecContext(ctx, "UPDATE scheduled_restriction_tasks SET last_state='idle',last_error=NULL WHERE id=?", task["id"])
		}
	}
	return nil
}

func (r *Runtime) syncAdministrators(ctx context.Context) error {
	rows, err := r.db.QueryContext(ctx, "SELECT chat_id FROM `groups` WHERE chat_id<>0 AND enabled=1 ORDER BY chat_id")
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
	for _, id := range ids {
		if err := r.syncChatAdmins(ctx, id); err != nil {
			slog.Warn("group admin sync failed", "chat_id", id, "error", err)
		}
	}
	return rows.Err()
}

func (r *Runtime) finalizeChannelToken(ctx context.Context, token string) error {
	release, err := verification.LockToken(ctx, r.db, token)
	if err != nil {
		return err
	}
	defer release()
	rows, err := r.queryMaps(ctx, `SELECT token,user_id,chat_id,tg_user_chat_id,group_message_id,private_message_id,username,first_name,human_verification_completed,channel_join_verified,used FROM quiz_tokens WHERE token=? AND expires_at>UTC_TIMESTAMP()`, token)
	if err != nil || len(rows) == 0 {
		return err
	}
	item := rows[0]
	if boolValue(item["used"]) || !boolValue(item["human_verification_completed"]) || !boolValue(item["channel_join_verified"]) {
		return nil
	}
	chatID := telegram.Int64(item["chat_id"])
	userID := telegram.Int64(item["user_id"])
	settings, _, _, err := r.store.VersionedSettings(ctx, &chatID)
	if err != nil {
		return err
	}
	if truthy(settings["require_channel_join"]) {
		target := strings.TrimSpace(settings["required_channel_chat_id"])
		if target == "" {
			return fmt.Errorf("required channel is not configured")
		}
		var chat any = target
		if id, parseErr := strconv.ParseInt(target, 10, 64); parseErr == nil {
			chat = id
		}
		member, lookupErr := r.tg.GetChatMember(ctx, chat, userID)
		if lookupErr != nil {
			return lookupErr
		}
		verified := activeMemberStatus(stringValue(member["status"]), boolValue(member["is_member"]))
		if _, err := r.db.ExecContext(ctx, "UPDATE quiz_tokens SET channel_join_verified=? WHERE token=? AND used=0", verified, token); err != nil {
			return err
		}
		if !verified {
			return nil
		}
	}
	if err := verification.Decide(ctx, r.db, r.tg, token, "approve"); err != nil {
		return err
	}
	user := User{ID: userID, Username: stringValue(item["username"]), FirstName: stringValue(item["first_name"])}
	return r.log(ctx, "verification", "all_requirements_completed", chatID, user, map[string]any{"result": "approved", "action": "approve", "details": map[string]any{"token": token, "source": "channel_member_update"}})
}

func (r *Runtime) processVerificationCompletions(ctx context.Context) error {
	items, err := r.queryMaps(ctx, `SELECT c.token FROM verification_completions c JOIN quiz_tokens q ON q.token=c.token WHERE c.status='pending' AND q.used=1 AND q.status IN ('approved','declined') AND (c.retry_at IS NULL OR c.retry_at<=UTC_TIMESTAMP()) ORDER BY c.created_at LIMIT 50`)
	if err != nil {
		return err
	}
	for _, item := range items {
		token := stringValue(item["token"])
		release, lockErr := verification.LockToken(ctx, r.db, token)
		if lockErr != nil {
			continue
		}
		err := verification.Complete(ctx, r.db, r.tg, token)
		release()
		if err != nil {
			slog.Warn("verification completion retry failed", "token", token, "error", err)
		}
	}
	return nil
}

func (r *Runtime) banVerificationFailure(ctx context.Context, chatID, userID int64, cooldownMinutes int) error {
	if cooldownMinutes <= 0 {
		return nil
	}
	if cooldownMinutes > 30*24*60 {
		return fmt.Errorf("invalid verification cooldown")
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO verification_cooldowns (chat_id,user_id,until_at) VALUES (?,?,UTC_TIMESTAMP()+INTERVAL ? MINUTE) ON DUPLICATE KEY UPDATE until_at=VALUES(until_at)`, chatID, userID, cooldownMinutes); err != nil {
		return err
	}
	member, err := r.tg.GetChatMember(ctx, chatID, userID)
	if err != nil {
		return err
	}
	if activeMemberStatus(stringValue(member["status"]), boolValue(member["is_member"])) {
		return nil
	}
	until := time.Now().UTC().Add(time.Duration(cooldownMinutes) * time.Minute)
	return r.tg.BanChatMemberUntil(ctx, chatID, userID, &until, false)
}

func (r *Runtime) deleteVerificationMessages(ctx context.Context, groupChatID, privateChatID, groupMessageID, privateMessageID int64) error {
	var errs []error
	if groupChatID != 0 && groupMessageID > 0 {
		if err := r.deleteVerificationMessageTarget(ctx, groupChatID, groupMessageID, "group"); err != nil {
			errs = append(errs, err)
		}
	}
	if privateChatID != 0 && privateMessageID > 0 {
		if err := r.deleteVerificationMessageTarget(ctx, privateChatID, privateMessageID, "private"); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (r *Runtime) deleteVerificationMessageTarget(ctx context.Context, chatID, messageID int64, scope string) error {
	err := r.tg.DeleteMessage(ctx, chatID, messageID)
	if err == nil {
		_, _ = r.db.ExecContext(ctx, "DELETE FROM bot_message_delete_queue WHERE chat_id=? AND message_id=?", chatID, messageID)
		return nil
	}
	_, queueErr := r.db.ExecContext(ctx, `INSERT INTO bot_message_delete_queue (chat_id,message_id,delete_at,attempts,last_error) VALUES (?,?,UTC_TIMESTAMP(),0,?) ON DUPLICATE KEY UPDATE delete_at=UTC_TIMESTAMP(),attempts=0,last_error=VALUES(last_error)`, chatID, messageID, truncate(err.Error(), 1000))
	slog.Warn("verification message delete failed; queued for retry", "scope", scope, "chat_id", chatID, "message_id", messageID, "error", err, "queue_error", queueErr)
	if queueErr != nil {
		return errors.Join(err, queueErr)
	}
	return err
}

func (r *Runtime) enqueueBotMessage(ctx context.Context, chatID, messageID int64, policy *time.Duration) error {
	enabled, _ := r.store.Setting(ctx, "self_delete_enabled", "0")
	var delay time.Duration
	if truthy(enabled) {
		minutes, _ := r.store.Setting(ctx, "self_delete_minutes", "5")
		value, _ := strconv.Atoi(minutes)
		if value < 1 {
			value = 1
		}
		delay = time.Duration(value) * time.Minute
	} else if policy != nil {
		delay = *policy
	} else {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO bot_message_delete_queue (chat_id,message_id,delete_at,attempts,last_error) VALUES (?,?,?,0,NULL) ON DUPLICATE KEY UPDATE delete_at=VALUES(delete_at),attempts=0,last_error=NULL`, chatID, messageID, time.Now().UTC().Add(delay))
	return err
}
func (r *Runtime) sendTemporary(ctx context.Context, chatID int64, text, buttons string, delay time.Duration) {
	extra := map[string]any{"parse_mode": "HTML"}
	if markup := buttonMarkup(buttons); markup != nil {
		extra["reply_markup"] = markup
	}
	if sent, err := r.send(ctx, chatID, text, extra); err == nil {
		_ = r.enqueueBotMessage(ctx, chatID, telegram.Int64(sent["message_id"]), &delay)
	}
}
func (r *Runtime) chatTitle(ctx context.Context, chatID int64) string {
	var title string
	_ = r.db.QueryRowContext(ctx, "SELECT COALESCE(title,'') FROM `groups` WHERE chat_id=?", chatID).Scan(&title)
	return title
}
func (r *Runtime) deleteMessage(ctx context.Context, chatID, messageID int64) bool {
	return r.deleteMessageErr(ctx, chatID, messageID) == nil
}

// Persist before sending so completed punishment cannot lose its cleanup.
func (r *Runtime) deleteModeratedMessage(ctx context.Context, chatID, messageID int64) (bool, error) {
	if err := r.checkMessageCurrent(ctx); err != nil {
		return false, err
	}
	r.forgetContext(chatID, messageID)
	var evidence any
	if guard, ok := ctx.Value(messageGuardKey{}).(messageGuard); ok {
		evidence = guard.EventKey
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO bot_message_delete_queue (chat_id,message_id,delete_at,evidence_event_key) VALUES (?,?,UTC_TIMESTAMP(),?) ON DUPLICATE KEY UPDATE evidence_event_key=VALUES(evidence_event_key),delete_at=LEAST(delete_at,VALUES(delete_at))`, chatID, messageID, evidence); err != nil {
		return false, err
	}
	if err := r.deleteMessageErr(ctx, chatID, messageID); err != nil {
		return false, nil // The deletion worker owns retries and permanent failures.
	}
	_, err := r.db.ExecContext(ctx, "DELETE FROM bot_message_delete_queue WHERE chat_id=? AND message_id=? AND evidence_event_key<=>?", chatID, messageID, evidence)
	return true, err
}
func (r *Runtime) deleteMessageErr(ctx context.Context, chatID, messageID int64) error {
	ctx, release, err := r.lockGroupOperation(ctx, chatID)
	if err != nil {
		return err
	}
	defer release()
	if enabled, err := r.groupEnabled(ctx, chatID); err != nil {
		return err
	} else if !enabled {
		return errStaleMessage
	}
	if err := r.checkMessageCurrent(ctx); err != nil {
		return err
	}
	return r.tg.DeleteMessage(ctx, chatID, messageID)
}
func (r *Runtime) applyContentAction(ctx context.Context, chatID, userID int64, action string, minutes int, reason string) (count int, err error) {
	ctx, release, err := r.lockMemberOperation(ctx, chatID, userID)
	if err != nil {
		return 0, err
	}
	defer release()
	if enabled, err := r.groupEnabled(ctx, chatID); err != nil {
		return 0, err
	} else if !enabled {
		return 0, errStaleMessage
	}
	defer func() {
		if action == "" || action == "none" {
			return
		}
		if err == nil {
			err = r.recordPenalty(ctx, chatID, userID, action, reason)
		}
		result := "success"
		if err != nil {
			result = "failed"
		}
		logErr := r.logValues(ctx, "moderation", "content_action", chatID, &User{ID: userID}, map[string]any{"target_user_id": userID, "action": action, "result": result, "reason": reason})
		if err == nil {
			err = logErr
		}
	}()
	if err := r.checkMessageCurrent(ctx); err != nil {
		return 0, err
	}
	if action != "" && action != "none" && !r.mayPunish(ctx, chatID, userID) {
		return 0, fmt.Errorf("target permissions unknown or protected")
	}
	if action == "temp_mute" && (minutes < 1 || minutes > 30*24*60) {
		return 0, fmt.Errorf("temporary mute must be between 60 seconds and 30 days")
	}
	switch action {
	case "warn":
		return r.addWarning(ctx, chatID, userID, reason)
	case "temp_mute":
		return 0, r.restrict(ctx, chatID, userID, untilTime(minutes*60))
	case "perm_mute":
		return 0, r.restrict(ctx, chatID, userID, nil)
	case "kick":
		if err := r.tg.BanChatMember(ctx, chatID, userID, false); err != nil {
			return 0, err
		}
		return 0, r.tg.UnbanChatMember(ctx, chatID, userID)
	case "ban":
		return 0, r.tg.BanChatMember(ctx, chatID, userID, false)
	case "ban_delete_all":
		err := r.deleteUserMessages(ctx, chatID, userID)
		if err == nil {
			err = r.tg.BanChatMember(ctx, chatID, userID, true)
		}
		return 0, err
	}
	return 0, nil
}
func intValue(value any, fallback int) int {
	switch v := value.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		parsed, err := strconv.Atoi(v)
		if err == nil {
			return parsed
		}
	}
	return fallback
}
func bundleRule(items []map[string]any, typeKey string) map[string]any {
	for _, item := range items {
		if stringValue(item["type_key"]) == typeKey {
			return item
		}
	}
	return nil
}
func fullPermissions(allowed bool) map[string]any {
	result := map[string]any{}
	for _, field := range permissionFields {
		result[field] = allowed
	}
	return result
}
func scheduledIDs(signature string) map[string]bool {
	result := map[string]bool{}
	for _, id := range strings.Split(signature, "|") {
		id, _, _ = strings.Cut(id, ":")
		if id = strings.TrimSpace(id); id != "" {
			result[id] = true
		}
	}
	return result
}
func scheduledDifference(left, right map[string]bool) map[string]bool {
	result := map[string]bool{}
	for id := range left {
		if !right[id] {
			result[id] = true
		}
	}
	return result
}
func scheduledMessage(task map[string]any, field string) string {
	template := strings.TrimSpace(stringValue(task[field]))
	if template == "" {
		return ""
	}
	return render(template, map[string]string{
		"task_name":  html.EscapeString(stringValue(task["name"])),
		"start_time": html.EscapeString(stringValue(task["start_time"])),
		"end_time":   html.EscapeString(stringValue(task["end_time"])),
	})
}
func scheduledActive(task map[string]any, now time.Time) bool {
	offset := intValue(task["timezone_offset_minutes"], 480)
	local := now.Add(time.Duration(offset) * time.Minute)
	weekdays := map[int]bool{}
	var days []int
	if json.Unmarshal([]byte(stringValue(task["weekdays_json"])), &days) != nil || len(days) == 0 {
		days = []int{1, 2, 3, 4, 5, 6, 7}
	}
	for _, day := range days {
		weekdays[day] = true
	}
	start := minutesOfDay(stringValue(task["start_time"]))
	end := minutesOfDay(stringValue(task["end_time"]))
	current := local.Hour()*60 + local.Minute()
	weekday := int(local.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	if start == end {
		return weekdays[weekday]
	}
	if start < end {
		return weekdays[weekday] && current >= start && current < end
	}
	if current >= start {
		return weekdays[weekday]
	}
	previous := weekday - 1
	if previous == 0 {
		previous = 7
	}
	return weekdays[previous] && current < end
}
func minutesOfDay(value string) int {
	parts := strings.Split(value, ":")
	if len(parts) != 2 {
		return 0
	}
	hour, _ := strconv.Atoi(parts[0])
	minute, _ := strconv.Atoi(parts[1])
	return hour*60 + minute
}

var _ = fmt.Sprintf
