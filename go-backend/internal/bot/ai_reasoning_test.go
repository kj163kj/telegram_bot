package bot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

type reasoningTestTransport func(*http.Request) (*http.Response, error)

func (transport reasoningTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestPerformAIReasoningEffort(t *testing.T) {
	tests := []struct {
		name, format, effort, path, response string
		base, host, instructionRole          string
		stream                               bool
		options                              map[string]any
	}{
		{
			name: "official chat completions default", format: "openai_chat_completions",
			host: "api.openai.com", instructionRole: "system",
			path: "/v1/chat/completions", response: `{"choices":[{"message":{"content":"{\"status\":\"clean\"}"}}]}`,
			options: map[string]any{"temperature": float64(0), "max_tokens": float64(160)},
		},
		{
			name: "official chat completions with reasoning", format: "openai_chat_completions", effort: "high",
			base: "https://API.OPENAI.COM:443/v1/", host: "api.openai.com", instructionRole: "developer",
			path: "/v1/chat/completions", response: `{"choices":[{"message":{"content":"{\"status\":\"clean\"}"}}]}`,
			options: map[string]any{"reasoning_effort": "high", "max_completion_tokens": float64(8192)},
		},
		{
			name: "compatible chat completions with reasoning", format: "openai_chat_completions", effort: "high",
			base: "https://api.openai.com.fixture.example", host: "api.openai.com.fixture.example", instructionRole: "system",
			path: "/chat/completions", stream: true,
			response: "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"{\\\"status\\\":\\\"clean\\\"}\"}}]}\n\n",
			options:  map[string]any{"reasoning_effort": "high", "max_completion_tokens": float64(8192)},
		},
		{
			name: "chat completions with reasoning disabled", format: "openai_chat_completions", effort: "none",
			path: "/chat/completions", response: `{"choices":[{"message":{"content":"{\"status\":\"clean\"}"}}]}`,
			options: map[string]any{"reasoning_effort": "none", "max_completion_tokens": float64(160)},
		},
		{
			name: "responses default", format: "openai_responses",
			path: "/responses", response: `{"output":[{"content":[{"type":"output_text","text":"{\"status\":\"clean\"}"}]}]}`,
			options: map[string]any{"temperature": float64(0), "max_output_tokens": float64(160)},
		},
		{
			name: "responses with reasoning", format: "openai_responses", effort: "medium",
			path: "/responses", response: `{"output":[{"type":"reasoning","summary":[]},{"content":[{"type":"output_text","text":"{\"status\":\"clean\"}"}]}]}`,
			options: map[string]any{"reasoning": map[string]any{"effort": "medium"}, "max_output_tokens": float64(8192)},
		},
		{
			name: "anthropic default", format: "anthropic",
			path: "/v1/messages", response: `{"content":[{"type":"text","text":"{\"status\":\"clean\"}"}]}`,
			options: map[string]any{"temperature": float64(0), "max_tokens": float64(160)},
		},
		{
			name: "anthropic with reasoning", format: "anthropic", effort: "low",
			path: "/v1/messages", stream: true,
			response: "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"thinking\"}}\n\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"{\\\"status\\\":\\\"clean\\\"}\"}}\n\n",
			options:  map[string]any{"thinking": map[string]any{"type": "adaptive"}, "output_config": map[string]any{"effort": "low"}, "max_tokens": float64(8192)},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			base := test.base
			if test.host == "" {
				base = "https://fixture.example"
			}
			transport := reasoningTestTransport(func(req *http.Request) (*http.Response, error) {
				var payload map[string]any
				if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
					return nil, err
				}
				if req.URL.Path != test.path || payload["stream"] != test.stream {
					t.Errorf("got path %s and stream=%v, want %s and stream=%v", req.URL.Path, payload["stream"], test.path, test.stream)
				}
				if test.host != "" && !strings.EqualFold(req.URL.Hostname(), test.host) {
					t.Errorf("got host %s, want %s", req.URL.Hostname(), test.host)
				}
				if test.instructionRole != "" {
					messages, ok := payload["messages"].([]any)
					if !ok || len(messages) != 2 {
						t.Errorf("got messages %#v, want two messages", payload["messages"])
					} else {
						instruction, ok := messages[0].(map[string]any)
						if !ok || instruction["role"] != test.instructionRole {
							t.Errorf("got instruction %#v, want role %q", messages[0], test.instructionRole)
						}
					}
				}
				for _, field := range []string{"model", "stream", "messages", "input", "system"} {
					delete(payload, field)
				}
				if !reflect.DeepEqual(payload, test.options) {
					t.Errorf("got request options %#v, want %#v", payload, test.options)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(test.response))}, nil
			})

			runtime := &Runtime{aiHTTP: &http.Client{Transport: transport}}
			model := map[string]any{"api_format": test.format, "base_url": base, "model": "fixture", "stream_enabled": test.stream}
			if test.effort != "" {
				model["reasoning_effort"] = test.effort
			}
			result, err := runtime.performAI(context.Background(), "message", nil, model)
			if err != nil || result["status"] != "clean" {
				t.Fatalf("expected clean result, got %v, error=%v", result, err)
			}
		})
	}
}
