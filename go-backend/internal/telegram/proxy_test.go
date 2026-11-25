package telegram

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testProxyLoader struct {
	url string
	err error
}

func (l *testProxyLoader) TelegramProxyURL(context.Context) (string, error) {
	return l.url, l.err
}

func TestProxyTransportReloadsAndFailsClosed(t *testing.T) {
	var directRequests atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directRequests.Add(1)
		fmt.Fprint(w, `{"ok":true,"result":{"via":"direct"}}`)
	}))
	defer origin.Close()

	newProxy := func(name string) *httptest.Server {
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.String() != origin.URL+"/botfixture-bot-token/getMe" ||
				r.Header.Get("Proxy-Authorization") != "Basic dXNlcjpwQHNz" {
				t.Errorf("incorrect proxy request path or credentials")
				http.Error(w, "incorrect proxy request", http.StatusBadRequest)
				return
			}
			fmt.Fprintf(w, `{"ok":true,"result":{"via":%q}}`, name)
		}))
		t.Cleanup(proxy.Close)
		return proxy
	}
	proxyURL := func(server *httptest.Server) string {
		return strings.Replace(server.URL, "://", "://user:p%40ss@", 1)
	}
	first := newProxy("first")
	second := newProxy("second")
	loader := &testProxyLoader{url: proxyURL(first)}
	client := NewClientWithProxy(origin.URL, staticToken("fixture-bot-token"), 2*time.Second, loader)
	t.Cleanup(client.http.CloseIdleConnections)
	assertRoute := func(want string) {
		t.Helper()
		result, err := client.GetMe(context.Background())
		if err != nil || result["via"] != want {
			t.Fatalf("GetMe() via %v, want %q, error %v", result["via"], want, err)
		}
	}
	assertRoute("first")
	loader.url = proxyURL(second)
	assertRoute("second")

	second.Close()
	for _, settings := range []testProxyLoader{
		{url: proxyURL(second)},
		{url: "https://user:p%40ss@proxy.example"},
		{err: errors.New("failed to fetch p@ss")},
	} {
		*loader = settings
		_, err := client.GetMe(context.Background())
		if err == nil {
			t.Fatal("failed proxy settings fell back to a direct request")
		}
		for _, secret := range []string{"p%40ss", "p@ss", "fixture-bot-token"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatal("Telegram proxy error exposes a credential")
			}
		}
	}
	if directRequests.Load() != 0 {
		t.Fatalf("unexpected direct requests while proxy was enabled: %d", directRequests.Load())
	}
	*loader = testProxyLoader{}
	assertRoute("direct")
}

func TestProxyTransportUsesAuthenticatedHTTPConnect(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "telegram.invalid:443" ||
			r.Header.Get("Proxy-Authorization") != "Basic dXNlcjpwQHNz" {
			t.Errorf("incorrect HTTPS proxy CONNECT request")
		}
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	loader := &testProxyLoader{url: strings.Replace(proxy.URL, "://", "://user:p%40ss@", 1)}
	client := NewClientWithProxy("https://telegram.invalid", staticToken("fixture-bot-token"), 2*time.Second, loader)
	defer client.http.CloseIdleConnections()
	_, err := client.GetMe(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Telegram proxy request failed") {
		t.Fatalf("expected proxy CONNECT error, got %v", err)
	}
}

func TestProxyTransportUsesAuthenticatedSOCKS5(t *testing.T) {
	const host = "telegram.invalid"
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	proxyDone := make(chan error, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			proxyDone <- err
			return
		}
		defer connection.Close()
		proxyDone <- serveSOCKS5TestRequest(connection, host)
	}()

	proxy := url.URL{Scheme: "socks5", Host: listener.Addr().String(), User: url.UserPassword("user", "p@ss")}
	loader := &testProxyLoader{url: proxy.String()}
	client := NewClientWithProxy("http://"+host, staticToken("fixture-bot-token"), 2*time.Second, loader)
	defer client.http.CloseIdleConnections()
	result, err := client.GetMe(context.Background())
	if err != nil || result["via"] != "socks5" {
		t.Fatalf("GetMe() via %v, want SOCKS5, error %v", result["via"], err)
	}
	if err := <-proxyDone; err != nil {
		t.Fatal(err)
	}
}

func serveSOCKS5TestRequest(connection net.Conn, host string) error {
	if err := connection.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	checkBytes := func(want []byte) error {
		got := make([]byte, len(want))
		if _, err := io.ReadFull(connection, got); err != nil {
			return err
		}
		if !bytes.Equal(got, want) {
			return errors.New("unexpected SOCKS5 packet")
		}
		return nil
	}
	if err := checkBytes([]byte{5, 2, 0, 2}); err != nil {
		return err
	}
	if _, err := connection.Write([]byte{5, 2}); err != nil {
		return err
	}
	if err := checkBytes([]byte("\x01\x04user\x04p@ss")); err != nil {
		return err
	}
	if _, err := connection.Write([]byte{1, 0}); err != nil {
		return err
	}
	target := append([]byte{5, 1, 0, 3, byte(len(host))}, []byte(host)...)
	if err := checkBytes(append(target, 0, 80)); err != nil {
		return err
	}
	if _, err := connection.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 80}); err != nil {
		return err
	}
	req, err := http.ReadRequest(bufio.NewReader(connection))
	if err != nil {
		return err
	}
	defer req.Body.Close()
	if req.Method != http.MethodPost || req.URL.Path != "/botfixture-bot-token/getMe" || req.Host != host {
		return errors.New("incorrect request sent over SOCKS5")
	}
	if _, err := io.Copy(io.Discard, req.Body); err != nil {
		return err
	}
	body := `{"ok":true,"result":{"via":"socks5"}}`
	_, err = fmt.Fprintf(connection, "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	return err
}
