-- The Telegram user account (MTProto) that finds deleted accounts in groups.
-- It only reads the lists and the bot removes what it finds. One row, id 1.
-- The api hash, login code hash and session are encrypted with a key derived
-- from JWT_SECRET.
-- (The statement splitter is not comment aware: no semicolons or quotes here.)
CREATE TABLE IF NOT EXISTS mtproto_account (
    id TINYINT NOT NULL PRIMARY KEY,
    api_id INT NOT NULL DEFAULT 0,
    api_hash TEXT NULL,
    phone VARCHAR(32) NOT NULL DEFAULT '',
    phone_code_hash TEXT NULL,
    session MEDIUMTEXT NULL,
    status VARCHAR(24) NOT NULL DEFAULT 'logged_out',
    account_user_id BIGINT NULL,
    account_name VARCHAR(255) NOT NULL DEFAULT '',
    last_error TEXT NULL,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

-- The latest cleanup of each group, and a request to run it now.
CREATE TABLE IF NOT EXISTS deleted_cleanup_runs (
    chat_id BIGINT NOT NULL PRIMARY KEY,
    requested_at DATETIME NULL,
    started_at DATETIME NULL,
    finished_at DATETIME NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'idle',
    removed_checked INT NOT NULL DEFAULT 0,
    members_checked INT NOT NULL DEFAULT 0,
    unbanned INT NOT NULL DEFAULT 0,
    kicked INT NOT NULL DEFAULT 0,
    last_error TEXT NULL
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

-- One row per deleted account the bot acted on: unban clears it from the
-- removed users list, kick removes it from the members.
CREATE TABLE IF NOT EXISTS deleted_account_cleanups (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    chat_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    action VARCHAR(16) NOT NULL,
    status VARCHAR(16) NOT NULL,
    error TEXT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    KEY idx_cleanup_chat (chat_id, id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
