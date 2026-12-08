package bot

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/verification"
)

// join_gate_mode values. A join request always runs the verification it
// starts; the mode decides only what happens to members who join directly.
const (
	joinGateRequest = "join_request" // direct joins are left to Telegram's own settings
	joinGateMute    = "mute_on_join" // direct joins are muted until verified
)

// handleDirectJoin starts a verification for a member who joined without a
// join request, in a group whose join gate mutes new members. The member
// stays muted until the verification passes.
func (r *Runtime) handleDirectJoin(ctx context.Context, event *ChatMemberEvent) error {
	user, chat := event.NewChatMember.User, event.Chat
	// Only supergroups can restrict a member.
	if user.IsBot || user.ID == 0 || chat.Type != "supergroup" {
		return nil
	}
	// A member let in through a join request was verified (or approved by an
	// administrator) on the way in.
	if event.ViaJoinRequest || event.InviteLink != nil && event.InviteLink.CreatesJoinRequest {
		return nil
	}
	if status := event.NewChatMember.Status; status == "creator" || status == "administrator" {
		return nil
	}
	// The cached settings keep a join cheap in groups that use join requests.
	settings, err := r.groupSettings(ctx, chat.ID)
	if err != nil {
		return err
	}
	if settings["join_gate_mode"] != joinGateMute {
		return nil
	}
	if enabled, err := r.groupEnabled(ctx, chat.ID); err != nil || !enabled {
		return err
	}
	mode := firstNonEmpty(settings["verification_mode"], "full_quiz")
	requireChannel := truthy(settings["require_channel_join"])
	if mode == "auto_approve" && !requireChannel {
		return nil // nothing to verify, as a join request would be approved at once
	}
	if mode == "auto_approve" {
		mode = "turnstile_only"
	}
	// An administrator who adds someone vouches for them.
	if event.From.ID != 0 && event.From.ID != user.ID && isChatAdmin(ctx, r.tg, chat.ID, event.From.ID) {
		return nil
	}
	release, err := verification.Lock(ctx, r.db, chat.ID, user.ID)
	if err != nil {
		return err
	}
	defer release()
	if err := r.upsertGroup(ctx, chat); err != nil {
		return err
	}
	if err := r.log(ctx, "verification", "direct_join", chat.ID, user, map[string]any{"result": "received"}); err != nil {
		return err
	}
	cooldownMinutes := intSetting(settings, "cooldown_minutes", 10)
	expires := intSetting(settings, "quiz_expires_minutes", 15)
	var cooldownUntil time.Time
	err = r.db.QueryRowContext(ctx, "SELECT until_at FROM verification_cooldowns WHERE user_id=? AND chat_id=?", user.ID, chat.ID).Scan(&cooldownUntil)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && time.Until(cooldownUntil.UTC()) >= time.Second {
		return r.removeDuringCooldown(ctx, chat, user, cooldownUntil.UTC(), settings)
	}
	token, err := r.directJoinToken(ctx, event, mode, expires)
	if err != nil || token == "" {
		return err
	}
	muted, err := verification.MuteMember(ctx, r.db, r.tg, token, chat.ID, user.ID)
	if err != nil {
		return err
	}
	if !muted {
		// Left again, or promoted, before the mute: there is no one to verify.
		if _, err := r.db.ExecContext(ctx, "UPDATE quiz_tokens SET used=1,status='superseded' WHERE token=? AND used=0", token); err != nil {
			return err
		}
		return verification.QueueMessageCleanup(ctx, r.db, token)
	}
	// The member cannot be messaged privately before they open the bot; the
	// group message links to the private chat instead.
	return r.sendVerificationInvites(ctx, token, chat, user, 0, settings, expires, cooldownMinutes)
}

