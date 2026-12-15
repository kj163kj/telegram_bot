-- Scope the automation to the exact pair. Linking a different channel
-- must never transfer button destinations or pin preferences to it.
CREATE TABLE IF NOT EXISTS discussion_settings (
    chat_id BIGINT NOT NULL,
    channel_id BIGINT NOT NULL,
    enabled TINYINT(1) NOT NULL DEFAULT 0,
    auto_pin TINYINT(1) NOT NULL DEFAULT 1,
    buttons_enabled TINYINT(1) NOT NULL DEFAULT 0,
    button_columns TINYINT NOT NULL DEFAULT 2,
    buttons JSON NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    updated_at DATETIME NOT NULL,
    PRIMARY KEY (chat_id, channel_id),
    KEY discussion_channel (channel_id, enabled, buttons_enabled)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
