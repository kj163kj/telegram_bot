package api

import (
	"net/http"
	"strings"

	"telegram-verify/go-backend/internal/telegram"
	webutil "telegram-verify/go-backend/internal/web"
)

// Telegram owns the relationship. Read linked_chat_id on every request
// so a change in the client never needs a second binding in our database.
func (s *Server) getDiscussion(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, id) {
		return
	}
	var exists bool
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM `groups` WHERE chat_id=?)", id).Scan(&exists); err != nil {
		internalError(w, err)
		return
	}
	if id >= 0 || !exists {
		webutil.Detail(w, 404, "请先选择已管理的超级群")
		return
	}
	group, err := s.telegram.GetChat(r.Context(), id)
	if err != nil {
		webutil.Detail(w, 502, "无法读取群组，请检查 Bot 权限")
		return
	}
	if group["type"] != "supergroup" {
		webutil.Detail(w, 400, "只有超级群可以作为频道评论区，请先在 Telegram 中升级群组")
		return
	}
	channelID := telegram.Int64(group["linked_chat_id"])
	values, _, _, err := s.store.VersionedSettings(r.Context(), &id)
	if err != nil {
		internalError(w, err)
		return
	}
	required := truthy(values["require_channel_join"])
	result := map[string]any{"channel_id": channelID, "require_channel_join": required}
	if required {
		target := strings.TrimSpace(values["required_channel_chat_id"])
		result["required_channel_chat_id"] = target
		if channelID != 0 {
			// Omit the comparison when Telegram cannot resolve a username.
			if numeric, ok := channelTarget(target).(int64); ok {
				result["verification_matches"] = numeric == channelID
			} else if chat, err := s.telegram.GetChat(r.Context(), target); err == nil {
				result["verification_matches"] = telegram.Int64(chat["id"]) == channelID
			}
		}
	}
	if channelID != 0 {
		if channel, err := s.telegram.GetChat(r.Context(), channelID); err == nil {
			result["title"] = channel["title"]
			result["username"] = channel["username"]
		}
	}
	webutil.JSON(w, 200, result)
}
