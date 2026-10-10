package actions

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"telegram-verify/go-backend/internal/database"
)

var ErrUnknown = errors.New("external action outcome unknown; reconcile before retry")

type contextKey struct{}
type scope struct {
	db    *database.DB
	event string
}

func WithEvent(ctx context.Context, db *database.DB, event string) context.Context {
	return context.WithValue(ctx, contextKey{}, scope{db, event})
}
func Event(ctx context.Context) string {
	value, _ := ctx.Value(contextKey{}).(scope)
	return value.event
}

func stepKey(method string, raw []byte) (string, error) {
	body := raw
	var canonical map[string]json.RawMessage
	if json.Unmarshal(raw, &canonical) == nil {
		delete(canonical, "until_date")
		var err error
		body, err = json.Marshal(canonical)
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte(method+":"), body...))), nil
}

// Confirm records a mutation only after its resulting Telegram state was observed.
func Confirm(ctx context.Context, method string, payload any, result any) error {
	value, ok := ctx.Value(contextKey{}).(scope)
	if !ok {
		return nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	key, err := stepKey(method, raw)
	if err != nil {
		return err
	}
	response, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = value.db.ExecContext(ctx, "UPDATE action_ledger SET status='succeeded',result_json=?,last_error=NULL WHERE event_key=? AND step_key=? AND status IN ('running','unknown')", string(response), value.event, key)
	return err
}

func FrozenPayload(ctx context.Context, method string, payload any) (json.RawMessage, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	value, ok := ctx.Value(contextKey{}).(scope)
	if !ok {
		return raw, nil
	}
	key, err := stepKey(method, raw)
	if err != nil {
		return nil, err
	}
	var saved []byte
	err = value.db.QueryRowContext(ctx, "SELECT payload_json FROM action_ledger WHERE event_key=? AND step_key=?", value.event, key).Scan(&saved)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(saved), nil
}

func Execute(ctx context.Context, method string, payload any, result any, call func(json.RawMessage, any) error, definite func(error) bool) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	value, ok := ctx.Value(contextKey{}).(scope)
	if !ok {
		return call(raw, result)
	}
	key, err := stepKey(method, raw)
	if err != nil {
		return err
	}
	release, err := value.db.AcquireLock(ctx, database.ScopedLockName("action", value.event+key), 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	var status string
	var saved, frozen []byte
	err = value.db.QueryRowContext(ctx, "SELECT status,result_json,payload_json FROM action_ledger WHERE event_key=? AND step_key=?", value.event, key).Scan(&status, &saved, &frozen)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if status == "succeeded" {
		if result != nil && len(saved) > 0 {
			return json.Unmarshal(saved, result)
		}
		return nil
	}
	if status == "running" || status == "unknown" {
		return ErrUnknown
	}
	if len(frozen) > 0 {
		raw = frozen
	}
	_, err = value.db.ExecContext(ctx, `INSERT INTO action_ledger (event_key,step_key,method,payload_json,status) VALUES (?,?,?,?,'running') ON DUPLICATE KEY UPDATE status='running',payload_json=COALESCE(payload_json,VALUES(payload_json)),updated_at=UTC_TIMESTAMP()`, value.event, key, method, string(raw))
	if err != nil {
		return err
	}
	var response json.RawMessage
	err = call(raw, &response)
	state := "succeeded"
	var reason any
	if err != nil {
		state = "unknown"
		if definite(err) {
			state = "failed"
		}
		reason = err.Error()
	}
	finishCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var responseValue any
	if len(response) > 0 {
		responseValue = string(response)
	}
	_, saveErr := value.db.ExecContext(finishCtx, "UPDATE action_ledger SET status=?,result_json=?,last_error=?,updated_at=UTC_TIMESTAMP() WHERE event_key=? AND step_key=?", state, responseValue, reason, value.event, key)
	if saveErr != nil {
		return fmt.Errorf("persist external action outcome: %w", saveErr)
	}
	if err != nil {
		if state == "unknown" {
			return fmt.Errorf("%w: %v", ErrUnknown, err)
		}
		return err
	}
	if result != nil && len(response) > 0 {
		return json.Unmarshal(response, result)
	}
	return nil
}
