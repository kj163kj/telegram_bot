package api

import (
	"net/http"
	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) getProtection(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	if _, err := s.store.DB().ExecContext(r.Context(), "INSERT IGNORE INTO group_protection (chat_id) VALUES (?)", chatID); err != nil {
		internalError(w, err)
		return
	}
	item, err := s.store.QueryMap(r.Context(), "SELECT *,COALESCE(until_at>UTC_TIMESTAMP(),0) AS active FROM group_protection WHERE chat_id=?", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, 200, item)
}

func (s *Server) setProtection(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	if chatID == 0 {
		webutil.Detail(w, 400, "请选择实际群组")
		return
	}
	var p struct {
		Active  bool `json:"active"`
		Minutes int  `json:"minutes"`
	}
	if !decode(w, r, &p) {
		return
	}
	if p.Minutes == 0 {
		p.Minutes = 10
	}
	if p.Minutes < 1 || p.Minutes > 1440 {
		webutil.Detail(w, 400, "保护时长必须为 1-1440 分钟")
		return
	}
	if p.Active {
		settings, _, _, err := s.store.VersionedSettings(r.Context(), &chatID)
		if err != nil {
			internalError(w, err)
			return
		}
		var count int
		if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM questions WHERE chat_id=? AND active=1", chatID).Scan(&count); err != nil {
			internalError(w, err)
			return
		}
		if count == 0 {
			if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM questions WHERE chat_id=0 AND active=1").Scan(&count); err != nil {
				internalError(w, err)
				return
			}
		}
		if count < intAny(settings["quiz_count"], 10) {
			webutil.Detail(w, 400, "题库数量不足，无法启用答题保护")
			return
		}
	}
	query := "UPDATE group_protection SET until_at=NULL,actor_id=? WHERE chat_id=?"
	args := []any{currentAdmin(r).ID, chatID}
	if p.Active {
		query = "UPDATE group_protection SET until_at=UTC_TIMESTAMP()+INTERVAL ? MINUTE,actor_id=? WHERE chat_id=?"
		args = []any{p.Minutes, currentAdmin(r).ID, chatID}
	}
	if _, err := s.rowExec(r, "group_protection", "chat_id", chatID, query, args...); err != nil {
		configurationError(w, err)
		return
	}
	s.getProtection(w, r)
}
