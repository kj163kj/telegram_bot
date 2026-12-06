package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"telegram-verify/go-backend/internal/mtproto"
	webutil "telegram-verify/go-backend/internal/web"
)

// The Telegram user account that cleans deleted accounts (总设置 -> 清理账号)
// is managed by super administrators only. A group's cleanup page
// (注销账号清理) shows its runs to the group's administrators.

func (s *Server) mtprotoService(w http.ResponseWriter) (*mtproto.Service, bool) {
	if s.mtproto == nil {
		webutil.Detail(w, http.StatusServiceUnavailable, "Telegram 用户账号不可用：服务未配置 JWT_SECRET")
		return nil, false
	}
	return s.mtproto, true
}

func (s *Server) proxySetting(ctx context.Context) (string, error) {
	return s.store.Setting(ctx, "telegram_proxy_url", "")
}

func (s *Server) mtprotoAccount(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	service, ok := s.mtprotoService(w)
	if !ok {
		return
	}
	account, err := service.Account(r.Context())
	if err != nil {
		webutil.Detail(w, http.StatusConflict, err.Error())
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{
		"configured": account.Configured(), "status": account.Status, "api_id": account.APIID,
		"phone": maskPhone(account.Phone), "account_user_id": account.UserID, "account_name": account.Name,
		"last_error": account.LastError, "device": "iPad",
	})
}

func (s *Server) mtprotoSendCode(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	service, ok := s.mtprotoService(w)
	if !ok {
		return
	}
	var payload struct {
		APIID   int    `json:"api_id"`
		APIHash string `json:"api_hash"`
		Phone   string `json:"phone"`
	}
	if !decode(w, r, &payload) {
		return
	}
	err := service.SendCode(r.Context(), payload.APIID, payload.APIHash, payload.Phone)
	s.auditMTProto(r, "mtproto_code_requested", err)
	if !mtprotoResult(w, err) {
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"status": mtproto.StatusCodeSent})
}

func (s *Server) mtprotoSignIn(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	service, ok := s.mtprotoService(w)
	if !ok {
		return
	}
	var payload struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &payload) {
		return
	}
	status, err := service.SignIn(r.Context(), payload.Code)
	s.auditMTProto(r, "mtproto_sign_in", err)
	if !mtprotoResult(w, err) {
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"status": status})
}

func (s *Server) mtprotoPassword(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	service, ok := s.mtprotoService(w)
	if !ok {
		return
	}
	var payload struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &payload) {
		return
	}
	err := service.Password(r.Context(), payload.Password)
	s.auditMTProto(r, "mtproto_password", err)
	if !mtprotoResult(w, err) {
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"status": mtproto.StatusActive})
}

func (s *Server) mtprotoLogout(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	service, ok := s.mtprotoService(w)
	if !ok {
		return
	}
	err := service.Logout(r.Context())
	s.auditMTProto(r, "mtproto_logout", err)
	if !mtprotoResult(w, err) {
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"status": mtproto.StatusLoggedOut})
}

// mtprotoResult writes the response for a failed account operation.
func mtprotoResult(w http.ResponseWriter, err error) bool {
	var loginErr mtproto.LoginError
	switch {
	case err == nil:
		return true
	case errors.As(err, &loginErr):
		webutil.Detail(w, http.StatusBadRequest, loginErr.Message)
	case errors.Is(err, mtproto.ErrBusy):
		webutil.Detail(w, http.StatusConflict, err.Error())
	default:
		webutil.Detail(w, http.StatusBadGateway, "连接 Telegram 失败："+err.Error())
	}
	return false
}

// auditMTProto records who changed the account login; never a code, a
// password or a hash.
func (s *Server) auditMTProto(r *http.Request, event string, err error) {
	result := "success"
	if err != nil {
		result = "failed"
	}
	_, _ = s.store.DB().ExecContext(r.Context(), "INSERT INTO admin_logs (category,event_type,actor_user_id,result) VALUES ('maintenance',?,?,?)", event, currentAdmin(r).ID, result)
}

func maskPhone(phone string) string {
	if len(phone) <= 7 {
		return phone
	}
	return phone[:len(phone)-7] + strings.Repeat("*", 4) + phone[len(phone)-3:]
}

// deletedCleanupOverview shows a group's cleanup: whether the account can
// run it, the latest run, and the accounts it cleared.
func (s *Server) deletedCleanupOverview(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	accountStatus, accountName := mtproto.StatusLoggedOut, ""
	if s.mtproto != nil {
		if account, err := s.mtproto.Account(r.Context()); err == nil {
			accountStatus, accountName = account.Status, account.Name
		}
	}
	runs, err := s.store.QueryMaps(r.Context(), "SELECT requested_at,started_at,finished_at,status,removed_checked,members_checked,unbanned,kicked,COALESCE(last_error,'') AS last_error FROM deleted_cleanup_runs WHERE chat_id=?", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	var run map[string]any // nil until the group's first run
	if len(runs) > 0 {
		run = runs[0]
	}
	totals, err := s.store.QueryMap(r.Context(), "SELECT COALESCE(SUM(action='unban' AND status='done'),0) AS unbanned,COALESCE(SUM(action='kick' AND status='done'),0) AS kicked FROM deleted_account_cleanups WHERE chat_id=?", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	records, err := s.store.QueryMaps(r.Context(), "SELECT id,user_id,action,status,COALESCE(error,'') AS error,created_at FROM deleted_account_cleanups WHERE chat_id=? ORDER BY id DESC LIMIT 50", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{
		"account": map[string]any{"status": accountStatus, "name": accountName},
		"run":     run, "totals": totals, "records": records,
	})
}

// runDeletedCleanup asks for the group's cleanup to run at the bot's next
// check, within about a minute.
func (s *Server) runDeletedCleanup(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok {
		return
	}
	if chatID >= 0 {
		webutil.Detail(w, http.StatusBadRequest, "请选择具体的群")
		return
	}
	if !s.requireChat(w, r, chatID) {
		return
	}
	if _, err := s.store.DB().ExecContext(r.Context(), "INSERT INTO deleted_cleanup_runs (chat_id,requested_at) VALUES (?,UTC_TIMESTAMP()) ON DUPLICATE KEY UPDATE requested_at=UTC_TIMESTAMP()", chatID); err != nil {
		internalError(w, err)
		return
	}
	_, _ = s.store.DB().ExecContext(r.Context(), "INSERT INTO admin_logs (category,event_type,chat_id,actor_user_id) VALUES ('maintenance','deleted_cleanup_requested',?,?)", chatID, currentAdmin(r).ID)
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}
