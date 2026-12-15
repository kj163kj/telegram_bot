package verification

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

var ErrApprovalRequirements = errors.New("automatic approval requirements are no longer satisfied")

type manualApprovalKey struct{}

// WithManualApproval is used only after the calling administrator has been
// authorized. The explicit override is persisted with the decision so recovery
// does not confuse it with an automatic verification result.
func WithManualApproval(ctx context.Context) context.Context {
	return context.WithValue(ctx, manualApprovalKey{}, true)
}

func approvalSource(ctx context.Context, prior string) string {
	if manual, _ := ctx.Value(manualApprovalKey{}).(bool); manual || prior == "manual" {
		return "manual"
	}
	return "automatic"
}

// Re-read effective settings without a TTL cache. A historical successful
// channel check is not authorization for a later automatic approval attempt.
func checkAutomaticApproval(ctx context.Context, db *database.DB, tg *telegram.Client, token string, chatID, userID int64) error {
	settings, _, _, err := store.New(db, time.Second).VersionedSettings(ctx, &chatID)
	if err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(settings["require_channel_join"])) {
	case "1", "true", "yes", "on":
	default:
		return nil
	}
	target := strings.TrimSpace(settings["required_channel_chat_id"])
	if target == "" {
		return fmt.Errorf("%w: required channel is not configured", ErrApprovalRequirements)
	}
	var chat any = target
	if id, err := strconv.ParseInt(target, 10, 64); err == nil {
		chat = id
	}
	// A Telegram administrator can change the linked channel outside
	// this panel, and a username can be reassigned. Check again at the
	// point of approval, including retries and unmuting after a quiz.
	if chatID < -1_000_000_000_000 {
		group, err := tg.GetChat(ctx, chatID)
		if err != nil {
			return err
		}
		if linked := telegram.Int64(group["linked_chat_id"]); linked != 0 {
			id, numeric := chat.(int64)
			if !numeric {
				channel, err := tg.GetChat(ctx, chat)
				if err != nil {
					return err
				}
				id = telegram.Int64(channel["id"])
			}
			if id != linked {
				if _, err := db.ExecContext(ctx, "UPDATE quiz_tokens SET channel_join_verified=0 WHERE token=? AND used=0", token); err != nil {
					return err
				}
				return fmt.Errorf("%w: verification target differs from linked channel", ErrApprovalRequirements)
			}
			chat = linked
		}
	}
	member, err := tg.GetChatMember(ctx, chat, userID)
	if err != nil {
		return err
	}
	verified := memberPresent(member)
	if _, err := db.ExecContext(ctx, "UPDATE quiz_tokens SET channel_join_verified=? WHERE token=? AND used=0", verified, token); err != nil {
		return err
	}
	if !verified {
		return fmt.Errorf("%w: join the current required channel or request an administrator decision", ErrApprovalRequirements)
	}
	return nil
}
