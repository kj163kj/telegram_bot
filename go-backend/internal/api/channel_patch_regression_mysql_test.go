package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

func TestMySQLChannelSingleFieldTogglePatch(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := map[string]any{}
		switch {
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			result = map[string]any{"type": "channel", "id": -100123}
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			result = map[string]any{"id": 1}
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			result = map[string]any{"status": "administrator"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	ctx := context.Background()
	cfg := config.Load()
	cfg.BotInternalURL = upstream.URL
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	if err := database.Bootstrap(ctx, db, cfg); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	server := New(cfg, data)
	server.telegram = telegram.NewClient(upstream.URL, quizTestToken("channel-patch-fixture"), time.Second)
	handler := server.Handler()
	original, _, _, err := data.VersionedSettings(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := data.UpdateSettingsAtVersion(ctx, map[string]string{
			"require_channel_join": original["require_channel_join"], "required_channel_chat_id": original["required_channel_chat_id"],
		}, nil); err != nil {
			t.Error(err)
		}
	}()
	if _, err := data.UpdateSettingsAtVersion(ctx, map[string]string{"require_channel_join": "0", "required_channel_chat_id": "@existing_channel"}, nil); err != nil {
		t.Fatal(err)
	}
	adminRow, err := db.ExecContext(ctx, "INSERT INTO admins (username,password_hash,role,active,first_login_completed) VALUES (?,'fixture','super_admin',1,1)", fmt.Sprintf("channel-patch-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	adminID, err := adminRow.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	defer db.ExecContext(ctx, "DELETE FROM admins WHERE id=?", adminID)
	defer db.ExecContext(ctx, "DELETE FROM admin_sessions WHERE admin_id=?", adminID)
	admin, err := data.AdminByID(ctx, adminID)
	if err != nil {
		t.Fatal(err)
	}
	accessToken, err := server.auth.CreateToken(*admin)
	if err != nil {
		t.Fatal(err)
	}

	for _, scope := range []string{"global", "group_override", "group_inherited"} {
		t.Run(scope, func(t *testing.T) {
			path := "/api/admin/settings"
			var chatID *int64
			expectedChannel := "@existing_channel"
			if scope != "global" {
				id := -int64(time.Now().UnixNano())
				chatID = &id
				path = fmt.Sprintf("/api/admin/groups/%d/settings", id)
				if _, err := db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Channel Patch Regression',1)", id); err != nil {
					t.Fatal(err)
				}
				defer db.ExecContext(ctx, "DELETE FROM `groups` WHERE chat_id=?", id)
				defer db.ExecContext(ctx, "DELETE FROM configuration_versions WHERE resource=?", fmt.Sprintf("group:%d", id))
				defer db.ExecContext(ctx, "DELETE FROM group_settings WHERE chat_id=?", id)
				if err := data.SeedGroupSettings(ctx, id); err != nil {
					t.Fatal(err)
				}
				patch := map[string]string{"require_channel_join": "0"}
				if scope == "group_override" {
					expectedChannel = "@group_channel"
					patch["required_channel_chat_id"] = expectedChannel
				}
				if _, err := data.UpdateGroupSettingsAtVersion(ctx, id, patch, nil, nil); err != nil {
					t.Fatal(err)
				}
			}
			read := func() (map[string]string, int64) {
				t.Helper()
				values, _, version, err := data.VersionedSettings(ctx, chatID)
				if err != nil {
					t.Fatal(err)
				}
				return values, version
			}
			write := func(patch map[string]string, version int64) *httptest.ResponseRecorder {
				t.Helper()
				body, err := json.Marshal(map[string]any{"values": patch, "expected_version": version})
				if err != nil {
					t.Fatal(err)
				}
				request := httptest.NewRequest(http.MethodPut, path, strings.NewReader(string(body)))
				request.Header.Set("Authorization", "Bearer "+accessToken)
				request.Header.Set("Content-Type", "application/json")
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				return response
			}
			for _, enabled := range []string{"1", "0", "1"} {
				_, version := read()
				response := write(map[string]string{"require_channel_join": enabled}, version)
				if response.Code != http.StatusOK {
					t.Fatalf("toggle %s status=%d body=%s", enabled, response.Code, response.Body.String())
				}
				saved, after := read()
				if saved["require_channel_join"] != enabled || saved["required_channel_chat_id"] != expectedChannel || after == version {
					t.Fatalf("toggle lost existing channel or version: enabled=%s channel=%s version=%d", saved["require_channel_join"], saved["required_channel_chat_id"], after)
				}
			}
			_, version := read()
			// The supplied field is valid on its own, but the final enabled
			// configuration cannot lose its existing channel.
			response := write(map[string]string{"required_channel_chat_id": ""}, version)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("invalid merged channel accepted: %d %s", response.Code, response.Body.String())
			}
			saved, after := read()
			if after != version || saved["required_channel_chat_id"] != expectedChannel {
				t.Fatal("invalid patch changed data or version")
			}
			if response := write(map[string]string{"require_channel_join": "0"}, after); response.Code != http.StatusOK {
				t.Fatalf("disable failed: %d %s", response.Code, response.Body.String())
			}
		})
	}
}
