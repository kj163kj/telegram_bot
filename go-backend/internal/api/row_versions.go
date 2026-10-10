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
