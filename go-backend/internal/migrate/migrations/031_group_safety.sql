CREATE TABLE group_protection (
 chat_id BIGINT PRIMARY KEY,until_at DATETIME NULL,actor_id BIGINT NULL,
 version BIGINT NOT NULL DEFAULT 1,
 updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE TABLE safety_join_events (
 event_key VARCHAR(128) PRIMARY KEY,chat_id BIGINT NOT NULL,user_id BIGINT NOT NULL,
 created_at DATETIME NOT NULL,KEY idx_join_window(chat_id,created_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE TABLE member_observation (
 chat_id BIGINT NOT NULL,user_id BIGINT NOT NULL,joined_at DATETIME NOT NULL,
 PRIMARY KEY(chat_id,user_id),KEY idx_observation_cleanup(joined_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE TABLE safety_message_events (
 event_key VARCHAR(128) PRIMARY KEY,chat_id BIGINT NOT NULL,user_id BIGINT NOT NULL,
 message_id BIGINT NOT NULL,fingerprint CHAR(64) NOT NULL,
 created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 KEY idx_safety_member(chat_id,user_id,created_at),
 KEY idx_safety_duplicate(chat_id,fingerprint,created_at),KEY idx_safety_cleanup(created_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
INSERT IGNORE INTO settings (`key`,value) VALUES
 ('raid_alert_enabled','0'),('raid_window_seconds','60'),('raid_threshold','20'),
 ('observation_enabled','0'),('observation_minutes','10'),('observation_link_enabled','1'),
 ('observation_rate_per_minute','5'),('observation_action','observe'),('observation_mute_minutes','10'),
 ('duplicate_ad_enabled','0'),('duplicate_ad_threshold','3'),('duplicate_ad_action','observe');
