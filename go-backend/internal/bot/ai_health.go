package bot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"
)

// AI models are used in a fixed order: the primary while it works, the backup
// while the primary is down, and none while both are down. A failed call marks
// its model down at once. Down models are not called by message checks; a
// probe every minute calls each down primary or backup and marks it available
// on the first success. The super admins hear of every change of the model in
// use. While no model is available, AI checks are skipped and messages pass
// unreviewed, counted per group as an "AI 不可用" outage.

// errAIUnavailable means no model was called: none is set up, or the primary
// and the backup are both down.
var errAIUnavailable = errors.New("AI 不可用")

// aiProbeInterval is how often down models are probed.
var aiProbeInterval = time.Minute

const aiProbeText = "connection test"

const (
	aiServingPrimary = "primary"
	aiServingBackup  = "backup"
	aiServingNone    = "none"
	aiServingOff     = "off" // No primary model is set up.
)

type aiChainModel struct {
	item      map[string]any
	id        int64
	name      string
	down      bool
	lastError string
}

// aiChain is the configured primary and backup models with their health.
type aiChain struct {
	primary *aiChainModel
	backup  *aiChainModel
}

func (c aiChain) serving() string {
	switch {
	case c.primary == nil:
		return aiServingOff
	case !c.primary.down:
		return aiServingPrimary
	case c.backup != nil && !c.backup.down:
		return aiServingBackup
	}
	return aiServingNone
}

// usable lists the models a check may call, in order.
func (c aiChain) usable() []*aiChainModel {
	if c.primary == nil {
		return nil
	}
	models := make([]*aiChainModel, 0, 2)
	for _, model := range []*aiChainModel{c.primary, c.backup} {
		if model != nil && !model.down {
			models = append(models, model)
		}
	}
	return models
}

func (c aiChain) unavailableReason() string {
	if c.primary == nil {
		return "未启用 AI 模型"
	}
	reasons := []string{fmt.Sprintf("主模型 %s：%s", c.primary.name, c.primary.lastError)}
	if c.backup != nil {
		reasons = append(reasons, fmt.Sprintf("备用模型 %s：%s", c.backup.name, c.backup.lastError))
	}
	return strings.Join(reasons, "；")
}

// loadAIChain reads the primary model, the backup (only while a primary
// exists, so switching the primary off switches AI review off) and their
// health.
func loadAIChain(ctx context.Context, q rowQuerier) (aiChain, error) {
	var chain aiChain
	primary, err := queryMapsWith(ctx, q, "SELECT * FROM ai_models WHERE active=1 ORDER BY id DESC LIMIT 1")
	if err != nil || len(primary) == 0 {
		return chain, err
	}
	chain.primary = newAIChainModel(primary[0])
	backup, err := queryMapsWith(ctx, q, "SELECT * FROM ai_models WHERE backup=1 AND active=0 AND id<>? ORDER BY id DESC LIMIT 1", chain.primary.id)
	if err != nil {
		return aiChain{}, err
	}
	ids := []any{chain.primary.id}
	if len(backup) > 0 {
		chain.backup = newAIChainModel(backup[0])
		ids = append(ids, chain.backup.id)
	}
	rows, err := q.QueryContext(ctx, "SELECT model_id,COALESCE(last_error,'') FROM ai_model_health WHERE down_since IS NOT NULL AND model_id IN (?"+strings.Repeat(",?", len(ids)-1)+")", ids...)
	if err != nil {
		return aiChain{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var lastError string
		if err := rows.Scan(&id, &lastError); err != nil {
			return aiChain{}, err
		}
		for _, model := range []*aiChainModel{chain.primary, chain.backup} {
			if model != nil && model.id == id {
				model.down, model.lastError = true, lastError
			}
		}
	}
	return chain, rows.Err()
}

func newAIChainModel(item map[string]any) *aiChainModel {
	return &aiChainModel{item: item, id: int64(intValue(item["id"], 0)), name: stringValue(item["name"])}
}

// markAIModelDown records a failed call or probe. down_since keeps the time
// of the first failure.
func (r *Runtime) markAIModelDown(ctx context.Context, modelID int64, cause error) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO ai_model_health (model_id,down_since,last_error,last_probe_at) VALUES (?,UTC_TIMESTAMP(),?,UTC_TIMESTAMP())
ON DUPLICATE KEY UPDATE down_since=COALESCE(down_since,VALUES(down_since)),last_error=VALUES(last_error),last_probe_at=VALUES(last_probe_at)`, modelID, truncate(cause.Error(), 1000))
	return err
}

func (r *Runtime) markAIModelUp(ctx context.Context, modelID int64) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO ai_model_health (model_id,down_since,last_error,last_probe_at) VALUES (?,NULL,NULL,UTC_TIMESTAMP())
ON DUPLICATE KEY UPDATE down_since=NULL,last_error=NULL,last_probe_at=VALUES(last_probe_at)`, modelID)
	return err
}

