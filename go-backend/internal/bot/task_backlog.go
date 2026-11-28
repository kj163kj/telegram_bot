package bot

import (
	"context"
	"encoding/json"
	"log/slog"

	"telegram-verify/go-backend/internal/actions"
)

// taskBacklogMaintenance keeps the failed-task list to what still needs a
// person:
//   - unresolved ban, unban and restrict actions from the last seven days are
//     confirmed by asking Telegram for the member's state (nothing is sent
//     again; unmatched actions stay unknown), newest first, 20 per run;
//   - unresolved message sends, deletions and edits, and failed scheduled
//     deletions, are archived after 48 hours: Telegram no longer lets a bot
//     delete or edit a message that old, so nothing can be done about them.
func (r *Runtime) taskBacklogMaintenance(ctx context.Context) error {
	rows, err := r.queryMaps(ctx, "SELECT event_key,method,payload_json FROM action_ledger WHERE archived_at IS NULL AND method IN ('banChatMember','unbanChatMember','restrictChatMember') AND (status='unknown' OR status='running' AND updated_at<UTC_TIMESTAMP()-INTERVAL 5 MINUTE) AND updated_at>UTC_TIMESTAMP()-INTERVAL 7 DAY ORDER BY updated_at DESC LIMIT 20")
	if err != nil {
		return err
	}
	confirmed := 0
	for _, row := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := r.tg.Call(actions.WithEvent(ctx, r.db, stringValue(row["event_key"])), stringValue(row["method"]), json.RawMessage(stringValue(row["payload_json"])), nil); err == nil {
			confirmed++
		}
	}
	archived := int64(0)
	for _, query := range []string{
		"UPDATE action_ledger SET archived_at=UTC_TIMESTAMP() WHERE archived_at IS NULL AND status IN ('unknown','running') AND method IN ('sendMessage','deleteMessage','deleteMessages','editMessageText','editMessageReplyMarkup') AND updated_at<UTC_TIMESTAMP()-INTERVAL 48 HOUR LIMIT 1000",
		"UPDATE bot_message_delete_queue SET archived_at=UTC_TIMESTAMP() WHERE archived_at IS NULL AND status IN ('failed','needs_review') AND created_at<UTC_TIMESTAMP()-INTERVAL 48 HOUR LIMIT 1000",
	} {
		result, err := r.db.ExecContext(ctx, query)
		if err != nil {
			return err
		}
		n, _ := result.RowsAffected()
		archived += n
	}
	if confirmed > 0 || archived > 0 {
		slog.Info("task backlog maintenance", "checked", len(rows), "confirmed", confirmed, "archived", archived)
		_, err = r.db.ExecContext(ctx, "INSERT INTO admin_logs (category,event_type,details_json) VALUES ('maintenance','task_backlog_maintenance',?)", mustJSON(map[string]any{"checked": len(rows), "confirmed": confirmed, "archived": archived}))
	}
	return err
}
