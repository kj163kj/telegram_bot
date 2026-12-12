package telegram

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"telegram-verify/go-backend/internal/telegramproxy"
)

type ProxyLoader interface {
	TelegramProxyURL(context.Context) (string, error)
}

type proxyTransport struct {
	loader  ProxyLoader
	mu      sync.Mutex
	proxy   string
	current *http.Transport
	// direct carries requests to a local Bot API server, which is reached
	// without the proxy.
	direct *http.Transport
}

// directRouteKey marks a request to a local Bot API server.
type directRouteKey struct{}

func (t *proxyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Context().Value(directRouteKey{}) != nil {
		return t.direct.RoundTrip(req)
	}
	raw, err := t.loader.TelegramProxyURL(req.Context())
	if err != nil {
		return nil, redactedTransportError{cause: err, text: "load Telegram proxy settings failed"}
	}
	raw = strings.TrimSpace(raw)
	transport, err := t.transportFor(raw)
	if err != nil {
		return nil, err
	}
	response, err := transport.RoundTrip(req)
	if err != nil && raw != "" {
		return nil, redactedTransportError{cause: err, text: "Telegram proxy request failed"}
	}
	return response, err
}

func (t *proxyTransport) transportFor(raw string) (*http.Transport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if raw == t.proxy {
		return t.current, nil
	}
	proxy, err := telegramproxy.Parse(raw)
	if err != nil {
		return nil, err
	}
	previous := t.current
	t.current = previous.Clone()
	t.current.Proxy = http.ProxyURL(proxy)
	t.proxy = raw
	previous.CloseIdleConnections()
	return t.current, nil
}

func (t *proxyTransport) CloseIdleConnections() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.current.CloseIdleConnections()
}
