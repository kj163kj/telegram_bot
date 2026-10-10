package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"telegram-verify/go-backend/internal/configuration"
	webutil "telegram-verify/go-backend/internal/web"
)

func expectedRowVersion(r *http.Request) (int64, error) {
	n, err := strconv.ParseInt(r.Header.Get("X-Expected-Version"), 10, 64)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%w: expected_version is required", configuration.ErrInvalid)
	}
	return n, nil
}

func (s *Server) rowExec(r *http.Request, table, column string, id int64, query string, args ...any) (sql.Result, error) {
	var result sql.Result
	err := s.rowTx(r, table, column, id, func(tx *sql.Tx) error {
		var err error
		result, err = tx.ExecContext(r.Context(), query, args...)
		return err
	})
	if err == nil && r.Method != http.MethodDelete {
		result = versionedResult{result}
	}
	return result, err
}

type versionedResult struct{ sql.Result }

func (versionedResult) RowsAffected() (int64, error) { return 1, nil }

func (s *Server) rowTx(r *http.Request, table, column string, id int64, fn func(*sql.Tx) error) error {
	expected, err := expectedRowVersion(r)
	if err != nil {
		return err
	}
	return s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		var version int64
		if err := tx.QueryRowContext(r.Context(), "SELECT version FROM "+table+" WHERE "+column+"=? FOR UPDATE", id).Scan(&version); err != nil {
			return err
		}
		if version != expected {
			return configuration.ErrConflict
		}
		if err := fn(tx); err != nil {
			return err
		}
		var err error
		if r.Method != http.MethodDelete {
			_, err = tx.ExecContext(r.Context(), "UPDATE "+table+" SET version=version+1 WHERE "+column+"=?", id)
		}
		return err
	})
}

func mergeRowPayload(w http.ResponseWriter, r *http.Request, payload, current map[string]any) (map[string]any, bool) {
	expected, err := expectedRowVersion(r)
	if err != nil {
		configurationError(w, err)
		return nil, false
	}
	if expected != telegramInt(current["version"]) {
		configurationError(w, configuration.ErrConflict)
		return nil, false
	}
	patch := payload
	if values, ok := payload["values"].(map[string]any); ok {
		patch = values
	}
	merged := map[string]any{}
	raw, err := json.Marshal(current)
	if err != nil {
		internalError(w, err)
		return nil, false
	}
	if err := json.Unmarshal(raw, &merged); err != nil {
		internalError(w, err)
		return nil, false
	}
	for k, v := range patch {
		if k == "expected_version" {
			continue
		}
		if k == "id" || k == "chat_id" || k == "version" || k == "created_at" || k == "updated_at" {
			webutil.Detail(w, 400, "immutable configuration field")
			return nil, false
		}
		if _, ok := current[k]; !ok {
			webutil.Detail(w, 400, "unknown configuration field: "+k)
			return nil, false
		}
		merged[k] = v
	}
	return merged, true
}

// Merge a typed row patch with the version it was based on before validation.
func (s *Server) decodeRowUpdate(w http.ResponseWriter, r *http.Request, table string, id int64, target any) bool {
	var payload map[string]any
	if !decode(w, r, &payload) {
		return false
	}
	current, err := s.store.QueryMap(r.Context(), "SELECT * FROM "+table+" WHERE id=?", id)
	if err != nil {
		configurationError(w, err)
		return false
	}
	expected, err := expectedRowVersion(r)
	if err != nil || expected != telegramInt(current["version"]) {
		if err == nil {
			err = configuration.ErrConflict
		}
		configurationError(w, err)
		return false
	}
	raw, err := json.Marshal(target)
	if err != nil {
		internalError(w, err)
		return false
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		internalError(w, err)
		return false
	}
	if table == "questions" {
		serializeQuestion(current)
	}
	for key := range fields {
		if key == "api_key" {
			continue
		}
		if value, exists := current[key]; exists && value != nil {
			fields[key] = value
		} else if encoded := current[key+"_json"]; encoded != nil {
			var value any
			if err := json.Unmarshal([]byte(stringValue(encoded)), &value); err != nil {
				internalError(w, err)
				return false
			}
			fields[key] = value
		}
	}
	patch := payload
	if values, exists := payload["values"]; exists {
		var ok bool
		patch, ok = values.(map[string]any)
		if !ok {
			webutil.Detail(w, 400, "values must be an object")
			return false
		}
	}
	for key, value := range patch {
		if key == "expected_version" {
			continue
		}
		if key == "chat_id" {
			if telegramInt(value) != telegramInt(current[key]) {
				webutil.Detail(w, 400, "immutable configuration field")
				return false
			}
			continue
		}
		if _, exists := fields[key]; !exists {
			webutil.Detail(w, 400, "unknown configuration field: "+key)
			return false
		}
		fields[key] = value
	}
	raw, err = json.Marshal(fields)
	if err == nil {
		err = json.Unmarshal(raw, target)
	}
	if err != nil {
		webutil.Detail(w, 400, "invalid configuration field type")
		return false
	}
	return true
}
