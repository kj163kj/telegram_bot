ALTER TABLE keyword_rules ADD COLUMN priority INT NOT NULL DEFAULT 0;
ALTER TABLE keyword_replies ADD COLUMN priority INT NOT NULL DEFAULT 0;
ALTER TABLE keyword_replies ADD COLUMN cooldown_seconds INT NOT NULL DEFAULT 0;
CREATE TABLE keyword_cooldowns (chat_id BIGINT NOT NULL,user_id BIGINT NOT NULL,rule_kind VARCHAR(16) NOT NULL,rule_id BIGINT NOT NULL,available_at DATETIME NOT NULL,last_event_key VARCHAR(255) NOT NULL,updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,PRIMARY KEY(chat_id,user_id,rule_kind,rule_id),INDEX idx_keyword_cooldown_time(available_at)) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
