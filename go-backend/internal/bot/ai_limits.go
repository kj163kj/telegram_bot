package bot

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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
	// A manual test is a probe: its result marks the model available or down
	// at once, so a fixed model is used again without waiting for the probe.
	started := time.Now()
	result, err := r.callAIModel(req.Context(), aiProbeText, nil, items[0])
	if req.Context().Err() == nil {
		r.recordAIHealth(req.Context(), payload.ModelID, err)
	}
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		slog.Warn("AI model test failed", "model_id", payload.ModelID, "error", err)
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "detail": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "latency_ms": time.Since(started).Milliseconds(), "status": result["status"]})
}

// callAI asks the first usable model: the primary while it works, else the
// backup (see ai_health.go). A model that fails is marked down and the next
// usable one is asked at once; down models are left to the probe. With no
// usable model nothing is called and the error wraps errAIUnavailable. The
// result names the model that answered; the error lists why each failed.
func (r *Runtime) callAI(ctx context.Context, text string, rules any) (map[string]any, error) {
	chain, err := loadAIChain(ctx, r.db)
	if err != nil {
		return nil, err
	}
	models := chain.usable()
	if len(models) == 0 {
		return nil, fmt.Errorf("%w：%s", errAIUnavailable, chain.unavailableReason())
	}
	failures := make([]string, 0, len(models))
	failed := false
	defer func() {
		if failed {
			syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if err := r.syncAIServing(syncCtx); err != nil {
				slog.Warn("update AI serving state", "error", err)
			}
		}
	}()
	for _, model := range models {
		result, err := r.callAIModel(ctx, text, rules, model.item)
		if err == nil {
			answered := make(map[string]any, len(result)+3)
			for key, value := range result {
				answered[key] = value
			}
			answered["model_id"] = model.item["id"]
			answered["model_name"] = model.name
			if model != chain.primary {
				answered["model_fallback"] = true
			}
			return answered, nil
		}
		// A superseded message or a stopping service is not a model failure.
		if errors.Is(err, errStaleMessage) || ctx.Err() != nil {
			return nil, err
		}
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		if markErr := r.markAIModelDown(saveCtx, model.id, err); markErr != nil {
			slog.Warn("record AI model failure", "model_id", model.id, "error", markErr)
		}
		cancel()
		failed = true
		failures = append(failures, fmt.Sprintf("%s: %v", model.name, err))
	}
	return nil, errors.New(strings.Join(failures, "; "))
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
	watched, stopWatching := r.cancelWhenSuperseded(ctx)
	defer stopWatching()
	requestCtx, cancel := context.WithTimeout(watched, time.Duration(timeout)*time.Second)
	defer cancel()
	started := time.Now()
	result, callErr := r.performAI(requestCtx, text, rules, item)
	if callErr != nil && errors.Is(context.Cause(watched), errStaleMessage) {
		// The message was edited and its new version gets its own check.
		// Not a model failure: health and the failure count stay unchanged.
		return nil, errStaleMessage
	}
	saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer saveCancel()
	err = r.db.InTx(saveCtx, func(tx *sql.Tx) error {
		if callErr == nil && event != "" {
			if _, err := tx.ExecContext(saveCtx, "INSERT IGNORE INTO ai_call_results (event_key,prompt_key,result_json) VALUES (?,?,?)", event, key, mustJSON(result)); err != nil {
				return err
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
