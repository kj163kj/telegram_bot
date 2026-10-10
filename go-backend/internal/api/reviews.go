package api

import (
	"database/sql"
	"github.com/go-chi/chi/v5"
	"net/http"
	"strings"
	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) reviewRoutes(r chi.Router) {
	r.Get("/reviews", s.listReviews)
	r.Post("/reviews/{reviewID}/resolve", s.resolveReview)
}
func (s *Server) listReviews(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "" {
		status = "pending"
	}
	if status != "pending" && status != "in_progress" && status != "resolved" && status != "rejected" {
		webutil.Detail(w, 400, "invalid status")
		return
	}
	chatID := queryInt64(r, "chat_id", 0)
	scope, args, err := s.scopeForAdmin(r.Context(), currentAdmin(r), chatID, "chat_id")
	if err != nil {
		writeAPIError(w, err)
		return
	}
	items, err := s.store.QueryMaps(r.Context(), "SELECT * FROM moderation_reviews WHERE status=?"+scope+" ORDER BY created_at DESC LIMIT 100", append([]any{status}, args...)...)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, 200, map[string]any{"items": items})
}
func (s *Server) resolveReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "reviewID")
	if !ok {
		return
	}
	var p struct {
		Status     string `json:"status"`
		Resolution string `json:"resolution"`
	}
	if !decode(w, r, &p) {
		return
	}
	if p.Status != "resolved" && p.Status != "rejected" {
		webutil.Detail(w, 400, "invalid resolution status")
		return
	}
	if len(p.Resolution) > 4096 {
		webutil.Detail(w, 400, "resolution too long")
		return
	}
	var chatID int64
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT chat_id FROM moderation_reviews WHERE id=?", id).Scan(&chatID); err != nil {
		if err == sql.ErrNoRows {
			webutil.Detail(w, 404, "review not found")
		} else {
			internalError(w, err)
		}
		return
	}
	if !s.requireChat(w, r, chatID) {
		return
	}
	result, err := s.store.DB().ExecContext(r.Context(), "UPDATE moderation_reviews SET status=?,assigned_to=?,resolution=? WHERE id=? AND status IN ('pending','in_progress')", p.Status, currentAdmin(r).ID, p.Resolution, id)
	if err != nil {
		internalError(w, err)
		return
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		webutil.Detail(w, http.StatusConflict, "review already resolved or missing")
		return
	}
	var row map[string]any
	row, err = s.store.QueryMap(r.Context(), "SELECT * FROM moderation_reviews WHERE id=?", id)
	if err != nil && err != sql.ErrNoRows {
		internalError(w, err)
		return
	}
	webutil.JSON(w, 200, map[string]any{"success": true, "review": row})
}
