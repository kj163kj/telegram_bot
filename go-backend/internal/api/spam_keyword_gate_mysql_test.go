package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestMySQLSpamKeywordGateMatchModes(t *testing.T) {
	f := newCRAuthFixture(t)
	const chatID int64 = -1000009807001
	clean := func() {
		f.exec("DELETE FROM spam_filter_rules WHERE chat_id=?", chatID)
		f.exec("DELETE FROM spam_filter_settings WHERE chat_id=?", chatID)
		f.exec("DELETE FROM `groups` WHERE chat_id=?", chatID)
	}
	clean()
	t.Cleanup(clean)
	f.exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Gate',1)", chatID)
	token := f.token(f.admin("super_admin", true).ID)
	base := fmt.Sprintf("/api/admin/groups/%d/spam-filter", chatID)
	read := func() map[string]any {
		t.Helper()
		out := f.call(token, http.MethodGet, base, nil)
		crStatus(t, out, http.StatusOK)
		var body struct {
			Settings map[string]any `json:"settings"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Settings
	}
	settings := read()
	if settings["keyword_gate_match_type"] != "keyword" || settings["keyword_gate_match_mode"] != "fuzzy" {
		t.Fatalf("defaults: %v", settings)
	}
	save := func(values map[string]any) *httpResult {
		t.Helper()
		out := f.call(token, http.MethodPut, base+"/settings", map[string]any{"expected_version": read()["version"], "values": values})
		return &httpResult{out.Code, out.Body.String()}
	}

	bad := save(map[string]any{"keyword_gate_mode": "blacklist", "keyword_gate_match_type": "regex", "keyword_gate_keywords": "代充\n(未闭合"})
	if bad.code != http.StatusBadRequest || !strings.Contains(bad.body, "第 2 条正则表达式无效") {
		t.Fatalf("invalid regex: %d %s", bad.code, bad.body)
	}
	if got := save(map[string]any{"keyword_gate_match_type": "fuzzy"}); got.code != http.StatusBadRequest {
		t.Fatalf("invalid match type accepted: %d", got.code)
	}
	ok := save(map[string]any{"keyword_gate_mode": "blacklist", "keyword_gate_match_type": "regex", "keyword_gate_match_mode": "exact", "keyword_gate_keywords": "^代(充|开)\n\\d{6,}"})
	if ok.code != http.StatusOK {
		t.Fatalf("save: %d %s", ok.code, ok.body)
	}
	settings = read()
	if settings["keyword_gate_match_type"] != "regex" || settings["keyword_gate_match_mode"] != "fuzzy" || settings["keyword_gate_mode"] != "blacklist" {
		t.Fatalf("a regex list keeps fuzzy matching: %v", settings)
	}
	if got := save(map[string]any{"keyword_gate_match_type": "keyword", "keyword_gate_match_mode": "exact", "keyword_gate_keywords": "代充,引流"}); got.code != http.StatusOK {
		t.Fatalf("exact keywords: %d %s", got.code, got.body)
	}
	if settings = read(); settings["keyword_gate_match_mode"] != "exact" {
		t.Fatalf("exact not stored: %v", settings)
	}

	preview := func(body map[string]any) (int, map[string]any) {
		t.Helper()
		out := f.call(token, http.MethodPost, base+"/keyword-preview", body)
		var result map[string]any
		_ = json.Unmarshal(out.Body.Bytes(), &result)
		return out.Code, result
	}
	code, result := preview(map[string]any{"text": "代开 发票", "keywords": "foo\n^代(充|开)", "match_type": "regex", "match_mode": "fuzzy"})
	if code != 200 || result["matched"] != true || result["pattern"] != "^代(充|开)" {
		t.Fatalf("regex preview: %d %v", code, result)
	}
	code, result = preview(map[string]any{"text": "代充吗", "keywords": "代充,引流", "match_type": "keyword", "match_mode": "exact"})
	if code != 200 || result["matched"] != false {
		t.Fatalf("exact preview: %d %v", code, result)
	}
	if code, _ = preview(map[string]any{"text": "x", "keywords": "[", "match_type": "regex", "match_mode": "fuzzy"}); code != 400 {
		t.Fatalf("invalid regex preview: %d", code)
	}
	scoped := f.token(f.admin("group_admin", true).ID)
	crStatus(t, f.call(scoped, http.MethodPost, base+"/keyword-preview", map[string]any{"text": "x", "keywords": "x"}), http.StatusForbidden)
}

type httpResult struct {
	code int
	body string
}
