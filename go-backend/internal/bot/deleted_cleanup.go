package bot

import (
	"context"
	"errors"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/mtproto"
	"telegram-verify/go-backend/internal/telegram"
)

// deletedCleanupRemover carries out the deleted account cleanup's removals
// through the Bot API. The Telegram user account only finds the accounts;
// the bot, an administrator with ban rights, removes them.
type deletedCleanupRemover struct{ r *Runtime }

var _ mtproto.Remover = deletedCleanupRemover{}

// longestRetryAfter is the longest Bot API rate limit waited out in place.
const longestRetryAfter = 30 * time.Second

// Unban lifts a ban, which clears the account from the removed users list.
func (d deletedCleanupRemover) Unban(ctx context.Context, chatID, userID int64) error {
	return d.do(ctx, chatID, userID, func(ctx context.Context) error {
		return d.r.tg.UnbanChatMember(ctx, chatID, userID)
	})
}

// Kick bans and unbans a member: it leaves the group and does not stay in
// the removed users list.
func (d deletedCleanupRemover) Kick(ctx context.Context, chatID, userID int64) error {
	return d.do(ctx, chatID, userID, func(ctx context.Context) error {
		if err := d.r.tg.BanChatMember(ctx, chatID, userID, false); err != nil {
			return err
		}
		return d.r.tg.UnbanChatMember(ctx, chatID, userID)
	})
}

func (d deletedCleanupRemover) do(ctx context.Context, chatID, userID int64, call func(context.Context) error) error {
	ctx, release, err := d.r.lockMemberOperation(ctx, chatID, userID)
	if err != nil {
		return mtproto.StopRunError{Err: err}
	}
	defer release()
	for attempt := 0; ; attempt++ {
		err := call(ctx)
		var apiErr *telegram.APIError
		if attempt == 0 && errors.As(err, &apiErr) && apiErr.RetryAfter > 0 && apiErr.RetryAfter <= longestRetryAfter {
			timer := time.NewTimer(apiErr.RetryAfter + time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			continue
		}
		return classifyRemoval(err)
	}
}

// classifyRemoval decides how far a Bot API failure reaches: this user only
// (an ID Telegram does not resolve, the group owner), the group (no ban
// rights, the bot removed) or the run (rate limits, Telegram unavailable).
func classifyRemoval(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *telegram.APIError
	if !errors.As(err, &apiErr) {
		return mtproto.StopRunError{Err: err}
	}
	description := strings.ToLower(apiErr.Description)
	switch {
	case apiErr.ErrorCode == 429 || apiErr.ErrorCode >= 500:
		return mtproto.StopRunError{Err: err}
	case apiErr.ErrorCode == 403,
		strings.Contains(description, "not enough rights"),
		strings.Contains(description, "need administrator rights"),
		strings.Contains(description, "chat_admin_required"),
		strings.Contains(description, "chat not found"):
		return mtproto.StopGroupError{Err: err}
	}
	return err
}
