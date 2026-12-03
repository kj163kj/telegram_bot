package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net/http"
	"strings"
	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/database"
	webutil "telegram-verify/go-backend/internal/web"
	"time"
)

type taskSpec struct{ Table, ID, Chat, Due string }

var taskSpecs = map[string]taskSpec{
	"content":      {"content_jobs", "id", "chat_id", "available_at"},
	"update":       {"telegram_update_queue", "id", "group_id", "available_at"},
	"deletion":     {"bot_message_delete_queue", "id", "chat_id", "delete_at"},
	"notification": {"notification_outbox", "event_key", "chat_id", "retry_at"},
	"verification": {"verification_completions", "token", "(SELECT q.chat_id FROM quiz_tokens q WHERE q.token=verification_completions.token)", "retry_at"},
}

func (s *Server) taskRoutes(router chi.Router) {
	router.Get("/failed-tasks", s.failedTasks)
	router.Post("/failed-tasks/{kind}/{taskID}/retry", s.retryFailedTask)
	router.Post("/failed-tasks/archive", s.archiveFailedTasks)
	router.Post("/actions/reconcile", s.reconcileAction)
	router.Post("/actions/reconcile-all", s.reconcileAllActions)
	router.Post("/actions/confirm", s.confirmAction)
}

func (s *Server) failedTasks(w http.ResponseWriter, r *http.Request) {
	chatID := queryInt64(r, "chat_id", 0)
	parts := []string{}
	arguments := []any{}
	for kind, spec := range taskSpecs {
		scope, args, err := s.scopeForAdmin(r.Context(), currentAdmin(r), chatID, spec.Chat)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		parts = append(parts, "SELECT '"+kind+"' AS kind,CAST("+spec.ID+" AS CHAR) AS id,'' AS step_key,"+spec.Chat+" AS chat_id,status,attempts,last_error,updated_at,'' AS method FROM "+spec.Table+" WHERE status IN ('failed','needs_review') AND archived_at IS NULL"+scope)
		arguments = append(arguments, args...)
	}
	if currentAdmin(r).Role == "super_admin" {
		scope, args, err := s.scopeForAdmin(r.Context(), currentAdmin(r), chatID, "CAST(JSON_UNQUOTE(JSON_EXTRACT(payload_json,'$.chat_id')) AS SIGNED)")
		if err != nil {
			writeAPIError(w, err)
			return
		}
		parts = append(parts, "SELECT 'action' AS kind,event_key AS id,step_key,CAST(JSON_UNQUOTE(JSON_EXTRACT(payload_json,'$.chat_id')) AS SIGNED) AS chat_id,status,0 AS attempts,last_error,updated_at,method FROM action_ledger WHERE status IN ('unknown','running') AND archived_at IS NULL"+scope)
		arguments = append(arguments, args...)
	}
	page := maxInt(queryInt(r, "page", 1), 1)
	pageSize := minInt(maxInt(queryInt(r, "page_size", 10), 1), 100)
	union := "(" + strings.Join(parts, " UNION ALL ") + ") failed"
	var total int
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM "+union, arguments...).Scan(&total); err != nil {
		internalError(w, err)
		return
	}
	items, err := s.store.QueryMaps(r.Context(), "SELECT * FROM "+union+" ORDER BY updated_at DESC,kind,id,step_key LIMIT ? OFFSET ?", append(append([]any{}, arguments...), pageSize, (page-1)*pageSize)...)
	if err != nil {
		internalError(w, err)
		return
	}
	token, _ := s.store.BotToken(r.Context())
	for _, item := range items {
		if token != "" {
			item["last_error"] = strings.ReplaceAll(stringValue(item["last_error"]), token, "[redacted]")
		}
		item["late"] = stringValue(item["kind"]) == "update" && lateUpdateError(stringValue(item["last_error"]))
	}
	webutil.JSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "page_size": pageSize, "pages": maxInt((total+pageSize-1)/pageSize, 1)})
}

// A late update arrived after a newer update of its group had started. The
// queue refuses to run it again (it could undo the newer action), so a retry
// would only fail the same way.
func lateUpdateError(lastError string) bool {
	return strings.HasPrefix(lastError, "late update ")
}

