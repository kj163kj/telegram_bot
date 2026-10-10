package bot

import (
	"context"
	"errors"
	"telegram-verify/go-backend/internal/actions"
)

func (r *Runtime) recoverWarnings(ctx context.Context) error {
	items, err := r.queryMaps(ctx, "SELECT event_key,chat_id,user_id,reason FROM warning_events WHERE status='pending' AND decision_json IS NOT NULL ORDER BY id LIMIT 100")
	if err != nil {
		return err
	}
	var failures []error
	for _, item := range items {
		chatID := int64(intValue(item["chat_id"], 0))
		enabled, err := r.groupEnabled(ctx, chatID)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !enabled {
			continue
		}
		_, err = r.addWarning(actions.WithEvent(ctx, r.db, stringValue(item["event_key"])), chatID, int64(intValue(item["user_id"], 0)), stringValue(item["reason"]))
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
