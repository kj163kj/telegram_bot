package web

import (
	"net/http/httptest"
	"testing"
)

func TestClientIPTrustBoundary(t *testing.T) {
	for _, tc := range []struct{ peer, forwarded, real, want string }{
		{"203.0.113.2:123", "198.51.100.1", "", "203.0.113.2"},
		{"127.0.0.1:123", "198.51.100.1", "", "198.51.100.1"},
		{"127.0.0.1:123", "192.0.2.99, 203.0.113.2", "", "203.0.113.2"},
		{"[::1]:123", "", "2001:db8::12", "2001:db8::12"},
		{"127.0.0.1:123", "bad", "198.51.100.1", "127.0.0.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.peer
		r.Header.Set("X-Forwarded-For", tc.forwarded)
		r.Header.Set("X-Real-IP", tc.real)
		if got := ClientIP(r, "127.0.0.0/8,::1/128"); got != tc.want {
			t.Errorf("peer %s XFF %s: %s != %s", tc.peer, tc.forwarded, got, tc.want)
		}
	}
}
