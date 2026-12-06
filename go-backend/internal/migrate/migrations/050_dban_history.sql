-- /dban with a count or all: the Telegram user account finds the member
-- messages and the bot deletes them, in the background. One row per such
-- /dban. requested is the number of latest messages, or 0 for all of them.
-- (The statement splitter is not comment aware: no semicolons or quotes here.)
CREATE TABLE IF NOT EXISTS dban_history_jobs (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    event_key VARCHAR(160) NOT NULL,
    chat_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    reply_message_id BIGINT NOT NULL,
    requested INT NOT NULL DEFAULT 0,
    target_name VARCHAR(1024) NOT NULL DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'pending',
    attempts INT NOT NULL DEFAULT 0,
    found INT NOT NULL DEFAULT 0,
    deleted INT NOT NULL DEFAULT 0,
    note TEXT NULL,
    next_attempt_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uq_dban_history_event (event_key),
    KEY idx_dban_history_due (status, next_attempt_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
