CREATE TABLE IF NOT EXISTS action_ledger (
    event_key VARCHAR(128) NOT NULL,
    step_key CHAR(64) NOT NULL,
    method VARCHAR(64) NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'pending',
    result_json JSON NULL,last_error TEXT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    PRIMARY KEY (event_key,step_key), KEY idx_actions_status (status,updated_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
