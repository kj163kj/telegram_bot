package bot

import (
	"context"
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

	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/telegram"
)

var permissionFields = []string{
	"can_send_messages", "can_send_audios", "can_send_documents", "can_send_photos",
	"can_send_videos", "can_send_video_notes", "can_send_voice_notes", "can_send_polls",
	"can_send_other_messages", "can_add_web_page_previews", "can_change_info",
	"can_invite_users", "can_pin_messages", "can_manage_topics",
}

func (r *Runtime) processLeave(ctx context.Context, chat Chat, user User) error {
	if user.IsBot {
		return nil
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
			if sent, sendErr := r.send(ctx, chat.ID, text, map[string]any{"parse_mode": "HTML"}); sendErr == nil {
				_ = r.enqueueBotMessage(ctx, chat.ID, telegram.Int64(sent["message_id"]), nil)
			}
		}
	}
	if truthy(settings["leave_ban_enabled"]) {
		minutes, _ := strconv.Atoi(settings["leave_ban_duration_minutes"])
		payload := map[string]any{"chat_id": chat.ID, "user_id": user.ID}
		if minutes > 0 {
			payload["until_date"] = time.Now().UTC().Add(time.Duration(minutes) * time.Minute).Unix()
		}
		return r.call(ctx, "banChatMember", payload)
	}
	return nil
}

