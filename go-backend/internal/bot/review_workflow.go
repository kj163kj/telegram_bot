package bot

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/reviewcase"
	"telegram-verify/go-backend/internal/telegram"
	"time"
)

var errReviewBlocked = errors.New("review requires a new authorized decision")

func (r *Runtime) persistReport(ctx context.Context, state reportState, evidence, version string) (int64, error) {
	key := fmt.Sprintf("report:%d:%d:%x", state.ChatID, state.MessageID, sha256.Sum256([]byte(evidence)))
	var id int64
	err := r.db.InTx(ctx, func(tx *sql.Tx) error {
		if version != "" {
			if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO message_versions (chat_id,message_id,update_id,event_key) VALUES (?,?,0,?)", state.ChatID, state.MessageID, version); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json,evidence_version,source) VALUES (?,?,?,?,?,'{}',?,'report')", key, state.ChatID, state.TargetID, state.MessageID, truncate(evidence, 16000), version); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT id FROM moderation_reviews WHERE event_key=?", key).Scan(&id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT IGNORE INTO review_reporters (review_id,user_id,reason) VALUES (?,?,?)", id, state.ReporterID, truncate(state.Reason, 4000))
		return err
	})
	return id, err
}

func (r *Runtime) handlePersistentReportCallback(ctx context.Context, callback *CallbackQuery) error {
	parts := strings.Split(callback.Data, ":")
	if len(parts) != 3 {
		return nil
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return nil
	}
	rows, err := r.queryMaps(ctx, "SELECT * FROM moderation_reviews WHERE id=? AND source='report'", id)
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return r.tg.AnswerCallback(ctx, callback.ID, "工单已不存在", true)
	}
	row := rows[0]
	chatID := telegram.Int64(row["chat_id"])
	if enabled, err := r.groupEnabled(ctx, chatID); err != nil || !enabled {
		return r.tg.AnswerCallback(ctx, callback.ID, "群功能已停用", true)
	}
	r.moderationCache.Delete(chatID)
	settings, err := r.moderationSettings(ctx, chatID)
	if err != nil {
		return err
	}
	role := r.operatorRole(ctx, chatID, &Message{Chat: Chat{ID: chatID}, From: &callback.From})
	if !truthy(settings["report_enabled"]) {
		return r.tg.AnswerCallback(ctx, callback.ID, "举报功能已停用", true)
	}
	if parts[2] == "4" {
		if !roleAllowed(settings, "report", role) || callback.Message == nil || callback.Message.Chat.ID != chatID {
			return r.tg.AnswerCallback(ctx, callback.ID, "无权追加举报", true)
		}
		if stringValue(row["status"]) != "pending" && stringValue(row["status"]) != "in_progress" {
			return r.tg.AnswerCallback(ctx, callback.ID, "该工单已结束", true)
		}
		_, err := r.db.ExecContext(ctx, "INSERT IGNORE INTO review_reporters (review_id,user_id,reason) VALUES (?,?,'按钮举报')", id, callback.From.ID)
		if err != nil {
			return err
		}
		return r.tg.AnswerCallback(ctx, callback.ID, "已合并到举报工单", false)
	}
	if role != "admin" && role != "super_admin" {
		return r.tg.AnswerCallback(ctx, callback.ID, "仅管理员可处理", true)
	}
	action := map[string]string{"1": "delete_kick", "2": "warn", "3": "delete"}[parts[2]]
	if action == "" {
		return nil
	}
	err = reviewcase.Submit(ctx, r.db, id, reviewcase.Actor{Kind: "telegram", ID: callback.From.ID}, reviewcase.Decision{Status: "resolved", Resolution: "Telegram 管理员处置", Action: action})
	if errors.Is(err, reviewcase.ErrConflict) {
		return r.tg.AnswerCallback(ctx, callback.ID, err.Error(), true)
	}
	if err != nil {
		return err
	}
	return r.tg.AnswerCallback(ctx, callback.ID, "已认领，正在处理", false)
}

func (r *Runtime) processReviewDecisions(ctx context.Context) error {
	rows, err := r.queryMaps(ctx, "SELECT id FROM moderation_reviews WHERE decision_status='pending' AND decision_retry_at<=UTC_TIMESTAMP() ORDER BY id LIMIT 25")
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := r.executeReviewDecision(ctx, telegram.Int64(row["id"])); err != nil {
			return err
		}
	}
	return r.syncReviewNotices(ctx)
}

