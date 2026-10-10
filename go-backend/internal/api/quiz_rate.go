package api

import (
	"net"
	"net/http"
	"time"

	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) quizRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}
		key := "quiz:" + ip + ":" + r.URL.Path
		limit := 120
		if r.Method == http.MethodPost {
			limit = 20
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
