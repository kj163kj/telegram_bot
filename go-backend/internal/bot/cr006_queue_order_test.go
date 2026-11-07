package bot

import (
	"database/sql"
	"testing"
	"time"
)

func TestCR006LateUpdatePolicy(t *testing.T) {
	received := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name       string
		updateID   int64
		receivedAt time.Time
		epoch      sql.NullTime
		late       bool
		reset      bool
	}{
		{"late smaller ID", 9, received.Add(time.Second), sql.NullTime{}, true, false},
		{"same update retry", 10, received, sql.NullTime{}, false, false},
		{"gaps need no waiting", 50, received.Add(time.Second), sql.NullTime{}, false, false},
		{"exactly one week", 1, received.Add(7 * 24 * time.Hour), sql.NullTime{}, false, true},
		{"new ID sequence after inactivity", 1, received.Add(8 * 24 * time.Hour), sql.NullTime{}, false, true},
		{"larger random ID starts a new sequence too", 50, received.Add(8 * 24 * time.Hour), sql.NullTime{}, false, true},
		{"reused ID after inactivity is not an old retry", 10, received.Add(8 * 24 * time.Hour), sql.NullTime{}, false, true},
		{"old retry retains original receive time", 9, received.Add(-8 * 24 * time.Hour), sql.NullTime{}, true, false},
		{"retry predates current sequence", 50, received, sql.NullTime{Time: received.Add(time.Hour), Valid: true}, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			late, reset := lateQueueUpdate(queuedUpdate{UpdateID: test.updateID, CreatedAt: test.receivedAt}, 10, sql.NullTime{Time: received, Valid: true}, test.epoch)
			if late != test.late || reset != test.reset {
				t.Fatalf("late=%v reset=%v, want %v %v", late, reset, test.late, test.reset)
			}
		})
	}
}
