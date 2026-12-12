package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/config"
)

const legacyRecoveryMarker = "legacy_admin_recovery_completed"

var defaultSettings = map[string]string{
	"raid_alert_enabled": "0", "raid_window_seconds": "60", "raid_threshold": "20",
	"observation_enabled": "0", "observation_minutes": "10", "observation_link_enabled": "1", "observation_rate_per_minute": "5", "observation_action": "observe", "observation_mute_minutes": "10",
	"duplicate_ad_enabled": "0", "duplicate_ad_threshold": "3", "duplicate_ad_action": "observe", "duplicate_ad_mute_minutes": "10",
	"quiz_count":                           "10",
	"required_correct_count":               "9",
	"pass_rate":                            "0.9",
	"cooldown_minutes":                     "10",
	"quiz_expires_minutes":                 "15",
	"welcome_message":                      "👋 <b>你好 {username}</b>\n请点击下方按钮，在 Mini App 中完成入群验证。",
	"group_welcome_message":                "👋 欢迎 {username} 加入 <b>{group_name}</b>\n请在 <b>{token_expires}</b> 内点击下方按钮，在私聊中完成身份验证。\n<blockquote>超时未完成验证将被封禁 {cooldown}</blockquote>",
	"group_cooldown_message":               "⏳ <b>仍在冷却期</b>\n{username}，请在 <b>{remaining} 分钟</b>后再申请入群。",
	"leave_notice_enabled":                 "0",
	"leave_notice_template":                "👋 <b>成员退群</b>\n{nickname} 已退出群组。\nID: {user_id}",
	"leave_ban_enabled":                    "0",
	"leave_ban_duration_minutes":           "0",
	"deleted_cleanup_enabled":              "0",
	"deleted_cleanup_interval_hours":       "24",
	"notice_content":                       "## 答题须知\n\n1. 本次验证随机抽取 10 道题\n2. 至少答对 9 道题方可通过\n3. 未通过将进入冷却期\n4. 请独立完成验证",
	"verification_mode":                    "full_quiz",
	"join_gate_mode":                       "join_request",
	"require_channel_join":                 "0",
	"required_channel_chat_id":             "",
	"required_channel_url":                 "",
	"verification_success_group_enabled":   "1",
	"verification_success_group_message":   "✅ <b>验证通过</b>\n欢迎 {username}，现在可以正常聊天了。\nID: {user_id}",
	"verification_success_group_buttons":   "[]",
	"verification_success_private_enabled": "1",
	"verification_success_private_message": "✅ <b>验证通过</b>\n{username}，返回群组即可正常聊天。\nID: {user_id}",
	"verification_success_private_buttons": "[]",
	"verification_failure_group_enabled":   "1",
	"verification_failure_group_message":   "❌ <b>验证未通过</b>\n{username} 的入群申请已拒绝。\nID: {user_id}",
	"verification_failure_group_buttons":   "[]",
	"verification_failure_private_enabled": "1",
	"verification_failure_private_message": "❌ <b>验证未通过</b>\n{username}，请在 <b>{cooldown}</b> 后重新提交入群申请。\nID: {user_id}",
	"verification_failure_private_buttons": "[]",
	"verification_timeout_group_enabled":   "1",
	"verification_timeout_group_message":   "⌛ <b>验证超时</b>\n{username} 未在规定时间内完成验证，入群申请已拒绝。\nID: {user_id}",
	"verification_timeout_group_buttons":   "[]",
	"verification_timeout_private_enabled": "1",
	"verification_timeout_private_message": "⌛ <b>验证超时</b>\n{username}，请重新提交入群申请。\nID: {user_id}",
	"verification_timeout_private_buttons": "[]",
	"bot_token":                            "",
	"telegram_proxy_url":                   "",
	"local_bot_api_enabled":                "0",
	"local_bot_api_id":                     "",
	"local_bot_api_hash":                   "",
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
	"raid_alert_enabled", "raid_window_seconds", "raid_threshold", "observation_enabled", "observation_minutes", "observation_link_enabled", "observation_rate_per_minute", "observation_action", "observation_mute_minutes", "duplicate_ad_enabled", "duplicate_ad_threshold", "duplicate_ad_action", "duplicate_ad_mute_minutes",
	"quiz_count", "required_correct_count", "pass_rate", "cooldown_minutes", "quiz_expires_minutes",
	"welcome_message", "group_welcome_message", "group_cooldown_message", "leave_notice_enabled",
	"leave_notice_template", "leave_ban_enabled", "leave_ban_duration_minutes", "deleted_cleanup_enabled", "deleted_cleanup_interval_hours", "notice_content",
	"verification_mode", "join_gate_mode", "require_channel_join", "required_channel_chat_id", "required_channel_url",
	"verification_success_group_enabled", "verification_success_group_message", "verification_success_group_buttons",
	"verification_success_private_enabled", "verification_success_private_message", "verification_success_private_buttons",
	"verification_failure_group_enabled", "verification_failure_group_message", "verification_failure_group_buttons",
	"verification_failure_private_enabled", "verification_failure_private_message", "verification_failure_private_buttons",
	"verification_timeout_group_enabled", "verification_timeout_group_message", "verification_timeout_group_buttons",
	"verification_timeout_private_enabled", "verification_timeout_private_message", "verification_timeout_private_buttons",
}

