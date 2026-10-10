package bot

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"telegram-verify/go-backend/internal/actions"
)

type scheduledNotice struct {
	Key  string
	Text string
}
type scheduledIntent struct {
	ID        string
	Signature string
	Before    map[string]any
	After     map[string]any
	Baseline  map[string]any
	Notices   []scheduledNotice
}

func permissionsEqual(a, b map[string]any) bool {
	if a == nil || b == nil {
		return false
	}
	for _, field := range permissionFields {
		if boolValue(a[field]) != boolValue(b[field]) {
			return false
		}
	}
	return true
}

func (r *Runtime) recoverScheduledIntent(ctx context.Context, chatID int64) (err error) {
	var raw []byte
	err = r.db.QueryRowContext(ctx, "SELECT intent_json FROM scheduled_restriction_states WHERE chat_id=?", chatID).Scan(&raw)
	if err == sql.ErrNoRows || err == nil && len(raw) == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_, _ = r.db.ExecContext(ctx, "UPDATE scheduled_restriction_states SET last_error=? WHERE chat_id=?", err.Error(), chatID)
		}
	}()
	var intent scheduledIntent
	if err = json.Unmarshal(raw, &intent); err != nil {
		return err
	}
	chat, err := r.tg.GetChat(ctx, chatID)
	if err != nil {
		return err
	}
	current, ok := chat["permissions"].(map[string]any)
	if !ok {
		return fmt.Errorf("scheduled recovery requires current permissions")
	}
	if !permissionsEqual(current, intent.After) {
		if !permissionsEqual(current, intent.Before) {
			return fmt.Errorf("permissions conflict; scheduled recovery paused")
		}
		actionCtx := actions.WithEvent(ctx, r.db, "schedule:"+intent.ID)
		if err = r.tg.SetChatPermissions(actionCtx, chatID, intent.After, nil); err != nil {
			return err
		}
	} else {
		payload := map[string]any{"chat_id": chatID, "permissions": intent.After, "use_independent_chat_permissions": true}
		if err := actions.Confirm(actions.WithEvent(ctx, r.db, "schedule:"+intent.ID), "setChatPermissions", payload, true); err != nil {
			return err
		}
	}
	return r.db.InTx(ctx, func(tx *sql.Tx) error {
		for _, notice := range intent.Notices {
			if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO notification_outbox (event_key,chat_id,payload_json) VALUES (?,?,?)", notice.Key, chatID, mustJSON(map[string]any{"chat_id": chatID, "text": notice.Text, "parse_mode": "HTML"})); err != nil {
				return err
			}
		}
		if intent.Signature == "" {
			_, err := tx.ExecContext(ctx, "DELETE FROM scheduled_restriction_states WHERE chat_id=?", chatID)
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE scheduled_restriction_states SET active_signature=?,restore_permissions_json=?,applied_permissions_json=?,intent_json=NULL,last_error=NULL WHERE chat_id=?", intent.Signature, mustJSON(intent.Baseline), mustJSON(intent.After), chatID)
		return err
	})
}
