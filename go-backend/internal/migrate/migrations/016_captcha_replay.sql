CREATE TABLE IF NOT EXISTS captcha_consumed (
    token_hash CHAR(64) PRIMARY KEY,expires_at DATETIME NOT NULL
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
