package api

import "testing"

func TestNormalizeReplyRegexUsesSingleMatchMode(t *testing.T) {
	payload := keywordReplyInput{
		Pattern:   `文档\s*下载`,
		MatchType: "regex",
		MatchMode: "exact",
		ParseMode: "none",
		ReplyText: "查看文档",
	}
	if err := normalizeReply(&payload); err != nil {
		t.Fatal(err)
	}
	if payload.MatchMode != "fuzzy" || payload.ParseMode != "HTML" {
		t.Fatalf("regex match mode=%q, want normalized fuzzy storage", payload.MatchMode)
	}
}

func TestNormalizeReplyKeywordKeepsExactMode(t *testing.T) {
	payload := keywordReplyInput{
		Pattern:   "文档",
		MatchType: "keyword",
		MatchMode: "exact",
		ParseMode: "none",
		ReplyText: "查看文档",
	}
	if err := normalizeReply(&payload); err != nil {
		t.Fatal(err)
	}
	if payload.MatchMode != "exact" || payload.ParseMode != "HTML" {
		t.Fatalf("keyword match mode=%q, want exact", payload.MatchMode)
	}
}
