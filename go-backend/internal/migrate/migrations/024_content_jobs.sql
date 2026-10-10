CREATE TABLE message_versions (
    chat_id BIGINT NOT NULL, message_id BIGINT NOT NULL, update_id BIGINT NOT NULL,
    event_key VARCHAR(255) NOT NULL,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    PRIMARY KEY (chat_id,message_id), INDEX idx_message_version_time (updated_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE TABLE content_jobs (
    id BIGINT PRIMARY KEY AUTO_INCREMENT, event_key VARCHAR(255) NOT NULL UNIQUE,
    chat_id BIGINT NOT NULL, message_id BIGINT NOT NULL, payload_json JSON NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'pending', attempts INT NOT NULL DEFAULT 0,
    available_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, lease_owner VARCHAR(64), lease_until DATETIME,
    last_error TEXT, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    INDEX idx_content_claim (status,available_at,id), INDEX idx_content_order (chat_id,status,id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE TABLE ai_call_results (
    event_key VARCHAR(255) NOT NULL, prompt_key VARCHAR(64) NOT NULL,
    result_json JSON NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (event_key,prompt_key)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
ALTER TABLE ai_models ADD COLUMN timeout_seconds INT NOT NULL DEFAULT 15;
ALTER TABLE ai_models ADD COLUMN daily_call_limit INT NOT NULL DEFAULT 10000;
CREATE TABLE ai_model_usage (
    model_id BIGINT NOT NULL, usage_day DATE NOT NULL,
    call_count INT NOT NULL DEFAULT 0, failure_count INT NOT NULL DEFAULT 0, latency_ms BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (model_id,usage_day)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE TABLE ai_model_breakers (
    model_id BIGINT PRIMARY KEY, consecutive_failures INT NOT NULL DEFAULT 0,
    open_until DATETIME, last_error TEXT,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
