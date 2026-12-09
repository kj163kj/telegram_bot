package verification

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

// How a verification began; stored per token in quiz_tokens.join_method.
const (
	JoinMethodRequest = "request" // a Telegram join request
	JoinMethodMute    = "mute"    // joined directly, muted until verified
)

// snapshotSource marks a member_restriction_snapshots row the verification
// owns. A moderation mute applied later takes the row over.
const snapshotSource = "verification"

// The member permissions managed here, the same set the bot's moderation uses.
var permissionFields = []string{
	"can_send_messages", "can_send_audios", "can_send_documents", "can_send_photos",
	"can_send_videos", "can_send_video_notes", "can_send_voice_notes", "can_send_polls",
	"can_send_other_messages", "can_add_web_page_previews", "can_change_info",
	"can_invite_users", "can_pin_messages", "can_manage_topics",
}

// removalMinimum is how soon an earlier timed restriction must end for
// restoreMember to treat it as over instead of restoring it.
const removalMinimum = 2 * time.Minute

func allPermissions(allowed bool) map[string]any {
	result := make(map[string]any, len(permissionFields))
	for _, field := range permissionFields {
		result[field] = allowed
	}
	return result
}

func permissionsMatch(member, want map[string]any) bool {
	for _, field := range permissionFields {
		if (member[field] == true) != (want[field] == true) {
			return false
		}
	}
	return true
}

func lockRestriction(ctx context.Context, db *database.DB, chatID, userID int64) (func(), error) {
	return db.AcquireLock(ctx, database.ScopedLockName("restriction", fmt.Sprintf("%d:%d", chatID, userID)), 5*time.Second)
}

