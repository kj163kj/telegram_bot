package api

import (
	"fmt"
	"net/http"
	"time"

	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) allowVerificationUser(r *http.Request, token *quizToken) bool {
	key := fmt.Sprintf("quiz-user:%d:%d:%s", token.ChatID, token.UserID, r.URL.Path)
	limit := 60
	if r.URL.Path == "/api/quiz/channel-membership" {
		limit = 30
	}
	now := time.Now()
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if s.loginAttempts == nil {
		s.loginAttempts = map[string]loginWindow{}
	}
	window := s.loginAttempts[key]
	if now.Sub(window.start) >= time.Minute {
		window = loginWindow{start: now}
	}
	if window.count >= limit || window.count == 0 && len(s.loginAttempts) >= 4096 {
		return false
	}
	window.count++
	s.loginAttempts[key] = window
	return true
}

func (s *Server) quizRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := webutil.ClientIP(r, s.cfg.TrustedProxyCIDRs)
		key := "quiz:" + ip + ":" + r.URL.Path
		limit := 120
		if r.Method == http.MethodPost {
			limit = 20
		}
		// Channel polling runs every four seconds per user. Keep a shared IP
		// budget for abuse protection without blocking small NAT/proxy groups.
		if r.URL.Path == "/api/quiz/channel-membership" {
			limit = 300
		}
		now := time.Now()
		s.loginMu.Lock()
		if s.loginAttempts == nil {
			s.loginAttempts = map[string]loginWindow{}
		}
		for k, value := range s.loginAttempts {
			if now.Sub(value.start) >= time.Minute {
				delete(s.loginAttempts, k)
			}
		}
		window := s.loginAttempts[key]
		allowed := window.count < limit && (window.count > 0 || len(s.loginAttempts) < 4096)
		if allowed {
			if window.start.IsZero() {
				window.start = now
			}
			window.count++
			s.loginAttempts[key] = window
		}
		s.loginMu.Unlock()
		if !allowed {
			w.Header().Set("Retry-After", "60")
			webutil.Detail(w, http.StatusTooManyRequests, "verification_rate_limited")
			return
		}
		next.ServeHTTP(w, r)
	})
}
