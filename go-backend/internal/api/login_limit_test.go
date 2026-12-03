package api

import (
	"fmt"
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
	for i := 0; i < loginFailureLimit; i++ {
		if !server.allowPasswordLogin(request, " Admin ") {
			t.Fatal("login blocked before limit")
		}
		server.recordPasswordResult(request, "admin", false)
	}
	if server.allowPasswordLogin(request, "ADMIN") {
		t.Fatal("failed passwords for the account from this client were not limited")
	}
	// A guesser elsewhere cannot lock the owner out of the account.
	owner := httptest.NewRequest(http.MethodPost, "/api/admin/login", nil)
	owner.RemoteAddr = "203.0.113.10:2000"
	if !server.allowPasswordLogin(owner, "admin") {
		t.Fatal("failures from another client locked the account")
	}
	for key, window := range server.loginAttempts {
		window.start = time.Now().Add(-2 * time.Minute)
		server.loginAttempts[key] = window
	}
	if !server.allowPasswordLogin(request, "admin") {
		t.Fatal("expired rate limit did not clear")
	}
}

func TestLoginSuccessClearsFailures(t *testing.T) {
	server := &Server{}
	request := httptest.NewRequest(http.MethodPost, "/api/admin/login", nil)
	for i := 0; i < loginFailureLimit-1; i++ {
		server.allowPasswordLogin(request, "owner")
		server.recordPasswordResult(request, "owner", false)
	}
	server.allowPasswordLogin(request, "owner")
	server.recordPasswordResult(request, "owner", true)
	server.allowPasswordLogin(request, "owner")
	server.recordPasswordResult(request, "owner", false)
	if !server.allowPasswordLogin(request, "owner") {
		t.Fatal("a successful login did not clear earlier failures")
	}
}

func TestLoginAttemptsPerClientAreBounded(t *testing.T) {
	server := &Server{}
	request := httptest.NewRequest(http.MethodPost, "/api/admin/login", nil)
	for i := 0; i < loginAttemptLimit; i++ {
		if !server.allowPasswordLogin(request, fmt.Sprintf("user-%d", i)) {
			t.Fatalf("attempt %d blocked before the per-client budget", i)
		}
	}
	if server.allowPasswordLogin(request, "another") {
		t.Fatal("rotating usernames bypassed the per-client budget")
	}
}

func TestLoginTableFullEvictsOldest(t *testing.T) {
	server := &Server{loginAttempts: map[string]loginWindow{}}
	now := time.Now()
	for i := 0; i < loginCapacity; i++ {
		server.loginAttempts[fmt.Sprintf("ip:198.51.100.%d-%d", i%250, i)] = loginWindow{start: now.Add(-30 * time.Second).Add(time.Duration(i) * time.Millisecond), count: 1}
	}
	request := httptest.NewRequest(http.MethodPost, "/api/admin/login", nil)
	if !server.allowPasswordLogin(request, "admin") {
		t.Fatal("a full table refused a new client")
	}
	if len(server.loginAttempts) != loginCapacity {
		t.Fatalf("table size=%d, want %d", len(server.loginAttempts), loginCapacity)
	}
	if _, kept := server.loginAttempts["ip:198.51.100.0-0"]; kept {
		t.Fatal("the oldest window was not evicted")
	}
}

func TestTelegramLoginLimitedPerClientIP(t *testing.T) {
	server := &Server{}
	for i := 0; i < telegramLoginLimit; i++ {
		request := httptest.NewRequest(http.MethodPost, "/api/admin/telegram-login", nil)
		request.RemoteAddr = fmt.Sprintf("192.0.2.1:%d", 40000+i) // a new port per connection
		if !server.allowTelegramLogin(request) {
			t.Fatalf("Telegram login %d blocked before the limit", i)
		}
	}
	request := httptest.NewRequest(http.MethodPost, "/api/admin/telegram-login", nil)
	request.RemoteAddr = "192.0.2.1:49999"
	if server.allowTelegramLogin(request) {
		t.Fatal("changing the source port bypassed the Telegram login limit")
	}
	if len(server.loginAttempts) != 1 {
		t.Fatalf("Telegram logins used %d keys, want one per client IP", len(server.loginAttempts))
	}
}