// MuteMember mutes a member who joined without a join request until the
// verification passes. The caller holds the member lock. It reports whether
// the member is now muted: administrators and members who already left are
// not. The snapshot keeps the member's own restriction from before the first
// mute, so approval restores exactly that and a retry cannot mistake the
// verification mute for it.
func MuteMember(ctx context.Context, db *database.DB, tg *telegram.Client, token string, chatID, userID int64) (bool, error) {
	release, err := lockRestriction(ctx, db, chatID, userID)
	if err != nil {
		return false, err
	}
	defer release()
	member, err := tg.GetChatMember(ctx, chatID, userID)
	if err != nil {
		return false, err
	}
	state, _ := member["status"].(string)
	if state == "creator" || state == "administrator" || !memberPresent(member) {
		return false, nil
	}
	muted := allPermissions(false)
	// A regular member has no restriction of their own: approval lifts every
	// individual restriction. A restricted member keeps theirs.
	prior, priorUntil := allPermissions(true), int64(0)
	keep := "permissions_json=VALUES(permissions_json),prior_until=VALUES(prior_until)"
	if state == "restricted" {
		for _, field := range permissionFields {
			prior[field] = member[field] == true
		}
		priorUntil = telegram.Int64(member["until_date"])
		// Still restricted under an earlier verification snapshot (a retry, or
		// a rejoin while muted): its prior state is the original one.
		keep = "permissions_json=IF(source=VALUES(source),permissions_json,VALUES(permissions_json)),prior_until=IF(source=VALUES(source),prior_until,VALUES(prior_until))"
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO member_restriction_snapshots (chat_id,user_id,permissions_json,applied_permissions_json,prior_until,source) VALUES (?,?,?,?,?,?)
ON DUPLICATE KEY UPDATE `+keep+`,applied_permissions_json=VALUES(applied_permissions_json),source=VALUES(source)`, chatID, userID, mustJSON(prior), mustJSON(muted), priorUntil, snapshotSource); err != nil {
		return false, err
	}
	if state == "restricted" && permissionsMatch(member, muted) && telegram.Int64(member["until_date"]) == 0 {
		return true, nil
	}
	if err := tg.RestrictChatMember(actions.WithEvent(ctx, db, "verify:"+token+":mute"), chatID, userID, muted, nil); err != nil {
		return false, err
	}
	return true, nil
}

// restoreMember lifts the verification mute after approval. The caller holds
// the member lock. Only a mute the verification still owns is changed: a
// moderation mute applied meanwhile, or restrictions an administrator
// changed in Telegram, stay as they are.
func restoreMember(ctx context.Context, db *database.DB, tg *telegram.Client, token string, chatID, userID int64, member map[string]any) error {
	release, err := lockRestriction(ctx, db, chatID, userID)
	if err != nil {
		return err
	}
	defer release()
	var raw, appliedRaw []byte
	var priorUntil int64
	var source string
	err = db.QueryRowContext(ctx, "SELECT permissions_json,applied_permissions_json,prior_until,source FROM member_restriction_snapshots WHERE chat_id=? AND user_id=?", chatID, userID).Scan(&raw, &appliedRaw, &priorUntil, &source)
	if errors.Is(err, sql.ErrNoRows) || err == nil && source != snapshotSource {
		return nil
	}
	if err != nil {
		return err
	}
	var prior, applied map[string]any
	if json.Unmarshal(raw, &prior) != nil || json.Unmarshal(appliedRaw, &applied) != nil {
		return fmt.Errorf("invalid restriction snapshot")
	}
	state, _ := member["status"].(string)
	if state != "restricted" || !permissionsMatch(member, applied) || telegram.Int64(member["until_date"]) != 0 {
		// Nothing of the mute is left (the member was unmuted, left or was
		// banned), or someone else has changed it since.
		return forgetSnapshot(ctx, db, chatID, userID)
	}
	permissions := make(map[string]any, len(permissionFields))
	for _, field := range permissionFields {
		permissions[field] = prior[field] == true
	}
	var until *time.Time
	if priorUntil != 0 {
		if priorUntil > time.Now().Add(removalMinimum).Unix() {
			value := time.Unix(priorUntil, 0)
			until = &value
		} else {
			// The earlier restriction has ended or is about to.
			permissions = allPermissions(true)
		}
	}
	if err := tg.RestrictChatMember(actions.WithEvent(ctx, db, "verify:"+token+":unmute"), chatID, userID, permissions, until); err != nil {
		return err
	}
	return forgetSnapshot(ctx, db, chatID, userID)
}

// removeMember removes a member who did not pass, banned until the cooldown
// ends: the ban lasts exactly the group's cooldown, unless that is shorter
// than the shortest ban Telegram can take safely. A permanent ban, chosen by
// an administrator, has no end. The caller holds the
// member lock. A member who already left is banned for the cooldown by
// Complete, and a banned one is left alone.
func removeMember(ctx context.Context, db *database.DB, tg *telegram.Client, token string, chatID, userID int64, member map[string]any, cooldownUntil *time.Time, permanent bool) error {
	state, _ := member["status"].(string)
	// "restricted" includes a member who left while muted.
	if permanent && (state == "member" || state == "restricted") {
		if err := tg.BanChatMemberUntil(actions.WithEvent(ctx, db, "verify:"+token+":remove:permanent"), chatID, userID, nil, false); err != nil {
			return err
		}
	} else if state == "member" || state == "restricted" {
		until := time.Now().UTC().Add(tg.ShortestRestriction())
		if cooldownUntil != nil && cooldownUntil.After(until) {
			until = *cooldownUntil
		}
		// The deadline names the step: a retry after a short cooldown has run
		// out needs a fresh deadline, not the frozen one.
		actionCtx := actions.WithEvent(ctx, db, fmt.Sprintf("verify:%s:remove:%d", token, until.Unix()))
		if err := tg.BanChatMemberUntil(actionCtx, chatID, userID, &until, false); err != nil {
			return err
		}
	}
	// A ban clears restrictions, so the snapshot has nothing left to restore.
	return forgetSnapshot(ctx, db, chatID, userID)
}

// releaseLeftoverMute lifts a verification mute that outlived its own
// verification: a member who left while muted and was then let in through a
// join request would otherwise stay muted. It does nothing without such a
// snapshot, so the join request flow is unchanged for everyone else.
func releaseLeftoverMute(ctx context.Context, db *database.DB, tg *telegram.Client, token string, chatID, userID int64) error {
	var owned int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM member_restriction_snapshots WHERE chat_id=? AND user_id=? AND source=?", chatID, userID, snapshotSource).Scan(&owned); err != nil || owned == 0 {
		return err
	}
	member, err := tg.GetChatMember(ctx, chatID, userID)
	if err != nil {
		return err
	}
	return restoreMember(ctx, db, tg, token, chatID, userID, member)
}

func forgetSnapshot(ctx context.Context, db *database.DB, chatID, userID int64) error {
	_, err := db.ExecContext(ctx, "DELETE FROM member_restriction_snapshots WHERE chat_id=? AND user_id=? AND source=?", chatID, userID, snapshotSource)
	return err
}

// withMuteCooldown gives every declined muted verification the group's
// cooldown, manual rejections included: the member is removed and stays out
// until it ends. Automatic paths already pass their own cooldown.
func withMuteCooldown(ctx context.Context, db *database.DB, chatID int64) (context.Context, error) {
	policy, _ := ctx.Value(completionKey{}).(completionPolicy)
	if policy.Cooldown > 0 {
		return ctx, nil
	}
	settings, err := store.New(db, time.Second).GroupSettings(ctx, chatID)
	if err != nil {
		return ctx, err
	}
	minutes, _ := strconv.Atoi(settings["cooldown_minutes"])
	if minutes <= 0 {
		minutes = 10
	}
	if minutes > 30*24*60 {
		minutes = 30 * 24 * 60
	}
	return WithCompletion(ctx, policy.Kind, minutes*60), nil
}

// frozenPlan reads the completion plan frozen before the decision: the
// cooldown deadline, or a permanent ban.
func frozenPlan(ctx context.Context, db *database.DB, token string) (completionPlan, error) {
	var plan completionPlan
	var raw []byte
	if err := db.QueryRowContext(ctx, "SELECT payload_json FROM verification_completions WHERE token=?", token).Scan(&raw); err != nil {
		return plan, err
	}
	err := json.Unmarshal(raw, &plan)
	return plan, err
}

func mustJSON(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}
