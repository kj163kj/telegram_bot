package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/telegram"
)

func (r *Runtime) retentionMaintenance(ctx context.Context) error {
	queries := []string{
		"DELETE FROM rate_limit_decisions WHERE created_at<UTC_TIMESTAMP()-INTERVAL 90 DAY AND NOT EXISTS (SELECT 1 FROM telegram_update_queue q WHERE q.group_id=rate_limit_decisions.chat_id AND q.status IN ('pending','processing','failed','needs_review')) LIMIT 1000",
		"DELETE FROM admin_sessions WHERE expires_at<UTC_TIMESTAMP()-INTERVAL 1 DAY OR revoked_at<UTC_TIMESTAMP()-INTERVAL 1 DAY LIMIT 1000",
		"DELETE FROM captcha_consumed WHERE expires_at<UTC_TIMESTAMP()-INTERVAL 1 DAY LIMIT 1000",
		"DELETE FROM notification_outbox WHERE status='done' AND updated_at<UTC_TIMESTAMP()-INTERVAL 7 DAY LIMIT 1000",
		"DELETE FROM notification_outbox WHERE status='failed' AND updated_at<UTC_TIMESTAMP()-INTERVAL 7 DAY LIMIT 1000",
		"DELETE FROM safety_join_events WHERE created_at<UTC_TIMESTAMP()-INTERVAL 1 DAY LIMIT 1000",
		"DELETE FROM safety_message_events WHERE created_at<UTC_TIMESTAMP()-INTERVAL 48 HOUR LIMIT 1000",
		"DELETE FROM member_observation WHERE joined_at<UTC_TIMESTAMP()-INTERVAL 1 DAY LIMIT 1000",
		"DELETE FROM moderation_penalties WHERE created_at<UTC_TIMESTAMP()-INTERVAL 90 DAY AND NOT EXISTS (SELECT 1 FROM moderation_reviews r WHERE r.source='appeal' AND JSON_UNQUOTE(JSON_EXTRACT(r.result_json,'$.penalty_id'))=moderation_penalties.id AND r.status IN ('pending','in_progress')) LIMIT 1000",
		"DELETE FROM moderation_message_log WHERE created_at<UTC_TIMESTAMP()-INTERVAL 48 HOUR LIMIT 1000",
		"DELETE FROM bot_result_messages WHERE created_at<UTC_TIMESTAMP()-INTERVAL 48 HOUR LIMIT 1000",
		"DELETE FROM message_processing WHERE status='done' AND created_at<UTC_TIMESTAMP()-INTERVAL 48 HOUR LIMIT 1000",
		"DELETE FROM content_jobs WHERE status IN ('done','superseded') AND updated_at<UTC_TIMESTAMP()-INTERVAL 48 HOUR LIMIT 1000",
		"DELETE FROM content_jobs WHERE status='failed' AND updated_at<UTC_TIMESTAMP()-INTERVAL 7 DAY LIMIT 1000",
		"DELETE FROM message_versions WHERE updated_at<UTC_TIMESTAMP()-INTERVAL 48 HOUR AND NOT EXISTS (SELECT 1 FROM content_jobs j WHERE j.chat_id=message_versions.chat_id AND j.message_id=message_versions.message_id AND j.status IN ('pending','processing','failed','needs_review')) AND NOT EXISTS (SELECT 1 FROM moderation_reviews r WHERE r.chat_id=message_versions.chat_id AND r.message_id=message_versions.message_id AND r.status IN ('pending','in_progress')) LIMIT 1000",
		"DELETE FROM ai_call_results WHERE created_at<UTC_TIMESTAMP()-INTERVAL 90 DAY AND NOT EXISTS (SELECT 1 FROM content_jobs j WHERE j.event_key=ai_call_results.event_key AND j.status IN ('pending','processing')) LIMIT 1000",
		"DELETE FROM warning_events WHERE status='done' AND (revoked_at IS NOT NULL OR consumed_at IS NOT NULL) AND created_at<UTC_TIMESTAMP()-INTERVAL 90 DAY LIMIT 1000",
		"DELETE FROM warning_revocations WHERE created_at<UTC_TIMESTAMP()-INTERVAL 90 DAY LIMIT 1000",
		// The verify:<token> guards look tokens up by primary key; comparing
		// against CONCAT(token) instead scans every unfinished completion
		// for each candidate row.
		"DELETE FROM action_ledger WHERE status='succeeded' AND updated_at<UTC_TIMESTAMP()-INTERVAL 90 DAY AND NOT EXISTS (SELECT 1 FROM content_jobs j WHERE j.event_key=action_ledger.event_key AND j.status IN ('pending','processing')) AND NOT EXISTS (SELECT 1 FROM moderation_reviews r WHERE (CONCAT('review:',r.id)=action_ledger.event_key OR action_ledger.event_key LIKE CONCAT('review:',r.id,':%')) AND r.status IN ('pending','in_progress')) AND NOT EXISTS (SELECT 1 FROM warning_events e WHERE e.event_key=action_ledger.event_key AND e.status='pending') AND NOT EXISTS (SELECT 1 FROM quiz_tokens q WHERE q.token=SUBSTRING(action_ledger.event_key,8) AND action_ledger.event_key LIKE 'verify:%' AND q.used=0) AND NOT EXISTS (SELECT 1 FROM verification_completions c WHERE c.token=SUBSTRING_INDEX(SUBSTRING(action_ledger.event_key,8),':',1) AND action_ledger.event_key LIKE 'verify:%' AND action_ledger.event_key IN (CONCAT('verify:',c.token),CONCAT('verify:',c.token,':completion')) AND c.status NOT IN ('done','superseded')) AND NOT EXISTS (SELECT 1 FROM notification_outbox n WHERE CONCAT('notice:',n.event_key)=action_ledger.event_key AND n.status IN ('pending','needs_review')) AND NOT EXISTS (SELECT 1 FROM telegram_update_queue q WHERE CONCAT('update:',q.update_id)=action_ledger.event_key AND q.status IN ('pending','processing')) LIMIT 1000",
		"DELETE FROM admin_logs WHERE created_at<UTC_TIMESTAMP()-INTERVAL 90 DAY LIMIT 1000",
		"DELETE FROM ai_verdict_cache WHERE expires_at<UTC_TIMESTAMP() LIMIT 1000",
		"DELETE FROM keyword_cooldowns WHERE available_at<UTC_TIMESTAMP()-INTERVAL 1 DAY LIMIT 1000",
		"DELETE FROM verification_cooldowns WHERE until_at<UTC_TIMESTAMP()-INTERVAL 1 DAY LIMIT 1000",
		"DELETE FROM command_confirmations WHERE status IN ('done','cancelled') AND updated_at<UTC_TIMESTAMP()-INTERVAL 90 DAY LIMIT 1000",
		"DELETE FROM command_confirmations WHERE status='pending' AND expires_at<UTC_TIMESTAMP()-INTERVAL 1 DAY LIMIT 1000",
		"DELETE FROM member_leave_events WHERE status='done' AND updated_at<UTC_TIMESTAMP()-INTERVAL 90 DAY LIMIT 1000",
		"DELETE FROM deleted_account_cleanups WHERE created_at<UTC_TIMESTAMP()-INTERVAL 180 DAY LIMIT 1000",
		"DELETE FROM dban_history_jobs WHERE status IN ('done','failed') AND updated_at<UTC_TIMESTAMP()-INTERVAL 30 DAY LIMIT 1000",
		"DELETE FROM bot_message_delete_queue WHERE status='failed' AND updated_at<UTC_TIMESTAMP()-INTERVAL 7 DAY LIMIT 1000",
		"UPDATE moderation_reviews SET evidence='',result_json=JSON_OBJECT('redacted',true) WHERE status IN ('resolved','rejected') AND updated_at<UTC_TIMESTAMP()-INTERVAL 7 DAY AND evidence<>'' LIMIT 1000",
		"UPDATE review_reporters SET reason='' WHERE review_id IN (SELECT id FROM (SELECT DISTINCT r.id FROM moderation_reviews r JOIN review_reporters p ON p.review_id=r.id WHERE r.status IN ('resolved','rejected') AND r.updated_at<UTC_TIMESTAMP()-INTERVAL 7 DAY AND p.reason<>'' ORDER BY r.id LIMIT 1000) expired) AND reason<>''",
		"DELETE FROM quiz_tokens WHERE used=1 AND messages_cleanup_queued=1 AND status IN ('passed','failed','approved','declined','superseded','legacy_completed','expired','already_member') AND expires_at<UTC_TIMESTAMP()-INTERVAL 1 DAY AND NOT EXISTS (SELECT 1 FROM verification_completions c WHERE c.token=quiz_tokens.token AND c.status NOT IN ('done','superseded')) LIMIT 1000",
		"DELETE FROM verification_completions WHERE status IN ('done','superseded') AND updated_at<UTC_TIMESTAMP()-INTERVAL 7 DAY AND NOT EXISTS (SELECT 1 FROM quiz_tokens q WHERE q.token=verification_completions.token) LIMIT 1000",
		"DELETE FROM verification_current WHERE NOT EXISTS (SELECT 1 FROM quiz_tokens q WHERE q.token=verification_current.token) LIMIT 1000",
	}
	for _, query := range queries {
		if _, err := r.db.ExecContext(ctx, query); err != nil {
			return fmt.Errorf("retention maintenance: %w", err)
		}
	}
	r.messageControlCache.PruneExpired()
	r.keywordReplyCache.PruneExpired()
	r.keywordRuleCache.PruneExpired()
	r.spamSettingsCache.PruneExpired()
	r.spamRulesCache.PruneExpired()
	r.moderationCache.PruneExpired()
	r.groupTouchMu.Lock()
	for id, at := range r.groupTouches {
		if time.Since(at) > time.Hour {
			delete(r.groupTouches, id)
		}
	}
	r.groupTouchMu.Unlock()
	return nil
}

