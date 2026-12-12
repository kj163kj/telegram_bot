-- Where the bot sends its Bot API requests and receives its updates: the
-- cloud server api.telegram.org, or a local Bot API server the bot runs
-- next to itself when the owner configures one. One row, written by the bot
-- when it switches and read by the API so both use the same server.
-- cloud_logged_out_at is when the bot last logged out of the cloud server,
-- which then refuses it for ten minutes.
CREATE TABLE IF NOT EXISTS telegram_transport_state (
    id TINYINT PRIMARY KEY,
    transport VARCHAR(16) NOT NULL DEFAULT 'cloud',
    cloud_logged_out_at DATETIME NULL,
    local_started_at DATETIME NULL,
    switched_at DATETIME NULL,
    last_error TEXT NULL,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

INSERT IGNORE INTO telegram_transport_state (id) VALUES (1);
