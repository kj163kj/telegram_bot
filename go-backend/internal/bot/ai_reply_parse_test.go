package bot

import (
	"strings"
	"testing"
)

func TestExtractAIJSONToleratesWrappedReplies(t *testing.T) {
	for _, test := range []struct {
		name, content, required, wantStatus string
	}{
		{"plain", `{"status":"clean"}`, "status", "clean"},
		{"code fence", "```json\n{\"status\":\"violation\",\"type_key\":\"ad\",\"confidence\":0.97}\n```", "status", "violation"},
		{"leading prose", `We need to classify this message. It promotes resold cloud accounts. {"status":"violation","type_key":"ad","confidence":0.96}`, "status", "violation"},
		{"reasoning tags", "<think>The user posts betting tips {\"status\":\"clean\"} is wrong</think>\n{\"status\":\"violation\",\"type_key\":\"gambling\",\"confidence\":0.93}", "status", "violation"},
		{"quoted example before answer", `Allowed output: {"status":"clean"} or a violation. Answer: {"status":"uncertain","type_key":"ad","confidence":0.4}`, "status", "uncertain"},
		{"matcher", `Result: {"match":true,"confidence":0.95}`, "match", ""},
	} {
		result, err := extractAIJSON(test.content, test.required)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if _, ok := result[test.required]; !ok {
			t.Fatalf("%s: missing %s in %v", test.name, test.required, result)
		}
		if test.wantStatus != "" && result["status"] != test.wantStatus {
			t.Fatalf("%s: status=%v want %s", test.name, result["status"], test.wantStatus)
		}
	}
}

func TestExtractAIJSONReportsTheReply(t *testing.T) {
	_, err := extractAIJSON("Warning: upstream quota exceeded, please retry later", "status")
	if err == nil || !strings.Contains(err.Error(), "AI 回复不是有效 JSON") || !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatalf("unhelpful parse error: %v", err)
	}
	if _, err := extractAIJSON(`{"verdict":"spam"}`, "status"); err == nil {
		t.Fatal("object without the required key was accepted")
	}
	if _, err := extractAIJSON("  ", "status"); err == nil || !strings.Contains(err.Error(), "AI 回复为空") {
		t.Fatalf("empty reply error: %v", err)
	}
}

func TestAIReplyContentAcceptsEitherTransport(t *testing.T) {
	envelope := []byte(`{"choices":[{"message":{"content":"{\"status\":\"clean\"}"}}]}`)
	if content, err := aiReplyContent(envelope, true); err != nil || content != `{"status":"clean"}` {
		t.Fatalf("stream requested, JSON returned: %q %v", content, err)
	}
	stream := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"status\\\":\\\"clean\\\"}\"}}]}\n\ndata: [DONE]\n")
	if content, err := aiReplyContent(stream, false); err != nil || content != `{"status":"clean"}` {
		t.Fatalf("JSON requested, stream returned: %q %v", content, err)
	}
	if _, err := aiReplyContent([]byte("data: {\"error\":{\"message\":\"model overloaded\"}}\n"), true); err == nil || !strings.Contains(err.Error(), "model overloaded") {
		t.Fatalf("stream error event hidden: %v", err)
	}
}
