package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// A late update is refused again on every retry, so the API refuses the
// retry itself and the list marks the task for manual handling.
func TestMySQLLateUpdateRetryIsRefused(t *testing.T) {
	f := newCRAuthFixture(t)
	super := f.admin("super_admin", true)
	updateID := time.Now().UnixNano() % 1_000_000_000_000
	chat := -int64(1_009_800_000_000) - updateID%1_000_000
	late := fmt.Sprintf("late update %d: group already started update %d; manual review required, automatic replay refused", updateID, updateID+1)
	for i, lastError := range []string{late, "Telegram API 400: Bad Request: fixture"} {
		f.exec("INSERT INTO telegram_update_queue (update_id,shard_id,group_id,payload,status,last_error,processed_at) VALUES (?,0,?,'{}','failed',?,UTC_TIMESTAMP())", updateID+int64(i)*10, chat, lastError)
	}
	t.Cleanup(func() { f.db.ExecContext(f.ctx, "DELETE FROM telegram_update_queue WHERE group_id=?", chat) })
	token := f.token(super.ID)

	out := f.call(token, http.MethodGet, fmt.Sprintf("/api/admin/failed-tasks?chat_id=%d&page_size=100", chat), nil)
	crStatus(t, out, http.StatusOK)
	var list struct {
		Items []struct {
			ID   string `json:"id"`
			Late bool   `json:"late"`
		} `json:"items"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &list); err != nil || len(list.Items) != 2 {
		t.Fatalf("list=%s err=%v", out.Body.String(), err)
	}
	ids := map[bool]string{}
	for _, item := range list.Items {
		ids[item.Late] = item.ID
	}
	if ids[true] == "" || ids[false] == "" {
		t.Fatalf("late marking wrong: %s", out.Body.String())
	}
	out = f.call(token, http.MethodPost, "/api/admin/failed-tasks/update/"+ids[true]+"/retry", nil)
	crStatus(t, out, http.StatusConflict)
	var status string
	if err := f.db.QueryRowContext(f.ctx, "SELECT status FROM telegram_update_queue WHERE id=?", ids[true]).Scan(&status); err != nil || status != "failed" {
		t.Fatalf("late update status=%q err=%v, want failed", status, err)
	}
	out = f.call(token, http.MethodPost, "/api/admin/failed-tasks/update/"+ids[false]+"/retry", nil)
	crStatus(t, out, http.StatusOK)
}