func (r *Runtime) reviewActorAllowed(ctx context.Context, row map[string]any) (bool, error) {
	chatID, actorID := telegram.Int64(row["chat_id"]), telegram.Int64(row["assigned_to"])
	if stringValue(row["assigned_kind"]) == "telegram" {
		// Report tickets follow the report feature switch; AI, appeal and
		// safety tickets handled from a Telegram notice only need a group admin.
		if stringValue(row["source"]) == "report" {
			r.moderationCache.Delete(chatID)
			settings, err := r.moderationSettings(ctx, chatID)
			if err != nil {
				return false, err
			}
			if !truthy(settings["report_enabled"]) {
				return false, nil
			}
		}
		role := r.operatorRole(ctx, chatID, &Message{Chat: Chat{ID: chatID}, From: &User{ID: actorID}})
		return role == "admin" || role == "super_admin", nil
	}
	admin, err := r.store.AdminByID(ctx, actorID)
	if err != nil {
		return false, err
	}
	if admin == nil || !admin.Active {
		return false, nil
	}
	allowed, err := r.store.CanAccessChat(ctx, *admin, chatID)
	if err != nil || !allowed {
		return false, err
	}
	if admin.Role == "super_admin" || admin.AuthorizationSource != "telegram" || admin.TelegramUserID == nil {
		return true, nil
	}
	var source string
	if err := r.db.QueryRowContext(ctx, "SELECT source FROM group_bot_admins WHERE chat_id=? AND user_id=? AND active=1 AND backend_authorized=1", chatID, *admin.TelegramUserID).Scan(&source); err != nil {
		return false, err
	}
	if source == "manual" {
		return true, nil
	}
	member, err := r.tg.GetChatMember(ctx, chatID, *admin.TelegramUserID)
	if err != nil {
		return false, err
	}
	return member["status"] == "administrator" || member["status"] == "creator", nil
}

