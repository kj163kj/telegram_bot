package matching

import (
	"strings"
	"testing"
)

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

func TestPatternListsSplitAsEntered(t *testing.T) {
	keywords := Patterns("广告, 引流\n加微信；代充;\n\n  返利  ", "keyword")
	if strings.Join(keywords, "|") != "广告|引流|加微信|代充|返利" {
		t.Fatalf("keywords %q", keywords)
	}
	regexes := Patterns("a{1,3}b\r\n(代充|代开)\n", "regex")
	if len(regexes) != 2 || regexes[0] != "a{1,3}b" || regexes[1] != "(代充|代开)" {
		t.Fatalf("a regex keeps its commas: %q", regexes)
	}
}

func TestMatchAnyFollowsTypeAndMode(t *testing.T) {
	for _, test := range []struct {
		text, list, kind, mode, want string
		matched                      bool
	}{
		{"出售ＴＧ账号，私聊", "账号,飞机号", "keyword", "fuzzy", "账号", true},
		{"出售账号", "账号", "keyword", "exact", "", false},
		{" 账号 ", "飞机号\n账号", "keyword", "exact", "账号", true},
		{"代充 Netflix", "^代(充|开)\nfoo", "regex", "fuzzy", "^代(充|开)", true},
		{"我想代充", "^代(充|开)", "regex", "fuzzy", "", false},
		{"hello", "", "keyword", "fuzzy", "", false},
	} {
		pattern, matched, err := MatchAny(test.text, test.list, test.kind, test.mode)
		if err != nil || matched != test.matched || pattern != test.want {
			t.Errorf("MatchAny(%q, %q, %s, %s) = %q %v %v", test.text, test.list, test.kind, test.mode, pattern, matched, err)
		}
	}
}

func TestValidatePatternsNamesTheBadExpression(t *testing.T) {
	if err := ValidatePatterns("ok\n[\nfine", "regex"); err == nil || !strings.HasPrefix(err.Error(), "第 2 条正则表达式无效") {
		t.Fatalf("err %v", err)
	}
	if err := ValidatePatterns("[", "keyword"); err != nil {
		t.Fatalf("keywords are not expressions: %v", err)
	}
}
