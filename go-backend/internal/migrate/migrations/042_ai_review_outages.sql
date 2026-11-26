CREATE TABLE IF NOT EXISTS ai_review_outages (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    chat_id BIGINT NOT NULL,
    open_chat_id BIGINT NULL,
    started_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_failed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    resolved_at DATETIME NULL,
    failed_checks INT NOT NULL DEFAULT 1,
    last_error TEXT NOT NULL,
    notified TINYINT NOT NULL DEFAULT 0,
    UNIQUE KEY uq_ai_outage_open (open_chat_id),
    KEY idx_ai_outage_chat (chat_id, started_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

UPDATE moderation_reviews SET source='ai_unavailable'
WHERE source='system' AND event_key LIKE 'ai-error:%';

UPDATE moderation_reviews
SET status='resolved', resolution='AI 不可用记录：这不是 AI 的判定，故障期间消息未经 AI 审核直接放行。已自动归档，无需人工处置。'
WHERE source='ai_unavailable' AND status IN ('pending','in_progress') AND decision_json IS NULL;
