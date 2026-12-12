package configuration

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/telegramproxy"
)

var ErrInvalid = errors.New("invalid configuration")

func ValidatePatch(values map[string]string, group bool) error {
	allowed := database.DefaultSettings()
	if group {
		allowed = map[string]string{}
		for _, key := range database.GroupDefaultKeys() {
			allowed[key] = ""
		}
	}
	for key, value := range values {
		if _, ok := allowed[key]; !ok || key == "setup_completed" {
			return fmt.Errorf("unsupported setting: %s", key)
		}
		if len(value) > 16000 {
			return fmt.Errorf("%s exceeds size limit", key)
		}
		if strings.HasSuffix(key, "_enabled") || key == "require_channel_join" {
			if value != "0" && value != "1" {
				return fmt.Errorf("%s must be 0 or 1", key)
			}
		}
		if strings.HasSuffix(key, "_buttons") {
			var buttons []struct {
				Text string `json:"text"`
				URL  string `json:"url"`
			}
			if json.Unmarshal([]byte(value), &buttons) != nil || len(buttons) > 8 {
				return fmt.Errorf("invalid buttons: %s", key)
			}
			for _, b := range buttons {
				u, err := url.Parse(b.URL)
				if err != nil || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "tg") || b.Text == "" || len(b.Text) > 64 {
					return fmt.Errorf("invalid button: %s", key)
				}
			}
		}
	}
	return validate(values, true)
}

func Validate(values map[string]string) error {
	return validate(values, false)
}

// Patch validation cannot assume absent fields are empty. Cross-field checks
// involving existing values run again on the merged configuration before write.
func validate(values map[string]string, partial bool) error {
	for key, bounds := range map[string][2]int64{"raid_window_seconds": {10, 3600}, "raid_threshold": {2, 1000}, "observation_minutes": {1, 1440}, "observation_rate_per_minute": {1, 1000}, "observation_mute_minutes": {1, 43200}, "duplicate_ad_threshold": {2, 100}, "duplicate_ad_mute_minutes": {1, 43200}} {
		if raw, ok := values[key]; ok {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < bounds[0] || n > bounds[1] {
				return fmt.Errorf("invalid %s", key)
			}
		}
	}
	for _, key := range []string{"observation_action", "duplicate_ad_action"} {
		if value, ok := values[key]; ok && value != "observe" && value != "warn" && value != "temp_mute" {
			return fmt.Errorf("invalid %s", key)
		}
	}
	ranges := map[string][2]int64{"quiz_count": {1, 100}, "required_correct_count": {1, 100}, "cooldown_minutes": {1, 43200}, "quiz_expires_minutes": {1, 1440}, "leave_ban_duration_minutes": {0, 43200}, "deleted_cleanup_interval_hours": {1, 720}, "self_delete_minutes": {1, 2880}}
	for key, bounds := range ranges {
		if value, ok := values[key]; ok {
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n < bounds[0] || n > bounds[1] {
				return fmt.Errorf("%s must be %d-%d", key, bounds[0], bounds[1])
			}
		}
	}
	enums := map[string][]string{"captcha_provider": {"turnstile", "recaptcha_v3", "hcaptcha"}, "verification_mode": {"full_quiz", "notice_turnstile", "turnstile_only", "auto_approve"}, "join_gate_mode": {"join_request", "mute_on_join"}, "group_guard_mode": {"super_admin_only", "deny_all", "allow_all"}}
	for key, options := range enums {
		if value, ok := values[key]; ok {
			valid := false
			for _, v := range options {
				valid = valid || value == v
			}
			if !valid {
				return fmt.Errorf("invalid %s", key)
			}
		}
	}
	for _, key := range []string{"recaptcha_min_score", "pass_rate"} {
		if value, ok := values[key]; ok {
			n, err := strconv.ParseFloat(value, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 1 {
				return fmt.Errorf("%s must be between 0 and 1", key)
			}
		}
	}
	count, _ := strconv.Atoi(values["quiz_count"])
	required, _ := strconv.Atoi(values["required_correct_count"])
	if count > 0 && required > count {
		return fmt.Errorf("required_correct_count cannot exceed quiz_count")
	}
	channel, channelProvided := values["required_channel_chat_id"]
	if values["require_channel_join"] == "1" && (!partial || channelProvided) && strings.TrimSpace(channel) == "" {
		return fmt.Errorf("required channel is missing")
	}
	if raw, ok := values["site_url"]; ok && raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return fmt.Errorf("invalid site_url")
		}
	}
	if raw, ok := values["telegram_proxy_url"]; ok {
		if _, err := telegramproxy.Parse(raw); err != nil {
			return err
		}
	}
	if raw, ok := values["local_bot_api_id"]; ok && raw != "" {
		if id, err := strconv.Atoi(raw); err != nil || id <= 0 {
			return fmt.Errorf("api_id 必须是正整数")
		}
	}
	if raw, ok := values["local_bot_api_hash"]; ok && raw != "" && !apiHashPattern.MatchString(raw) {
		return fmt.Errorf("api_hash 应为 32 位十六进制字符")
	}
	return nil
}

var apiHashPattern = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
