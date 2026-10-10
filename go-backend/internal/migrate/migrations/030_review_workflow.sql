ALTER TABLE moderation_reviews
 ADD COLUMN source VARCHAR(32) NOT NULL DEFAULT 'ai',
 ADD COLUMN evidence_version VARCHAR(128) NULL,
 ADD COLUMN assigned_kind VARCHAR(16) NOT NULL DEFAULT 'backend',
 ADD COLUMN decision_json JSON NULL,
 ADD COLUMN decision_status VARCHAR(24) NULL,
 ADD COLUMN decision_attempts INT NOT NULL DEFAULT 0,
 ADD COLUMN decision_retry_at DATETIME NULL,
 ADD COLUMN decision_error TEXT NULL,
 ADD KEY idx_review_decisions(decision_status,decision_retry_at);
CREATE TABLE review_reporters (
 review_id BIGINT NOT NULL,user_id BIGINT NOT NULL,reason TEXT NOT NULL,
 created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(review_id,user_id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE TABLE moderation_penalties (
 id BIGINT PRIMARY KEY AUTO_INCREMENT,event_key VARCHAR(128) NOT NULL,
 chat_id BIGINT NOT NULL,user_id BIGINT NOT NULL,action VARCHAR(32) NOT NULL,
 reason TEXT NOT NULL,reversed_at DATETIME NULL,
 created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 UNIQUE KEY uq_penalty(event_key,chat_id,user_id,action),
 KEY idx_penalty_member(chat_id,user_id,created_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
