package bot

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/actions"
)

func (r *Runtime) handleModelTest(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	provided := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
	if r.cfg.InternalToken == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(r.cfg.InternalToken)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var payload struct {
		ModelID int64 `json:"model_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, req.Body, 4096)).Decode(&payload) != nil || payload.ModelID <= 0 {
		http.Error(w, "invalid model", http.StatusBadRequest)
		return
	}
	items, err := r.queryMaps(req.Context(), "SELECT * FROM ai_models WHERE id=?", payload.ModelID)
	if err != nil || len(items) != 1 {
		http.Error(w, "model unavailable", http.StatusNotFound)
		return
	}
	started := time.Now()
	result, err := r.callAIModel(req.Context(), "connection test", nil, items[0])
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "detail": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "latency_ms": time.Since(started).Milliseconds(), "status": result["status"]})
}

func (r *Runtime) callAI(ctx context.Context, text string, rules any) (map[string]any, error) {
	models, err := r.queryMaps(ctx, "SELECT * FROM ai_models WHERE active=1 ORDER BY id DESC LIMIT 1")
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, fmt.Errorf("AI model unavailable")
	}
	return r.callAIModel(ctx, text, rules, models[0])
}

func (r *Runtime) callAIModel(ctx context.Context, text string, rules any, item map[string]any) (map[string]any, error) {
	event := actions.Event(ctx)
	promptKey := []any{text, rules, item["id"], item["updated_at"]}
	if effort := stringValue(item["reasoning_effort"]); effort != "" {
		promptKey = append(promptKey, effort)
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(mustJSON(promptKey))))
	if event != "" {
		var raw []byte
		err := r.db.QueryRowContext(ctx, "SELECT result_json FROM ai_call_results WHERE event_key=? AND prompt_key=?", event, key).Scan(&raw)
		if err == nil {
			var result map[string]any
			err = json.Unmarshal(raw, &result)
			return result, err
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
	}
	id := item["id"]
	err := r.db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO ai_model_breakers (model_id) VALUES (?)", id); err != nil {
			return err
		}
		var open sql.NullTime
		if err := tx.QueryRowContext(ctx, "SELECT open_until FROM ai_model_breakers WHERE model_id=? FOR UPDATE", id).Scan(&open); err != nil {
			return err
		}
		if open.Valid && open.Time.After(time.Now()) {
			return fmt.Errorf("AI circuit open until %s", open.Time.UTC().Format(time.RFC3339))
		}
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO ai_model_usage (model_id,usage_day) VALUES (?,UTC_DATE())", id); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "UPDATE ai_model_usage SET call_count=call_count+1 WHERE model_id=? AND usage_day=UTC_DATE() AND call_count<?", id, intValue(item["daily_call_limit"], 10000))
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("AI daily call budget exhausted")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	timeout := intValue(item["timeout_seconds"], 15)
	if timeout < 1 || timeout > 30 {
		timeout = 15
	}
	requestCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	started := time.Now()
	result, callErr := r.performAI(requestCtx, text, rules, item)
	saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer saveCancel()
	err = r.db.InTx(saveCtx, func(tx *sql.Tx) error {
		if callErr != nil {
			if _, err := tx.ExecContext(saveCtx, "UPDATE ai_model_breakers SET consecutive_failures=consecutive_failures+1,open_until=IF(consecutive_failures>=3,UTC_TIMESTAMP()+INTERVAL 5 MINUTE,NULL),last_error=? WHERE model_id=?", truncate(callErr.Error(), 1000), id); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(saveCtx, "UPDATE ai_model_breakers SET consecutive_failures=0,open_until=NULL,last_error=NULL WHERE model_id=?", id); err != nil {
				return err
			}
			if event != "" {
				if _, err := tx.ExecContext(saveCtx, "INSERT IGNORE INTO ai_call_results (event_key,prompt_key,result_json) VALUES (?,?,?)", event, key, mustJSON(result)); err != nil {
					return err
				}
			}
		}
		_, err := tx.ExecContext(saveCtx, "UPDATE ai_model_usage SET failure_count=failure_count+?,latency_ms=latency_ms+? WHERE model_id=? AND usage_day=UTC_DATE()", boolInt(callErr != nil), time.Since(started).Milliseconds(), id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, callErr
}
