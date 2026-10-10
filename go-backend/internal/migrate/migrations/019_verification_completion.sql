CREATE TABLE verification_completions (
 token VARCHAR(128) PRIMARY KEY,
 payload_json JSON NOT NULL,
 status VARCHAR(24) NOT NULL DEFAULT 'pending',
 attempts INT NOT NULL DEFAULT 0,
 retry_at DATETIME NULL,
 last_error TEXT NULL,
 created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
 KEY idx_completion_due(status,retry_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
ALTER TABLE quiz_tokens ADD COLUMN request_event_key VARCHAR(128) NULL,
 ADD UNIQUE KEY idx_verification_request_event(request_event_key);
