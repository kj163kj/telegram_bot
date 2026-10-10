package api

import (
	"net/http"
	"time"

	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) requireQuizIdentity(w http.ResponseWriter, r *http.Request, token *quizToken) bool {
	user, _, err := s.validateInitData(r.Context(), r.Header.Get("X-Telegram-Init-Data"), 24*time.Hour)
	if err != nil {
		webutil.Detail(w, http.StatusUnauthorized, "Telegram Mini App authentication is required")
		return false
	}
	if telegramInt(user["id"]) != token.UserID {
		webutil.Detail(w, http.StatusForbidden, "This verification belongs to another user")
		return false
	}
	return true
}
