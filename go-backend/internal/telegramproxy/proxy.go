package telegramproxy

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

var errInvalidURL = errors.New("Telegram proxy URL must use http:// or socks5:// with a valid host and optional port")

// Parse validates an optional Telegram proxy URL without including credentials in errors.
func Parse(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "socks5") || u.Hostname() == "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return nil, errInvalidURL
	}
	if host := u.Hostname(); strings.Contains(host, ":") && !strings.HasPrefix(u.Host, "[") {
		return nil, errInvalidURL
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, errInvalidURL
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return nil, errInvalidURL
	}
	if u.User != nil {
		user := u.User.Username()
		password, _ := u.User.Password()
		if user == "" || (u.Scheme == "socks5" && (len(user) > 255 || len(password) > 255)) {
			return nil, errors.New("invalid Telegram proxy credentials")
		}
	}
	return u, nil
}