func (r *Runtime) checkWebhook(ctx context.Context) error {
	var info map[string]any
	if err := r.tg.Call(ctx, "getWebhookInfo", nil, &info); err != nil {
		return err
	}
	site, err := r.store.Setting(ctx, "site_url", "")
	if err != nil {
		return err
	}
	if info["url"] != r.webhookURL(site, r.botAPI.mode()) {
		return fmt.Errorf("webhook URL differs from configured site")
	}
	if connections := telegram.Int64(info["max_connections"]); connections != webhookMaxConnections {
		return fmt.Errorf("webhook delivers over %d connections, want %d: updates may arrive out of order", connections, webhookMaxConnections)
	}
	if telegram.Int64(info["last_error_date"]) > time.Now().Add(-5*time.Minute).Unix() {
		return fmt.Errorf("Telegram reports a recent webhook delivery error")
	}
	return nil
}

func (r *Runtime) businessHealth(w http.ResponseWriter, req *http.Request) {
	ctx, cancel := context.WithTimeout(req.Context(), 3*time.Second)
	defer cancel()
	state := map[string]any{"ok": true, "service": "go-bot"}
	status := http.StatusOK
	if r.db.LockHealth() != nil {
		state["ok"] = false
		state["locks"] = "unavailable"
		status = 503
	}
	if r.db.PingContext(ctx) != nil {
		state["ok"] = false
		status = 503
		state["database"] = "unavailable"
	} else {
		state["database"] = "ready"
		tasks, err := r.queryMaps(ctx, "SELECT task_name,heartbeat_at,success_at,failures FROM task_heartbeats ORDER BY task_name")
		if err != nil {
			state["ok"] = false
			status = 503
		} else {
			state["tasks"] = tasks
		}
		var ready int
		args := []any{"message_delete", "notifications", "verification_expiry", "scheduled_restrictions", "webhook"}
		for i := 0; i < contentWorkerCount(); i++ {
			args = append(args, fmt.Sprintf("content_worker_%d", i))
		}
		if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM task_heartbeats WHERE task_name IN ("+strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+") AND heartbeat_at>=UTC_TIMESTAMP()-INTERVAL 2 MINUTE AND last_error IS NULL", args...).Scan(&ready); err != nil || ready != len(args) {
			state["ok"] = false
			status = 503
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(state)
}

func contentWorkerCount() int {
	n := envInt("BOT_AI_WORKERS", 4)
	if n < 1 {
		return 1
	}
	if n > 16 {
		return 16
	}
	return n
}

func (r *Runtime) businessMetrics(w http.ResponseWriter, req *http.Request) {
	ctx, cancel := context.WithTimeout(req.Context(), 3*time.Second)
	defer cancel()
	queries := map[string]string{
		"telegram_pending":      "SELECT COUNT(*) FROM telegram_update_queue WHERE status='pending'",
		"telegram_failed":       "SELECT COUNT(*) FROM telegram_update_queue WHERE status='failed'",
		"content_pending":       "SELECT COUNT(*) FROM content_jobs WHERE status IN ('pending','processing')",
		"content_failed":        "SELECT COUNT(*) FROM content_jobs WHERE status='failed'",
		"reviews_pending":       "SELECT COUNT(*) FROM moderation_reviews WHERE status IN ('pending','in_progress')",
		"actions_unknown":       "SELECT COUNT(*) FROM action_ledger WHERE status IN ('running','unknown')",
		"deletion_failed":       "SELECT COUNT(*) FROM bot_message_delete_queue WHERE status='failed'",
		"ai_calls_today":        "SELECT COALESCE(SUM(call_count),0) FROM ai_model_usage WHERE usage_day=UTC_DATE()",
		"ai_failures_today":     "SELECT COALESCE(SUM(failure_count),0) FROM ai_model_usage WHERE usage_day=UTC_DATE()",
		"ai_latency_ms_today":   "SELECT COALESCE(SUM(latency_ms),0) FROM ai_model_usage WHERE usage_day=UTC_DATE()",
		"reviews_resolved_7d":   "SELECT COUNT(*) FROM moderation_reviews WHERE status IN ('resolved','rejected') AND updated_at>=UTC_TIMESTAMP()-INTERVAL 7 DAY",
		"reviews_rejected_7d":   "SELECT COUNT(*) FROM moderation_reviews WHERE status='rejected' AND updated_at>=UTC_TIMESTAMP()-INTERVAL 7 DAY",
		"penalties_reversed_7d": "SELECT COUNT(*) FROM moderation_penalties WHERE reversed_at>=UTC_TIMESTAMP()-INTERVAL 7 DAY",
	}
	// Content jobs of a group run one at a time, each waiting for the AI.
	// These show whether that order makes messages wait behind others.
	for name, query := range contentQueueMetrics {
		queries[name] = query
	}
	for name, query := range queries {
		var count int64
		if err := r.db.QueryRowContext(ctx, query).Scan(&count); err == nil {
			fmt.Fprintf(w, "nmverify_%s %d\n", name, count)
		}
	}
	for name, value := range r.tg.Metrics() {
		fmt.Fprintf(w, "nmverify_telegram_%s %d\n", name, value)
	}
}

var contentQueueMetrics = map[string]string{
	"content_oldest_wait_seconds":    "SELECT COALESCE(TIMESTAMPDIFF(SECOND,MIN(created_at),UTC_TIMESTAMP()),0) FROM content_jobs WHERE status IN ('pending','processing')",
	"content_max_group_backlog":      "SELECT COALESCE(MAX(n),0) FROM (SELECT COUNT(*) n FROM content_jobs WHERE status IN ('pending','processing') GROUP BY chat_id) backlog",
	"content_max_latency_seconds_1h": "SELECT COALESCE(MAX(TIMESTAMPDIFF(SECOND,created_at,updated_at)),0) FROM content_jobs WHERE status IN ('done','superseded') AND updated_at>=UTC_TIMESTAMP()-INTERVAL 1 HOUR",
}
