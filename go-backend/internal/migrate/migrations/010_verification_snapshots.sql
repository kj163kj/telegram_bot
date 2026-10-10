ALTER TABLE quiz_tokens ADD COLUMN question_snapshot JSON NULL;
ALTER TABLE quiz_tokens ADD COLUMN required_correct_snapshot INT NULL;
ALTER TABLE quiz_tokens ADD COLUMN status VARCHAR(32) NOT NULL DEFAULT 'pending';
ALTER TABLE quiz_tokens ADD COLUMN decision VARCHAR(16) NULL;
ALTER TABLE quiz_tokens ADD COLUMN last_error TEXT NULL;
ALTER TABLE quiz_tokens ADD COLUMN retry_at DATETIME NULL;
CREATE TABLE IF NOT EXISTS verification_current (
    chat_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    token VARCHAR(64) NOT NULL,
    PRIMARY KEY (chat_id,user_id),
    UNIQUE KEY uq_current_token (token)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
INSERT IGNORE INTO verification_current (chat_id,user_id,token)
SELECT chat_id,user_id,token FROM (
    SELECT chat_id,user_id,token,ROW_NUMBER() OVER (PARTITION BY chat_id,user_id ORDER BY created_at DESC,token DESC) AS rn
    FROM quiz_tokens WHERE used=0
) attempts WHERE rn=1;
UPDATE quiz_tokens q LEFT JOIN verification_current c ON c.token=q.token
SET q.used=1,q.status='superseded' WHERE q.used=0 AND c.token IS NULL;
UPDATE quiz_tokens SET status='legacy_completed' WHERE used=1 AND status='pending';
CREATE TABLE IF NOT EXISTS verification_cooldowns (
    chat_id BIGINT NOT NULL,user_id BIGINT NOT NULL,until_at DATETIME NOT NULL,
    PRIMARY KEY (chat_id,user_id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE TABLE IF NOT EXISTS moderation_reviews (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    event_key VARCHAR(128) NOT NULL,
    chat_id BIGINT NOT NULL,user_id BIGINT NOT NULL,message_id BIGINT NOT NULL,
    evidence TEXT NOT NULL,result_json JSON NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'pending',
    assigned_to BIGINT NULL, resolution TEXT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uq_review_event (event_key),
    KEY idx_review_status (status,created_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
