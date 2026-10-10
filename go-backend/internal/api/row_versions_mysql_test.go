package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"testing"
	"time"
)

func TestMySQLConfigurationPatchConflictAndMapPreservation(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Second)
	s := New(cfg, data)
	name := fmt.Sprintf("row-%d", time.Now().UnixNano())
	result, err := db.ExecContext(ctx, "INSERT INTO admins (username,password_hash,role,active) VALUES (?,'fixture','super_admin',1)", name)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := result.LastInsertId()
	defer db.ExecContext(ctx, "DELETE FROM admins WHERE id=?", id)
	admin, err := data.AdminByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.auth.CreateToken(*admin)
	if err != nil {
		t.Fatal(err)
	}
	const chatID = int64(-980301)
	defer db.ExecContext(ctx, "DELETE FROM message_control_settings WHERE chat_id=?", chatID)
	path := fmt.Sprintf("/api/admin/groups/%d/message-control", chatID)
	call := func(method, body string, version int64) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		if version > 0 {
			req.Header.Set("X-Expected-Version", fmt.Sprint(version))
		}
		out := httptest.NewRecorder()
		s.Handler().ServeHTTP(out, req)
		return out
	}
	read := func() map[string]any {
		out := call("GET", "", 0)
		if out.Code != 200 {
			t.Fatal(out.Body.String())
		}
		var values map[string]any
		if err := json.Unmarshal(out.Body.Bytes(), &values); err != nil {
			t.Fatal(err)
		}
		return values
	}
	initial := read()
	version := int64(initial["version"].(float64))
	out := call("PUT", `{"values":{"auto_delete_types":{"links":true}}}`, version)
	if out.Code != 200 {
		t.Fatalf("patch=%d %s", out.Code, out.Body.String())
	}
	saved := read()
	version = int64(saved["version"].(float64))
	results := make(chan int, 2)
	var wg sync.WaitGroup
	for _, body := range []string{`{"values":{"long_text_reply":"first"}}`, `{"values":{"long_text_reply":"second"}}`} {
		wg.Add(1)
		go func(body string) { defer wg.Done(); results <- call("PUT", body, version).Code }(body)
	}
	wg.Wait()
	close(results)
	counts := map[int]int{}
	for status := range results {
		counts[status]++
	}
	if counts[200] != 1 || counts[409] != 1 {
		t.Fatalf("concurrent statuses=%v", counts)
	}
	saved = read()
	if saved["auto_delete_types"].(map[string]any)["links"] != true {
		t.Fatal("unrelated nested configuration lost")
	}
	result, err = db.ExecContext(ctx, "INSERT INTO keyword_replies (chat_id,pattern,reply_text,buttons_json,active) VALUES (?,'original','reply','[{\"text\":\"button\",\"url\":\"https://example.com\"}]',1)", chatID)
	if err != nil {
		t.Fatal(err)
	}
	replyID, _ := result.LastInsertId()
	defer db.ExecContext(ctx, "DELETE FROM keyword_replies WHERE id=?", replyID)
	patch := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", fmt.Sprintf("/api/admin/keyword-replies/%d", replyID), strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		out := httptest.NewRecorder()
		s.Handler().ServeHTTP(out, req)
		return out
	}
	if out := patch(`{"values":{"pattern":"changed"},"expected_version":1}`); out.Code != 200 {
		t.Fatalf("typed patch=%d %s", out.Code, out.Body.String())
	}
	row, err := data.QueryMap(ctx, "SELECT pattern,reply_text,buttons_json,active FROM keyword_replies WHERE id=?", replyID)
	if err != nil || row["pattern"] != "changed" || row["reply_text"] != "reply" || telegramInt(row["active"]) != 1 || !strings.Contains(stringValue(row["buttons_json"]), "example.com") {
		t.Fatalf("typed patch lost unrelated fields: %v %v", row, err)
	}
	if out := patch(`{"values":{"pattern":"stale"},"expected_version":1}`); out.Code != 409 {
		t.Fatalf("stale patch=%d %s", out.Code, out.Body.String())
	}
	if out := patch(`{"values":{"chat_id":-999},"expected_version":2}`); out.Code != 400 {
		t.Fatalf("scope change=%d %s", out.Code, out.Body.String())
	}
}
