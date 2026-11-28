-- AI verdicts reused for identical messages in the same group for two hours.
-- Only hashes and the verdict are kept, never the message text.
CREATE TABLE IF NOT EXISTS ai_verdict_cache (
    cache_key CHAR(64) NOT NULL PRIMARY KEY,
    chat_id BIGINT NOT NULL,
    content_hash CHAR(64) NOT NULL,
    result_json JSON NOT NULL,
    hits INT NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at DATETIME NOT NULL,
    KEY idx_ai_verdict_cache_content (chat_id, content_hash),
    KEY idx_ai_verdict_cache_expires (expires_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
