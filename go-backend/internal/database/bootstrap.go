package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/config"
)

var defaultSettings = map[string]string{
	"raid_alert_enabled":"0","raid_window_seconds":"60","raid_threshold":"20",
	"observation_enabled":"0","observation_minutes":"10","observation_link_enabled":"1","observation_rate_per_minute":"5","observation_action":"observe","observation_mute_minutes":"10",
	"duplicate_ad_enabled":"0","duplicate_ad_threshold":"3","duplicate_ad_action":"observe","duplicate_ad_mute_minutes":"10",
	"quiz_count":                           "10",
	"required_correct_count":               "9",
	"pass_rate":                            "0.9",
	"cooldown_minutes":                     "10",
	"quiz_expires_minutes":                 "15",
	"welcome_message":                      "你好 {username} ，请点击下方按钮进入 Mini App 进行验证！",
	"group_welcome_message":                "你好 {username} 欢迎进入 {group_name} ，请在 {token_expires} 内点击下方按钮在私聊中完成身份验证，否则您将被封禁 {cooldown}。",
	"group_cooldown_message":               "{username} 您仍在冷却期，请等待 {remaining} 分钟后再申请。",
	"leave_notice_enabled":                 "0",
	"leave_notice_template":                "{nickname} 已退出群组。\nID: {user_id}",
	"leave_ban_enabled":                    "0",
	"leave_ban_duration_minutes":           "0",
	"notice_content":                       "## 答题须知\n\n1. 本次验证随机抽取 10 道题\n2. 至少答对 9 道题方可通过\n3. 未通过将进入冷却期\n4. 请独立完成验证",
	"verification_mode":                    "full_quiz",
	"require_channel_join":                 "0",
	"required_channel_chat_id":             "",
	"required_channel_url":                 "",
	"verification_success_group_enabled":   "1",
	"verification_success_group_message":   "恭喜您 {username} 验证成功，返回群组即可正常聊天。\nID: {user_id}",
	"verification_success_group_buttons":   "[]",
	"verification_success_private_enabled": "1",
	"verification_success_private_message": "恭喜您 {username} 验证成功，返回群组即可正常聊天。\nID: {user_id}",
	"verification_success_private_buttons": "[]",
	"verification_failure_group_enabled":   "1",
	"verification_failure_group_message":   "{username} 验证未通过，入群申请已拒绝。\nID: {user_id}",
	"verification_failure_group_buttons":   "[]",
	"verification_failure_private_enabled": "1",
	"verification_failure_private_message": "{username}，您的验证未通过，请在 {cooldown} 后重新提交入群申请。\nID: {user_id}",
	"verification_failure_private_buttons": "[]",
	"verification_timeout_group_enabled":   "1",
	"verification_timeout_group_message":   "{username} 未在规定时间内完成验证，入群申请已拒绝。\nID: {user_id}",
	"verification_timeout_group_buttons":   "[]",
	"verification_timeout_private_enabled": "1",
	"verification_timeout_private_message": "{username}，您的验证已超时，请重新提交入群申请。\nID: {user_id}",
	"verification_timeout_private_buttons": "[]",
	"bot_token":                            "",
	"captcha_provider":                     "turnstile",
	"cf_turnstile_secret":                  "",
	"cf_turnstile_site_key":                "",
	"recaptcha_site_key":                   "",
	"recaptcha_secret":                     "",
	"recaptcha_min_score":                  "0.5",
	"recaptcha_action":                     "telegram_join_verify",
	"hcaptcha_site_key":                    "",
	"hcaptcha_secret":                      "",
	"site_url":                             "",
	"setup_completed":                      "0",
	"site_name":                            "nmVerify",
	"site_logo_url":                        "",
	"site_font_family":                     `"MiSans VF", MiSans, "PingFang SC", "Microsoft Yahei", HanHei SC, Arial, system-ui, sans-serif`,
	"site_font_url":                        "",
	"self_delete_enabled":                  "0",
	"self_delete_minutes":                  "5",
	"group_guard_mode":                     "super_admin_only",
}

