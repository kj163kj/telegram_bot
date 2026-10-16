package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
	"testing"
	"time"
)

func TestMySQLProcessingRecoveryContracts(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	var joined atomic.Bool
	var approvals atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := any(true)
		switch {
		case strings.HasSuffix(r.URL.Path, "getChatMember"):
			status := "left"
			if joined.Load() {
				status = "member"
			}
			result = map[string]any{"status": status}
		case strings.HasSuffix(r.URL.Path, "sendMessage"):
			result = map[string]any{"message_id": 98765}
		case strings.HasSuffix(r.URL.Path, "approveChatJoinRequest"):
			approvals.Add(1)
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer upstream.Close()
	cfg := config.Load()
	cfg.TelegramAPIBaseURL = upstream.URL
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Millisecond)
	if err = data.UpdateSettings(ctx, map[string]string{"bot_token": "recovery-test-token"}); err != nil {
		t.Fatal(err)
	}
	server := New(cfg, data)
	const chatID = int64(-989901)
	cleanup := func() {
		_, _ = db.ExecContext(ctx, "DELETE FROM review_decision_history WHERE review_id IN (SELECT id FROM moderation_reviews WHERE chat_id=?)", chatID)
		_, _ = db.ExecContext(ctx, "DELETE FROM verification_completions WHERE token IN (SELECT token FROM quiz_tokens WHERE chat_id=?)", chatID)
		for _, table := range []string{"moderation_reviews", "content_jobs", "quiz_tokens", "verification_current", "admin_logs"} {
			_, _ = db.ExecContext(ctx, "DELETE FROM "+table+" WHERE chat_id=?", chatID)
		}
	}
	cleanup()
	defer cleanup()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, e := db.ExecContext(ctx, query, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec("INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Recovery',1) ON DUPLICATE KEY UPDATE enabled=1", chatID)
	if err = data.UpdateGroupSettings(ctx, chatID, map[string]string{"require_channel_join": "1", "required_channel_chat_id": "-1009899"}); err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("recovery-%d", time.Now().UnixNano())
	exec("INSERT INTO quiz_tokens (token,chat_id,user_id,expires_at,human_verification_completed,channel_join_verified) VALUES (?,?,1,UTC_TIMESTAMP()+INTERVAL 10 MINUTE,1,1)", key, chatID)
	exec("INSERT INTO verification_current (chat_id,user_id,token) VALUES (?,1,?) ON DUPLICATE KEY UPDATE token=VALUES(token)", chatID, key)
	record := &quizToken{Token: key, ChatID: chatID, UserID: 1, HumanVerificationCompleted: true, ChannelJoinVerified: true}
	outcome, err := server.finalize(ctx, record)
	if err != nil || outcome.Approved || outcome.ChannelVerified || approvals.Load() != 0 {
		t.Fatalf("stale membership accepted: %+v %v", outcome, err)
	}
	var stored bool
	if err = db.QueryRowContext(ctx, "SELECT channel_join_verified FROM quiz_tokens WHERE token=?", key).Scan(&stored); err != nil || stored {
		t.Fatalf("stale flag not cleared: %v", err)
	}
	// Freeze a terminal verification failure and enough content tasks to require paging.
	exec("UPDATE quiz_tokens SET used=1,status='declined' WHERE token=?", key)
	exec("INSERT INTO verification_completions (token,payload_json,status,last_error) VALUES (?,'{}','failed','fixture')", key)
	for i := 0; i < 12; i++ {
		exec("INSERT INTO content_jobs (event_key,chat_id,message_id,payload_json,status) VALUES (?,?,?,'{}','failed')", fmt.Sprintf("%s-content-%d", key, i), chatID, i+1)
	}
	result, err := db.ExecContext(ctx, "INSERT INTO admins (username,password_hash,role,active) VALUES (?,'fixture','super_admin',1)", key)
	if err != nil {
		t.Fatal(err)
	}
	adminID, _ := result.LastInsertId()
	admin, err := data.AdminByID(ctx, adminID)
	if err != nil {
		t.Fatal(err)
	}
	jwt, err := server.auth.CreateToken(*admin)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+jwt)
		out := httptest.NewRecorder()
		server.Handler().ServeHTTP(out, req)
		return out
	}
	response := call("GET", fmt.Sprintf("/api/admin/failed-tasks?chat_id=%d&page=2&page_size=10", chatID), "")
	var page struct {
		Total int              `json:"total"`
		Items []map[string]any `json:"items"`
	}
	if response.Code != 200 {
		t.Fatalf("failed tasks: %d %s", response.Code, response.Body.String())
	}
	json.Unmarshal(response.Body.Bytes(), &page)
	if page.Total != 13 || len(page.Items) != 3 {
		t.Fatalf("bad task page: %+v", page)
	}
	response = call("POST", "/api/admin/failed-tasks/verification/"+key+"/retry", "")
	if response.Code != 200 {
		t.Fatalf("completion retry: %d %s", response.Code, response.Body.String())
	}
	for i := 0; i < 101; i++ {
		exec("INSERT INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json) VALUES (?,?,1,1,'fixture','{}')", fmt.Sprintf("%s-review-%d", key, i), chatID)
	}
	response = call("GET", fmt.Sprintf("/api/admin/reviews?chat_id=%d&page=6&page_size=20", chatID), "")
	page.Total = 0
	page.Items = nil
	json.Unmarshal(response.Body.Bytes(), &page)
	if response.Code != 200 || page.Total != 101 || len(page.Items) != 1 {
		t.Fatalf("review page: %d %+v", response.Code, page)
	}
	var reviewID int64
	db.QueryRowContext(ctx, "SELECT id FROM moderation_reviews WHERE event_key=?", key+"-review-0").Scan(&reviewID)
	exec("UPDATE moderation_reviews SET status='in_progress',assigned_kind='backend',assigned_to=?,decision_json=?,decision_status='failed',decision_error='stale evidence' WHERE id=?", adminID, `{"action":"delete","status":"resolved"}`, reviewID)
	response = call("POST", fmt.Sprintf("/api/admin/reviews/%d/reset-decision", reviewID), `{"close":false}`)
	if response.Code != 200 {
		t.Fatalf("reset: %d %s", response.Code, response.Body.String())
	}
	var generation int
	var hasDecision bool
	db.QueryRowContext(ctx, "SELECT decision_generation,decision_json IS NOT NULL FROM moderation_reviews WHERE id=?", reviewID).Scan(&generation, &hasDecision)
	if generation != 1 || hasDecision {
		t.Fatal("decision was not reset")
	}
	exec("UPDATE moderation_reviews SET decision_json=?,decision_status='failed' WHERE id=?", `{"action":"delete_kick","status":"resolved"}`, reviewID)
	exec("INSERT INTO action_ledger (event_key,step_key,method,status) VALUES (?,'partial','deleteMessage','succeeded')", fmt.Sprintf("review:%d:1", reviewID))
	response = call("POST", fmt.Sprintf("/api/admin/reviews/%d/reset-decision", reviewID), `{"close":false}`)
	if response.Code != 409 {
		t.Fatalf("partial action allowed revision: %d", response.Code)
	}
	response = call("POST", fmt.Sprintf("/api/admin/reviews/%d/reset-decision", reviewID), `{"close":true}`)
	if response.Code != 200 {
		t.Fatalf("archive: %d %s", response.Code, response.Body.String())
	}
	// Both historical JSON formats must contribute to confidence and type totals.
	for _, details := range []string{`{"confidence":0.8,"type_key":"ad"}`, `{"details":{"confidence":1.0,"type_key":"ad"}}`} {
		exec("INSERT INTO admin_logs (chat_id,category,event_type,result,details_json) VALUES (?,'ai_review','ai_review_completed','violation',?)", chatID, details)
	}
	response = call("GET", fmt.Sprintf("/api/admin/stats?chat_id=%d", chatID), "")
	var stats struct {
		AI struct {
			Average float64          `json:"average_confidence"`
			Types   []map[string]any `json:"types"`
		} `json:"ai_review"`
	}
	json.Unmarshal(response.Body.Bytes(), &stats)
	if response.Code != 200 || stats.AI.Average != 0.9 || len(stats.AI.Types) != 1 {
		t.Fatalf("stats: %d %s", response.Code, response.Body.String())
	}
}
