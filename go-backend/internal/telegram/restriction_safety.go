package telegram

import (
	"encoding/json"
	"fmt"
	"time"
)

func validateRestrictionDeadline(method string, raw []byte, now time.Time, timeout time.Duration) error {
	if method != "restrictChatMember" && method != "banChatMember" {
		return nil
	}
	var payload struct {
		UntilDate *int64 `json:"until_date"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("%w: invalid deadline: %v", ErrUnsafeDeadline, err)
	}
	if payload.UntilDate == nil || *payload.UntilDate == 0 {
		return nil // Explicit permanent restriction, or a full restoration.
	}
	if timeout <= 0 {
		return fmt.Errorf("%w: an HTTP timeout is required", ErrUnsafeDeadline)
	}
	deadline := time.Unix(*payload.UntilDate, 0)
	if deadline.Sub(now) <= 30*time.Second+timeout+time.Second || deadline.Sub(now) > 366*24*time.Hour {
		return ErrUnsafeDeadline
	}
	return nil
}

// A normal member proves a complete restoration only when every permission
// managed by this client was explicitly allowed. A partial grant, temporary
// restriction, or any false permission must not be acknowledged this way.
func restoresAllPermissions(permissions map[string]any) bool {
	required := []string{
		"can_send_messages", "can_send_audios", "can_send_documents", "can_send_photos",
		"can_send_videos", "can_send_video_notes", "can_send_voice_notes", "can_send_polls",
		"can_send_other_messages", "can_add_web_page_previews", "can_change_info",
		"can_invite_users", "can_pin_messages", "can_manage_topics",
	}
	for _, field := range required {
		if permissions[field] != true {
			return false
		}
	}
	for _, value := range permissions {
		if value != true {
			return false
		}
	}
	return true
}
