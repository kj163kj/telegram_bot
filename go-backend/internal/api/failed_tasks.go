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
	router.Post("/actions/reconcile", s.reconcileAction)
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
		parts = append(parts, "SELECT '"+kind+"' AS kind,CAST("+spec.ID+" AS CHAR) AS id,'' AS step_key,"+spec.Chat+" AS chat_id,status,attempts,last_error,updated_at,'' AS method FROM "+spec.Table+" WHERE status IN ('failed','needs_review')"+scope)
		arguments = append(arguments, args...)
	}
	if currentAdmin(r).Role == "super_admin" {
		scope, args, err := s.scopeForAdmin(r.Context(), currentAdmin(r), chatID, "CAST(JSON_UNQUOTE(JSON_EXTRACT(payload_json,'$.chat_id')) AS SIGNED)")
		if err != nil {
			writeAPIError(w, err)
			return
		}
		parts = append(parts, "SELECT 'action' AS kind,event_key AS id,step_key,CAST(JSON_UNQUOTE(JSON_EXTRACT(payload_json,'$.chat_id')) AS SIGNED) AS chat_id,status,0 AS attempts,last_error,updated_at,method FROM action_ledger WHERE status IN ('unknown','running')"+scope)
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
	}
	webutil.JSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "page_size": pageSize, "pages": maxInt((total+pageSize-1)/pageSize, 1)})
}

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
