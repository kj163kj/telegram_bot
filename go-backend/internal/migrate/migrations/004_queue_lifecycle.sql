ALTER TABLE telegram_update_queue
    ADD COLUMN processed_at DATETIME NULL,
    ADD COLUMN last_error TEXT NULL;

ALTER TABLE telegram_update_queue
    ADD INDEX idx_telegram_update_queue_retention (status, processed_at);
