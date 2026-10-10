CREATE TABLE task_heartbeats (task_name VARCHAR(64) PRIMARY KEY,heartbeat_at DATETIME NOT NULL,success_at DATETIME,last_error TEXT,failures BIGINT NOT NULL DEFAULT 0) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE INDEX idx_processing_retention ON message_processing (status,created_at);
