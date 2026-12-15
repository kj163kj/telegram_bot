-- Keep Telegram's native discussion threads for all existing pairs.
ALTER TABLE discussion_settings ADD COLUMN comments_enabled TINYINT(1) NOT NULL DEFAULT 1;
