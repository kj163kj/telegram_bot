package matching

import (
	"fmt"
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

// Patterns splits a list of patterns as the admin entered it. Regular
// expressions come one per line, as a comma or semicolon may be part of
// one; keywords may also be separated by commas or semicolons.
func Patterns(list, kind string) []string {
	separators := func(r rune) bool { return r == '\n' || r == '\r' }
	if kind != "regex" {
		separators = func(r rune) bool { return strings.ContainsRune("\r\n,，;；", r) }
	}
	var result []string
	for _, item := range strings.FieldsFunc(list, separators) {
		if item = strings.TrimSpace(item); item != "" {
			result = append(result, item)
		}
	}
	return result
}

// MatchAny reports the first pattern in the list that matches the text.
// A regular expression that does not compile is an error; the caller
// validates lists before storing them.
func MatchAny(text, list, kind, mode string) (string, bool, error) {
	for _, pattern := range Patterns(list, kind) {
		matched, err := Match(text, pattern, kind, mode)
		if err != nil {
			return pattern, false, err
		}
		if matched {
			return pattern, true, nil
		}
	}
	return "", false, nil
}

// ValidatePatterns checks that every regular expression in a list
// compiles, and names the first that does not by its position.
func ValidatePatterns(list, kind string) error {
	if kind != "regex" {
		return nil
	}
	for i, pattern := range Patterns(list, kind) {
		if _, err := regexp.Compile("(?i)" + pattern); err != nil {
			return fmt.Errorf("第 %d 条正则表达式无效：%v", i+1, err)
		}
	}
	return nil
}
