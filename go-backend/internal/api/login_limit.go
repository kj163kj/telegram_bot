package api

import (
	"net/http"
	"strings"
	"time"

	webutil "telegram-verify/go-backend/internal/web"
)

type loginWindow struct {
	start time.Time
	count int
}

const (
	loginWindowLength = time.Minute
	// Failed passwords for one account from one client. Counting per client
	// keeps a guesser elsewhere from locking the owner out of the account.
	loginFailureLimit = 10
	// All password checks from one client, successful or not; bounds the
	// bcrypt work one address can cause.
	loginAttemptLimit = 20
	// Telegram login checks from one client (HMAC only, but each may query
	// Telegram for the member's status).
	telegramLoginLimit = 20
	loginCapacity      = 4096
)

func loginFailureKey(ip, username string) string {
	return "fail:" + strings.ToLower(strings.TrimSpace(username)) + "|" + ip
}

// allowPasswordLogin reports whether a password check for username may run
// now, and counts it against the client's attempt budget. Call
// recordPasswordResult with the outcome afterwards.
func (s *Server) allowPasswordLogin(r *http.Request, username string) bool {
	ip := webutil.ClientIP(r, s.cfg.TrustedProxyCIDRs)
	now := time.Now()
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	s.expireLoginWindows(now)
	if s.loginAttempts[loginFailureKey(ip, username)].count >= loginFailureLimit {
		return false
	}
	return s.countLoginWindow("ip:"+ip, loginAttemptLimit, now)
}

// recordPasswordResult counts a failed password for this account and client,
// or clears that count after a success.
func (s *Server) recordPasswordResult(r *http.Request, username string, ok bool) {
	key := loginFailureKey(webutil.ClientIP(r, s.cfg.TrustedProxyCIDRs), username)
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if ok {
		delete(s.loginAttempts, key)
		return
	}
	s.countLoginWindow(key, loginFailureLimit+1, time.Now())
}

func (s *Server) allowTelegramLogin(r *http.Request) bool {
	ip := webutil.ClientIP(r, s.cfg.TrustedProxyCIDRs)
	now := time.Now()
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	s.expireLoginWindows(now)
	return s.countLoginWindow("telegram:"+ip, telegramLoginLimit, now)
}

func (s *Server) expireLoginWindows(now time.Time) {
	for key, window := range s.loginAttempts {
		if now.Sub(window.start) >= loginWindowLength {
			delete(s.loginAttempts, key)
		}
	}
}

// countLoginWindow adds one to key unless it already reached limit. When the
// table is full the oldest window makes room: a flood of new keys must not
// refuse every other client's login.
func (s *Server) countLoginWindow(key string, limit int, now time.Time) bool {
	if s.loginAttempts == nil {
		s.loginAttempts = make(map[string]loginWindow)
	}
	window, exists := s.loginAttempts[key]
	if window.count >= limit {
		return false
	}
	if !exists && len(s.loginAttempts) >= loginCapacity {
		oldestKey, oldest := "", now
		for candidate, value := range s.loginAttempts {
			if !value.start.After(oldest) {
				oldestKey, oldest = candidate, value.start
			}
		}
		delete(s.loginAttempts, oldestKey)
	}
	if window.start.IsZero() {
		window.start = now
	}
	window.count++
	s.loginAttempts[key] = window
	return true
}
