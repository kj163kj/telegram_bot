package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestMySQLModerationSettingsAcceptLegacyDBanFields(t *testing.T) {
	fixture := newCRAuthFixture(t)
	token := fixture.token(fixture.admin("super_admin", true).ID)
	const chatID int64 = -980302
	fixture.exec("INSERT INTO moderation_command_settings (chat_id,dban_delete_mode,dban_delete_days,dban_delete_count) VALUES (?,'days',3,8)", chatID)
	t.Cleanup(func() { fixture.exec("DELETE FROM moderation_command_settings WHERE chat_id=?", chatID) })
	path := fmt.Sprintf("/api/admin/groups/%d/moderation-commands", chatID)
	update := fixture.call(token, http.MethodPut, path, map[string]any{
		"expected_version": 1,
		"values": map[string]any{
			"dban_enabled": 0, "dban_delete_mode": "count", "dban_delete_days": 2, "dban_delete_count": 20,
		},
	})
	crStatus(t, update, http.StatusOK)
	read := fixture.call(token, http.MethodGet, path, nil)
	crStatus(t, read, http.StatusOK)
	var settings struct {
		Version     int    `json:"version"`
		DBanEnabled int    `json:"dban_enabled"`
		Mode        string `json:"dban_delete_mode"`
		Days        int    `json:"dban_delete_days"`
		Count       int    `json:"dban_delete_count"`
	}
	if err := json.Unmarshal(read.Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Version != 2 || settings.DBanEnabled != 0 || settings.Mode != "days" || settings.Days != 3 || settings.Count != 8 {
		t.Fatalf("expected only the command setting to change: %+v", settings)
	}
}
