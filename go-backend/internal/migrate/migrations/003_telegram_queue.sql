CREATE TABLE IF NOT EXISTS telegram_update_queue (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    update_id BIGINT NOT NULL,
    shard_id INT NOT NULL,
    payload LONGTEXT NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'pending',
    attempts INT NOT NULL DEFAULT 0,
    available_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uniq_telegram_update_queue_update_id (update_id),
    INDEX idx_telegram_update_queue_poll (status, available_at, update_id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
