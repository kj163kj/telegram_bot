package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"net/http"
	"strings"
	"telegram-verify/go-backend/internal/actions"
	webutil "telegram-verify/go-backend/internal/web"
)

type taskSpec struct{ Table, ID, Chat, Due string }

var taskSpecs = map[string]taskSpec{
	"content":      {"content_jobs", "id", "chat_id", "available_at"},
	"update":       {"telegram_update_queue", "id", "group_id", "available_at"},
	"deletion":     {"bot_message_delete_queue", "id", "chat_id", "delete_at"},
	"notification": {"notification_outbox", "event_key", "0", "retry_at"},
}

func (s *Server) taskRoutes(router chi.Router) {
	router.Get("/failed-tasks", s.failedTasks)
	router.Post("/failed-tasks/{kind}/{taskID}/retry", s.retryFailedTask)
	router.Post("/actions/reconcile", s.reconcileAction)
}

func (s *Server) failedTasks(w http.ResponseWriter, r *http.Request) {
	items := []map[string]any{}
	chatID := queryInt64(r, "chat_id", 0)
	for kind, spec := range taskSpecs {
		if kind == "notification" && (currentAdmin(r).Role != "super_admin" || chatID != 0) {
			continue
		}
		scope, args, err := s.scopeForAdmin(r.Context(), currentAdmin(r), chatID, spec.Chat)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		rows, err := s.store.QueryMaps(r.Context(), "SELECT "+spec.ID+" AS id,"+spec.Chat+" AS chat_id,status,attempts,last_error,updated_at FROM "+spec.Table+" WHERE status IN ('failed','needs_review')"+scope+" ORDER BY updated_at DESC LIMIT 100", args...)
		if err != nil {
			internalError(w, err)
			return
		}
		for _, row := range rows {
			row["kind"] = kind
			items = append(items, row)
		}
	}
	if currentAdmin(r).Role == "super_admin" {
		rows, err := s.store.QueryMaps(r.Context(), "SELECT event_key AS id,step_key,method,status,last_error,updated_at FROM action_ledger WHERE status IN ('unknown','running') ORDER BY updated_at DESC LIMIT 100")
		if err != nil {
			internalError(w, err)
			return
		}
		for _, row := range rows {
			row["kind"] = "action"
			items = append(items, row)
		}
	}
	token, _ := s.store.BotToken(r.Context())
	for _, item := range items {
		if token != "" {
			item["last_error"] = strings.ReplaceAll(stringValue(item["last_error"]), token, "[redacted]")
		}
	}
	webutil.JSON(w, 200, map[string]any{"items": items})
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
	if kind == "notification" {
		if !requireSuper(w, r) {
			return
		}
	} else if !s.requireChat(w, r, chatID) {
		return
	}
	if status != "failed" {
		webutil.Detail(w, 409, "task outcome requires review before retry")
		return
	}
	conflict := errors.New("task already changed")
	err := s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), "UPDATE "+spec.Table+" SET status='pending',attempts=0,last_error=NULL,"+spec.Due+"=UTC_TIMESTAMP() WHERE "+spec.ID+"=? AND status='failed'", id)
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
