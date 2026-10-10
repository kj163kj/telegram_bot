package matching

import "testing"

func TestNormalizedKeywordsAndRegexPreservation(t *testing.T) {
	for _, text := range []string{"ＡＤ", "a\u200bd", "  ad  "} {
		got, err := Match(text, "ad", "keyword", "exact")
		if err != nil || !got {
			t.Fatalf("%q: %v %v", text, got, err)
		}
	}
	got, err := Match("ad  sale", "ad {2}sale", "regex", "fuzzy")
	if err != nil || got {
		t.Fatal("regex quantifier semantics changed")
	}
	if _, err := Match("ad", "[", "regex", "fuzzy"); err == nil {
		t.Fatal("invalid regex accepted")
	}
	if got, _ := Match("ad", "", "keyword", "fuzzy"); got {
		t.Fatal("empty pattern matched")
	}
}
