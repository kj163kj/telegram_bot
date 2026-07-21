ALTER TABLE message_control_settings ADD COLUMN long_text_action VARCHAR(32) NOT NULL DEFAULT 'none';
ALTER TABLE message_control_settings ADD COLUMN long_text_action_duration_seconds INT NOT NULL DEFAULT 60;
ALTER TABLE message_control_settings ADD COLUMN long_text_reply TEXT NOT NULL;
ALTER TABLE message_control_settings ADD COLUMN rate_limit_reply TEXT NOT NULL;
