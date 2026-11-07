package configuration

import "testing"

func TestChannelTogglePatchDefersMissingFieldsToMergedValidation(t *testing.T) {
	for _, group := range []bool{false, true} {
		for _, value := range []string{"1", "0"} {
			patch := map[string]string{"require_channel_join": value}
			if err := ValidatePatch(patch, group); err != nil {
				t.Fatalf("single-field toggle rejected: group=%v value=%s err=%v", group, value, err)
			}
			merged := map[string]string{"required_channel_chat_id": "@configured_channel", "require_channel_join": value}
			if err := Validate(merged); err != nil {
				t.Fatalf("configured channel toggle rejected: %v", err)
			}
		}
		for _, patch := range []map[string]string{
			{"require_channel_join": "true"},
			{"require_channel_join": "1", "required_channel_chat_id": ""},
			{"require_channel_join": "1", "required_channel_chat_id": "  "},
		} {
			if err := ValidatePatch(patch, group); err == nil {
				t.Fatalf("invalid supplied fields accepted: group=%v patch=%v", group, patch)
			}
		}
	}
	for _, merged := range []map[string]string{
		{"require_channel_join": "1"},
		{"require_channel_join": "1", "required_channel_chat_id": ""},
		{"require_channel_join": "1", "required_channel_chat_id": "  "},
		{"quiz_count": "2", "required_correct_count": "3"},
	} {
		if err := Validate(merged); err == nil {
			t.Fatalf("invalid final configuration accepted: %v", merged)
		}
	}
}

func TestPatchStillValidatesProvidedFields(t *testing.T) {
	for _, patch := range []map[string]string{
		{"quiz_count": "0"},
		{"required_correct_count": "101"},
		{"quiz_count": "2", "required_correct_count": "3"},
		{"pass_rate": "NaN"},
		{"verification_mode": "invalid"},
		{"site_url": "javascript:alert(1)"},
		{"notice_content": string(make([]byte, 16001))},
		{"unknown_field": "value"},
	} {
		if err := ValidatePatch(patch, false); err == nil {
			t.Fatalf("invalid patch accepted: %v", patch)
		}
	}
	if err := ValidatePatch(map[string]string{"required_correct_count": "3"}, true); err != nil {
		t.Fatalf("valid single-field patch rejected: %v", err)
	}
}