func (r *Runtime) processMessageDeletes(ctx context.Context) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,chat_id,message_id,attempts FROM bot_message_delete_queue WHERE delete_at<=UTC_TIMESTAMP() ORDER BY delete_at LIMIT 100 FOR UPDATE SKIP LOCKED`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	type item struct {
		id, chatID, messageID int64
		attempts              int
	}
	items := []item{}
	for rows.Next() {
		var value item
		if err := rows.Scan(&value.id, &value.chatID, &value.messageID, &value.attempts); err == nil {
			items = append(items, value)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		_ = tx.Rollback()
		return err
	}
	if err := rows.Close(); err != nil {
		_ = tx.Rollback()
		return err
	}
	for _, value := range items {
		if _, err := tx.ExecContext(ctx, "UPDATE bot_message_delete_queue SET delete_at=UTC_TIMESTAMP()+INTERVAL 30 SECOND WHERE id=?", value.id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, value := range items {
		err := r.tg.DeleteMessage(ctx, value.chatID, value.messageID)
		if err == nil {
			_, _ = r.db.ExecContext(ctx, "DELETE FROM bot_message_delete_queue WHERE id=?", value.id)
			continue
		}
		attempts := value.attempts + 1
		if attempts >= 3 {
			_, _ = r.db.ExecContext(ctx, "DELETE FROM bot_message_delete_queue WHERE id=?", value.id)
		} else {
			_, _ = r.db.ExecContext(ctx, "UPDATE bot_message_delete_queue SET attempts=?,last_error=?,delete_at=UTC_TIMESTAMP()+INTERVAL 30 SECOND WHERE id=?", attempts, truncate(err.Error(), 1000), value.id)
		}
	}
	return nil
}

func (r *Runtime) processExpiredTokens(ctx context.Context) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT token,user_id,chat_id,tg_user_chat_id,group_message_id,private_message_id,username,first_name FROM quiz_tokens WHERE used=0 AND expires_at<=UTC_TIMESTAMP() ORDER BY expires_at LIMIT 100 FOR UPDATE SKIP LOCKED")
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	items := []map[string]any{}
	cols, _ := rows.Columns()
	for rows.Next() {
		values := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range values {
			ptr[i] = &values[i]
		}
		if rows.Scan(ptr...) == nil {
			item := map[string]any{}
			for i, k := range cols {
				if b, ok := values[i].([]byte); ok {
					item[k] = string(b)
				} else {
					item[k] = values[i]
				}
			}
			items = append(items, item)
		}
	}
	_ = rows.Close()
	for _, item := range items {
		_, _ = tx.ExecContext(ctx, "UPDATE quiz_tokens SET used=1 WHERE token=? AND used=0", item["token"])
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, item := range items {
		chatID := telegram.Int64(item["chat_id"])
		userID := telegram.Int64(item["user_id"])
		privateChatID := firstNonZero(telegram.Int64(item["tg_user_chat_id"]), userID)
		user := User{ID: userID, Username: stringValue(item["username"]), FirstName: stringValue(item["first_name"])}
		settings, _ := r.groupSettings(ctx, chatID)
		groupTitle := r.chatTitle(ctx, chatID)
		cooldownMinutes := intSetting(settings, "cooldown_minutes", 10)
		if cooldownMinutes < 0 {
			cooldownMinutes = 0
		}
		deleteErr := r.deleteVerificationMessages(ctx, chatID, privateChatID, telegram.Int64(item["group_message_id"]), telegram.Int64(item["private_message_id"]))
		declineErr := r.resolveJoin(ctx, chatID, userID, "decline")
		banErr := r.banVerificationFailure(ctx, chatID, userID, cooldownMinutes)
		if deleteErr != nil || declineErr != nil || banErr != nil {
			slog.Error("expired verification cleanup failed", "token", item["token"], "chat_id", chatID, "user_id", userID, "delete_error", deleteErr, "decline_error", declineErr, "ban_error", banErr)
		}
		_, _ = r.db.ExecContext(ctx, "INSERT INTO quiz_logs (user_id,chat_id,username,first_name,total,correct,passed) VALUES (?,?,?,?,0,0,0)", userID, chatID, item["username"], item["first_name"])
		if truthy(settings["verification_timeout_group_enabled"]) {
			r.sendTemporary(ctx, chatID, render(settings["verification_timeout_group_message"], templateValues(user, groupTitle, nil)), settings["verification_timeout_group_buttons"], 30*time.Second)
		}
		target := firstNonZero(telegram.Int64(item["tg_user_chat_id"]), userID)
		if truthy(settings["verification_timeout_private_enabled"]) {
			r.sendTemporary(ctx, target, render(settings["verification_timeout_private_message"], templateValues(user, groupTitle, nil)), settings["verification_timeout_private_buttons"], 30*time.Second)
		}
		_ = r.log(ctx, "verification", "verification_timeout", chatID, user, map[string]any{"result": "failed", "action": "decline", "details": map[string]any{"token": item["token"]}})
	}
	return nil
}

func (r *Runtime) initializeVerificationExpiry(ctx context.Context) error {
	result, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO settings (`key`,value) VALUES ('verification_expiry_worker_initialized','1')")
	if err != nil {
		return err
	}
	changed, _ := result.RowsAffected()
	if changed == 1 {
		_, err = r.db.ExecContext(ctx, "UPDATE quiz_tokens SET used=1 WHERE used=0 AND expires_at<=UTC_TIMESTAMP()")
	}
	return err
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
	rows, err := r.queryMaps(ctx, `SELECT DISTINCT chat_id FROM scheduled_restriction_tasks WHERE chat_id<>0 AND active=1 UNION SELECT chat_id FROM scheduled_restriction_states WHERE COALESCE(active_signature,'')<>''`)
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
			ids = append(ids, stringValue(task["id"]))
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
	var restore sql.NullString
	_ = r.db.QueryRowContext(ctx, "SELECT COALESCE(active_signature,''),restore_permissions_json FROM scheduled_restriction_states WHERE chat_id=?", chatID).Scan(&previous, &restore)
	if signature == previous {
		return nil
	}
	previousIDs := scheduledIDs(previous)
	currentIDs := scheduledIDs(signature)
	startedIDs := scheduledDifference(currentIDs, previousIDs)
	endedIDs := scheduledDifference(previousIDs, currentIDs)

	if signature != "" {
		restoreJSON := ""
		if previous == "" {
			if chat, err := r.tg.GetChat(ctx, chatID); err == nil {
				restoreJSON = mustJSON(chat["permissions"])
			}
		}
		if err := r.tg.SetChatPermissions(ctx, chatID, merged, nil); err != nil {
			return err
		}
		_, err = r.db.ExecContext(ctx, `INSERT INTO scheduled_restriction_states (chat_id,active_signature,restore_permissions_json,last_error) VALUES (?,?,?,NULL) ON DUPLICATE KEY UPDATE active_signature=VALUES(active_signature),restore_permissions_json=COALESCE(restore_permissions_json,VALUES(restore_permissions_json)),last_error=NULL`, chatID, signature, nullString(restoreJSON))
		if err != nil {
			return err
		}
	} else if previous != "" {
		permissions := fullPermissions(true)
		if restore.Valid && restore.String != "" {
			_ = json.Unmarshal([]byte(restore.String), &permissions)
		}
		if err := r.tg.SetChatPermissions(ctx, chatID, permissions, nil); err != nil {
			return err
		}
		_, _ = r.db.ExecContext(ctx, "DELETE FROM scheduled_restriction_states WHERE chat_id=?", chatID)
	}
	for _, task := range tasks {
		id := stringValue(task["id"])
		if startedIDs[id] {
			_, _ = r.db.ExecContext(ctx, "UPDATE scheduled_restriction_tasks SET last_state='active',last_applied_at=UTC_TIMESTAMP(),last_error=NULL WHERE id=?", task["id"])
			if text := scheduledMessage(task, "trigger_message"); text != "" {
				_, _ = r.send(ctx, chatID, text, map[string]any{"parse_mode": "HTML"})
			}
		}
		if endedIDs[id] {
			_, _ = r.db.ExecContext(ctx, "UPDATE scheduled_restriction_tasks SET last_state='idle',last_error=NULL WHERE id=?", task["id"])
			if text := scheduledMessage(task, "release_message"); text != "" {
				_, _ = r.send(ctx, chatID, text, map[string]any{"parse_mode": "HTML"})
			}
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
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("quiz", token), 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	rows, err := r.queryMaps(ctx, `SELECT token,user_id,chat_id,tg_user_chat_id,group_message_id,private_message_id,username,first_name,human_verification_completed,channel_join_verified,used FROM quiz_tokens WHERE token=?`, token)
	if err != nil || len(rows) == 0 {
		return err
	}
	item := rows[0]
	if boolValue(item["used"]) || !boolValue(item["human_verification_completed"]) || !boolValue(item["channel_join_verified"]) {
		return nil
	}
	chatID := telegram.Int64(item["chat_id"])
	userID := telegram.Int64(item["user_id"])
	if err := r.resolveJoin(ctx, chatID, userID, "approve"); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, "UPDATE quiz_tokens SET used=1 WHERE token=? AND used=0", token)
	if err != nil {
		return err
	}
	changed, _ := result.RowsAffected()
	if changed == 0 {
		return nil
	}
	privateID := firstNonZero(telegram.Int64(item["tg_user_chat_id"]), userID)
	r.deleteVerificationMessages(ctx, chatID, privateID, telegram.Int64(item["group_message_id"]), telegram.Int64(item["private_message_id"]))
	user := User{ID: userID, Username: stringValue(item["username"]), FirstName: stringValue(item["first_name"])}
	settings, _ := r.groupSettings(ctx, chatID)
	groupTitle := r.chatTitle(ctx, chatID)
	if truthy(settings["verification_success_group_enabled"]) {
		r.sendTemporary(ctx, chatID, render(settings["verification_success_group_message"], templateValues(user, groupTitle, nil)), settings["verification_success_group_buttons"], 30*time.Second)
	}
	if truthy(settings["verification_success_private_enabled"]) {
		r.sendTemporary(ctx, privateID, render(settings["verification_success_private_message"], templateValues(user, groupTitle, nil)), settings["verification_success_private_buttons"], 30*time.Second)
	}
	return r.log(ctx, "verification", "all_requirements_completed", chatID, user, map[string]any{"result": "approved", "action": "approve", "details": map[string]any{"token": token, "source": "channel_member_update"}})
}

func (r *Runtime) banVerificationFailure(ctx context.Context, chatID, userID int64, cooldownMinutes int) error {
	if cooldownMinutes <= 0 {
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
	return r.tg.DeleteMessage(ctx, chatID, messageID) == nil
}
func (r *Runtime) deleteMessageErr(ctx context.Context, chatID, messageID int64) error {
	return r.tg.DeleteMessage(ctx, chatID, messageID)
}
func (r *Runtime) applyContentAction(ctx context.Context, chatID, userID int64, action string, minutes int, reason string) (int, error) {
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
		_, err := r.deleteUserMessages(ctx, chatID, userID, map[string]string{"dban_delete_mode": "all"})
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
