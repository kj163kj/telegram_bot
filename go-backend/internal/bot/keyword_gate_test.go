package bot

import "testing"

func TestKeywordGateMatchesLikeKeywordReplies(t *testing.T) {
	for _, test := range []struct {
		name     string
		settings map[string]string
		text     string
		want     bool
	}{
		// Settings saved before the match modes existed: fuzzy keywords.
		{"legacy fuzzy", map[string]string{"keyword_gate_keywords": "代充\n引流"}, "专业代充，价格低", true},
		{"commas separate keywords", map[string]string{"keyword_gate_keywords": "加微信,代充"}, "可以代充吗", true},
		{"full-width text is normalized", map[string]string{"keyword_gate_keywords": "tg"}, "出售ＴＧ号", true},
		{"exact needs the whole message", map[string]string{"keyword_gate_keywords": "代充", "keyword_gate_match_mode": "exact"}, "代充吗", false},
		{"exact whole message", map[string]string{"keyword_gate_keywords": "代充", "keyword_gate_match_mode": "exact"}, " 代充 ", true},
		{"regex", map[string]string{"keyword_gate_keywords": "^(代充|代开)\\s*\\S+", "keyword_gate_match_type": "regex"}, "代开 发票", true},
		{"regex miss", map[string]string{"keyword_gate_keywords": "^(代充|代开)", "keyword_gate_match_type": "regex"}, "我要代开", false},
		{"a bad stored regex never matches", map[string]string{"keyword_gate_keywords": "[\n广告", "keyword_gate_match_type": "regex"}, "广告", true},
		{"no keywords", map[string]string{}, "anything", false},
	} {
		if got := keywordGateMatched(test.settings, test.text); got != test.want {
			t.Errorf("%s: matched=%v, want %v", test.name, got, test.want)
		}
	}
}
