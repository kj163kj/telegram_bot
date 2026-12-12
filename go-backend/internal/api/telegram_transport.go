package api

import (
	"net/http"

	webutil "telegram-verify/go-backend/internal/web"
)

// telegramTransport reports which Bot API server the bot uses and how its
// local server is doing, for the 本地 Bot API settings page.
func (s *Server) telegramTransport(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	state, err := s.store.QueryMap(r.Context(), "SELECT transport,cloud_logged_out_at,local_started_at,switched_at,COALESCE(last_error,'') AS last_error FROM telegram_transport_state WHERE id=1")
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, state)
}
