package bot

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"telegram-verify/go-backend/internal/database"
)

var (
	telegramTagRE    = regexp.MustCompile(`<(/?)([a-zA-Z-]+)((?:\s[^<>]*)?)>`)
	telegramEntityRE = regexp.MustCompile(`&(lt|gt|amp|quot|#\d+|#x[0-9a-fA-F]+);`)
	telegramHTMLTags = map[string]bool{"b": true, "strong": true, "i": true, "em": true, "u": true, "ins": true, "s": true, "strike": true, "del": true,
		"span": true, "tg-spoiler": true, "a": true, "code": true, "pre": true, "blockquote": true, "tg-emoji": true}
)

// checkTelegramHTML reports what Telegram would refuse to parse with
// parse_mode HTML: unsupported or unbalanced tags and unescaped <, > or &.
func checkTelegramHTML(text string) error {
	var open []string
	pos := 0
	plain := func(s string) error {
		if strings.ContainsAny(telegramEntityRE.ReplaceAllString(s, ""), "<>&") {
			return fmt.Errorf("unescaped character in %q", s)
		}
		return nil
	}
	for _, m := range telegramTagRE.FindAllStringSubmatchIndex(text, -1) {
		if err := plain(text[pos:m[0]]); err != nil {
			return err
		}
		pos = m[1]
		name := strings.ToLower(text[m[4]:m[5]])
		if !telegramHTMLTags[name] {
			return fmt.Errorf("unsupported tag <%s>", name)
		}
		if text[m[2]:m[3]] != "/" {
			open = append(open, name)
			continue
		}
		if len(open) == 0 || open[len(open)-1] != name {
			return fmt.Errorf("unbalanced </%s>", name)
		}
		open = open[:len(open)-1]
	}
	if err := plain(text[pos:]); err != nil {
		return err
	}
	if len(open) > 0 {
		return fmt.Errorf("unclosed <%s>", open[len(open)-1])
	}
	return nil
}

func TestCheckTelegramHTMLCatchesBrokenMarkup(t *testing.T) {
	for _, bad := range []string{"<b>x", "<b>x</i>", "a < b", "a & b", "<div>x</div>"} {
		if checkTelegramHTML(bad) == nil {
			t.Fatalf("%q passed", bad)
		}
	}
	if err := checkTelegramHTML(`<b>x</b> &amp; <a href="tg://user?id=1">y</a><blockquote expandable>z</blockquote>`); err != nil {
		t.Fatal(err)
	}
}

// Every default template and fixed bot text is valid Telegram HTML, before
// and after hostile names and reasons are filled in.
func TestMessageTextsAreTelegramHTML(t *testing.T) {
	user := User{ID: 42, FirstName: "<Eve & Co>", Username: ""}
	values := templateValues(user, "群<&>", map[string]any{"token_expires": "10 分钟", "cooldown": "30 分钟", "remaining": 8, "duration": "1小时"})
	values["nickname"] = values["username"]
	texts := map[string]string{
		"defaultLongTextReply": defaultLongTextReply, "defaultRateLimitReply": defaultRateLimitReply,
		"defaultWelcomeMessage": defaultWelcomeMessage, "defaultGroupWelcomeMessage": defaultGroupWelcomeMessage,
		"verificationLinkExpiredText": verificationLinkExpiredText, "verificationLinkMismatchText": verificationLinkMismatchText,
	}
	defaults := database.DefaultSettings()
	for key, value := range defaults {
		if strings.HasSuffix(key, "_message") || strings.HasSuffix(key, "_template") {
			texts[key] = value
		}
	}
	if defaults["welcome_message"] != defaultWelcomeMessage || defaults["group_welcome_message"] != defaultGroupWelcomeMessage {
		t.Fatal("bot welcome fallbacks differ from the database defaults")
	}
	for _, command := range []string{"mute", "warn", "ban", "dban", "kick", "unmute", "unban", "unwarn", "other"} {
		texts["commandSuccess:"+command] = commandSuccess(command, mentionHTML(user), user.ID, "<script> & more", 600, 1, nil)
	}
	texts["reportNoticeText"] = reportNoticeText(reportState{ChatID: -1001234567890, MessageID: 5, TargetID: 42, ReporterID: 7, Reason: "<广告> & 诈骗", ChatTitle: "A<&>B", Target: user})
	texts["appendQuote"] = strings.Join(appendQuote([]string{"x"}, "<b>原文</b> & 更多", true), "\n")
	for name, text := range texts {
		if err := checkTelegramHTML(text); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, text)
		}
		if rendered := render(text, values); checkTelegramHTML(rendered) != nil {
			t.Fatalf("%s rendered: %v\n%s", name, checkTelegramHTML(rendered), rendered)
		}
	}
	if strings.Contains(texts["reportNoticeText"], "<广告>") || !strings.Contains(texts["reportNoticeText"], "<blockquote>&lt;广告&gt; &amp; 诈骗</blockquote>") {
		t.Fatalf("report reason not quoted and escaped:\n%s", texts["reportNoticeText"])
	}
	if got := appendQuote(nil, "  ", false); len(got) != 0 {
		t.Fatalf("empty quote added %v", got)
	}
	// Result messages keep "ID:" at the start of a line so replies to them
	// still find the target user.
	for _, command := range []string{"mute", "warn", "ban", "kick", "unmute", "unban", "unwarn"} {
		if match := linkedResultIDRE.FindStringSubmatch(texts["commandSuccess:"+command]); len(match) != 2 || match[1] != "42" {
			t.Fatalf("%s result lost its linked ID line:\n%s", command, texts["commandSuccess:"+command])
		}
	}
}