// recordAIHealth stores a call result for a model and announces any change
// of the model in use. It runs on its own short deadline so that a check
// close to its own deadline still records what it learned.
func (r *Runtime) recordAIHealth(ctx context.Context, modelID int64, cause error) {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var err error
	if cause != nil {
		err = r.markAIModelDown(saveCtx, modelID, cause)
	} else {
		err = r.markAIModelUp(saveCtx, modelID)
	}
	if err != nil {
		slog.Warn("record AI model health", "model_id", modelID, "error", err)
		return
	}
	if err := r.syncAIServing(saveCtx); err != nil {
		slog.Warn("update AI serving state", "error", err)
	}
}

// probeAIModels calls each down primary or backup once, then announces any
// change of the model in use. When both come back in the same round the
// primary is used. Run every minute.
func (r *Runtime) probeAIModels(ctx context.Context) error {
	chain, err := loadAIChain(ctx, r.db)
	if err != nil {
		return err
	}
	for _, model := range []*aiChainModel{chain.primary, chain.backup} {
		if model == nil || !model.down {
			continue
		}
		_, callErr := r.callAIModel(ctx, aiProbeText, nil, model.item)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if callErr != nil {
			err = r.markAIModelDown(ctx, model.id, callErr)
		} else {
			slog.Info("AI model available again", "model_id", model.id, "model", model.name)
			err = r.markAIModelUp(ctx, model.id)
		}
		if err != nil {
			return err
		}
	}
	return r.syncAIServing(ctx)
}

type aiServingState struct {
	serving    string
	primaryID  sql.NullInt64
	backupID   sql.NullInt64
	backupDown bool
	generation int64
	outageSecs sql.NullInt64
}

// syncAIServing compares the model in use with the one last announced and,
// on a change, notifies the super admins. While a model is in use, the open
// per-group outages are closed; the announcement of a recovery counts the
// checks they skipped. The state row lock makes each change announced once.
func (r *Runtime) syncAIServing(ctx context.Context) error {
	return r.db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO ai_service_state (id) VALUES (1)"); err != nil {
			return err
		}
		var old aiServingState
		if err := tx.QueryRowContext(ctx, "SELECT serving,primary_id,backup_id,backup_down,generation,TIMESTAMPDIFF(SECOND,outage_started_at,UTC_TIMESTAMP()) FROM ai_service_state WHERE id=1 FOR UPDATE").
			Scan(&old.serving, &old.primaryID, &old.backupID, &old.backupDown, &old.generation, &old.outageSecs); err != nil {
			return err
		}
		chain, err := loadAIChain(ctx, tx)
		if err != nil {
			return err
		}
		next := chain.serving()
		skipped := 0
		if next == aiServingPrimary || next == aiServingBackup {
			if err := tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(failed_checks),0) FROM ai_review_outages WHERE open_chat_id IS NOT NULL").Scan(&skipped); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE ai_review_outages SET open_chat_id=NULL,resolved_at=UTC_TIMESTAMP() WHERE open_chat_id IS NOT NULL"); err != nil {
				return err
			}
		}
		text := aiServingNotice(old, chain, next, skipped)
		generation := old.generation
		if text != "" {
			generation++
			if err := notifySuperAdmins(ctx, tx, fmt.Sprintf("ai-service:%d", generation), text); err != nil {
				return err
			}
		}
		var primaryID, backupID any
		backupDown := false
		if chain.primary != nil {
			primaryID = chain.primary.id
		}
		if chain.backup != nil {
			backupID, backupDown = chain.backup.id, chain.backup.down
		}
		_, err = tx.ExecContext(ctx, `UPDATE ai_service_state SET
outage_started_at=CASE WHEN ?<>'none' THEN NULL WHEN serving='none' THEN outage_started_at ELSE UTC_TIMESTAMP() END,
changed_at=IF(serving<>?,UTC_TIMESTAMP(),changed_at),
serving=?,primary_id=?,backup_id=?,backup_down=?,generation=? WHERE id=1`, next, next, next, primaryID, backupID, boolInt(backupDown), generation)
		return err
	})
}

