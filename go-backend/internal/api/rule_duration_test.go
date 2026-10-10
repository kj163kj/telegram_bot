package api

import "testing"

func TestKeywordTemporaryMuteRejectsInvalidDurations(t *testing.T) {
	for _, minutes := range []int{-1, 0, 43201, int(^uint(0) >> 1)} {
		input := keywordRuleInput{Pattern: "spam", Action: "temp_mute", DurationMinutes: minutes}
		if err := normalizeRule(&input); err == nil {
			t.Fatalf("accepted invalid temporary mute: %d", minutes)
		}
	}
	for _, minutes := range []int{1, 43200} {
		input := keywordRuleInput{Pattern: "spam", Action: "temp_mute", DurationMinutes: minutes}
		if err := normalizeRule(&input); err != nil {
			t.Fatalf("rejected boundary %d: %v", minutes, err)
		}
	}
	input := keywordRuleInput{Pattern: "spam", Action: "perm_mute"}
	if err := normalizeRule(&input); err != nil {
		t.Fatalf("explicit permanent action rejected: %v", err)
	}
}
