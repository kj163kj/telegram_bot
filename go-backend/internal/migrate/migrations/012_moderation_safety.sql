CREATE TABLE IF NOT EXISTS warning_events (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,event_key VARCHAR(128) NOT NULL,
    chat_id BIGINT NOT NULL,user_id BIGINT NOT NULL,reason TEXT NOT NULL,
    warning_count INT NOT NULL,status VARCHAR(16) NOT NULL DEFAULT 'pending',
    revoked_at DATETIME NULL,created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uq_warning_event (event_key,chat_id,user_id),KEY idx_warning_member (chat_id,user_id,id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE TABLE IF NOT EXISTS member_restriction_snapshots (
    chat_id BIGINT NOT NULL,user_id BIGINT NOT NULL,permissions_json JSON NOT NULL,
    applied_permissions_json JSON NOT NULL,prior_until BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (chat_id,user_id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE TABLE IF NOT EXISTS bot_result_messages (
    chat_id BIGINT NOT NULL,message_id BIGINT NOT NULL,target_user_id BIGINT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,PRIMARY KEY (chat_id,message_id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE TABLE IF NOT EXISTS message_processing (
    event_key VARCHAR(128) PRIMARY KEY,chat_id BIGINT NOT NULL,message_id BIGINT NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'pending',created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
ALTER TABLE scheduled_restriction_states ADD COLUMN applied_permissions_json JSON NULL;
ALTER TABLE group_bot_admins ADD COLUMN telegram_present TINYINT NOT NULL DEFAULT 0;
ALTER TABLE group_bot_admins ADD COLUMN management_authorized TINYINT NOT NULL DEFAULT 0;
ALTER TABLE group_bot_admins ADD COLUMN backend_authorized TINYINT NOT NULL DEFAULT 0;
UPDATE group_bot_admins SET telegram_present=1,backend_authorized=1 WHERE source='telegram' AND active=1;