// aiServingNotice is the announcement of a change of the model in use, or ""
// when there is nothing to announce. Switching AI review on or off by setting
// up or removing the primary model is not announced, unless the model set up
// is already down.
func aiServingNotice(old aiServingState, chain aiChain, next string, skipped int) string {
	if next == aiServingOff || old.serving == aiServingOff && next != aiServingNone {
		return ""
	}
	primary := chain.primary
	backupName := func() string { return html.EscapeString(chain.backup.name) }
	samePair := old.primaryID.Valid && old.primaryID.Int64 == primary.id && (chain.backup == nil && !old.backupID.Valid || chain.backup != nil && old.backupID.Valid && old.backupID.Int64 == chain.backup.id)
	if next == old.serving {
		if next == aiServingPrimary && samePair && chain.backup != nil && old.backupDown && !chain.backup.down {
			return fmt.Sprintf("✅ <b>备用模型已恢复</b>\n备用模型：<b>%s</b>", backupName())
		}
		return ""
	}
	switch next {
	case aiServingBackup:
		if old.serving == aiServingNone {
			return aiRecoveredNotice(chain, next, old.outageSecs, skipped)
		}
		return fmt.Sprintf("⚠️ <b>主模型不可用，已切换到备用模型</b>\n主模型：<b>%s</b>\n原因：<code>%s</code>\n备用模型：<b>%s</b>\n<blockquote>每分钟探测一次主模型，恢复后自动切回并通知。</blockquote>",
			html.EscapeString(primary.name), html.EscapeString(truncate(primary.lastError, 300)), backupName())
	case aiServingPrimary:
		if old.serving == aiServingNone {
			return aiRecoveredNotice(chain, next, old.outageSecs, skipped)
		}
		return fmt.Sprintf("✅ <b>主模型可用，已切回主模型</b>\n主模型：<b>%s</b>", html.EscapeString(primary.name))
	}
	lines := []string{"⚠️ <b>AI 不可用</b>", fmt.Sprintf("主模型：<b>%s</b>\n原因：<code>%s</code>", html.EscapeString(primary.name), html.EscapeString(truncate(primary.lastError, 300)))}
	if chain.backup != nil {
		lines = append(lines, fmt.Sprintf("备用模型：<b>%s</b>\n原因：<code>%s</code>", backupName(), html.EscapeString(truncate(chain.backup.lastError, 300))))
	} else {
		lines = append(lines, "备用模型：未设置")
	}
	lines = append(lines, "<blockquote>恢复之前，所有群的消息不经过 AI 审核，直接放行。这不是 AI 的判定结果，无需逐条复核。每分钟探测一次，AI 恢复后会再通知。</blockquote>")
	return strings.Join(lines, "\n")
}

func aiRecoveredNotice(chain aiChain, next string, outageSecs sql.NullInt64, skipped int) string {
	model, role := chain.primary, "主模型"
	if next == aiServingBackup {
		model, role = chain.backup, "备用模型"
	}
	text := fmt.Sprintf("✅ <b>AI 已恢复</b>\n当前使用：<b>%s</b>（%s）", html.EscapeString(model.name), role)
	if outageSecs.Valid {
		text += fmt.Sprintf("\n不可用约 <b>%s</b>，期间共 <b>%d</b> 次检查未经 AI 审核。", outageDuration(time.Duration(outageSecs.Int64)*time.Second), skipped)
	}
	switch {
	case next == aiServingBackup:
		text += fmt.Sprintf("\n<blockquote>主模型 %s 仍不可用，每分钟继续探测，恢复后自动切回。</blockquote>", html.EscapeString(chain.primary.name))
	case chain.backup != nil && chain.backup.down:
		text += fmt.Sprintf("\n<blockquote>备用模型 %s 仍不可用，每分钟继续探测。</blockquote>", html.EscapeString(chain.backup.name))
	}
	return text
}

// notifySuperAdmins queues text for every active super admin who has linked
// a Telegram account.
func notifySuperAdmins(ctx context.Context, tx *sql.Tx, key, text string) error {
	rows, err := tx.QueryContext(ctx, "SELECT telegram_user_id FROM admins WHERE role='super_admin' AND active=1 AND telegram_user_id IS NOT NULL ORDER BY id")
	if err != nil {
		return err
	}
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if id != 0 {
			ids = append(ids, id)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(ids) == 0 {
		slog.Warn("no super admin with a Telegram account to notify about AI availability")
	}
	for _, id := range ids {
		payload := map[string]any{"chat_id": id, "text": text, "parse_mode": "HTML"}
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO notification_outbox (event_key,chat_id,payload_json) VALUES (?,?,?)", fmt.Sprintf("%s:%d", key, id), 0, mustJSON(payload)); err != nil {
			return err
		}
	}
	return nil
}
