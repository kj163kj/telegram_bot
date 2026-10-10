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
)

func TestMySQLStatisticsBeyond200AndReviewAuthorization(t *testing.T) {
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
	name := fmt.Sprintf("stats-%d", time.Now().UnixNano())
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
	token, err := server.auth.CreateToken(*admin)
	if err != nil {
		t.Fatal(err)
	}
	const chatID = int64(-970601)
	_, err = db.ExecContext(ctx, "DELETE FROM admin_logs WHERE chat_id=?", chatID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 250; i++ {
		if _, err := db.ExecContext(ctx, `INSERT INTO admin_logs (chat_id,category,event_type,command,result,details_json) VALUES (?,'command','command_used','/mute','success','{"details":{"duration_seconds":60}}')`, chatID); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.ExecContext(ctx, `INSERT INTO admin_logs (chat_id,category,event_type,result,details_json) VALUES (?,'ai_review','ai_review_completed','clean','{}'),(?,'ai_review','ai_review_completed','review','{"confidence":0.4}')`, chatID, chatID)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		server.Handler().ServeHTTP(out, req)
		return out
	}
	out := call("GET", fmt.Sprintf("/api/admin/stats?chat_id=%d", chatID), "")
	if out.Code != 200 {
		t.Fatalf("stats: %d %s", out.Code, out.Body.String())
	}
	var payload struct {
		Moderation struct {
			Totals map[string]int `json:"totals"`
		} `json:"moderation"`
		AI struct {
			Totals map[string]int `json:"totals"`
		} `json:"ai_review"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Moderation.Totals["temp_mute"] != 250 || payload.AI.Totals["clean"] != 1 || payload.AI.Totals["uncertain"] != 1 {
		t.Fatalf("aggregates=%+v", payload)
	}
	review, err := db.ExecContext(ctx, "INSERT INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json) VALUES (?,?,1,1,'fixture','{}')", name, chatID)
	if err != nil {
		t.Fatal(err)
	}
	reviewID, _ := review.LastInsertId()
	defer db.ExecContext(ctx, "DELETE FROM moderation_reviews WHERE id=?", reviewID)
	if _, err := db.ExecContext(ctx, "UPDATE admins SET role='admin' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	out = call(http.MethodPost, fmt.Sprintf("/api/admin/reviews/%d/resolve", reviewID), `{"status":"rejected"}`)
	if out.Code != 403 {
		t.Fatalf("cross-group review accepted: %d %s", out.Code, out.Body.String())
	}
	if _, err := db.ExecContext(ctx, "UPDATE admins SET role='super_admin' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	out = call(http.MethodPost, fmt.Sprintf("/api/admin/reviews/%d/resolve", reviewID), `{"status":"rejected"}`)
	if out.Code != 200 {
		t.Fatalf("resolve: %d %s", out.Code, out.Body.String())
	}
	out = call(http.MethodPost, fmt.Sprintf("/api/admin/reviews/%d/resolve", reviewID), `{"status":"resolved"}`)
	if out.Code != 409 {
		t.Fatalf("repeated review accepted: %d %s", out.Code, out.Body.String())
	}
}
