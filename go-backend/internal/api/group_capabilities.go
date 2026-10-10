package api

import (
	"net/http"
	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) groupCapabilities(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, id) {
		return
	}
	if id == 0 {
		webutil.JSON(w, 200, map[string]any{"available": false})
		return
	}
	me, err := s.telegram.GetMe(r.Context())
	if err != nil {
		webutil.Detail(w, 502, "无法查询 Bot 身份")
		return
	}
	chat, err := s.telegram.GetChat(r.Context(), id)
	if err != nil {
		webutil.Detail(w, 502, "无法查询群信息")
		return
	}
	member, err := s.telegram.GetChatMember(r.Context(), id, telegramInt(me["id"]))
	if err != nil {
		webutil.Detail(w, 502, "无法确认 Bot 群权限")
		return
	}
	status := stringValue(member["status"])
	webutil.JSON(w, 200, map[string]any{"available": true, "type": chat["type"], "is_forum": chat["is_forum"] == true, "status": status, "can_delete_messages": status == "creator" || member["can_delete_messages"] == true, "can_restrict_members": status == "creator" || member["can_restrict_members"] == true, "can_invite_users": status == "creator" || member["can_invite_users"] == true, "can_manage_topics": status == "creator" || member["can_manage_topics"] == true})
}
