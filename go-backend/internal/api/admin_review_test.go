package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"telegram-verify/go-backend/internal/auth"
)

// A fixed identity models requests which already passed authentication before a
// concurrent account mutation. The handler must still enforce its write guard.
type crAdminLoader struct{ admin auth.Admin }

func (l crAdminLoader) AdminByID(context.Context, int64) (*auth.Admin, error) {
	admin := l.admin
	return &admin, nil
}

func crIdentityHandler(t *testing.T, admin auth.Admin, next http.Handler) (http.Handler, string) {
	t.Helper()
	service := auth.New("isolated-review-test-signing-secret", crAdminLoader{admin})
	token, err := service.CreateToken(admin)
	if err != nil {
		t.Fatal(err)
	}
	return service.Middleware(next), token
}

func crRequest(handler http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestCR001CompletedFirstLoginRejected(t *testing.T) {
	server := &Server{}
	handler, token := crIdentityHandler(t, auth.Admin{ID: 1, Role: "group_admin", Active: true, FirstLoginCompleted: true}, http.HandlerFunc(server.completeFirstLogin))
	out := crRequest(handler, token, http.MethodPost, "/api/admin/complete-first-login", `{"username":"changed","password":"changed-password-123456"}`)
	if out.Code != http.StatusConflict {
		t.Fatalf("completed first login status=%d, want 409", out.Code)
	}
}

func TestCR009MalformedLogScopeRejected(t *testing.T) {
	server := &Server{}
	for _, role := range []string{"group_admin", "super_admin"} {
		handler, token := crIdentityHandler(t, auth.Admin{ID: 1, Role: role, Active: true}, http.HandlerFunc(server.logs))
		for _, value := range []string{"invalid", " ", "-1x", "1.5", "9223372036854775808"} {
			out := crRequest(handler, token, http.MethodGet, "/api/admin/logs?chat_id="+url.QueryEscape(value), "")
			if out.Code != http.StatusBadRequest {
				t.Errorf("role=%s chat_id=%q status=%d, want 400", role, value, out.Code)
			}
		}
	}
}

func TestCR005AdminEditRequiresVersion(t *testing.T) {
	server := &Server{}
	router := chi.NewRouter()
	router.Put("/api/admin/admin-users/{adminID}", server.updateAdminUser)
	handler, token := crIdentityHandler(t, auth.Admin{ID: 1, Role: "super_admin", Active: true}, router)
	for _, extra := range []string{"", `,"expected_version":null`, `,"expected_version":0`, `,"expected_version":-1`} {
		out := crRequest(handler, token, http.MethodPut, "/api/admin/admin-users/2", `{"username":"target","role":"group_admin","active":1`+extra+`}`)
		if out.Code != http.StatusPreconditionRequired {
			t.Errorf("version %q status=%d, want 428", extra, out.Code)
		}
	}
}
