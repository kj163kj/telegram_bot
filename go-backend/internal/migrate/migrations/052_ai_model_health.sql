-- The circuit breaker is replaced by a health flag per model. A failed call
-- marks the model down and calls go to the backup, or nowhere, until a probe
-- every minute finds it working again. The old breaker table is no longer
-- read and is kept only so the previous release can still run after a rollback.
CREATE TABLE IF NOT EXISTS ai_model_health (
    model_id BIGINT PRIMARY KEY,
    down_since DATETIME NULL,
    last_error TEXT NULL,
    last_probe_at DATETIME NULL,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

-- One row. serving is primary, backup, none or off, as last announced to the
-- super admins, so each change is announced once.
CREATE TABLE IF NOT EXISTS ai_service_state (
    id TINYINT PRIMARY KEY,
    serving VARCHAR(16) NOT NULL DEFAULT 'primary',
    primary_id BIGINT NULL,
    backup_id BIGINT NULL,
    backup_down TINYINT NOT NULL DEFAULT 0,
    outage_started_at DATETIME NULL,
    generation BIGINT NOT NULL DEFAULT 0,
    changed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

INSERT IGNORE INTO ai_service_state (id) VALUES (1);
