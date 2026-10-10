CREATE TABLE IF NOT EXISTS admin_sessions (
    id CHAR(64) PRIMARY KEY,admin_id BIGINT NOT NULL,
    password_fingerprint CHAR(64) NOT NULL,
    authenticated_at DATETIME NOT NULL,expires_at DATETIME NOT NULL,
    revoked_at DATETIME NULL,created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    KEY idx_session_admin (admin_id,revoked_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
