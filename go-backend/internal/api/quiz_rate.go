package api

import (
	"fmt"
	"net/http"
	"time"

	webutil "telegram-verify/go-backend/internal/web"
)

const (
	quizRateCapacity = 4096
	quizIPBudget     = 600
)

type quizIPWindow struct {
	loginWindow
	routes map[string]int
}

// Only fixed route identifiers may become keys. Unknown paths and unsupported
// methods share one bucket, and captcha aliases share their mutation budget.
func quizRateRoute(r *http.Request) (string, int) {
	switch r.Method + " " + r.URL.Path {
	case "GET /api/quiz/notice":
		return "notice", 120
	case "GET /api/quiz/appearance":
		return "appearance", 120
	case "GET /api/quiz/config":
		return "config", 120
	case "GET /api/quiz/status":
		return "status", 120
	case "GET /api/quiz/questions":
		return "questions", 120
	case "POST /api/quiz/validate-token":
		return "validate-token", 20
	case "POST /api/quiz/captcha-verify", "POST /api/quiz/turnstile-verify":
		return "captcha-verify", 20
	case "POST /api/quiz/submit":
		return "submit", 20
	case "POST /api/quiz/channel-membership":
		return "channel-membership", 300
	default:
		return "unknown", 120
	}
}

func (s *Server) allowVerificationUser(r *http.Request, token *quizToken) bool {
	route, _ := quizRateRoute(r)
	key := fmt.Sprintf("%d:%d:%s", token.ChatID, token.UserID, route)
	limit := 60
	if route == "channel-membership" {
		limit = 30
	}
	now := time.Now()
	s.quizMu.Lock()
	defer s.quizMu.Unlock()
	if s.quizUserAttempts == nil {
		s.quizUserAttempts = map[string]loginWindow{}
	}
	for key, window := range s.quizUserAttempts {
		if now.Sub(window.start) >= time.Minute {
			delete(s.quizUserAttempts, key)
		}
	}
	window := s.quizUserAttempts[key]
	if window.count >= limit || window.count == 0 && len(s.quizUserAttempts) >= quizRateCapacity {
		return false
	}
	if window.start.IsZero() {
		window.start = now
	}
	window.count++
	s.quizUserAttempts[key] = window
	return true
}

func (s *Server) quizRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := webutil.ClientIP(r, s.cfg.TrustedProxyCIDRs)
		route, limit := quizRateRoute(r)
		// Channel polling runs every four seconds per user. Keep a shared IP
		// budget for abuse protection without blocking small NAT/proxy groups.
		now := time.Now()
		s.quizMu.Lock()
		if s.quizIPAttempts == nil {
			s.quizIPAttempts = map[string]quizIPWindow{}
		}
		for k, value := range s.quizIPAttempts {
			if now.Sub(value.start) >= time.Minute {
				delete(s.quizIPAttempts, k)
			}
		}
		window := s.quizIPAttempts[ip]
		allowed := window.count < quizIPBudget && window.routes[route] < limit &&
			(window.count > 0 || len(s.quizIPAttempts) < quizRateCapacity)
		if allowed {
			if window.start.IsZero() {
				window.start = now
				window.routes = map[string]int{}
			}
			window.count++
			window.routes[route]++
			s.quizIPAttempts[ip] = window
		}
		s.quizMu.Unlock()
		if !allowed {
			w.Header().Set("Retry-After", "60")
			webutil.Detail(w, http.StatusTooManyRequests, "verification_rate_limited")
			return
		}
		next.ServeHTTP(w, r)
	})
}
