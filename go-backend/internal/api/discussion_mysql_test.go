package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/telegram"
)

func TestMySQLDiscussionAndVerification(t *testing.T) {
	f := newCRAuthFixture(t)
	if err := database.Bootstrap(f.ctx, f.db, f.server.cfg); err != nil {
		t.Fatal(err)
	}
	const groupID int64 = -1001234071818
	const channelID int64 = -1001234071819
	const path = "/api/admin/groups/-1001234071818"
	f.exec("INSERT INTO `groups` (chat_id,title,chat_type) VALUES (?,'Discussion','supergroup')", groupID)
	defer f.exec("DELETE FROM `groups` WHERE chat_id=?", groupID)
	defer f.exec("DELETE FROM group_settings WHERE chat_id=?", groupID)
	defer f.exec("DELETE FROM configuration_versions WHERE resource=?", fmt.Sprintf("group:%d", groupID))
	defer f.exec("DELETE FROM admin_logs WHERE chat_id=?", groupID)
	original, _, _, err := f.server.store.VersionedSettings(f.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, err := f.server.store.UpdateSettingsAtVersion(f.ctx, map[string]string{"require_channel_join": original["require_channel_join"], "required_channel_chat_id": original["required_channel_chat_id"]}, nil)
		if err != nil {
			t.Error(err)
		}
	}()
	if _, err := f.server.store.UpdateSettingsAtVersion(f.ctx, map[string]string{"require_channel_join": "0", "required_channel_chat_id": "@other"}, nil); err != nil {
		t.Fatal(err)
	}

	var linked atomic.Int64
	var rights, canDelete atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			ChatID json.RawMessage `json:"chat_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		result := map[string]any{"id": 1}
		switch {
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			switch string(payload.ChatID) {
			case fmt.Sprint(groupID):
				result = map[string]any{"type": "supergroup", "id": groupID, "linked_chat_id": linked.Load()}
			case `"@news"`, fmt.Sprint(channelID):
				result = map[string]any{"type": "channel", "id": channelID, "username": "news"}
			default:
				result = map[string]any{"type": "channel", "id": channelID - 1}
			}
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			result = map[string]any{"status": "administrator", "can_delete_messages": canDelete.Load() && string(payload.ChatID) == fmt.Sprint(groupID), "can_pin_messages": rights.Load() && string(payload.ChatID) == fmt.Sprint(groupID), "can_edit_messages": rights.Load() && string(payload.ChatID) == fmt.Sprint(channelID)}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	f.server.telegram = telegram.NewClient(upstream.URL, channelTestToken{}, time.Second)
	f.server.mtproto = nil // linkage must also work without a user session
	token := f.token(f.admin("super_admin", true).ID)
	version := func(chatID *int64) int64 {
		_, _, v, err := f.server.store.VersionedSettings(f.ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	call := func(method, url string, p map[string]any, status int) {
		t.Helper()
		resp := f.call(token, method, url, p)
		if resp.Code != status {
			t.Fatalf("%s %s %v: HTTP %d want %d: %s", method, url, p, resp.Code, status, resp.Body.String())
		}
	}
	group := int64(groupID)
	patch := func(values map[string]string, status int) {
		t.Helper()
		call("PUT", path+"/settings", map[string]any{"values": values, "expected_version": version(&group)}, status)
	}
	check := func(wantID int64, required bool, match string) {
		t.Helper()
		resp := f.call(token, "GET", path+"/discussion", nil)
		var state struct {
			Channel  int64           `json:"channel_id"`
			Required bool            `json:"require_channel_join"`
			Matches  json.RawMessage `json:"verification_matches"`
		}
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &state) != nil || state.Channel != wantID || state.Required != required || string(state.Matches) != match {
			t.Fatalf("unexpected discussion state: %d %s", resp.Code, resp.Body.String())
		}
	}
	crStatus(t, f.call(f.token(f.admin("group_admin", true).ID), "GET", path+"/discussion", nil), 403)
	crStatus(t, f.call(token, "POST", path+"/discussion", nil), 405)
	check(0, false, "")
	linked.Store(channelID)
	check(channelID, false, "")
	before := version(&group)
	defer f.exec("DELETE FROM discussion_settings WHERE chat_id=?", groupID)
	read := func(v int, enabled, comments, pin bool, count int) {
		t.Helper()
		resp := f.call(token, "GET", path+"/discussion", nil)
		var state struct {
			Version  int `json:"version"`
			Settings struct {
				Enabled  bool  `json:"enabled"`
				AutoPin  bool  `json:"auto_pin"`
				Comments bool  `json:"comments_enabled"`
				Buttons  []any `json:"buttons"`
			} `json:"settings"`
		}
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &state) != nil || state.Version != v || state.Settings.Enabled != enabled || state.Settings.Comments != comments || state.Settings.AutoPin != pin || len(state.Settings.Buttons) != count {
			t.Fatalf("unexpected discussion settings: %d %s", resp.Code, resp.Body.String())
		}
	}
	read(0, false, true, true, 0)
	options := map[string]any{"enabled": true, "auto_pin": true, "buttons_enabled": true, "button_columns": 2, "buttons": []any{}}
	payload := map[string]any{"channel_id": channelID, "expected_version": 0, "settings": options}
	save := func(status int) { t.Helper(); call("PUT", path+"/discussion", payload, status) }
	crStatus(t, f.call(f.token(f.admin("group_admin", true).ID), "PUT", path+"/discussion", payload), 403)
	save(400) // no buttons
	options["buttons"] = []any{map[string]string{"text": "News", "url": "https://t.me/news"}}
	save(400) // missing channel edit rights
	options["auto_pin"] = false
	options["buttons_enabled"] = false
	save(400) // missing group pin rights
	options["buttons_enabled"] = true
	rights.Store(true)
	save(200)
	save(409)
	read(1, true, true, false, 1)
	linked.Store(channelID - 1)
	read(0, false, true, true, 0)
	payload["expected_version"] = 1
	save(409)
	linked.Store(channelID)
	rights.Store(false)
	options["enabled"] = false
	save(200)
	save(409)
	read(2, false, true, false, 1)
	// Disabling comments requires consent and delete rights, but no pin rights.
	payload["expected_version"] = 2
	options["enabled"], options["comments_enabled"], options["buttons_enabled"] = true, false, false
	payload["confirm_disable_comments"] = true
	save(400)
	canDelete.Store(true)
	delete(payload, "confirm_disable_comments")
	save(400)
	payload["confirm_disable_comments"] = true
	save(200)
	read(3, true, false, false, 1)
	delete(payload, "confirm_disable_comments")
	payload["expected_version"] = 3
	options["auto_pin"] = true
	save(200) // unrelated changes don't need fresh consent
	payload["expected_version"] = 4
	options["enabled"] = false
	save(200)
	payload["expected_version"] = 5
	options["enabled"] = true
	save(400) // resuming deletion requires confirmation
	canDelete.Store(false)
	options["comments_enabled"] = true
	save(200)
	read(6, true, true, true, 1)
	patch(map[string]string{"require_channel_join": "1"}, 400)
	call("PUT", "/api/admin/settings", map[string]any{"values": map[string]string{"require_channel_join": "1"}, "expected_version": version(nil)}, 400)
	if version(&group) != before {
		t.Fatal("rejected edit changed version")
	}
	// With just the switch overridden, changing the default target
	// must not silently change this enabled group's verification.
	call("PUT", "/api/admin/settings", map[string]any{"values": map[string]string{"required_channel_chat_id": "@news"}, "expected_version": version(nil)}, 200)
	patch(map[string]string{"require_channel_join": "1"}, 200)
	call("PUT", "/api/admin/settings", map[string]any{"values": map[string]string{"required_channel_chat_id": "@other"}, "expected_version": version(nil)}, 400)
	patch(map[string]string{"required_channel_chat_id": "@news"}, 200)
	call("PUT", "/api/admin/settings", map[string]any{"values": map[string]string{"required_channel_chat_id": "@other"}, "expected_version": version(nil)}, 200)
	patch(map[string]string{"required_channel_chat_id": "@other"}, 400)
	call("PUT", path+"/settings", map[string]any{"inherit": []string{"required_channel_chat_id"}, "expected_version": version(&group)}, 400)
	call("POST", "/api/admin/groups/settings/apply", map[string]any{"chat_ids": []int64{groupID}, "keys": []string{"required_channel_chat_id"}, "versions": map[int64]int64{groupID: version(&group)}, "defaults_version": version(nil)}, 400)
	check(channelID, true, "true")
	// Changing or removing the Telegram link is visible immediately.
	before = version(&group)
	linked.Store(channelID - 1)
	check(channelID-1, true, "false")
	linked.Store(0)
	check(0, true, "")
	if version(&group) != before {
		t.Fatal("reading a link changed verification settings")
	}
	linked.Store(channelID)
	patch(map[string]string{"required_channel_chat_id": fmt.Sprint(channelID)}, 200)
	check(channelID, true, "true")
	patch(map[string]string{"require_channel_join": "0", "required_channel_chat_id": "@other"}, 200)
	check(channelID, false, "")
}
