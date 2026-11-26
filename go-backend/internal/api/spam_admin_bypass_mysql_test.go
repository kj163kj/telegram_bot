package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestMySQLSpamFilterAdminBypassSetting(t *testing.T) {
	fixture := newCRAuthFixture(t)
	token := fixture.token(fixture.admin("super_admin", true).ID)
	const chatID int64 = -980411
	cleanup := func() {
		fixture.exec("DELETE FROM spam_filter_rules WHERE chat_id=?", chatID)
		fixture.exec("DELETE FROM spam_filter_settings WHERE chat_id=?", chatID)
	}
	cleanup()
	t.Cleanup(cleanup)
	type settings struct {
		Version     int  `json:"version"`
		Enabled     int  `json:"enabled"`
		IncludeBots int  `json:"include_bots"`
		SkipAdmins  *int `json:"skip_admins"`
	}
	read := func() settings {
		t.Helper()
		out := fixture.call(token, http.MethodGet, fmt.Sprintf("/api/admin/groups/%d/spam-filter", chatID), nil)
		crStatus(t, out, http.StatusOK)
		var body struct {
			Settings settings `json:"settings"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Settings
	}
	save := func(version int, values map[string]any) {
		t.Helper()
		out := fixture.call(token, http.MethodPut, fmt.Sprintf("/api/admin/groups/%d/spam-filter/settings", chatID), map[string]any{"expected_version": version, "values": values})
		crStatus(t, out, http.StatusOK)
	}

	initial := read()
	if initial.SkipAdmins == nil || *initial.SkipAdmins != 1 {
		t.Fatalf("admins must bypass AI review by default: %+v", initial)
	}
	save(initial.Version, map[string]any{"skip_admins": 0})
	off := read()
	if off.SkipAdmins == nil || *off.SkipAdmins != 0 || off.Version != initial.Version+1 {
		t.Fatalf("bypass not turned off: %+v", off)
	}
	// Saving another field keeps the stored choice.
	save(off.Version, map[string]any{"include_bots": 1})
	other := read()
	if other.SkipAdmins == nil || *other.SkipAdmins != 0 || other.IncludeBots != 1 {
		t.Fatalf("unrelated save changed the bypass: %+v", other)
	}
	save(other.Version, map[string]any{"skip_admins": 1})
	if on := read(); on.SkipAdmins == nil || *on.SkipAdmins != 1 {
		t.Fatalf("bypass not turned back on: %+v", on)
	}
}
