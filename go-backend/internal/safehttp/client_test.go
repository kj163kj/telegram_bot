package safehttp

import (
	"context"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

func TestValidateURL(t *testing.T) {
	hosts := "api.openai.com,api.anthropic.com,127.0.0.1,169.254.169.254,::1,::ffff:127.0.0.1"
	for _, raw := range []string{
		"http://api.openai.com/v1", "file:///etc/passwd", "https://evil.example/v1",
		"https://api.openai.com.evil.example/v1", "https://user:pass@api.openai.com/v1",
		"https://api.openai.com:8443/v1", "https://api.openai.com/v1?target=x",
		"https://api.openai.com/v1?", "https://api.openai.com/v1#x", "https://api.openai.com/v1#",
		"https://127.0.0.1/v1", "https://169.254.169.254/v1", "https://[::1]/v1",
		"https://[::ffff:127.0.0.1]/v1", "://broken", "https://api.openai.com./v1",
	} {
		t.Run(raw, func(t *testing.T) {
			if ValidateURL(raw, hosts) == nil {
				t.Fatal("unsafe URL accepted")
			}
		})
	}
	for _, raw := range []string{"https://api.openai.com/v1", "https://API.OPENAI.COM:443/v1", "https://api.anthropic.com"} {
		if err := ValidateURL(raw, hosts); err != nil {
			t.Fatalf("valid URL %q: %v", raw, err)
		}
	}
}

func TestPrivateAndReservedAddresses(t *testing.T) {
	for _, raw := range []string{
		"0.0.0.0", "10.0.0.1", "127.0.0.1", "100.100.100.200", "169.254.169.254",
		"172.16.0.1", "192.168.1.1", "192.0.0.8", "192.0.2.1", "198.18.0.1",
		"198.51.100.1", "203.0.113.1", "224.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:127.0.0.1", "fc00::1", "fe80::1", "2001:db8::1",
		"2002:7f00:1::", "64:ff9b::7f00:1", "2001::1", "3fff::1",
	} {
		if publicIP(netip.MustParseAddr(raw)) {
			t.Errorf("unsafe IP %s accepted", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"} {
		if !publicIP(netip.MustParseAddr(raw)) {
			t.Errorf("public IP %s rejected", raw)
		}
	}
}

func TestDialRejectsLocalDNSAndAddresses(t *testing.T) {
	for _, destination := range []string{"localhost:443", "127.0.0.1:443", "[::1]:443", "169.254.169.254:443", "8.8.8.8:80"} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		conn, err := dialPublic(ctx, "tcp", destination)
		cancel()
		if err == nil {
			conn.Close()
			t.Fatalf("unsafe destination %s accepted", destination)
		}
	}
}

func TestClientRejectsBeforeNetwork(t *testing.T) {
	client := NewClient("api.openai.com", time.Second)
	for _, raw := range []string{"https://127.0.0.1/v1", "https://evil.example/v1", "http://api.openai.com/v1"} {
		request, _ := http.NewRequest(http.MethodPost, raw, nil)
		if _, err := client.Do(request); err == nil {
			t.Fatal("unsafe outbound request accepted")
		}
	}
	if client.CheckRedirect(&http.Request{}, nil) == nil {
		t.Fatal("redirects must be rejected")
	}
	if client.Transport.(*guardedTransport).base.Proxy != nil {
		t.Fatal("AI traffic must not bypass IP checks through a proxy")
	}
}

func TestValidateURLWithoutAHostList(t *testing.T) {
	for _, hosts := range []string{"", " ", "*"} {
		for _, raw := range []string{"https://www.kuaiaiapi.com/v1", "https://api.example-ai.net", "https://relay.example.org:443/v1"} {
			if err := ValidateURL(raw, hosts); err != nil {
				t.Fatalf("hosts %q: public URL %q rejected: %v", hosts, raw, err)
			}
		}
		// Only the host list is gone: the rest of the protection stays.
		for _, raw := range []string{
			"http://api.example-ai.net/v1", "https://api.example-ai.net:8443/v1", "https://user:pass@api.example-ai.net",
			"https://api.example-ai.net/v1?x=1", "https://127.0.0.1/v1", "https://10.0.0.5/v1", "https://169.254.169.254/latest",
			"https://[::1]/v1", "file:///etc/passwd", "https:///v1",
		} {
			if ValidateURL(raw, hosts) == nil {
				t.Fatalf("hosts %q: unsafe URL %q accepted", hosts, raw)
			}
		}
	}
	// A configured list still restricts.
	if ValidateURL("https://api.example-ai.net/v1", "api.openai.com") == nil {
		t.Fatal("a host outside a configured list was accepted")
	}
}
