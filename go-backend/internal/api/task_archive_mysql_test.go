package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// Archived tasks leave the failed-task list, keep their status, and only the
// admins who may see a task can archive it; actions need a super admin.
func TestMySQLFailedTaskArchive(t *testing.T) {
	fixture := newCRAuthFixture(t)
	superToken := fixture.token(fixture.admin("super_admin", true).ID)
	groupToken := fixture.token(fixture.admin("group_admin", true).ID)
	const chatID, otherChatID = int64(-976101), int64(-976102)
	cleanup := func() {
		fixture.exec("DELETE FROM content_jobs WHERE chat_id IN (?,?)", chatID, otherChatID)
		fixture.exec("DELETE FROM action_ledger WHERE event_key LIKE 'archive-test:%'")
	}
	cleanup()
	t.Cleanup(cleanup)
	job := func(chat int64, key string) string {
		t.Helper()
		id, err := fixture.exec("INSERT INTO content_jobs (chat_id,event_key,message_id,payload_json,status,last_error) VALUES (?,?,1,'{}','failed','boom')", chat, key).LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(id)
	}
	first, second, other := job(chatID, "archive-test:a"), job(chatID, "archive-test:b"), job(otherChatID, "archive-test:c")
	fixture.exec("INSERT INTO action_ledger (event_key,step_key,method,payload_json,status) VALUES ('archive-test:action','s1','deleteMessage',?,'unknown')", fmt.Sprintf(`{"chat_id":%d,"message_id":1}`, chatID))
	list := func(chat int64) map[string]bool {
		t.Helper()
		out := fixture.call(superToken, http.MethodGet, fmt.Sprintf("/api/admin/failed-tasks?chat_id=%d&page_size=100", chat), nil)
		if out.Code != http.StatusOK {
			t.Fatalf("list HTTP %d: %s", out.Code, out.Body.String())
		}
		var body struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, item := range body.Items {
			seen[fmt.Sprint(item["kind"], ":", item["id"])] = true
		}
		return seen
	}
	archive := func(token string, payload any, expected int) int {
		t.Helper()
		out := fixture.call(token, http.MethodPost, "/api/admin/failed-tasks/archive", payload)
		if out.Code != expected {
			t.Fatalf("archive HTTP %d, want %d: %s", out.Code, expected, out.Body.String())
		}
		var body struct {
			Archived int `json:"archived"`
		}
		_ = json.Unmarshal(out.Body.Bytes(), &body)
		return body.Archived
	}

	if seen := list(chatID); !seen["content:"+first] || !seen["content:"+second] || !seen["action:archive-test:action"] {
		t.Fatalf("failed tasks before archiving: %v", seen)
	}
	if n := archive(superToken, map[string]any{"items": []map[string]string{{"kind": "content", "id": first}}}, http.StatusOK); n != 1 {
		t.Fatalf("archived %d, want 1", n)
	}
	if seen := list(chatID); seen["content:"+first] || !seen["content:"+second] {
		t.Fatalf("single archive result: %v", seen)
	}
	archive(groupToken, map[string]any{"items": []map[string]string{{"kind": "action", "id": "archive-test:action", "step_key": "s1"}}}, http.StatusForbidden)
	if n := archive(superToken, map[string]any{"all": true, "chat_id": chatID}, http.StatusOK); n != 2 {
		t.Fatalf("archive all archived %d, want 2 (job and action of this group)", n)
	}
	if seen := list(chatID); len(seen) != 0 {
		t.Fatalf("tasks left after archiving the group: %v", seen)
	}
	if seen := list(otherChatID); !seen["content:"+other] {
		t.Fatal("archiving one group archived another group's task")
	}
	var status string
	if err := fixture.db.QueryRowContext(t.Context(), "SELECT status FROM action_ledger WHERE event_key='archive-test:action'").Scan(&status); err != nil || status != "unknown" {
		t.Fatalf("archived action status=%q err=%v, want unknown", status, err)
	}

	out := fixture.call(superToken, http.MethodPost, "/api/admin/actions/reconcile-all", map[string]any{"chat_id": chatID})
	if out.Code != http.StatusOK {
		t.Fatalf("reconcile-all HTTP %d: %s", out.Code, out.Body.String())
	}
	out = fixture.call(groupToken, http.MethodPost, "/api/admin/actions/reconcile-all", map[string]any{"chat_id": chatID})
	if out.Code != http.StatusForbidden {
		t.Fatalf("group admin reconcile-all HTTP %d, want 403", out.Code)
	}
}
