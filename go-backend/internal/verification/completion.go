package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

type completionKey struct{}
type completionPolicy struct {
	Kind      string
	Cooldown  int
	Permanent bool
}

func WithCompletion(ctx context.Context, kind string, cooldownSeconds int) context.Context {
	return context.WithValue(ctx, completionKey{}, completionPolicy{Kind: kind, Cooldown: cooldownSeconds})
}

// WithPermanentBan makes a decline ban the user for good instead of for the
// cooldown: an administrator's 拒绝并永久封禁.
func WithPermanentBan(ctx context.Context) context.Context {
	return context.WithValue(ctx, completionKey{}, completionPolicy{Permanent: true})
}

func permanentBanRequested(ctx context.Context) bool {
	policy, _ := ctx.Value(completionKey{}).(completionPolicy)
	return policy.Permanent
}

type notification struct {
	Targets []int64
	Text    string
	Buttons json.RawMessage
}
type completionPlan struct {
	ChatID         int64
	UserID         int64
	PrivateID      int64
	GroupMessage   int64
	PrivateMessage int64
	Decision       string
	CooldownUntil  *time.Time
	PermanentBan   bool `json:",omitempty"`
	Notifications  []notification
	DeleteAfter    int
}

func prepareCompletion(ctx context.Context, db *database.DB, token, decision string) error {
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM verification_completions WHERE token=?", token).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	var plan completionPlan
	var username, firstName, title string
	if err := db.QueryRowContext(ctx, `SELECT q.chat_id,q.user_id,COALESCE(q.tg_user_chat_id,q.user_id),COALESCE(q.group_message_id,0),COALESCE(q.private_message_id,0),COALESCE(q.username,''),COALESCE(q.first_name,''),COALESCE(g.title,'') FROM quiz_tokens q LEFT JOIN `+"`groups`"+` g ON g.chat_id=q.chat_id WHERE token=?`, token).Scan(&plan.ChatID, &plan.UserID, &plan.PrivateID, &plan.GroupMessage, &plan.PrivateMessage, &username, &firstName, &title); err != nil {
		return err
	}
	data := store.New(db, time.Second)
	settings, err := data.GroupSettings(ctx, plan.ChatID)
	if err != nil {
		return err
	}
	policy, _ := ctx.Value(completionKey{}).(completionPolicy)
	if policy.Kind == "" && decision == "approve" {
		policy.Kind = "success"
	}
	if policy.Cooldown < 0 || policy.Cooldown > 30*24*3600 || policy.Cooldown > 0 && policy.Cooldown < 60 {
		return fmt.Errorf("invalid verification cooldown")
	}
	plan.Decision = decision
	plan.DeleteAfter = 30
	if enabled, err := data.Setting(ctx, "self_delete_enabled", "0"); err != nil {
		return err
	} else if enabled == "1" {
		text, err := data.Setting(ctx, "self_delete_minutes", "5")
		if err != nil {
			return err
		}
		minutes, err := strconv.Atoi(text)
		if err != nil || minutes < 1 || minutes > 2880 {
			return fmt.Errorf("invalid self delete duration")
		}
		plan.DeleteAfter = minutes * 60
	}
	if decision == "decline" && policy.Cooldown > 0 {
		until := time.Now().UTC().Add(time.Duration(policy.Cooldown) * time.Second)
		plan.CooldownUntil = &until
	}
	plan.PermanentBan = decision == "decline" && policy.Permanent
	label := firstName
	if username != "" {
		label = "@" + username
	}
	if label == "" {
		label = "用户"
	}
	mention := fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, plan.UserID, html.EscapeString(label))
	replace := strings.NewReplacer("{username}", mention, "{user_id}", strconv.FormatInt(plan.UserID, 10), "{group_name}", html.EscapeString(title), "{cooldown}", fmt.Sprintf("%d 分钟", policy.Cooldown/60))
	if policy.Kind != "" {
		for _, scope := range []string{"group", "private"} {
			prefix := "verification_" + policy.Kind + "_" + scope + "_"
			if settings[prefix+"enabled"] != "1" || settings[prefix+"message"] == "" {
				continue
			}
			targets := []int64{plan.ChatID}
			if scope == "private" {
				targets = []int64{plan.PrivateID}
				if plan.PrivateID != plan.UserID {
					targets = append(targets, plan.UserID)
				}
			}
			buttons := json.RawMessage(settings[prefix+"buttons"])
			if len(buttons) == 0 {
				buttons = json.RawMessage("[]")
			}
			plan.Notifications = append(plan.Notifications, notification{targets, replace.Replace(settings[prefix+"message"]), buttons})
		}
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "INSERT IGNORE INTO verification_completions (token,payload_json) VALUES (?,?)", token, string(raw))
	return err
}

