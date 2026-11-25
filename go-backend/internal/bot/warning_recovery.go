package bot

import (
	"context"
	"errors"
	"telegram-verify/go-backend/internal/actions"
)

func (r *Runtime) recoverWarnings(ctx context.Context) error {
	items, err := r.queryMaps(ctx, "SELECT w.event_key,w.chat_id,w.user_id,w.reason FROM warning_events w WHERE w.status='pending' AND w.decision_json IS NOT NULL"+
		" AND NOT EXISTS (SELECT 1 FROM `groups` g WHERE g.chat_id=w.chat_id AND g.enabled=0) ORDER BY w.id LIMIT 100")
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
