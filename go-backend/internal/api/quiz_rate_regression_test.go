package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func quizRateRequest(handler http.Handler, method, path, ip string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	request.RemoteAddr = ip + ":1234"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func quizRateHandler(server *Server) http.Handler {
	return server.quizRateLimit(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
}

func TestQuizRateUnknownPathsHaveBoundedKeys(t *testing.T) {
	server := &Server{}
	handler := server.routes()
	for i := 0; i < 5000; i++ {
		response := quizRateRequest(handler, http.MethodGet, fmt.Sprintf("/api/quiz/unknown-%d", i), "192.0.2.1")
		expected := http.StatusNotFound
		if i >= 120 {
			expected = http.StatusTooManyRequests
		}
		if response.Code != expected {
			t.Fatalf("unknown request %d: status=%d, want %d", i, response.Code, expected)
		}
		if response.Code == http.StatusTooManyRequests && response.Header().Get("Retry-After") != "60" {
			t.Fatal("rate limit lost Retry-After")
		}
	}
	if len(server.quizIPAttempts) != 1 || len(server.quizIPAttempts["192.0.2.1"].routes) != 1 {
		t.Fatalf("unknown paths allocated unbounded keys: %#v", server.quizIPAttempts)
	}
	if len(server.loginAttempts) != 0 || len(server.quizUserAttempts) != 0 {
		t.Fatal("anonymous requests consumed login or authenticated quiz capacity")
	}
	if !server.allowPasswordLogin(httptest.NewRequest(http.MethodPost, "/api/admin/login", nil), "admin") {
		t.Fatal("unknown quiz flood blocked login")
	}
	if response := quizRateRequest(quizRateHandler(server), http.MethodGet, "/api/quiz/config", "192.0.2.2"); response.Code != http.StatusNoContent {
		t.Fatalf("unknown quiz flood blocked another IP: %d", response.Code)
	}
}

func TestQuizRateIPBudgetSpansRoutes(t *testing.T) {
	server := &Server{}
	handler := quizRateHandler(server)
	for _, route := range []struct {
		method, path string
		count        int
	}{
		{http.MethodPost, "/api/quiz/channel-membership", 300},
		{http.MethodGet, "/api/quiz/status", 120},
		{http.MethodGet, "/api/quiz/config", 120},
		{http.MethodGet, "/api/quiz/notice", 60},
	} {
		for i := 0; i < route.count; i++ {
			if response := quizRateRequest(handler, route.method, route.path, "192.0.2.1"); response.Code != http.StatusNoContent {
				t.Fatalf("%s request %d blocked before total budget: %d", route.path, i, response.Code)
			}
		}
	}
	response := quizRateRequest(handler, http.MethodGet, "/api/quiz/questions", "192.0.2.1")
	if response.Code != http.StatusTooManyRequests || response.Header().Get("Retry-After") != "60" {
		t.Fatalf("route rotation bypassed IP budget: %d %v", response.Code, response.Header())
	}
}

func TestQuizRateCapacityIsolatedAndExpires(t *testing.T) {
	server := &Server{
		loginAttempts:    map[string]loginWindow{},
		quizIPAttempts:   map[string]quizIPWindow{},
		quizUserAttempts: map[string]loginWindow{},
	}
	now := time.Now()
	for i := 0; i < quizRateCapacity; i++ {
		key := fmt.Sprint(i)
		server.loginAttempts[key] = loginWindow{start: now, count: 1}
	}
	handler := quizRateHandler(server)
	if response := quizRateRequest(handler, http.MethodGet, "/api/quiz/status", "192.0.2.1"); response.Code != http.StatusNoContent {
		t.Fatalf("full login capacity blocked quiz: %d", response.Code)
	}
	server.quizIPAttempts = map[string]quizIPWindow{}
	for i := 0; i < quizRateCapacity; i++ {
		server.quizIPAttempts[fmt.Sprint(i)] = quizIPWindow{loginWindow: loginWindow{start: now, count: 1}}
	}
	request := httptest.NewRequest(http.MethodPost, "/api/quiz/channel-membership", nil)
	if !server.allowVerificationUser(request, &quizToken{ChatID: 1, UserID: 2}) {
		t.Fatal("anonymous or login capacity blocked authenticated quiz user")
	}
	server.loginAttempts = nil
	if !server.allowPasswordLogin(request, "admin") {
		t.Fatal("full quiz capacity blocked login")
	}
	if response := quizRateRequest(handler, http.MethodGet, "/api/quiz/status", "192.0.2.1"); response.Code != http.StatusTooManyRequests {
		t.Fatalf("quiz IP capacity exceeded: %d", response.Code)
	}
	for key, window := range server.quizIPAttempts {
		window.start = now.Add(-time.Minute)
		server.quizIPAttempts[key] = window
	}
	if response := quizRateRequest(handler, http.MethodGet, "/api/quiz/status", "192.0.2.1"); response.Code != http.StatusNoContent || len(server.quizIPAttempts) != 1 {
		t.Fatalf("expired quiz IP capacity not reclaimed: %d entries=%d", response.Code, len(server.quizIPAttempts))
	}
	server.quizUserAttempts = map[string]loginWindow{}
	for i := 0; i < quizRateCapacity; i++ {
		server.quizUserAttempts[fmt.Sprint(i)] = loginWindow{start: now, count: 1}
	}
	if server.allowVerificationUser(request, &quizToken{ChatID: 1, UserID: 2}) {
		t.Fatal("quiz user capacity exceeded")
	}
	for key, window := range server.quizUserAttempts {
		window.start = now.Add(-time.Minute)
		server.quizUserAttempts[key] = window
	}
	if !server.allowVerificationUser(request, &quizToken{ChatID: 1, UserID: 2}) || len(server.quizUserAttempts) != 1 {
		t.Fatal("expired quiz user capacity not reclaimed")
	}
}

func TestQuizRateChannelPollingAllowsNATGroup(t *testing.T) {
	server := &Server{}
	server.cfg.TrustedProxyCIDRs = "127.0.0.0/8"
	handler := quizRateHandler(server)
	for poll := 0; poll < 15; poll++ {
		for user := int64(1); user <= 20; user++ {
			request := httptest.NewRequest(http.MethodPost, "/api/quiz/channel-membership", nil)
			request.RemoteAddr = "127.0.0.1:1234"
			request.Header.Set("X-Forwarded-For", "192.0.2.1")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusNoContent || !server.allowVerificationUser(request, &quizToken{ChatID: 1, UserID: user}) {
				t.Fatalf("NAT polling blocked: poll=%d user=%d status=%d", poll, user, response.Code)
			}
		}
	}
	if len(server.quizIPAttempts) != 1 || server.quizIPAttempts["192.0.2.1"].count != 300 {
		t.Fatalf("trusted proxy IP handling changed: %#v", server.quizIPAttempts)
	}
	if response := quizRateRequest(handler, http.MethodPost, "/api/quiz/channel-membership", "192.0.2.1"); response.Code != http.StatusTooManyRequests {
		t.Fatalf("channel IP limit not enforced: %d", response.Code)
	}
}

func TestQuizRateMutationAliasesAndUserLimits(t *testing.T) {
	server := &Server{}
	handler := quizRateHandler(server)
	for i := 0; i < 20; i++ {
		path := "/api/quiz/captcha-verify"
		if i%2 == 1 {
			path = "/api/quiz/turnstile-verify"
		}
		if response := quizRateRequest(handler, http.MethodPost, path, "192.0.2.1"); response.Code != http.StatusNoContent {
			t.Fatalf("captcha blocked before limit: %d", response.Code)
		}
	}
	if response := quizRateRequest(handler, http.MethodPost, "/api/quiz/turnstile-verify", "192.0.2.1"); response.Code != http.StatusTooManyRequests {
		t.Fatal("captcha alias bypassed mutation limit")
	}
	for _, path := range []string{"/api/quiz/submit", "/api/quiz/channel-membership"} {
		request := httptest.NewRequest(http.MethodPost, path, nil)
		token := &quizToken{ChatID: 1, UserID: 2}
		limit := 60
		if path == "/api/quiz/channel-membership" {
			limit = 30
		}
		for i := 0; i < limit; i++ {
			if !server.allowVerificationUser(request, token) {
				t.Fatalf("%s blocked before user limit", path)
			}
		}
		if server.allowVerificationUser(request, token) {
			t.Fatalf("%s exceeded user limit", path)
		}
		if !server.allowVerificationUser(request, &quizToken{ChatID: 1, UserID: 3}) {
			t.Fatal("one user's limit blocked another user")
		}
	}
}