// Complete runs under the verification member lock. Its payload is frozen before the decision.
func Complete(ctx context.Context, db *database.DB, tg *telegram.Client, token string) (err error) {
	var raw []byte
	var state string
	var used bool
	if err = db.QueryRowContext(ctx, "SELECT c.payload_json,c.status,q.used FROM verification_completions c JOIN quiz_tokens q ON q.token=c.token WHERE c.token=?", token).Scan(&raw, &state, &used); err != nil {
		return err
	}
	if used {
		if err = QueueMessageCleanup(ctx, db, token); err != nil {
			return err
		}
	}
	if !used || state == "done" || state == "superseded" {
		return nil
	}
	defer func() {
		if err != nil {
			state := "pending"
			var apiErr *telegram.APIError
			if errors.As(err, &apiErr) && apiErr.ErrorCode >= 400 && apiErr.ErrorCode < 500 && apiErr.ErrorCode != 429 {
				state = "failed"
			}
			if errors.Is(err, actions.ErrUnknown) {
				state = "needs_review"
			}
			delay := 30
			if errors.As(err, &apiErr) && apiErr.RetryAfter > 0 {
				delay = int(apiErr.RetryAfter.Seconds()) + 1
			}
			_, _ = db.ExecContext(ctx, "UPDATE verification_completions SET status=?,attempts=attempts+1,last_error=?,retry_at=UTC_TIMESTAMP()+INTERVAL ? SECOND WHERE token=?", state, err.Error(), delay, token)
		}
	}()
	var plan completionPlan
	if err = json.Unmarshal(raw, &plan); err != nil {
		return err
	}
	ctx = actions.WithEvent(ctx, db, "verify:"+token+":completion")
	var current string
	if err = db.QueryRowContext(ctx, "SELECT token FROM verification_current WHERE chat_id=? AND user_id=?", plan.ChatID, plan.UserID).Scan(&current); err != nil {
		return err
	}
	if current != token {
		_, err = db.ExecContext(ctx, "UPDATE verification_completions SET status='superseded' WHERE token=?", token)
		return err
	}
	if plan.Decision == "approve" {
		if _, err = db.ExecContext(ctx, "DELETE FROM verification_cooldowns WHERE chat_id=? AND user_id=?", plan.ChatID, plan.UserID); err != nil {
			return err
		}
	}
	if plan.CooldownUntil != nil && plan.CooldownUntil.After(time.Now().UTC()) {
		var enabled bool
		if err = db.QueryRowContext(ctx, "SELECT enabled FROM `groups` WHERE chat_id=?", plan.ChatID).Scan(&enabled); err != nil {
			return err
		}
		if enabled {
			if _, err = db.ExecContext(ctx, "INSERT INTO verification_cooldowns (chat_id,user_id,until_at) VALUES (?,?,?) ON DUPLICATE KEY UPDATE until_at=VALUES(until_at)", plan.ChatID, plan.UserID, *plan.CooldownUntil); err != nil {
				return err
			}
			member, lookupErr := tg.GetChatMember(ctx, plan.ChatID, plan.UserID)
			if lookupErr != nil {
				return lookupErr
			}
			status, _ := member["status"].(string)
			if status == "" {
				return fmt.Errorf("member state unavailable")
			}
			if status == "left" && time.Until(*plan.CooldownUntil) >= tg.ShortestRestriction() {
				if err = tg.BanChatMemberUntil(ctx, plan.ChatID, plan.UserID, plan.CooldownUntil, false); err != nil {
					return err
				}
			}
		}
	}
	if plan.PermanentBan {
		if err = banForGood(ctx, tg, plan.ChatID, plan.UserID); err != nil {
			return err
		}
	}
	for _, notice := range plan.Notifications {
		var buttons []map[string]string
		if err = json.Unmarshal(notice.Buttons, &buttons); err != nil {
			return err
		}
		rows := [][]map[string]string{}
		for i := 0; i < len(buttons); i += 2 {
			end := i + 2
			if end > len(buttons) {
				end = len(buttons)
			}
			rows = append(rows, buttons[i:end])
		}
		extra := map[string]any{"parse_mode": "HTML"}
		if len(rows) > 0 {
			extra["reply_markup"] = map[string]any{"inline_keyboard": rows}
		}
		var sendErr error
		for _, target := range notice.Targets {
			message, e := tg.SendMessage(ctx, target, notice.Text, extra)
			if e != nil {
				sendErr = e
				if errors.Is(e, actions.ErrUnknown) {
					return e
				}
				continue
			}
			if _, err = db.ExecContext(ctx, `INSERT IGNORE INTO bot_message_delete_queue (chat_id,message_id,delete_at) VALUES (?,?,UTC_TIMESTAMP()+INTERVAL ? SECOND)`, target, telegram.Int64(message["message_id"]), plan.DeleteAfter); err != nil {
				return err
			}
			sendErr = nil
			break
		}
		if sendErr != nil {
			return sendErr
		}
	}
	_, err = db.ExecContext(ctx, "UPDATE verification_completions SET status='done',last_error=NULL,retry_at=NULL WHERE token=?", token)
	return err
}

// banForGood bans a declined user permanently unless they are an
// administrator or already banned for good.
func banForGood(ctx context.Context, tg *telegram.Client, chatID, userID int64) error {
	member, err := tg.GetChatMember(ctx, chatID, userID)
	if err != nil {
		return err
	}
	status, _ := member["status"].(string)
	if status == "" {
		return fmt.Errorf("member state unavailable")
	}
	if status == "creator" || status == "administrator" || status == "kicked" && telegram.Int64(member["until_date"]) == 0 {
		return nil
	}
	return tg.BanChatMemberUntil(ctx, chatID, userID, nil, false)
}

func memberPresent(member map[string]any) bool {
	state, _ := member["status"].(string)
	return state == "creator" || state == "administrator" || state == "member" || state == "restricted" && member["is_member"] == true
}
