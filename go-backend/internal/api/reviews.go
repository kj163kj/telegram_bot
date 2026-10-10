package api

import (
	"database/sql"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net/http"
	"strings"
	"telegram-verify/go-backend/internal/reviewcase"
	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) reviewRoutes(r chi.Router) {
	r.Get("/reviews", s.listReviews)
	r.Post("/reviews/{reviewID}/resolve", s.resolveReview)
	r.Post("/reviews/{reviewID}/claim", s.claimReview)
	r.Post("/reviews/{reviewID}/release", s.releaseReview)
	r.Post("/reviews/{reviewID}/retry", s.retryReview)
	r.Post("/reviews/{reviewID}/takeover", s.takeoverReview)
	r.Get("/penalties", s.listPenalties)
}

func (s *Server) takeoverReview(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	id, ok := s.authorizeReview(w, r)
	if !ok {
		return
	}
	result, err := s.store.DB().ExecContext(r.Context(), "UPDATE moderation_reviews SET assigned_kind='backend',assigned_to=? WHERE id=? AND status='in_progress' AND (decision_json IS NULL OR decision_status='failed') AND NOT EXISTS (SELECT 1 FROM action_ledger WHERE event_key=? AND status IN ('unknown','running'))", currentAdmin(r).ID, id, fmt.Sprintf("review:%d", id))
	if err != nil {
		internalError(w, err)
		return
	}
	count, err := result.RowsAffected()
	if err != nil {
		internalError(w, err)
		return
	}
	if count != 1 {
		webutil.Detail(w, 409, "工单正在执行或需要先核对未知结果")
		return
	}
	webutil.JSON(w, 200, map[string]any{"success": true})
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
	items, err := s.store.QueryMaps(r.Context(), "SELECT moderation_reviews.*,(SELECT COUNT(*) FROM review_reporters p WHERE p.review_id=moderation_reviews.id) AS reporter_count FROM moderation_reviews WHERE status=?"+scope+" ORDER BY created_at DESC LIMIT 100", append([]any{status}, args...)...)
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
		Action     string `json:"action"`
		Minutes    int    `json:"minutes"`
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
	if p.Action == "" {
		p.Action = "none"
	}
	if err := reviewcase.Validate(reviewcase.Decision{Status: p.Status, Resolution: p.Resolution, Action: p.Action, Minutes: p.Minutes}); err != nil {
		webutil.Detail(w, 400, err.Error())
		return
	}
	err := reviewcase.Submit(r.Context(), s.store.DB(), id, reviewcase.Actor{Kind: "backend", ID: currentAdmin(r).ID}, reviewcase.Decision{Status: p.Status, Resolution: p.Resolution, Action: p.Action, Minutes: p.Minutes})
	if err != nil {
		if errors.Is(err, reviewcase.ErrConflict) {
			webutil.Detail(w, 409, err.Error())
			return
		}
		internalError(w, err)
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

func (s *Server) claimReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt64(w, r, "reviewID")
	if !ok {
		return
	}
	var chatID int64
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT chat_id FROM moderation_reviews WHERE id=?", id).Scan(&chatID); err != nil {
		configurationError(w, err)
		return
	}
	if !s.requireChat(w, r, chatID) {
		return
	}
	if err := reviewcase.Claim(r.Context(), s.store.DB(), id, reviewcase.Actor{Kind: "backend", ID: currentAdmin(r).ID}); err != nil {
		if errors.Is(err, reviewcase.ErrConflict) {
			webutil.Detail(w, 409, err.Error())
		} else {
			internalError(w, err)
		}
		return
	}
	webutil.JSON(w, 200, map[string]any{"success": true})
}

func (s *Server) releaseReview(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeReview(w, r)
	if !ok {
		return
	}
	if err := reviewcase.Release(r.Context(), s.store.DB(), id, reviewcase.Actor{Kind: "backend", ID: currentAdmin(r).ID}); err != nil {
		if errors.Is(err, reviewcase.ErrConflict) {
			webutil.Detail(w, 409, err.Error())
		} else {
			internalError(w, err)
		}
		return
	}
	webutil.JSON(w, 200, map[string]any{"success": true})
}

func (s *Server) authorizeReview(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathInt64(w, r, "reviewID")
	if !ok {
		return 0, false
	}
	var chatID int64
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT chat_id FROM moderation_reviews WHERE id=?", id).Scan(&chatID); err != nil {
		configurationError(w, err)
		return 0, false
	}
	return id, s.requireChat(w, r, chatID)
}

func (s *Server) retryReview(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeReview(w, r)
	if !ok {
		return
	}
	result, err := s.store.DB().ExecContext(r.Context(), "UPDATE moderation_reviews SET decision_status='pending',decision_attempts=0,decision_error=NULL,decision_retry_at=UTC_TIMESTAMP() WHERE id=? AND decision_status IN ('failed','needs_review') AND assigned_kind='backend' AND assigned_to=? AND NOT EXISTS (SELECT 1 FROM action_ledger WHERE event_key=? AND status IN ('unknown','running'))", id, currentAdmin(r).ID, fmt.Sprintf("review:%d", id))
	if err != nil {
		internalError(w, err)
		return
	}
	count, _ := result.RowsAffected()
	if count != 1 {
		webutil.Detail(w, 409, "需先核对未知动作结果或由认领人重试")
		return
	}
	webutil.JSON(w, 200, map[string]any{"success": true})
}

func (s *Server) listPenalties(w http.ResponseWriter, r *http.Request) {
	scope, args, err := s.scopeForAdmin(r.Context(), currentAdmin(r), queryInt64(r, "chat_id", 0), "chat_id")
	if err != nil {
		writeAPIError(w, err)
		return
	}
	items, err := s.store.QueryMaps(r.Context(), "SELECT * FROM moderation_penalties WHERE 1=1"+scope+" ORDER BY id DESC LIMIT 100", args...)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, 200, map[string]any{"items": items})
}
