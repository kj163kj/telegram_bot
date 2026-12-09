package verification

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/telegram"
)

var ErrStale = errors.New("verification request is no longer current")

func Lock(ctx context.Context, db *database.DB, chatID, userID int64) (func(), error) {
	groupRelease, err := db.AcquireLock(ctx, database.ScopedLockName("groupop", fmt.Sprint(chatID)), 5*time.Second)
	if err != nil {
		return nil, err
	}
	memberRelease, err := db.AcquireLock(ctx, database.ScopedLockName("verify", fmt.Sprintf("%d:%d", chatID, userID)), 5*time.Second)
	if err != nil {
		groupRelease()
		return nil, err
	}
	return func() { memberRelease(); groupRelease() }, nil
}
func LockToken(ctx context.Context, db *database.DB, token string) (func(), error) {
	var chatID, userID int64
	if err := db.QueryRowContext(ctx, "SELECT chat_id,user_id FROM quiz_tokens WHERE token=?", token).Scan(&chatID, &userID); err != nil {
		return nil, err
	}
	return Lock(ctx, db, chatID, userID)
}

// Decide runs under the member lock. The recorded intent survives process failure.
func Decide(ctx context.Context, db *database.DB, tg *telegram.Client, token, decision string) error {
	if decision != "approve" && decision != "decline" {
		return fmt.Errorf("invalid verification decision")
	}
	var chatID, userID int64
	var used bool
	var status, prior, source, joinMethod string
	if err := db.QueryRowContext(ctx, `SELECT q.chat_id,q.user_id,q.used,q.status,COALESCE(q.decision,''),q.decision_source,q.join_method FROM quiz_tokens q JOIN verification_current c ON c.token=q.token WHERE q.token=?`, token).Scan(&chatID, &userID, &used, &status, &prior, &source, &joinMethod); err != nil {
		return fmt.Errorf("%w: %v", ErrStale, err)
	}
	if used {
		if prior == decision && status == decision+"d" {
			if err := Complete(ctx, db, tg, token); err != nil {
				slog.Warn("verification completion pending recovery", "token", token, "error", err)
			}
			return nil
		}
		return ErrStale
	}
	if prior != "" && prior != decision {
		return ErrStale
	}
	var enabled bool
	if err := db.QueryRowContext(ctx, "SELECT enabled FROM `groups` WHERE chat_id=?", chatID).Scan(&enabled); err != nil {
		return err
	}
	if !enabled {
		return ErrStale
	}
	source = approvalSource(ctx, source)
	if joinMethod == JoinMethodMute && decision == "decline" && !permanentBanRequested(ctx) {
		var err error
		if ctx, err = withMuteCooldown(ctx, db, chatID); err != nil {
			return err
		}
	}
	if _, err := db.ExecContext(ctx, "UPDATE quiz_tokens SET decision=?,decision_source=?,status='deciding' WHERE token=? AND used=0", decision, source, token); err != nil {
		return err
	}
	if err := prepareCompletion(ctx, db, token, decision); err != nil {
		return err
	}
	actionCtx := actions.WithEvent(ctx, db, "verify:"+token)
	method := "approveChatJoinRequest"
	if decision == "decline" {
		method = "declineChatJoinRequest"
	}
	member, err := tg.GetChatMember(ctx, chatID, userID)
	if err != nil {
		_, _ = db.ExecContext(ctx, "UPDATE quiz_tokens SET status='retry',last_error=?,retry_at=UTC_TIMESTAMP()+INTERVAL 30 SECOND WHERE token=? AND used=0", err.Error(), token)
		return err
	}
	state, _ := member["status"].(string)
	if state != "member" && state != "restricted" && state != "administrator" && state != "creator" && state != "left" && state != "kicked" {
		return fmt.Errorf("member state unavailable")
	}
	if joinMethod == JoinMethodMute {
		err = decideMuted(ctx, db, tg, token, chatID, userID, decision, source, member)
		if errors.Is(err, ErrStale) {
			return err
		}
	} else if memberPresent(member) && decision == "decline" {
		return markAlreadyMember(ctx, db, token)
	} else if !memberPresent(member) {
		if decision == "approve" && source != "manual" {
			if err := checkAutomaticApproval(ctx, db, tg, token, chatID, userID); err != nil {
				if _, saveErr := db.ExecContext(ctx, "UPDATE quiz_tokens SET status='retry',last_error=?,retry_at=UTC_TIMESTAMP()+INTERVAL 30 SECOND WHERE token=? AND used=0", err.Error(), token); saveErr != nil {
					return fmt.Errorf("persist approval retry: %w", saveErr)
				}
				return err
			}
		}
		err = tg.Call(actionCtx, method, map[string]any{"chat_id": chatID, "user_id": userID}, nil)
	}
	if joinMethod != JoinMethodMute && errors.Is(err, actions.ErrUnknown) {
		member, lookupErr := tg.GetChatMember(ctx, chatID, userID)
		state, _ := member["status"].(string)
		if lookupErr == nil && decision == "approve" && (state == "member" || state == "administrator" || state == "creator" || state == "restricted" && member["is_member"] == true) {
			err = actions.Confirm(actionCtx, method, map[string]any{"chat_id": chatID, "user_id": userID}, true)
		}
	}
	if err != nil {
		_, _ = db.ExecContext(ctx, "UPDATE quiz_tokens SET status='retry',last_error=?,retry_at=UTC_TIMESTAMP()+INTERVAL 30 SECOND WHERE token=? AND used=0", err.Error(), token)
		return err
	}
	if joinMethod != JoinMethodMute && decision == "approve" {
		if err := releaseLeftoverMute(ctx, db, tg, token, chatID, userID); err != nil {
			slog.Warn("leftover verification mute pending manual release", "token", token, "error", err)
		}
	}
	_, err = db.ExecContext(ctx, "UPDATE quiz_tokens SET used=1,status=?,last_error=NULL,retry_at=NULL WHERE token=? AND used=0", decision+"d", token)
	if err == nil {
		if completionErr := Complete(ctx, db, tg, token); completionErr != nil {
			slog.Warn("verification completion pending recovery", "token", token, "error", completionErr)
		}
	}
	return err
}

// decideMuted carries out a decision for a member who joined directly and was
// muted: approval lifts the mute, anything else removes the member until the
// cooldown ends.
func decideMuted(ctx context.Context, db *database.DB, tg *telegram.Client, token string, chatID, userID int64, decision, source string, member map[string]any) error {
	state, _ := member["status"].(string)
	if decision == "approve" {
		if source != "manual" {
			if err := checkAutomaticApproval(ctx, db, tg, token, chatID, userID); err != nil {
				return err
			}
		}
		return restoreMember(ctx, db, tg, token, chatID, userID, member)
	}
	if state == "creator" || state == "administrator" {
		return markAlreadyMember(ctx, db, token)
	}
	plan, err := frozenPlan(ctx, db, token)
	if err != nil {
		return err
	}
	return removeMember(ctx, db, tg, token, chatID, userID, member, plan.CooldownUntil, plan.PermanentBan)
}

// markAlreadyMember ends a verification whose decline no longer applies
// because the user is a full member, and reports it as stale.
func markAlreadyMember(ctx context.Context, db *database.DB, token string) error {
	if _, err := db.ExecContext(ctx, "UPDATE quiz_tokens SET used=1,status='already_member' WHERE token=?", token); err != nil {
		return err
	}
	if err := QueueMessageCleanup(ctx, db, token); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "UPDATE verification_completions SET status='superseded' WHERE token=?", token); err != nil {
		return err
	}
	return ErrStale
}