func (r *Runtime) executeReviewDecision(ctx context.Context, id int64) error {
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("review", fmt.Sprint(id)), 0)
	if errors.Is(err, database.ErrLockUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	rows, err := r.queryMaps(ctx, "SELECT * FROM moderation_reviews WHERE id=? AND decision_status='pending'", id)
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return nil
	}
	row := rows[0]
	var decision reviewcase.Decision
	if err := json.Unmarshal([]byte(stringValue(row["decision_json"])), &decision); err != nil {
		return err
	}
	ctx = actions.WithEvent(ctx, r.db, reviewcase.EventKey(id, intValue(row["decision_generation"], 0)))
	chatID, userID := telegram.Int64(row["chat_id"]), telegram.Int64(row["user_id"])
	ctx, memberRelease, err := r.lockMemberOperation(ctx, chatID, userID)
	if err != nil {
		return err
	}
	defer memberRelease()
	enabled, err := r.groupEnabled(ctx, chatID)
	if err == nil && !enabled {
		err = fmt.Errorf("%w: 群功能已停用", errReviewBlocked)
	}
	if err == nil {
		allowed, checkErr := r.reviewActorAllowed(ctx, row)
		err = checkErr
		if err == nil && !allowed {
			err = fmt.Errorf("%w: 操作者授权已撤销或无法确认", errReviewBlocked)
		}
	}
	if err == nil && (decision.Action == "unmute" || decision.Action == "unban" || decision.Action == "unwarn") {
		err = r.checkAppealReversal(ctx, row, decision.Action)
	}
	// 判为正常 does nothing to the member or the message, so it needs no
	// member check; this also lets admins close tickets about other admins.
	touchesMember := decision.DeleteMessage || (decision.Action != "" && decision.Action != "none")
	alreadyBanned := false
	if err == nil && touchesMember && decision.Action != "unmute" && decision.Action != "unban" && decision.Action != "unwarn" {
		if version := stringValue(row["evidence_version"]); version != "" && telegram.Int64(row["message_id"]) > 0 {
			ctx = context.WithValue(ctx, messageGuardKey{}, messageGuard{chatID, telegram.Int64(row["message_id"]), version})
			err = r.checkMessageCurrent(ctx)
		}
		if err == nil {
			standing, lookupErr := r.memberStanding(ctx, chatID, userID)
			switch standing {
			case standingBanned:
				alreadyBanned = true
			case standingAdmin:
				err = fmt.Errorf("%w: 目标是群管理员", errReviewBlocked)
			case standingUnknown:
				err = fmt.Errorf("%w: 无法向 Telegram 确认目标身份", errReviewBlocked)
				if lookupErr != nil {
					err = fmt.Errorf("无法向 Telegram 确认目标身份：%w", lookupErr)
				}
			}
		}
	}
	// A banned member keeps the ban: the message is still removed, but a mute,
	// warning or kick is skipped because it would lift or weaken the ban.
	skipPenalty := alreadyBanned && !banAction(decision.Action)
	deleteReviewed := func() error {
		if telegram.Int64(row["message_id"]) <= 0 || stringValue(row["evidence_version"]) == "" {
			return fmt.Errorf("消息证据版本不可确认")
		}
		deleteErr := r.deleteMessageErr(ctx, chatID, telegram.Int64(row["message_id"]))
		// Someone else removed the message first: the penalty still applies.
		if messageAlreadyDeleted(deleteErr) {
			return nil
		}
		return deleteErr
	}
	if err == nil {
		switch decision.Action {
		case "delete", "delete_kick":
			err = deleteReviewed()
			if err == nil && decision.Action == "delete_kick" && !skipPenalty {
				_, err = r.applyContentAction(ctx, chatID, userID, "kick", 0, decision.Resolution)
			}
		case "unmute":
			err = r.unrestrict(ctx, chatID, userID)
		case "unban":
			member, checkErr := r.tg.GetChatMember(ctx, chatID, userID)
			err = checkErr
			if err == nil && member["status"] != "kicked" && member["status"] != "left" {
				err = fmt.Errorf("成员状态已变化，请人工核对")
			}
			if err == nil {
				err = r.tg.UnbanChatMember(ctx, chatID, userID)
			}
		case "unwarn":
			var data struct {
				PenaltyID int64 `json:"penalty_id"`
			}
			err = json.Unmarshal([]byte(stringValue(row["result_json"])), &data)
			var originalEvent string
			if err == nil {
				err = r.db.QueryRowContext(ctx, "SELECT event_key FROM moderation_penalties WHERE id=?", data.PenaltyID).Scan(&originalEvent)
			}
			if err == nil {
				_, err = r.removeSpecificWarning(ctx, chatID, userID, originalEvent)
			}
		default:
			if decision.DeleteMessage {
				err = deleteReviewed()
			}
			if err == nil && !skipPenalty {
				_, err = r.applyContentAction(ctx, chatID, userID, decision.Action, decision.Minutes, decision.Resolution)
			}
		}
	}
	finishCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err != nil {
		state := "pending"
		if errors.Is(err, actions.ErrUnknown) {
			state = "needs_review"
		} else if !retryable(err) || intValue(row["decision_attempts"], 0) >= 7 || errors.Is(err, errStaleMessage) || errors.Is(err, errReviewBlocked) {
			state = "failed"
		}
		delay := retryAfter(err)
		if delay < 30*time.Second {
			delay = 30 * time.Second
		}
		_, saveErr := r.db.ExecContext(finishCtx, "UPDATE moderation_reviews SET decision_status=?,decision_error=?,decision_attempts=decision_attempts+1,decision_retry_at=UTC_TIMESTAMP()+INTERVAL ? SECOND WHERE id=?", state, truncate(err.Error(), 1000), int64(delay.Seconds())+1, id)
		return saveErr
	}
	penaltySkipped := skipPenalty && decision.Action != "delete" && decision.Action != "none" && decision.Action != ""
	if penaltySkipped {
		decision.Resolution = strings.TrimSpace(decision.Resolution + "（成员已被封禁，未重复处罚）")
	}
	return r.db.InTx(finishCtx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(finishCtx, "UPDATE moderation_reviews SET status=?,decision_status='done',decision_error=NULL,resolution=IF(?,?,resolution) WHERE id=?", decision.Status, penaltySkipped, decision.Resolution, id); err != nil {
			return err
		}
		if stringValue(row["source"]) == "appeal" && (decision.Action == "unmute" || decision.Action == "unban" || decision.Action == "unwarn") {
			if _, err := tx.ExecContext(finishCtx, "UPDATE moderation_penalties SET reversed_at=UTC_TIMESTAMP() WHERE id=CAST(JSON_UNQUOTE(JSON_EXTRACT(?, '$.penalty_id')) AS UNSIGNED) AND chat_id=? AND user_id=?", row["result_json"], chatID, userID); err != nil {
				return err
			}
		}
		return reviewcase.NotifyReporters(finishCtx, tx, id, decision.Resolution)
	})
}

func (r *Runtime) checkAppealReversal(ctx context.Context, row map[string]any, action string) error {
	if stringValue(row["source"]) != "appeal" {
		return fmt.Errorf("解除限制只能通过对应处罚的申诉工单执行")
	}
	var data struct {
		PenaltyID int64 `json:"penalty_id"`
	}
	if err := json.Unmarshal([]byte(stringValue(row["result_json"])), &data); err != nil {
		return err
	}
	family := map[string]string{"unmute": "'mute','temp_mute','perm_mute'", "unban": "'ban','dban','ban_delete_all'", "unwarn": "'warn'"}[action]
	var valid, newer int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM moderation_penalties WHERE id=? AND chat_id=? AND user_id=? AND action IN ("+family+") AND reversed_at IS NULL", data.PenaltyID, row["chat_id"], row["user_id"]).Scan(&valid); err != nil {
		return err
	}
	if valid != 1 {
		return fmt.Errorf("处罚已撤销或解除动作不匹配")
	}
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM moderation_penalties WHERE id>? AND chat_id=? AND user_id=? AND action IN ("+family+") AND reversed_at IS NULL", data.PenaltyID, row["chat_id"], row["user_id"]).Scan(&newer); err != nil {
		return err
	}
	if newer > 0 {
		return fmt.Errorf("存在更新的限制，已暂停解除并保留限制")
	}
	return nil
}