const lateUpdateRetryRefused = "该更新晚于本群已开始处理的更新到达，重试仍会被拒绝；请在 Telegram 核对原事件并手动处理后归档"

func (s *Server) retryFailedTask(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "kind")
	spec, ok := taskSpecs[kind]
	if !ok {
		webutil.Detail(w, 400, "invalid task kind")
		return
	}
	id := chi.URLParam(r, "taskID")
	if len(id) > 128 {
		webutil.Detail(w, 400, "invalid task ID")
		return
	}
	var chatID int64
	var status string
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT "+spec.Chat+",status FROM "+spec.Table+" WHERE "+spec.ID+"=?", id).Scan(&chatID, &status); err != nil {
		if err == sql.ErrNoRows {
			webutil.Detail(w, 404, "task not found")
		} else {
			internalError(w, err)
		}
		return
	}
	if !s.requireChat(w, r, chatID) {
		return
	}
	if status != "failed" && !((kind == "verification" || kind == "notification") && status == "needs_review") {
		webutil.Detail(w, 409, "task outcome requires review before retry")
		return
	}
	if kind == "update" {
		var lastError string
		if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COALESCE(last_error,'') FROM telegram_update_queue WHERE id=?", id).Scan(&lastError); err != nil {
			internalError(w, err)
			return
		}
		if lateUpdateError(lastError) {
			webutil.Detail(w, 409, lateUpdateRetryRefused)
			return
		}
	}
	conflict := errors.New("task already changed")
	err := s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		if kind == "verification" || kind == "notification" {
			event := "notice:" + id
			if kind == "verification" {
				event = "verify:" + id + ":completion"
			}
			var unresolved int
			if err := tx.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM action_ledger WHERE event_key=? AND status IN ('unknown','running')", event).Scan(&unresolved); err != nil {
				return err
			}
			if unresolved > 0 {
				return fmt.Errorf("%w: 需先核对未知动作结果", conflict)
			}
		}
		result, err := tx.ExecContext(r.Context(), "UPDATE "+spec.Table+" SET status='pending',attempts=0,last_error=NULL,"+spec.Due+"=UTC_TIMESTAMP() WHERE "+spec.ID+"=? AND status=?", id, status)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return conflict
		}
		_, err = tx.ExecContext(r.Context(), "INSERT INTO admin_logs (category,event_type,chat_id,actor_user_id,details_json) VALUES ('maintenance','task_retry',?,?,?)", chatID, currentAdmin(r).ID, mustJSON(map[string]any{"kind": kind, "id": id}))
		return err
	})
	if err != nil {
		if errors.Is(err, conflict) {
			webutil.Detail(w, 409, err.Error())
		} else {
			internalError(w, err)
		}
		return
	}
	webutil.JSON(w, 200, map[string]any{"success": true})
}