// directJoinToken returns the verification for this join: the current one if
// the member is rejoining during it, otherwise a new one. It returns no token
// when the member was admitted by a verification that has just finished.
func (r *Runtime) directJoinToken(ctx context.Context, event *ChatMemberEvent, mode string, expires int) (string, error) {
	user, chatID := event.NewChatMember.User, event.Chat.ID
	token, err := newToken()
	if err != nil {
		return "", err
	}
	joinedAt := event.Date
	if joinedAt <= 0 {
		joinedAt = time.Now().Unix()
	}
	var superseded []string
	err = r.db.InTx(ctx, func(tx *sql.Tx) error {
		var existing, decision string
		var pending bool
		// The same update again (a retry): continue its verification, if open.
		lookupErr := tx.QueryRowContext(ctx, "SELECT token,used=0,COALESCE(decision,'') FROM quiz_tokens WHERE request_event_key=?", actions.Event(ctx)).Scan(&existing, &pending, &decision)
		if lookupErr == nil {
			token = ""
			if pending && decision != "approve" {
				token = existing
			}
			return nil
		}
		if !errors.Is(lookupErr, sql.ErrNoRows) {
			return lookupErr
		}
		var method string
		var recent bool
		lookupErr = tx.QueryRowContext(ctx, `SELECT q.token,q.join_method,COALESCE(q.decision,''),
	q.used=0 AND (q.expires_at>UTC_TIMESTAMP() OR COALESCE(q.decision,'')<>''),
	q.used=1 AND q.status='approved' AND COALESCE(d.created_at>=FROM_UNIXTIME(?)-INTERVAL 10 MINUTE,0)
FROM verification_current c JOIN quiz_tokens q ON q.token=c.token LEFT JOIN verification_completions d ON d.token=q.token
WHERE c.chat_id=? AND c.user_id=? FOR UPDATE`, joinedAt, chatID, user.ID).Scan(&existing, &method, &decision, &pending, &recent)
		switch {
		case errors.Is(lookupErr, sql.ErrNoRows):
		case lookupErr != nil:
			return lookupErr
		case pending && method == verification.JoinMethodMute:
			// Rejoining keeps the current challenge and deadline. An approval
			// being carried out finishes on its own and lifts the mute.
			token = ""
			if decision != "approve" {
				token = existing
			}
			return nil
		case recent:
			// Admitted by a verification that has just finished, such as an
			// approved join request whose update carried no join request marker.
			token = ""
			return nil
		}
		rows, err := tx.QueryContext(ctx, "SELECT token FROM quiz_tokens WHERE chat_id=? AND user_id=? AND used=0 FOR UPDATE", chatID, user.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var old string
			if err := rows.Scan(&old); err != nil {
				rows.Close()
				return err
			}
			superseded = append(superseded, old)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE quiz_tokens SET used=1,status='superseded' WHERE chat_id=? AND user_id=? AND used=0", chatID, user.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO quiz_tokens (token,user_id,chat_id,tg_user_chat_id,username,first_name,verification_mode,expires_at,request_event_key,join_method) VALUES (?,?,?,?,?,?,?,UTC_TIMESTAMP()+INTERVAL ? MINUTE,?,?)`, token, user.ID, chatID, user.ID, nullString(user.Username), nullString(user.FirstName), mode, expires, nullString(actions.Event(ctx)), verification.JoinMethodMute); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO verification_current (chat_id,user_id,token) VALUES (?,?,?) ON DUPLICATE KEY UPDATE token=VALUES(token)`, chatID, user.ID, token)
		return err
	})
	if err != nil {
		return "", err
	}
	for _, old := range superseded {
		if err := verification.QueueMessageCleanup(ctx, r.db, old); err != nil {
			return "", err
		}
	}
	return token, nil
}

// removeDuringCooldown removes a member who joined directly while still in a
// verification cooldown, until the cooldown ends.
func (r *Runtime) removeDuringCooldown(ctx context.Context, chat Chat, user User, until time.Time, settings map[string]string) error {
	if minimum := time.Now().UTC().Add(r.tg.ShortestRestriction()); until.Before(minimum) {
		until = minimum
	}
	if err := r.tg.BanChatMemberUntil(ctx, chat.ID, user.ID, &until, false); err != nil {
		return err
	}
	if err := r.log(ctx, "verification", "direct_join", chat.ID, user, map[string]any{"result": "cooldown", "action": "ban"}); err != nil {
		return err
	}
	remaining := int(math.Ceil(time.Until(until).Minutes()))
	text := render(settings["group_cooldown_message"], templateValues(user, chat.Title, map[string]any{"remaining": remaining}))
	if text != "" {
		_, _ = r.send(ctx, chat.ID, text, map[string]any{"parse_mode": "HTML"})
	}
	return nil
}
