package bot

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/matching"
	"time"
)

func (r *Runtime) noteJoined(ctx context.Context, chatID, userID, date int64) error {
	if date <= 0 {
		date = time.Now().Unix()
	}
	_, err := r.db.ExecContext(ctx, "INSERT INTO member_observation (chat_id,user_id,joined_at) VALUES (?,?,FROM_UNIXTIME(?)) ON DUPLICATE KEY UPDATE joined_at=GREATEST(joined_at,VALUES(joined_at))", chatID, userID, date)
	return err
}

func (r *Runtime) observeJoinRequest(ctx context.Context, event *ChatJoinRequest, settings map[string]string) error {
	if !truthy(settings["raid_alert_enabled"]) {
		return nil
	}
	date := event.Date
	if date <= 0 {
		date = time.Now().Unix()
	}
	if _, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO safety_join_events (event_key,chat_id,user_id,created_at) VALUES (?,?,?,FROM_UNIXTIME(?))", actions.Event(ctx), event.Chat.ID, event.From.ID, date); err != nil {
		return err
	}
	var count int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM safety_join_events WHERE chat_id=? AND created_at>=UTC_TIMESTAMP()-INTERVAL ? SECOND", event.Chat.ID, intSetting(settings, "raid_window_seconds", 60)).Scan(&count); err != nil {
		return err
	}
	if count < intSetting(settings, "raid_threshold", 20) {
		return nil
	}
	key := fmt.Sprintf("raid:%d:%d", event.Chat.ID, time.Now().Unix()/60)
	return r.createSafetyReview(ctx, key, event.Chat.ID, 0, 0, "raid", fmt.Sprintf("最近 %d 秒收到 %d 个入群申请", intSetting(settings, "raid_window_seconds", 60), count), "")
}

func (r *Runtime) createSafetyReview(ctx context.Context, key string, chatID, userID, messageID int64, source, evidence, version string) error {
	if _, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO moderation_reviews (event_key,chat_id,user_id,message_id,source,evidence,result_json,evidence_version) VALUES (?,?,?,?,?,?,'{}',?)", key, chatID, userID, messageID, source, truncate(evidence, 16000), version); err != nil {
		return err
	}
	var id int64
	if err := r.db.QueryRowContext(ctx, "SELECT id FROM moderation_reviews WHERE event_key=?", key).Scan(&id); err != nil {
		return err
	}
	return r.notifyReviewAdmins(ctx, id, chatID, "群安全观察", evidence)
}

func (r *Runtime) observeContent(ctx context.Context, message *Message) (bool, error) {
	if message.From == nil || message.From.IsBot {
		return false, nil
	}
	settings, err := r.store.GroupSettings(ctx, message.Chat.ID)
	if err != nil {
		return false, err
	}
	if !truthy(settings["observation_enabled"]) && !truthy(settings["duplicate_ad_enabled"]) {
		return false, nil
	}
	settings, _, _, err = r.store.VersionedSettings(ctx, &message.Chat.ID)
	if err != nil {
		return false, err
	}
	if !truthy(settings["observation_enabled"]) && !truthy(settings["duplicate_ad_enabled"]) {
		return false, nil
	}
	if !r.mayPunish(ctx, message.Chat.ID, message.From.ID) {
		return false, nil
	}
	fingerprint := contentFingerprint(message)
	if _, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO safety_message_events (event_key,chat_id,user_id,message_id,fingerprint) VALUES (?,?,?,?,?)", actions.Event(ctx), message.Chat.ID, message.From.ID, message.MessageID, fingerprint); err != nil {
		return false, err
	}
	link := strings.Contains(strings.ToLower(message.Content()), "http://") || strings.Contains(strings.ToLower(message.Content()), "https://") || strings.Contains(strings.ToLower(message.Content()), "t.me/")
	for _, entity := range append(append([]Entity{}, message.Entities...), message.CaptionEntities...) {
		link = link || entity.Type == "url" || entity.Type == "text_link"
	}
	reason, action := "", "observe"
	muteMinutes := intSetting(settings, "observation_mute_minutes", 10)
	if truthy(settings["observation_enabled"]) {
		var newMember bool
		err := r.db.QueryRowContext(ctx, "SELECT joined_at>=UTC_TIMESTAMP()-INTERVAL ? MINUTE FROM member_observation WHERE chat_id=? AND user_id=?", intSetting(settings, "observation_minutes", 10), message.Chat.ID, message.From.ID).Scan(&newMember)
		if err != nil && err != sql.ErrNoRows {
			return false, err
		}
		if newMember {
			var count int
			if err := r.db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT message_id) FROM safety_message_events WHERE chat_id=? AND user_id=? AND created_at>=UTC_TIMESTAMP()-INTERVAL 60 SECOND", message.Chat.ID, message.From.ID).Scan(&count); err != nil {
				return false, err
			}
			if link && truthy(settings["observation_link_enabled"]) || count > intSetting(settings, "observation_rate_per_minute", 5) {
				reason = "新成员观察期链接或发言频率命中"
				action = firstNonEmpty(settings["observation_action"], "observe")
			}
		}
	}
	if truthy(settings["duplicate_ad_enabled"]) && link {
		var count int
		if err := r.db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT message_id) FROM safety_message_events WHERE chat_id=? AND fingerprint=? AND created_at>=UTC_TIMESTAMP()-INTERVAL 10 MINUTE", message.Chat.ID, fingerprint).Scan(&count); err != nil {
			return false, err
		}
		if count >= intSetting(settings, "duplicate_ad_threshold", 3) {
			if reason != "" {
				reason += "；"
			}
			reason += "十分钟内重复链接内容达到门槛"
			action, muteMinutes = mergeSafetyAction(action, muteMinutes, firstNonEmpty(settings["duplicate_ad_action"], "observe"), intSetting(settings, "duplicate_ad_mute_minutes", 10))
		}
	}
	if reason == "" {
		return false, nil
	}
	key := fmt.Sprintf("observation:%d:%d:%s", message.Chat.ID, message.MessageID, fingerprint[:16])
	if err := r.createSafetyReview(ctx, key, message.Chat.ID, message.From.ID, message.MessageID, "observation", reason+"\n"+message.Content(), messageEventKey(message)); err != nil {
		return false, err
	}
	if action == "observe" {
		return false, nil
	}
	fresh, _, _, err := r.store.VersionedSettings(ctx, &message.Chat.ID)
	if err != nil {
		return false, err
	}
	if mustJSON(fresh) != mustJSON(settings) {
		return false, nil
	}
	_, err = r.applyContentAction(ctx, message.Chat.ID, message.From.ID, action, muteMinutes, reason)
	return true, err
}

func contentFingerprint(message *Message) string {
	urls := []string{}
	for _, entity := range append(append([]Entity{}, message.Entities...), message.CaptionEntities...) {
		if entity.Type == "text_link" && entity.URL != "" {
			urls = append(urls, strings.TrimSpace(entity.URL))
		}
	}
	sort.Strings(urls)
	raw, _ := json.Marshal([]any{matching.Normalize(message.Content()), urls})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func mergeSafetyAction(current string, minutes int, next string, nextMinutes int) (string, int) {
	rank := map[string]int{"observe": 0, "warn": 1, "temp_mute": 2, "perm_mute": 3, "kick": 4, "ban": 5}
	if rank[next] > rank[current] {
		return next, nextMinutes
	}
	if next == current && nextMinutes > minutes {
		return current, nextMinutes
	}
	return current, minutes
}
