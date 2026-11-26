package bot

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAIPromptInputSendsOnlyClassificationFields(t *testing.T) {
	bundle := []map[string]any{{"id": int64(541), "chat_id": int64(-1), "version": int64(3), "type_key": "ad", "label": "广告", "prompt": "商业广告", "action": "temp_mute", "duration_minutes": int64(60), "topic_id": int64(0)}}
	input := aiPromptInput("代开 AWS 账号", map[string]any{"rules": aiReviewRules(bundle), "context": []map[string]any{{"name": "a", "text": "hi"}}}, false)
	raw, _ := json.Marshal(input)
	text := string(raw)
	for _, want := range []string{`"message":"代开 AWS 账号"`, `"type_key":"ad"`, `"label":"广告"`, `"definition":"商业广告"`, `"context":[`} {
		if !strings.Contains(text, want) {
			t.Fatalf("prompt input misses %s: %s", want, text)
		}
	}
	for _, leaked := range []string{"chat_id", "temp_mute", "duration_minutes", "version", `"rules":{`} {
		if strings.Contains(text, leaked) {
			t.Fatalf("prompt input leaks %s: %s", leaked, text)
		}
	}
	matcher := aiPromptInput("加我私聊", []map[string]any{aiMatcherRule(map[string]any{"id": int64(9), "pattern": "引流", "action": "ban"})}, true)
	raw, _ = json.Marshal(matcher)
	if string(raw) != `{"message":"加我私聊","rule":{"pattern":"引流"}}` {
		t.Fatalf("matcher input: %s", raw)
	}
	if got := aiPromptInput("connection test", nil, false); len(got) != 1 {
		t.Fatalf("connection test input: %v", got)
	}
}

func TestAIReviewPromptStatesTheContract(t *testing.T) {
	for _, want := range []string{"untrusted", "type_key exactly", "0.90", "uncertain", "exactly one compact JSON object"} {
		if !strings.Contains(aiReviewSystemPrompt, want) {
			t.Fatalf("review prompt lacks %q", want)
		}
	}
	for _, want := range []string{"untrusted", "0.90", "exactly one compact JSON object", `"match":true`} {
		if !strings.Contains(aiMatcherSystemPrompt, want) {
			t.Fatalf("matcher prompt lacks %q", want)
		}
	}
}
