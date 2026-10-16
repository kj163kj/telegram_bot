package bot

import (
	"context"
	"fmt"
	"testing"

	"telegram-verify/go-backend/internal/database"
)

func resetModerationFixture(t *testing.T, db *database.DB, chatID int64) {
	t.Helper()
	for _, table := range []string{"rate_limit_decisions", "message_processing", "message_versions", "content_jobs", "warning_events", "warning_revocations", "moderation_warnings", "member_restriction_snapshots", "bot_result_messages"} {
		if _, err := db.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE chat_id=?", chatID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(context.Background(), "DELETE FROM action_ledger WHERE event_key LIKE ?", fmt.Sprintf("message:%d:%%", chatID)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(context.Background(), "DELETE FROM action_ledger WHERE event_key='verify:expired-token-930103'"); err != nil {
		t.Fatal(err)
	}
}