// Manual confirmation never re-sends a mutation. Operators must first inspect
// Telegram; sendMessage additionally needs the observed message ID for cleanup.
func (s *Server) confirmAction(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var p struct {
		EventKey  string `json:"event_key"`
		StepKey   string `json:"step_key"`
		Confirmed bool   `json:"confirmed"`
		MessageID int64  `json:"message_id"`
	}
	if !decode(w, r, &p) {
		return
	}
	if !p.Confirmed {
		webutil.Detail(w, 400, "请先在 Telegram 核对动作已完成")
		return
	}
	release, err := s.store.DB().AcquireLock(r.Context(), database.ScopedLockName("action", p.EventKey+p.StepKey), 5*time.Second)
	if err != nil {
		internalError(w, err)
		return
	}
	defer release()
	conflict := errors.New("动作状态已改变或不支持人工确认")
	err = s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		var method, state string
		if err := tx.QueryRowContext(r.Context(), "SELECT method,status FROM action_ledger WHERE event_key=? AND step_key=? FOR UPDATE", p.EventKey, p.StepKey).Scan(&method, &state); err != nil {
			return err
		}
		if state != "unknown" && state != "running" {
			return conflict
		}
		var result any = true
		switch method {
		case "sendMessage":
			if p.MessageID <= 0 {
				return conflict
			}
			result = map[string]any{"message_id": p.MessageID}
		case "deleteMessage", "approveChatJoinRequest", "declineChatJoinRequest":
		default:
			return conflict
		}
		if _, err := tx.ExecContext(r.Context(), "UPDATE action_ledger SET status='succeeded',result_json=?,last_error=NULL WHERE event_key=? AND step_key=?", mustJSON(result), p.EventKey, p.StepKey); err != nil {
			return err
		}
		_, err := tx.ExecContext(r.Context(), "INSERT INTO admin_logs (category,event_type,actor_user_id,details_json) VALUES ('maintenance','action_manually_confirmed',?,?)", currentAdmin(r).ID, mustJSON(p))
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

func (s *Server) reconcileAction(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var p struct {
		EventKey string `json:"event_key"`
		StepKey  string `json:"step_key"`
	}
	if !decode(w, r, &p) {
		return
	}
	var raw json.RawMessage
	var method, status string
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT method,payload_json,status FROM action_ledger WHERE event_key=? AND step_key=?", p.EventKey, p.StepKey).Scan(&method, &raw, &status); err != nil {
		if err == sql.ErrNoRows {
			webutil.Detail(w, 404, "action not found")
		} else {
			internalError(w, err)
		}
		return
	}
	if status != "running" && status != "unknown" {
		webutil.Detail(w, 409, "action already changed")
		return
	}
	if method != "banChatMember" && method != "unbanChatMember" && method != "restrictChatMember" {
		webutil.Detail(w, 409, "该动作无法通过 Telegram 查询确认，需人工核对")
		return
	}
	err := s.telegram.Call(actions.WithEvent(r.Context(), s.store.DB(), p.EventKey), method, raw, nil)
	if errors.Is(err, actions.ErrUnknown) {
		webutil.Detail(w, 409, "Telegram 状态尚不能确认，已保留未知结果")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, 200, map[string]any{"success": true})
}

// queryableMethods can be confirmed by asking Telegram for the member's state.
var queryableMethods = []string{"banChatMember", "unbanChatMember", "restrictChatMember"}

