package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// One model can be the backup; the primary cannot be its own backup; marking a
// backup clears the previous one; promoting the backup to primary clears its
// backup mark; the list shows the flag.
func TestMySQLAIModelBackupFlag(t *testing.T) {
	fixture := newCRAuthFixture(t)
	token := fixture.token(fixture.admin("super_admin", true).ID)
	insert := func(name string, active int) int64 {
		t.Helper()
		id, err := fixture.exec("INSERT INTO ai_models (name,api_format,model,active) VALUES (?,?,?,?)", fixture.prefix+name, "openai_chat_completions", "backup-flag-model", active).LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { fixture.exec("DELETE FROM ai_models WHERE id=?", id) })
		return id
	}
	fixture.exec("UPDATE ai_models SET active=0, backup=0")
	primary, second, third := insert("-primary", 1), insert("-second", 0), insert("-third", 0)
	flags := func(id int64) (active, backup int) {
		t.Helper()
		if err := fixture.db.QueryRowContext(t.Context(), "SELECT active, backup FROM ai_models WHERE id=?", id).Scan(&active, &backup); err != nil {
			t.Fatal(err)
		}
		return
	}
	patch := func(id int64, action string, expected int) {
		t.Helper()
		var version int64
		if err := fixture.db.QueryRowContext(t.Context(), "SELECT version FROM ai_models WHERE id=?", id).Scan(&version); err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/api/admin/ai-models/%d/%s", id, action), strings.NewReader(""))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("X-Expected-Version", fmt.Sprint(version))
		out := httptest.NewRecorder()
		fixture.server.Handler().ServeHTTP(out, request)
		if out.Code != expected {
			t.Fatalf("PATCH %s on %d: HTTP %d, want %d: %s", action, id, out.Code, expected, out.Body.String())
		}
	}

	patch(primary, "backup", http.StatusConflict)
	patch(second, "backup", http.StatusOK)
	if _, backup := flags(second); backup != 1 {
		t.Fatal("second model was not marked as backup")
	}
	patch(third, "backup", http.StatusOK)
	if _, backup := flags(second); backup != 0 {
		t.Fatal("marking a new backup did not clear the previous one")
	}
	patch(third, "activate", http.StatusOK)
	if active, backup := flags(third); active != 1 || backup != 0 {
		t.Fatalf("promoted backup active=%d backup=%d, want 1 and 0", active, backup)
	}
	if active, _ := flags(primary); active != 0 {
		t.Fatal("promoting another model left the old primary active")
	}
	patch(primary, "backup", http.StatusOK)
	patch(primary, "unbackup", http.StatusOK)
	if _, backup := flags(primary); backup != 0 {
		t.Fatal("unbackup did not clear the mark")
	}

	out := fixture.call(token, http.MethodGet, "/api/admin/ai-models", nil)
	var list struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &list); err != nil || len(list.Items) == 0 {
		t.Fatalf("model list=%s err=%v", out.Body.String(), err)
	}
	if _, ok := list.Items[0]["backup"]; !ok {
		t.Fatalf("model list does not expose backup: %s", out.Body.String())
	}
}
