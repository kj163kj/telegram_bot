package api

import (
	"net"
	"net/http"
	"strings"
	"time"
)

type loginWindow struct {
	start time.Time
	count int
}

func (s *Server) allowPasswordLogin(r *http.Request, username string) bool {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	keys := []string{"ip:" + ip, "user:" + strings.ToLower(strings.TrimSpace(username))}
	now := time.Now()
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if s.loginAttempts == nil {
		s.loginAttempts = make(map[string]loginWindow)
	}
	for key, window := range s.loginAttempts {
		if now.Sub(window.start) >= time.Minute {
			delete(s.loginAttempts, key)
		}
	}
	for _, key := range keys {
		if s.loginAttempts[key].count >= 10 {
			return false
		}
		if _, exists := s.loginAttempts[key]; !exists && len(s.loginAttempts) >= 4096 {
			return false
		}
	}
	for _, key := range keys {
		window := s.loginAttempts[key]
		if window.start.IsZero() {
			window.start = now
		}
		window.count++
		s.loginAttempts[key] = window
	}
	return true
}
