package bot

import (
	"fmt"
	"testing"

	"telegram-verify/go-backend/internal/telegram"
)

func TestUnsafeRestrictionDeadlineStopsAutomaticRetry(t *testing.T) {
	err := fmt.Errorf("content action: %w", telegram.ErrUnsafeDeadline)
	if retryable(err) {
		t.Fatal("a frozen unsafe deadline must wait for operator review, not automatic retry")
	}
	if !retryable(&telegram.APIError{ErrorCode: 429}) {
		t.Fatal("a genuine Telegram rate limit must remain retryable")
	}
}
