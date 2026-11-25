package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestMySQLAIModelReasoningEffortSettings(t *testing.T) {
	const collection = "/api/admin/ai-models"
	fixture := newCRAuthFixture(t)
	token := fixture.token(fixture.admin("super_admin", true).ID)
	checkStatus := func(actual, expected int, body string) {
		t.Helper()
		if actual != expected {
			t.Fatalf("HTTP status=%d, want %d: %s", actual, expected, body)
		}
	}
	read := func(id int64, expectedEffort string) int64 {
		t.Helper()
		out := fixture.call(token, http.MethodGet, collection, nil)
		checkStatus(out.Code, http.StatusOK, out.Body.String())
		var models struct {
			Items []struct {
				ID      int64   `json:"id"`
				Version int64   `json:"version"`
				Effort  *string `json:"reasoning_effort"`
			} `json:"items"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &models); err != nil {
			t.Fatal(err)
		}
		for _, model := range models.Items {
			if model.ID == id {
				if model.Effort == nil || *model.Effort != expectedEffort {
					t.Fatalf("model %d did not expose reasoning_effort=%q: %s", id, expectedEffort, out.Body.String())
				}
				return model.Version
			}
		}
		t.Fatalf("model %d missing from the model list", id)
		return 0
	}
	create := func(format, effort string, expectedStatus int) int64 {
		t.Helper()
		out := fixture.call(token, http.MethodPost, collection, map[string]string{
			"name": fixture.prefix, "api_format": format, "model": "fixture-model", "reasoning_effort": effort,
		})
		checkStatus(out.Code, expectedStatus, out.Body.String())
		if expectedStatus != http.StatusOK {
			return 0
		}
		var model struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &model); err != nil || model.ID == 0 {
			t.Fatalf("create model response=%s, error=%v", out.Body.String(), err)
		}
		t.Cleanup(func() { fixture.exec("DELETE FROM ai_models WHERE id=?", model.ID) })
		return model.ID
	}
	update := func(id, version int64, values map[string]string, expectedStatus int) {
		t.Helper()
		out := fixture.call(token, http.MethodPut, fmt.Sprintf("%s/%d", collection, id), map[string]any{
			"expected_version": version, "values": values,
		})
		checkStatus(out.Code, expectedStatus, out.Body.String())
	}

	legacy, err := fixture.exec("INSERT INTO ai_models (name,api_format,model) VALUES (?,?,?)",
		fixture.prefix+"-legacy", "openai_chat_completions", "legacy-model").LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fixture.exec("DELETE FROM ai_models WHERE id=?", legacy) })
	read(legacy, "")

	model := create("openai_responses", "high", http.StatusOK)
	version := read(model, "high")
	update(model, version, map[string]string{"name": fixture.prefix + "-renamed"}, http.StatusOK)
	current := read(model, "high")
	update(model, version, map[string]string{"reasoning_effort": "none"}, http.StatusConflict)
	update(model, current, map[string]string{"reasoning_effort": "xhigh"}, http.StatusOK)
	current = read(model, "xhigh")
	update(model, current, map[string]string{"reasoning_effort": "unlimited"}, http.StatusBadRequest)
	update(model, current, map[string]string{"reasoning_effort": ""}, http.StatusOK)
	read(model, "")

	anthropic := create("anthropic", "max", http.StatusOK)
	anthropicVersion := read(anthropic, "max")
	update(anthropic, anthropicVersion, map[string]string{"reasoning_effort": "none"}, http.StatusBadRequest)
	create("anthropic", "minimal", http.StatusBadRequest)
	read(anthropic, "max")
}
