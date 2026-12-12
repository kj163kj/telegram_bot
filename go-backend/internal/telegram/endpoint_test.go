package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fixedToken string

func (t fixedToken) BotToken(context.Context) (string, error) { return string(t), nil }

type switchable struct{ local atomic.Value }

func (s *switchable) TelegramEndpoint(context.Context) (string, error) {
	value, _ := s.local.Load().(string)
	return value, nil
}

type unusableProxy struct{}

func (unusableProxy) TelegramProxyURL(context.Context) (string, error) {
	return "http://127.0.0.1:1", nil
}

// Requests go to a local Bot API server while the loader names one, and
// reach it directly even when a proxy is configured for the cloud server.
func TestEndpointLoaderRoutesToALocalServerWithoutTheProxy(t *testing.T) {
	var cloudCalls, localCalls atomic.Int32
	serve := func(counter *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			counter.Add(1)
			if !strings.HasSuffix(r.URL.Path, "/bottest-token/getMe") {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"id": 1}})
		}))
	}
	cloud, local := serve(&cloudCalls), serve(&localCalls)
	defer cloud.Close()
	defer local.Close()

	endpoints := &switchable{}
	client := NewClient(cloud.URL, fixedToken("test-token"), 5*time.Second)
	client.UseEndpoints(endpoints)
	if err := client.Call(context.Background(), "getMe", nil, nil); err != nil {
		t.Fatal(err)
	}
	endpoints.local.Store(local.URL + "/")
	if err := client.Call(context.Background(), "getMe", nil, nil); err != nil {
		t.Fatal(err)
	}
	if cloudCalls.Load() != 1 || localCalls.Load() != 1 {
		t.Fatalf("cloud calls=%d local calls=%d, want 1 and 1", cloudCalls.Load(), localCalls.Load())
	}

	// With a proxy that cannot connect, only the local server is reachable.
	proxied := NewClientWithProxy(cloud.URL, fixedToken("test-token"), 5*time.Second, unusableProxy{})
	proxied.UseEndpoints(endpoints)
	if err := proxied.Call(context.Background(), "getMe", nil, nil); err != nil {
		t.Fatalf("local server through a broken proxy: %v", err)
	}
	endpoints.local.Store("")
	if err := proxied.Call(context.Background(), "getMe", nil, nil); err == nil {
		t.Fatal("the cloud server was reached without the configured proxy")
	}
	if localCalls.Load() != 2 || cloudCalls.Load() != 1 {
		t.Fatalf("cloud calls=%d local calls=%d, want 1 and 2", cloudCalls.Load(), localCalls.Load())
	}
}
