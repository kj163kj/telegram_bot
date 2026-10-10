ALTER TABLE admins ADD COLUMN authorization_source VARCHAR(16) NOT NULL DEFAULT 'manual';
ALTER TABLE group_bot_admins ADD COLUMN notify_enabled TINYINT NOT NULL DEFAULT 1;