func Bootstrap(ctx context.Context, db *DB, cfg config.Config) error {
	recovery := os.Getenv("NMVERIFY_RECOVER_LEGACY_ADMIN")
	if recovery != "" && recovery != "1" {
		return errors.New("NMVERIFY_RECOVER_LEGACY_ADMIN must be unset or explicitly set to 1")
	}
	if err := db.InTx(ctx, func(tx *sql.Tx) error {
		// This durable marker also serializes concurrent API/Bot bootstraps.
		// It is not an editable application setting.
		if _, err := tx.ExecContext(ctx, "INSERT INTO settings (`key`,value) VALUES (?, '0') ON DUPLICATE KEY UPDATE `key`=`key`", legacyRecoveryMarker); err != nil {
			return err
		}
		var recovered string
		if err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE `key`=? FOR UPDATE", legacyRecoveryMarker).Scan(&recovered); err != nil {
			return err
		}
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
		return bootstrapAdministrators(ctx, tx, cfg, recovery == "1", recovered)
	}); err != nil {
		return err
	}
	return rotateTelegramPlaceholders(ctx, db)
}

// Telegram logins used to create accounts whose password was this fixed,
// published string. Such an account could be signed into with it once its
// role or first-login flag changed.
const (
	telegramPlaceholderPassword = "telegram-login-pending"
	placeholderRotationMarker   = "telegram_placeholder_passwords_rotated"
)

// rotateTelegramPlaceholders replaces every remaining fixed placeholder hash
// with a random one, once. New accounts never get the fixed value, so the
// marker only has to record that existing ones were checked.
func rotateTelegramPlaceholders(ctx context.Context, db *DB) error {
	return db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO settings (`key`,value) VALUES (?, '0') ON DUPLICATE KEY UPDATE `key`=`key`", placeholderRotationMarker); err != nil {
			return err
		}
		var done string
		if err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE `key`=? FOR UPDATE", placeholderRotationMarker).Scan(&done); err != nil {
			return err
		}
		if done == "1" {
			return nil
		}
		rows, err := tx.QueryContext(ctx, "SELECT id,password_hash FROM admins ORDER BY id")
		if err != nil {
			return err
		}
		var matched []int64
		hashes := map[int64]string{}
		for rows.Next() {
			var id int64
			var hash string
			if err := rows.Scan(&id, &hash); err != nil {
				rows.Close()
				return err
			}
			if auth.VerifyPassword(telegramPlaceholderPassword, hash) {
				matched = append(matched, id)
				hashes[id] = hash
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, id := range matched {
			replacement, err := auth.UnusablePasswordHash()
			if err != nil {
				return err
			}
			// A changed hash also ends the account's sessions (they are bound
			// to the password fingerprint); it signs in again through Telegram.
			if _, err := tx.ExecContext(ctx, "UPDATE admins SET password_hash=? WHERE id=? AND password_hash=?", replacement, id, hashes[id]); err != nil {
				return err
			}
			details := fmt.Sprintf(`{"admin_id":%d}`, id)
			if _, err := tx.ExecContext(ctx, "INSERT INTO admin_logs (category,event_type,action,result,details_json) VALUES ('security','placeholder_password_rotated','rotate_password','succeeded',?)", details); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE settings SET value='1' WHERE `key`=?", placeholderRotationMarker)
		return err
	})
}

