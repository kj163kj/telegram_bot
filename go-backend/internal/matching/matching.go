package matching

import (
	"regexp"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var compiled = struct {
	sync.Mutex
	values map[string]*regexp.Regexp
}{values: map[string]*regexp.Regexp{}}

func Normalize(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, norm.NFKC.String(text))
	return strings.Join(strings.Fields(text), " ")
}
func Match(text, pattern, kind, mode string) (bool, error) {
	text = Normalize(text)
	if strings.TrimSpace(pattern) == "" {
		return false, nil
	}
	if kind == "regex" {
		compiled.Lock()
		defer compiled.Unlock()
		rule, ok := compiled.values[pattern]
		if !ok {
			var err error
			rule, err = regexp.Compile("(?i)" + pattern)
			if err != nil {
				return false, err
			}
			if len(compiled.values) >= 512 {
				compiled.values = map[string]*regexp.Regexp{}
			}
			compiled.values[pattern] = rule
		}
		return rule.MatchString(text), nil
	}
	pattern = Normalize(pattern)
	if mode == "exact" {
		return strings.EqualFold(text, pattern), nil
	}
	return strings.Contains(strings.ToLower(text), strings.ToLower(pattern)), nil
}
