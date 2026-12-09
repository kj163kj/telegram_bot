package api

import (
	"errors"
	"net/http"

	"telegram-verify/go-backend/internal/configuration"
	"telegram-verify/go-backend/internal/groupguard"
	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) groupGuardOverview(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	s.writeGroupGuardOverview(w, r)
}
func (s *Server) writeGroupGuardOverview(w http.ResponseWriter, r *http.Request) {
	settings, _, version, err := s.store.VersionedSettings(r.Context(), nil)
	if err != nil {
		internalError(w, err)
		return
	}
	items, err := s.store.QueryMaps(r.Context(), "SELECT * FROM group_join_requests ORDER BY FIELD(status,'pending','approved','denied','cancelled'),updated_at DESC LIMIT 100")
	if err != nil {
		internalError(w, err)
		return
	}
	var pending, bound int
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM group_join_requests WHERE status='pending'").Scan(&pending); err != nil {
		internalError(w, err)
		return
	}
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM admins WHERE role='super_admin' AND active=1 AND telegram_user_id IS NOT NULL").Scan(&bound); err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"mode": settings["group_guard_mode"], "expected_version": version, "requests": items, "pending_count": pending, "bound_super_admin_count": bound})
}
func (s *Server) saveGroupGuardMode(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var payload struct {
		Mode     string `json:"mode"`
		Expected *int64 `json:"expected_version"`
	}
	if !decode(w, r, &payload) {
		return
	}
	if payload.Expected == nil {
		webutil.Detail(w, http.StatusBadRequest, "expected_version is required")
		return
	}
	if err := groupguard.SetMode(r.Context(), s.store.DB(), payload.Mode, payload.Expected); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, configuration.ErrConflict) {
			status = http.StatusConflict
		}
		webutil.Detail(w, status, err.Error())
		return
	}
	s.store.InvalidateAll()
	s.writeGroupGuardOverview(w, r)
}

// leaveGroup makes the bot leave a group: its approval is withdrawn and the
// bot's leave task leaves the chat. Only a super administrator may do it.
func (s *Server) leaveGroup(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok {
		return
	}
	if chatID == 0 {
		webutil.Detail(w, http.StatusBadRequest, "默认题库不是群组")
		return
	}
	if err := groupguard.Leave(r.Context(), s.store.DB(), chatID, currentAdmin(r).ID); err != nil {
		if errors.Is(err, groupguard.ErrNotFound) {
			webutil.Detail(w, http.StatusNotFound, "群组不存在")
			return
		}
		internalError(w, err)
		return
	}
	s.store.InvalidateGroup(chatID)
	request, err := s.store.QueryMap(r.Context(), "SELECT status,leave_status,leave_error FROM group_join_requests WHERE chat_id=?", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true, "enabled": 0, "status_locked": true, "leave": request})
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
	var payload struct {
		Version *int64 `json:"expected_version"`
	}
	if !decode(w, r, &payload) {
		return
	}
	if payload.Version == nil {
		webutil.Detail(w, http.StatusBadRequest, "expected_version is required")
		return
	}
	var chatID int64
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT chat_id FROM group_join_requests WHERE id=?", id).Scan(&chatID); err != nil {
		webutil.Detail(w, http.StatusNotFound, "request not found")
		return
	}
	if err := groupguard.Decide(r.Context(), s.store.DB(), chatID, *payload.Version, currentAdmin(r).ID, approve, "admin_panel"); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, configuration.ErrConflict) {
			status = http.StatusConflict
		}
		webutil.Detail(w, status, err.Error())
		return
	}
	s.store.InvalidateGroup(chatID)
	request, err := s.store.QueryMap(r.Context(), "SELECT * FROM group_join_requests WHERE id=?", id)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true, "request": request})
}
