ALTER TABLE quiz_tokens
    ADD COLUMN messages_cleanup_queued BOOLEAN NOT NULL DEFAULT FALSE,
    ADD INDEX idx_verification_message_cleanup (messages_cleanup_queued, used, expires_at);