var groupDefaultKeys = []string{
	"raid_alert_enabled","raid_window_seconds","raid_threshold","observation_enabled","observation_minutes","observation_link_enabled","observation_rate_per_minute","observation_action","observation_mute_minutes","duplicate_ad_enabled","duplicate_ad_threshold","duplicate_ad_action","duplicate_ad_mute_minutes",
	"quiz_count", "required_correct_count", "pass_rate", "cooldown_minutes", "quiz_expires_minutes",
	"welcome_message", "group_welcome_message", "group_cooldown_message", "leave_notice_enabled",
	"leave_notice_template", "leave_ban_enabled", "leave_ban_duration_minutes", "notice_content",
	"verification_mode", "require_channel_join", "required_channel_chat_id", "required_channel_url",
	"verification_success_group_enabled", "verification_success_group_message", "verification_success_group_buttons",
	"verification_success_private_enabled", "verification_success_private_message", "verification_success_private_buttons",
	"verification_failure_group_enabled", "verification_failure_group_message", "verification_failure_group_buttons",
	"verification_failure_private_enabled", "verification_failure_private_message", "verification_failure_private_buttons",
	"verification_timeout_group_enabled", "verification_timeout_group_message", "verification_timeout_group_buttons",
	"verification_timeout_private_enabled", "verification_timeout_private_message", "verification_timeout_private_buttons",
}

func Bootstrap(ctx context.Context, db *DB, cfg config.Config) error {
	return db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO `groups` (chat_id, title, enabled) VALUES (0, '默认题库', 1) ON DUPLICATE KEY UPDATE chat_id = chat_id"); err != nil {
			return err
		}
		for key, value := range defaultSettings {
			if _, err := tx.ExecContext(ctx, "INSERT INTO settings (`key`, value) VALUES (?, ?) ON DUPLICATE KEY UPDATE `key` = `key`", key, value); err != nil {
				return err
			}
		}
		for _, key := range groupDefaultKeys {
			if _, err := tx.ExecContext(ctx, "INSERT INTO group_settings (chat_id, `key`, value) "+
				"SELECT 0, `key`, value FROM settings WHERE `key` = ? "+
				"ON DUPLICATE KEY UPDATE chat_id = chat_id", key); err != nil {
				return err
			}
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM admins").Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			if len(cfg.InitialAdminPassword) < 16 || len(cfg.InitialAdminPassword) > 72 || strings.TrimSpace(cfg.InitialAdminUsername) == "" {
				return errors.New("empty admin database: set INITIAL_ADMIN_USERNAME and INITIAL_ADMIN_PASSWORD (16-72 bytes) explicitly")
			}
			hash, err := auth.HashPassword(cfg.InitialAdminPassword)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `
INSERT INTO admins (username, password_hash, role, display_name, active, first_login_completed)
VALUES (?, ?, 'super_admin', '超级管理员', 1, 1)`, strings.TrimSpace(cfg.InitialAdminUsername), hash)
			if err != nil {
				return err
			}
		}
		var legacyID int64
		var legacyHash string
		err := tx.QueryRowContext(ctx, "SELECT id,password_hash FROM admins WHERE username='admin'").Scan(&legacyID, &legacyHash)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && auth.VerifyPassword("123456", legacyHash) {
			if _, err := tx.ExecContext(ctx, "UPDATE admins SET active=0 WHERE id=?", legacyID); err != nil {
				return err
			}
		}
		return nil
	})
}

func GroupDefaultKeys() []string {
	return append([]string(nil), groupDefaultKeys...)
}

func DefaultSettings() map[string]string {
	values := make(map[string]string, len(defaultSettings))
	for key, value := range defaultSettings {
		values[key] = value
	}
	return values
}
