package api

import (
	"net/http"
	"time"

	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) quizStatus(w http.ResponseWriter, r *http.Request) {
	token, err := s.token(r.Context(), r.URL.Query().Get("token"), true)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	if token.TelegramInitDataHash == "" {
		webutil.Detail(w, http.StatusUnauthorized, "Telegram Mini App authentication is required")
		return
	}
	if !s.requireQuizIdentity(w, r, token) {
		return
	}
	status := token.Status
	if !token.Used && !token.ExpiresAt.After(time.Now().UTC()) && status == "pending" {
		status = "expired"
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"status": status, "approved": status == "approved", "human_verification_completed": token.HumanVerificationCompleted, "channel_join_verified": token.ChannelJoinVerified, "terminal": token.Used || status == "expired", "captcha_verified": token.TurnstileVerified})
}
