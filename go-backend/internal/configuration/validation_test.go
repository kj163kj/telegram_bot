package configuration

import "testing"

func TestConfigurationRejectsUnsafeValues(t *testing.T) {
	for _, patch := range []map[string]string{
		{"bot_token": "x"}, {"unknown": "x"}, {"quiz_count": "0"}, {"cooldown_minutes": "9999999999999999999999"},
		{"leave_ban_duration_minutes": "43201"}, {"pass_rate": "NaN"}, {"require_channel_join": "true"},
		{"quiz_count": "2", "required_correct_count": "3"}, {"verification_mode": "unexpected"},
		{"duplicate_ad_mute_minutes": "0"}, {"duplicate_ad_mute_minutes": "43201"}, {"duplicate_ad_mute_minutes": "1.5"},
		{"verification_success_group_buttons": `[{"text":"x","url":"javascript:alert(1)"}]`},
	} {
		if err := ValidatePatch(patch, true); err == nil {
			t.Errorf("accepted %#v", patch)
		}
	}
	if err := ValidatePatch(map[string]string{"quiz_count": "2", "required_correct_count": "1", "leave_ban_duration_minutes": "0", "duplicate_ad_mute_minutes": "43200"}, true); err != nil {
		t.Fatal(err)
	}
}
