package api

import (
	"database/sql"
	"errors"
	"net/http"

	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) groupGuardOverview(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	s.writeGroupGuardOverview(w, r, nil)
}

func (s *Server) writeGroupGuardOverview(w http.ResponseWriter, r *http.Request, leaveErrors []int64) {
	mode, _ := s.store.Setting(r.Context(), "group_guard_mode", "super_admin_only")
	items, err := s.store.QueryMaps(r.Context(), "SELECT * FROM group_join_requests ORDER BY FIELD(status,'pending','approved','denied','cancelled'),updated_at DESC LIMIT 100")
	if err != nil {
		internalError(w, err)
		return
	}
	pending := 0
	for _, item := range items {
		if stringValue(item["status"]) == "pending" {
			pending++
		}
	}
	var bound int
	_ = s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM admins WHERE role='super_admin' AND active=1 AND telegram_user_id IS NOT NULL").Scan(&bound)
	response := map[string]any{"mode": mode, "requests": items, "pending_count": pending, "bound_super_admin_count": bound}
	if leaveErrors != nil {
		response["leave_errors"] = leaveErrors
	}
	webutil.JSON(w, http.StatusOK, response)
}

func (s *Server) saveGroupGuardMode(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var payload struct {
		Mode string `json:"mode"`
	}
	if !decode(w, r, &payload) {
		return
	}
	if !map[string]bool{"super_admin_only": true, "deny_all": true, "allow_all": true}[payload.Mode] {
		webutil.Detail(w, http.StatusBadRequest, "Invalid group guard mode")
		return
	}
	if err := s.store.UpdateSettings(r.Context(), map[string]string{"group_guard_mode": payload.Mode}); err != nil {
		internalError(w, err)
		return
	}
	pending, err := s.store.QueryMaps(r.Context(), "SELECT chat_id FROM group_join_requests WHERE status='pending'")
	if err != nil {
		internalError(w, err)
		return
	}
	leaveErrors := []int64{}
	if payload.Mode == "allow_all" || payload.Mode == "deny_all" {
		status, source, enabled := "approved", "allow_all", 1
		if payload.Mode == "deny_all" {
			status, source, enabled = "denied", "deny_all", 0
		}
		_, _ = s.store.DB().Exec(r.Context(), "UPDATE group_join_requests SET status=?,decision_source=?,decided_at=NOW() WHERE status='pending'", status, source)
		for _, item := range pending {
			chatID := telegramInt(item["chat_id"])
			_, _ = s.store.DB().Exec(r.Context(), "UPDATE `groups` SET enabled=? WHERE chat_id=?", enabled, chatID)
			if payload.Mode == "deny_all" {
				if err := s.telegram.Call(r.Context(), "leaveChat", map[string]any{"chat_id": chatID}, nil); err != nil {
					leaveErrors = append(leaveErrors, chatID)
				}
			}
		}
	}
	s.writeGroupGuardOverview(w, r, leaveErrors)
}

func (s *Server) approveGroupGuardRequest(w http.ResponseWriter, r *http.Request) {
	s.resolveGroupGuard(w, r, true)
}
func (s *Server) denyGroupGuardRequest(w http.ResponseWriter, r *http.Request) {
	s.resolveGroupGuard(w, r, false)
}

func (s *Server) resolveGroupGuard(w http.ResponseWriter, r *http.Request, approve bool) {
	if !requireSuper(w, r) {
		return
	}
	id, ok := pathInt64(w, r, "requestID")
	if !ok {
		return
	}
	if approve {
		mode, _ := s.store.Setting(r.Context(), "group_guard_mode", "super_admin_only")
		if mode == "deny_all" {
			webutil.Detail(w, http.StatusBadRequest, "当前策略禁止所有人拉群")
			return
		}
	}
	status := "denied"
	if approve {
		status = "approved"
	}
	var chatID int64
	err := s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), "UPDATE group_join_requests SET status=?,decision_source='admin_panel',decided_by_admin_id=?,decided_at=NOW() WHERE id=? AND status='pending'", status, currentAdmin(r).ID, id)
		if err != nil {
			return err
		}
		changed, _ := result.RowsAffected()
		if changed != 1 {
			return errors.New("该申请已处理")
		}
		if err := tx.QueryRowContext(r.Context(), "SELECT chat_id FROM group_join_requests WHERE id=?", id).Scan(&chatID); err != nil {
			return err
		}
		_, err = tx.ExecContext(r.Context(), "UPDATE `groups` SET enabled=? WHERE chat_id=?", boolInt(approve), chatID)
		return err
	})
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	request, _ := s.store.QueryMap(r.Context(), "SELECT * FROM group_join_requests WHERE id=?", id)
	response := map[string]any{"success": true, "request": request}
	if !approve {
		leaveError := ""
		if err := s.telegram.Call(r.Context(), "leaveChat", map[string]any{"chat_id": chatID}, nil); err != nil {
			leaveError = err.Error()
		}
		response["leave_error"] = leaveError
	}
	webutil.JSON(w, http.StatusOK, response)
}
