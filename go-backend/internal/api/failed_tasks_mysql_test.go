package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"testing"
	"time"
)

func TestMySQLFailedTaskAuthorizationAndSingleRetry(t *testing.T) {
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
	server := New(cfg, data)
	name := fmt.Sprintf("task-%d", time.Now().UnixNano())
	result, err := db.ExecContext(ctx, "INSERT INTO admins (username,password_hash,role,active) VALUES (?,'fixture','super_admin',1)", name)
	if err != nil {
		t.Fatal(err)
	}
	adminID, _ := result.LastInsertId()
	defer db.ExecContext(ctx, "DELETE FROM admins WHERE id=?", adminID)
	admin, err := data.AdminByID(ctx, adminID)
	if err != nil {
		t.Fatal(err)
	}
	token, err := server.auth.CreateToken(*admin)
	if err != nil {
		t.Fatal(err)
	}
	result, err = db.ExecContext(ctx, "INSERT INTO content_jobs (event_key,chat_id,message_id,payload_json,status,last_error) VALUES (?,-980201,1,'{}','failed','fixture')", name)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := result.LastInsertId()
	defer db.ExecContext(ctx, "DELETE FROM content_jobs WHERE id=?", taskID)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		server.Handler().ServeHTTP(out, req)
		return out
	}
	path := fmt.Sprintf("/api/admin/failed-tasks/content/%d/retry", taskID)
	_, _ = db.ExecContext(ctx, "UPDATE admins SET role='admin' WHERE id=?", adminID)
	if out := call("POST", path, ""); out.Code != 403 {
		t.Fatalf("cross-group retry=%d %s", out.Code, out.Body.String())
	}
	_, _ = db.ExecContext(ctx, "UPDATE admins SET role='super_admin' WHERE id=?", adminID)
	if out := call("POST", path, ""); out.Code != 200 {
		t.Fatalf("retry=%d %s", out.Code, out.Body.String())
	}
	if out := call("POST", path, ""); out.Code != 409 {
		t.Fatalf("repeat retry=%d %s", out.Code, out.Body.String())
	}
	if out := call("PUT", "/api/admin/groups/-980201/message-control", `{"rate_limit_restrict_seconds":30}`); out.Code != 400 {
		t.Fatalf("unsafe duration=%d %s", out.Code, out.Body.String())
	}
	if out := call("PUT", "/api/admin/groups/-980201/message-control", `{"rate_limit_restrict_seconds":1e99}`); out.Code != 400 {
		t.Fatalf("overflow duration=%d %s", out.Code, out.Body.String())
	}
}
