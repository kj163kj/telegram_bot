package api

import (
	"database/sql"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net/http"
	"strings"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/reviewcase"
	webutil "telegram-verify/go-backend/internal/web"
	"time"
)

func (s *Server) reviewRoutes(r chi.Router) {
	r.Get("/reviews", s.listReviews)
	r.Post("/reviews/{reviewID}/resolve", s.resolveReview)
	r.Post("/reviews/{reviewID}/claim", s.claimReview)
	r.Post("/reviews/{reviewID}/release", s.releaseReview)
	r.Post("/reviews/{reviewID}/retry", s.retryReview)
	r.Post("/reviews/{reviewID}/takeover", s.takeoverReview)
	r.Post("/reviews/{reviewID}/reset-decision", s.resetReviewDecision)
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
	result, err := s.store.DB().ExecContext(r.Context(), "UPDATE moderation_reviews SET assigned_kind='backend',assigned_to=? WHERE id=? AND status='in_progress' AND (decision_json IS NULL OR decision_status='failed') AND NOT EXISTS (SELECT 1 FROM action_ledger WHERE event_key=CONCAT('review:',moderation_reviews.id,IF(decision_generation=0,'',CONCAT(':',decision_generation))) AND status IN ('unknown','running'))", currentAdmin(r).ID, id)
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
	page := maxInt(queryInt(r, "page", 1), 1)
	pageSize := minInt(maxInt(queryInt(r, "page_size", 20), 1), 100)
	arguments := append([]any{status}, args...)
	var total int
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM moderation_reviews WHERE status=?"+scope, arguments...).Scan(&total); err != nil {
		internalError(w, err)
		return
	}
	items, err := s.store.QueryMaps(r.Context(), "SELECT moderation_reviews.*,(SELECT COUNT(*) FROM review_reporters p WHERE p.review_id=moderation_reviews.id) AS reporter_count FROM moderation_reviews WHERE status=?"+scope+" ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?", append(arguments, pageSize, (page-1)*pageSize)...)
	if err != nil {
		internalError(w, err)
		return
	}
	// Open AI outages are shown beside the queue, never as review items.
	outages, err := s.store.QueryMaps(r.Context(), "SELECT id,chat_id,started_at,last_failed_at,failed_checks,last_error FROM ai_review_outages WHERE resolved_at IS NULL"+scope+" ORDER BY started_at DESC LIMIT 50", args...)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "page_size": pageSize, "pages": maxInt((total+pageSize-1)/pageSize, 1), "ai_outages": outages})
}

// A failed decision with no completed or unknown external steps may be revised.
// Completed partial decisions can only be archived, never blindly replayed.
func (s *Server) resetReviewDecision(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeReview(w, r)
	if !ok {
		return
	}
	var p struct {
		Close bool `json:"close"`
	}
	if !decode(w, r, &p) {
		return
	}
	release, err := s.store.DB().AcquireLock(r.Context(), database.ScopedLockName("review", fmt.Sprint(id)), 5*time.Second)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	defer release()
	conflict := errors.New("工单已变化、已有成功动作或存在未知结果，请先核对；已部分执行的决定只能归档")
	err = s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		var generation int
		var decision, reason, kind, state string
		var actor int64
		if err := tx.QueryRowContext(r.Context(), "SELECT decision_generation,COALESCE(decision_json,''),COALESCE(decision_error,''),assigned_kind,COALESCE(assigned_to,0),COALESCE(decision_status,'') FROM moderation_reviews WHERE id=? AND status='in_progress' FOR UPDATE", id).Scan(&generation, &decision, &reason, &kind, &actor, &state); err != nil {
			return err
		}
		if decision == "" || state != "failed" || (currentAdmin(r).Role != "super_admin" && (kind != "backend" || actor != currentAdmin(r).ID)) {
			return conflict
		}
		event := reviewcase.EventKey(id, generation)
		var unknown, completed int
		if err := tx.QueryRowContext(r.Context(), "SELECT COALESCE(SUM(status IN ('unknown','running')),0),COALESCE(SUM(status='succeeded'),0) FROM action_ledger WHERE event_key=?", event).Scan(&unknown, &completed); err != nil {
			return err
		}
		if unknown > 0 || completed > 0 && !p.Close {
			return conflict
		}
		if _, err := tx.ExecContext(r.Context(), "INSERT INTO review_decision_history (review_id,generation,decision_json,decision_error,actor_id) VALUES (?,?,?,?,?)", id, generation, decision, reason, currentAdmin(r).ID); err != nil {
			return err
		}
		if p.Close {
			if _, err := tx.ExecContext(r.Context(), "UPDATE moderation_reviews SET status='resolved',resolution=CONCAT(COALESCE(resolution,''),'；失败决定已人工归档，已执行动作保留'),decision_status='archived' WHERE id=?", id); err != nil {
				return err
			}
			return reviewcase.NotifyReporters(r.Context(), tx, id, "失败决定已人工归档，已执行动作保留")
		}
		_, err := tx.ExecContext(r.Context(), "UPDATE moderation_reviews SET decision_generation=decision_generation+1,decision_json=NULL,decision_status=NULL,decision_attempts=0,decision_error=NULL,decision_retry_at=NULL,assigned_kind='backend',assigned_to=? WHERE id=?", currentAdmin(r).ID, id)
		return err
	})
	if err != nil {
		if errors.Is(err, conflict) || errors.Is(err, sql.ErrNoRows) {
			webutil.Detail(w, 409, conflict.Error())
		} else {
			internalError(w, err)
		}
		return
	}
	webutil.JSON(w, 200, map[string]any{"success": true})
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
	result, err := s.store.DB().ExecContext(r.Context(), "UPDATE moderation_reviews SET decision_status='pending',decision_attempts=0,decision_error=NULL,decision_retry_at=UTC_TIMESTAMP() WHERE id=? AND decision_status IN ('failed','needs_review') AND assigned_kind='backend' AND assigned_to=? AND NOT EXISTS (SELECT 1 FROM action_ledger WHERE event_key=CONCAT('review:',moderation_reviews.id,IF(decision_generation=0,'',CONCAT(':',decision_generation))) AND status IN ('unknown','running'))", id, currentAdmin(r).ID)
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
