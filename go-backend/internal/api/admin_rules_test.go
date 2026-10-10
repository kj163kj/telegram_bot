package api

import "testing"

func TestNormalizeAIModelRejectsUnsafeURLs(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1:8880/?", "https://169.254.169.254", "https://evil.example/v1", "https://api.openai.com/v1?"} {
		payload := aiModelInput{Name: "test", Model: "test", BaseURL: raw}
		if normalizeAIModel(&payload, "api.openai.com") == nil {
			t.Fatalf("unsafe AI model %q accepted", raw)
		}
	}
	for _, raw := range []string{"", "https://api.openai.com/v1"} {
		payload := aiModelInput{Name: "test", Model: "test", BaseURL: raw}
		if err := normalizeAIModel(&payload, "api.openai.com"); err != nil {
			t.Fatal(err)
		}
	}
}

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