// archiveFailedTasks hides failed tasks and unresolved actions from the list
// without changing their status: an archived unknown action is still never
// sent again. Either the listed items or everything the admin can see (for
// one group or all of them) is archived; actions need a super admin.
func (s *Server) archiveFailedTasks(w http.ResponseWriter, r *http.Request) {
	var p struct {
		All    bool  `json:"all"`
		ChatID int64 `json:"chat_id"`
		Items  []struct {
			Kind    string `json:"kind"`
			ID      string `json:"id"`
			StepKey string `json:"step_key"`
		} `json:"items"`
	}
	if !decode(w, r, &p) {
		return
	}
	admin := currentAdmin(r)
	super := admin.Role == "super_admin"
	var archived int64
	add := func(result sql.Result, err error) error {
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		archived += n
		return err
	}
	err := s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		if p.All {
			for _, spec := range taskSpecs {
				scope, args, err := s.scopeForAdmin(r.Context(), admin, p.ChatID, spec.Chat)
				if err != nil {
					return err
				}
				if err := add(tx.ExecContext(r.Context(), "UPDATE "+spec.Table+" SET archived_at=UTC_TIMESTAMP() WHERE status IN ('failed','needs_review') AND archived_at IS NULL"+scope, args...)); err != nil {
					return err
				}
			}
			if super {
				scope, args, err := s.scopeForAdmin(r.Context(), admin, p.ChatID, "CAST(JSON_UNQUOTE(JSON_EXTRACT(payload_json,'$.chat_id')) AS SIGNED)")
				if err != nil {
					return err
				}
				// A running action may still be in flight; leave fresh ones alone.
				if err := add(tx.ExecContext(r.Context(), "UPDATE action_ledger SET archived_at=UTC_TIMESTAMP() WHERE archived_at IS NULL AND (status='unknown' OR status='running' AND updated_at<UTC_TIMESTAMP()-INTERVAL 5 MINUTE)"+scope, args...)); err != nil {
					return err
				}
			}
			return nil
		}
		if len(p.Items) == 0 || len(p.Items) > 100 {
			return fmt.Errorf("%w: 请选择 1 至 100 个任务", errInvalidArchive)
		}
		for _, item := range p.Items {
			if item.Kind == "action" {
				if !super {
					return errForbiddenArchive
				}
				if err := add(tx.ExecContext(r.Context(), "UPDATE action_ledger SET archived_at=UTC_TIMESTAMP() WHERE event_key=? AND step_key=? AND status IN ('unknown','running') AND archived_at IS NULL", item.ID, item.StepKey)); err != nil {
					return err
				}
				continue
			}
			spec, ok := taskSpecs[item.Kind]
			if !ok || len(item.ID) > 128 {
				return fmt.Errorf("%w: invalid task", errInvalidArchive)
			}
			var chatID int64
			if err := tx.QueryRowContext(r.Context(), "SELECT "+spec.Chat+" FROM "+spec.Table+" WHERE "+spec.ID+"=?", item.ID).Scan(&chatID); err != nil {
				if err == sql.ErrNoRows {
					continue
				}
				return err
			}
			allowed, err := s.chatAuthorization(r.Context(), admin, chatID)
			if err != nil {
				return err
			}
			if !allowed {
				return errForbiddenArchive
			}
			if err := add(tx.ExecContext(r.Context(), "UPDATE "+spec.Table+" SET archived_at=UTC_TIMESTAMP() WHERE "+spec.ID+"=? AND status IN ('failed','needs_review') AND archived_at IS NULL", item.ID)); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && archived > 0 {
		_, err = s.store.DB().ExecContext(r.Context(), "INSERT INTO admin_logs (category,event_type,actor_user_id,details_json) VALUES ('maintenance','tasks_archived',?,?)", admin.ID, mustJSON(map[string]any{"count": archived, "all": p.All, "chat_id": p.ChatID}))
	}
	switch {
	case errors.Is(err, errForbiddenArchive):
		webutil.Detail(w, 403, "无权归档该任务")
	case errors.Is(err, errInvalidArchive):
		webutil.Detail(w, 400, err.Error())
	case err != nil:
		writeAPIError(w, err)
	default:
		webutil.JSON(w, 200, map[string]any{"archived": archived})
	}
}

var (
	errInvalidArchive   = errors.New("invalid archive request")
	errForbiddenArchive = errors.New("archive forbidden")
)

// reconcileAllActions asks Telegram about up to 50 unresolved ban, unban and
// restrict actions and records those whose member state matches. Nothing is
// sent again; unmatched actions stay unknown.
func (s *Server) reconcileAllActions(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var p struct {
		ChatID int64 `json:"chat_id"`
	}
	if !decode(w, r, &p) {
		return
	}
	scope, args, err := s.scopeForAdmin(r.Context(), currentAdmin(r), p.ChatID, "CAST(JSON_UNQUOTE(JSON_EXTRACT(payload_json,'$.chat_id')) AS SIGNED)")
	if err != nil {
		writeAPIError(w, err)
		return
	}
	rows, err := s.store.QueryMaps(r.Context(), "SELECT event_key,method,payload_json FROM action_ledger WHERE archived_at IS NULL AND method IN ('"+strings.Join(queryableMethods, "','")+"') AND (status='unknown' OR status='running' AND updated_at<UTC_TIMESTAMP()-INTERVAL 5 MINUTE)"+scope+" ORDER BY updated_at DESC LIMIT 50", args...)
	if err != nil {
		internalError(w, err)
		return
	}
	confirmed := 0
	for _, row := range rows {
		err := s.telegram.Call(actions.WithEvent(r.Context(), s.store.DB(), stringValue(row["event_key"])), stringValue(row["method"]), json.RawMessage(stringValue(row["payload_json"])), nil)
		if err == nil {
			confirmed++
		}
	}
	remaining := 0
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM action_ledger WHERE archived_at IS NULL AND method IN ('"+strings.Join(queryableMethods, "','")+"') AND status IN ('unknown','running')"+scope, args...).Scan(&remaining); err != nil {
		internalError(w, err)
		return
	}
	if confirmed > 0 {
		_, _ = s.store.DB().ExecContext(r.Context(), "INSERT INTO admin_logs (category,event_type,actor_user_id,details_json) VALUES ('maintenance','actions_reconciled',?,?)", currentAdmin(r).ID, mustJSON(map[string]any{"checked": len(rows), "confirmed": confirmed}))
	}
	webutil.JSON(w, 200, map[string]any{"checked": len(rows), "confirmed": confirmed, "remaining": remaining})
}
