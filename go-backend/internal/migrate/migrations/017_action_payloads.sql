ALTER TABLE action_ledger ADD COLUMN payload_json JSON NULL;
ALTER TABLE warning_events ADD COLUMN consumed_at DATETIME NULL;
CREATE TABLE IF NOT EXISTS warning_revocations (
    event_key VARCHAR(128) PRIMARY KEY,chat_id BIGINT NOT NULL,user_id BIGINT NOT NULL,
    remaining_count INT NOT NULL,created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
