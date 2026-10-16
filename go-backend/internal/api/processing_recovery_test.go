package api

import "testing"

func TestLegacyAndNestedAIResultsDecode(t *testing.T) {
	for _, raw := range []string{`{"confidence":0.95,"type_key":"ad"}`, `{"result":"violation","details":{"confidence":0.95,"type_key":"ad"}}`} {
		details := decodeLogDetails(raw)
		if details["confidence"] != 0.95 || details["type_key"] != "ad" {
			t.Fatalf("bad schema adapter: %v", details)
		}
	}
}
