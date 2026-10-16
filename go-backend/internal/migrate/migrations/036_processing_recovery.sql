CREATE TABLE rate_limit_decisions (
 event_key VARCHAR(128) PRIMARY KEY,
 chat_id BIGINT NOT NULL,
 user_id BIGINT NOT NULL,
 triggered BOOLEAN NOT NULL,
 settings_json JSON NOT NULL,
 created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 KEY idx_rate_decision_retention(created_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
ALTER TABLE bot_message_delete_queue ADD COLUMN evidence_event_key VARCHAR(128) NULL;
ALTER TABLE moderation_reviews ADD COLUMN decision_generation INT NOT NULL DEFAULT 0;
CREATE TABLE review_decision_history (
 id BIGINT PRIMARY KEY AUTO_INCREMENT,
 review_id BIGINT NOT NULL,
 generation INT NOT NULL,
 decision_json JSON NOT NULL,
 decision_error TEXT NULL,
 actor_id BIGINT NOT NULL,
 created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 UNIQUE KEY uq_review_generation(review_id,generation)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
