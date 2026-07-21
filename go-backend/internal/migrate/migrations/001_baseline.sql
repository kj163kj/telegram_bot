CREATE TABLE IF NOT EXISTS questions (
    id         BIGINT PRIMARY KEY AUTO_INCREMENT,
    chat_id    BIGINT DEFAULT 0,
    content    TEXT NOT NULL,
    option_a   TEXT NOT NULL,
    option_b   TEXT NOT NULL,
    option_c   TEXT NOT NULL,
    option_d   TEXT NOT NULL,
    answer     CHAR(1) NOT NULL CHECK (answer IN ('A','B','C','D')),
    options_json TEXT,
    answer_index INT DEFAULT 0,
    active     TINYINT DEFAULT 1,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS quiz_tokens (
    token      VARCHAR(64) PRIMARY KEY,
    user_id    BIGINT NOT NULL,
    chat_id    BIGINT NOT NULL,
    join_request_query_id VARCHAR(255),
    tg_user_chat_id BIGINT,
    group_message_id BIGINT,
    turnstile_verified TINYINT DEFAULT 0,
    human_verification_completed TINYINT DEFAULT 0,
    channel_join_verified TINYINT DEFAULT 0,
    telegram_init_data_hash VARCHAR(128),
    verification_mode VARCHAR(32) DEFAULT 'full_quiz',
    username   TEXT,
    first_name TEXT,
    used       TINYINT DEFAULT 0,
    expires_at DATETIME NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS quiz_logs (
    id         BIGINT PRIMARY KEY AUTO_INCREMENT,
    user_id    BIGINT NOT NULL,
    chat_id    BIGINT NOT NULL,
    username   TEXT,
    first_name TEXT,
    total      INT NOT NULL,
    correct    INT NOT NULL,
    passed     TINYINT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS settings (
    `key` VARCHAR(128) PRIMARY KEY,
    value TEXT NOT NULL
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `groups` (
    chat_id       BIGINT PRIMARY KEY,
    title         TEXT,
    username      VARCHAR(255),
    enabled       TINYINT DEFAULT 1,
    first_seen_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    last_seen_at  DATETIME DEFAULT CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS group_join_requests (
    id                    BIGINT PRIMARY KEY AUTO_INCREMENT,
    chat_id               BIGINT NOT NULL,
    group_title           TEXT,
    group_username        VARCHAR(255),
    inviter_user_id       BIGINT,
    inviter_username      VARCHAR(255),
    inviter_display_name  VARCHAR(255),
    status                VARCHAR(32) NOT NULL DEFAULT 'pending',
    decision_source       VARCHAR(32),
    decided_by_admin_id   BIGINT,
    created_at            DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at            DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    decided_at            DATETIME,
    UNIQUE KEY uniq_group_join_request_chat (chat_id),
    INDEX idx_group_join_request_status_time (status, updated_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS group_settings (
    chat_id BIGINT NOT NULL,
    `key`   VARCHAR(128) NOT NULL,
    value   TEXT NOT NULL,
    PRIMARY KEY (chat_id, `key`)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS keyword_rules (
    id               BIGINT PRIMARY KEY AUTO_INCREMENT,
    chat_id          BIGINT NOT NULL,
    pattern          TEXT NOT NULL,
    match_type       VARCHAR(16) DEFAULT 'keyword',
    match_mode       VARCHAR(16) DEFAULT 'fuzzy',
    action           VARCHAR(32) DEFAULT 'temp_mute',
    duration_minutes INT DEFAULT 10,
    reply_text       TEXT,
    delete_message   TINYINT DEFAULT 1,
    ai_enabled       TINYINT DEFAULT 0,
    ignore_admins    TINYINT DEFAULT 1,
    active           TINYINT DEFAULT 1,
    created_at       DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at       DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    INDEX idx_keyword_rules_chat_active (chat_id, active)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS keyword_replies (
    id               BIGINT PRIMARY KEY AUTO_INCREMENT,
    chat_id          BIGINT NOT NULL,
    pattern          TEXT NOT NULL,
    match_type       VARCHAR(16) DEFAULT 'keyword',
    match_mode       VARCHAR(16) DEFAULT 'fuzzy',
    parse_mode       VARCHAR(16) DEFAULT 'HTML',
    reply_text       TEXT NOT NULL,
    buttons_json     TEXT,
    ai_enabled       TINYINT DEFAULT 0,
    ignore_admins    TINYINT DEFAULT 1,
    active           TINYINT DEFAULT 1,
    created_at       DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at       DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    INDEX idx_keyword_replies_chat_active (chat_id, active)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS ai_models (
    id               BIGINT PRIMARY KEY AUTO_INCREMENT,
    name             VARCHAR(255) NOT NULL,
    api_format       VARCHAR(64) NOT NULL,
    model            VARCHAR(255) NOT NULL,
    base_url         TEXT,
    api_key          TEXT,
    stream_enabled   TINYINT DEFAULT 1,
    active           TINYINT DEFAULT 0,
    created_at       DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at       DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    INDEX idx_ai_models_active (active)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS spam_filter_settings (
    chat_id          BIGINT PRIMARY KEY,
    enabled          TINYINT DEFAULT 0,
    use_context      TINYINT DEFAULT 1,
    context_length   INT DEFAULT 5,
    reply_text       TEXT,
    include_bots     TINYINT DEFAULT 0,
    keyword_gate_mode VARCHAR(16) DEFAULT 'off',
    keyword_gate_keywords TEXT,
    updated_at       DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS spam_filter_rules (
    id               BIGINT PRIMARY KEY AUTO_INCREMENT,
    chat_id          BIGINT NOT NULL,
    type_key         VARCHAR(64) NOT NULL,
    label            VARCHAR(255) NOT NULL,
    prompt           TEXT NOT NULL,
    action           VARCHAR(64) DEFAULT 'temp_mute',
    duration_minutes INT DEFAULT 30,
    active           TINYINT DEFAULT 1,
    created_at       DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at       DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uniq_spam_filter_rule (chat_id, type_key),
    INDEX idx_spam_filter_rules_chat_active (chat_id, active)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS group_bot_admins (
    id         BIGINT PRIMARY KEY AUTO_INCREMENT,
    chat_id    BIGINT NOT NULL,
    user_id    BIGINT NOT NULL,
    label      VARCHAR(255),
    active     TINYINT DEFAULT 1,
    source     VARCHAR(32) DEFAULT 'manual',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uniq_group_bot_admin (chat_id, user_id),
    INDEX idx_group_bot_admins_chat_active (chat_id, active)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS moderation_command_settings (
    chat_id            BIGINT PRIMARY KEY,
    mute_enabled       TINYINT DEFAULT 1,
    mute_allow_members TINYINT DEFAULT 0,
    mute_allowed_roles VARCHAR(64) DEFAULT 'super_admin,admin',
    warn_enabled       TINYINT DEFAULT 1,
    warn_allow_members TINYINT DEFAULT 0,
    warn_allowed_roles VARCHAR(64) DEFAULT 'super_admin,admin',
    ban_enabled        TINYINT DEFAULT 1,
    ban_allow_members  TINYINT DEFAULT 0,
    ban_allowed_roles  VARCHAR(64) DEFAULT 'super_admin,admin',
    dban_enabled       TINYINT DEFAULT 1,
    dban_allow_members TINYINT DEFAULT 0,
    dban_allowed_roles VARCHAR(64) DEFAULT 'super_admin,admin',
    kick_enabled       TINYINT DEFAULT 1,
    kick_allow_members TINYINT DEFAULT 0,
    kick_allowed_roles VARCHAR(64) DEFAULT 'super_admin,admin',
    unmute_enabled       TINYINT DEFAULT 1,
    unmute_allow_members TINYINT DEFAULT 0,
    unmute_allowed_roles VARCHAR(64) DEFAULT 'super_admin,admin',
    unban_enabled        TINYINT DEFAULT 1,
    unban_allow_members  TINYINT DEFAULT 0,
    unban_allowed_roles  VARCHAR(64) DEFAULT 'super_admin,admin',
    unwarn_enabled       TINYINT DEFAULT 1,
    unwarn_allow_members TINYINT DEFAULT 0,
    unwarn_allowed_roles VARCHAR(64) DEFAULT 'super_admin,admin',
    report_enabled       TINYINT DEFAULT 1,
    report_allow_members TINYINT DEFAULT 1,
    report_allow_admins  TINYINT DEFAULT 0,
    report_allowed_roles VARCHAR(64) DEFAULT 'member',
    dban_delete_mode     VARCHAR(16) DEFAULT 'all',
    dban_delete_days     INT DEFAULT 1,
    dban_delete_count    INT DEFAULT 20,
    report_notify_mode   VARCHAR(32) DEFAULT 'private',
    warn_threshold     INT DEFAULT 3,
    warn_action        VARCHAR(32) DEFAULT 'temp_mute',
    warn_action_duration_minutes INT DEFAULT 10,
    updated_at         DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS moderation_warnings (
    chat_id       BIGINT NOT NULL,
    user_id       BIGINT NOT NULL,
    warn_count    INT DEFAULT 0,
    last_reason   TEXT,
    updated_at    DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    PRIMARY KEY (chat_id, user_id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS moderation_message_log (
    id         BIGINT PRIMARY KEY AUTO_INCREMENT,
    chat_id    BIGINT NOT NULL,
    user_id    BIGINT NOT NULL,
    message_id BIGINT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uniq_moderation_message (chat_id, message_id),
    INDEX idx_moderation_message_user_time (chat_id, user_id, created_at),
    INDEX idx_moderation_message_user_id (chat_id, user_id, id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS admin_logs (
    id              BIGINT PRIMARY KEY AUTO_INCREMENT,
    category        VARCHAR(32) NOT NULL,
    event_type      VARCHAR(64) NOT NULL,
    chat_id         BIGINT,
    user_id         BIGINT,
    username        VARCHAR(255),
    first_name      VARCHAR(255),
    actor_user_id   BIGINT,
    target_user_id  BIGINT,
    command         VARCHAR(64),
    keyword_rule_id BIGINT,
    keyword_pattern TEXT,
    action          VARCHAR(64),
    result          VARCHAR(64),
    reason          TEXT,
    message_text    TEXT,
    details_json    TEXT,
    created_at      DATETIME DEFAULT CURRENT_TIMESTAMP,
    INDEX idx_admin_logs_category_time (category, created_at),
    INDEX idx_admin_logs_chat_category_time (chat_id, category, created_at),
    INDEX idx_admin_logs_user_time (user_id, created_at),
    INDEX idx_admin_logs_actor_time (actor_user_id, created_at),
    INDEX idx_admin_logs_target_time (target_user_id, created_at),
    INDEX idx_admin_logs_command_time (command, created_at),
    INDEX idx_admin_logs_result_time (result, created_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS admins (
    id            BIGINT PRIMARY KEY AUTO_INCREMENT,
    username      VARCHAR(255) UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    role          VARCHAR(32) DEFAULT 'super_admin',
    telegram_user_id BIGINT UNIQUE,
    display_name  VARCHAR(255),
    active        TINYINT DEFAULT 1,
    first_login_completed TINYINT DEFAULT 1,
    created_at    DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at    DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    INDEX idx_admins_role_active (role, active),
    INDEX idx_admins_telegram (telegram_user_id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS admin_group_permissions (
    admin_id BIGINT NOT NULL,
    chat_id  BIGINT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (admin_id, chat_id),
    INDEX idx_admin_group_chat (chat_id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS admin_passkeys (
    id              BIGINT PRIMARY KEY AUTO_INCREMENT,
    admin_id        BIGINT NOT NULL,
    credential_id   VARCHAR(1024) NOT NULL,
    public_key      BLOB NOT NULL,
    sign_count      BIGINT DEFAULT 0,
    name            VARCHAR(255) NOT NULL,
    transports_json TEXT,
    created_at      DATETIME DEFAULT CURRENT_TIMESTAMP,
    last_used_at    DATETIME,
    UNIQUE KEY uniq_admin_passkey_credential (credential_id(255)),
    INDEX idx_admin_passkeys_admin (admin_id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS admin_passkey_challenges (
    id         VARCHAR(64) PRIMARY KEY,
    admin_id   BIGINT NOT NULL,
    purpose    VARCHAR(32) NOT NULL,
    challenge VARCHAR(255) NOT NULL,
    expires_at DATETIME NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    INDEX idx_admin_passkey_challenge_expiry (expires_at),
    INDEX idx_admin_passkey_challenge_admin (admin_id, purpose)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS message_control_settings (
    chat_id                         BIGINT PRIMARY KEY,
    auto_delete_enabled             TINYINT DEFAULT 0,
    auto_delete_types_json          TEXT NOT NULL,
    auto_delete_long_text_length    INT DEFAULT 1000,
    channel_whitelist_json          TEXT NOT NULL,
    command_delete_mode             VARCHAR(32) DEFAULT 'off',
    rate_limit_enabled              TINYINT DEFAULT 0,
    rate_limit_notify               TINYINT DEFAULT 1,
    rate_limit_media_group_as_one   TINYINT DEFAULT 0,
    rate_limit_window_seconds       INT DEFAULT 60,
    rate_limit_max_weight           INT DEFAULT 10,
    rate_limit_restrict_seconds     INT DEFAULT 60,
    rate_weights_json               TEXT NOT NULL,
    updated_at                      DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS scheduled_restriction_tasks (
    id              BIGINT PRIMARY KEY AUTO_INCREMENT,
    chat_id         BIGINT NOT NULL,
    name            VARCHAR(255) NOT NULL,
    active          TINYINT DEFAULT 1,
    start_time      VARCHAR(5) DEFAULT '00:00',
    end_time        VARCHAR(5) DEFAULT '23:59',
    weekdays_json   TEXT,
    permissions_json TEXT,
    timezone_offset_minutes INT DEFAULT 480,
    trigger_message TEXT,
    note            TEXT,
    last_state      VARCHAR(32) DEFAULT 'idle',
    last_applied_at DATETIME,
    last_error      TEXT,
    created_at      DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at      DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    INDEX idx_scheduled_restrictions_chat_active (chat_id, active),
    INDEX idx_scheduled_restrictions_chat_time (chat_id, start_time, end_time)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS scheduled_restriction_states (
    chat_id        BIGINT PRIMARY KEY,
    active_signature VARCHAR(255),
    restore_permissions_json TEXT,
    last_error     TEXT,
    updated_at     DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS bot_message_delete_queue (
    id         BIGINT PRIMARY KEY AUTO_INCREMENT,
    chat_id    BIGINT NOT NULL,
    message_id BIGINT NOT NULL,
    delete_at  DATETIME NOT NULL,
    attempts   INT DEFAULT 0,
    last_error TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uniq_bot_message_delete (chat_id, message_id),
    INDEX idx_bot_message_delete_due (delete_at, attempts)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