func bootstrapAdministrators(ctx context.Context, tx *sql.Tx, cfg config.Config, recovery bool, recovered string) error {
	rows, err := tx.QueryContext(ctx, "SELECT id,password_hash,COALESCE(role,''),COALESCE(active,0),username='admin' FROM admins ORDER BY id FOR UPDATE")
	if err != nil {
		return err
	}
	var count int
	var legacyID sql.NullInt64
	usableSuper := false
	for rows.Next() {
		var id int64
		var hash, role string
		var active int
		var legacyName bool
		if err := rows.Scan(&id, &hash, &role, &active, &legacyName); err != nil {
			rows.Close()
			return err
		}
		count++
		if legacyName && auth.VerifyPassword("123456", hash) {
			legacyID = sql.NullInt64{Int64: id, Valid: true}
		} else if active != 0 && role == "super_admin" {
			usableSuper = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if count == 0 && !recovery {
		if recovered != "0" {
			return errors.New("legacy administrator recovery was already consumed; an empty admin table does not authorize reuse of old bootstrap credentials")
		}
		_, err := insertBootstrapAdministrator(ctx, tx, cfg)
		return err
	}
	if recovery && usableSuper && recovered == "0" {
		return errors.New("legacy recovery refused: a usable super administrator exists; remove NMVERIFY_RECOVER_LEGACY_ADMIN")
	}
	if !legacyID.Valid {
		if recovery && !(recovered == "1" && usableSuper) {
			return errors.New("legacy recovery refused: no default-password legacy administrator exists; existing disabled accounts will not be unlocked")
		}
		return nil
	}
	if !usableSuper {
		if recovered != "0" {
			return errors.New("legacy administrator recovery was already consumed; restore access through an explicitly approved account recovery procedure")
		}
		if !recovery {
			return errors.New("no usable super administrator would remain: review docs/REVIEW_DATA_RECOVERY.md and explicitly configure NMVERIFY_RECOVER_LEGACY_ADMIN=1 with a new INITIAL_ADMIN_USERNAME and strong INITIAL_ADMIN_PASSWORD")
		}
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM admins WHERE username=?", strings.TrimSpace(cfg.InitialAdminUsername)).Scan(&exists); err != nil {
			return err
		}
		if exists != 0 {
			return errors.New("legacy recovery requires a new username; an existing account will never be overwritten or reactivated")
		}
		replacementID, err := insertBootstrapAdministrator(ctx, tx, cfg)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE settings SET value='1' WHERE `key`=?", legacyRecoveryMarker); err != nil {
			return err
		}
		details := fmt.Sprintf(`{"legacy_admin_id":%d,"replacement_admin_id":%d}`, legacyID.Int64, replacementID)
		if _, err := tx.ExecContext(ctx, "INSERT INTO admin_logs (category,event_type,action,result,details_json) VALUES ('security','legacy_admin_recovery','create_replacement_admin','succeeded',?)", details); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "UPDATE admins SET active=0 WHERE id=?", legacyID.Int64)
	return err
}

func insertBootstrapAdministrator(ctx context.Context, tx *sql.Tx, cfg config.Config) (int64, error) {
	if len(cfg.InitialAdminPassword) < 16 || len(cfg.InitialAdminPassword) > 72 || strings.TrimSpace(cfg.InitialAdminUsername) == "" {
		return 0, errors.New("administrator bootstrap requires a new INITIAL_ADMIN_USERNAME and INITIAL_ADMIN_PASSWORD (16-72 bytes)")
	}
	hash, err := auth.HashPassword(cfg.InitialAdminPassword)
	if err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `
INSERT INTO admins (username,password_hash,role,display_name,active,first_login_completed)
VALUES (?,?,'super_admin','超级管理员',1,1)`, strings.TrimSpace(cfg.InitialAdminUsername), hash)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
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
