package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDefaultCredentialsRejectedWithoutDatabase(t *testing.T) {
	server := &Server{}
	request := httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(`{"username":" ADMIN ","password":"123456"}`))
	response := httptest.NewRecorder()
	server.login(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("default credentials status=%d", response.Code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	server := &Server{}
	request := httptest.NewRequest(http.MethodPost, "/api/admin/login", nil)
	for i := 0; i < 10; i++ {
		if !server.allowPasswordLogin(request, " Admin ") {
			t.Fatal("login blocked before limit")
		}
	}
	if server.allowPasswordLogin(request, "admin") {
		t.Fatal("login not blocked at limit")
	}
	request.RemoteAddr = "203.0.113.10:2000"
	if server.allowPasswordLogin(request, "ADMIN") {
		t.Fatal("account limit bypassed from another address")
	}
	for key, window := range server.loginAttempts {
		window.start = time.Now().Add(-2 * time.Minute)
		server.loginAttempts[key] = window
	}
	if !server.allowPasswordLogin(request, "admin") {
		t.Fatal("expired rate limit did not clear")
	}
}
