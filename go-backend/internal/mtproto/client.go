package mtproto

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/dcs"
	"golang.org/x/net/proxy"

	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/telegramproxy"
)

// device is how the account's session appears in Telegram (Settings ->
// Devices): an iPad, as the owner asked.
var device = telegram.DeviceConfig{
	DeviceModel:    "iPad",
	SystemVersion:  "iPadOS 18.1",
	AppVersion:     "11.5",
	SystemLangCode: "zh",
	LangCode:       "zh",
}

// Service is the account as both processes use it.
type Service struct {
	db    *database.DB
	store *accountStore
	// proxyURL returns the configured Telegram proxy (telegram_proxy_url).
	proxyURL func(context.Context) (string, error)
	// accountConn connects the account for a cleanup or a history lookup;
	// tests replace it.
	accountConn accountConn
}

// New builds the service. secret is JWT_SECRET, which keys the encryption
// of the stored account.
func New(db *database.DB, secret string, proxyURL func(context.Context) (string, error)) (*Service, error) {
	s, err := newStore(db, secret)
	if err != nil {
		return nil, err
	}
	service := &Service{db: db, store: s, proxyURL: proxyURL}
	service.accountConn = service.connectAccount
	return service, nil
}

// Account returns the stored account without its secrets.
func (s *Service) Account(ctx context.Context) (Account, error) {
	return s.store.load(ctx)
}

// lock takes the account for one operation; wait is how long to wait for a
// running one.
func (s *Service) lock(ctx context.Context, wait time.Duration) (func(), error) {
	release, err := s.db.AcquireLock(ctx, lockName, wait)
	if errors.Is(err, database.ErrLockUnavailable) {
		return nil, ErrBusy
	}
	return release, err
}

// dial connects with the stored credentials and session and runs fn.
func (s *Service) dial(ctx context.Context, account Account, fn func(context.Context, *telegram.Client) error) error {
	if account.APIID <= 0 || account.apiHash == "" {
		return errors.New("请先填写 api_id 和 api_hash")
	}
	options := telegram.Options{
		SessionStorage: sessionStorage{s.store},
		Device:         device,
		NoUpdates:      true,
	}
	raw := ""
	if s.proxyURL != nil {
		var err error
		if raw, err = s.proxyURL(ctx); err != nil {
			return err
		}
	}
	parsed, err := telegramproxy.Parse(raw)
	if err != nil {
		return err
	}
	if parsed != nil {
		if parsed.Scheme != "socks5" {
			return errors.New("Telegram 用户账号只能通过 SOCKS5 代理连接，请在总设置中改用 socks5:// 代理或清空代理")
		}
		dialer, err := proxy.FromURL(parsed, proxy.Direct)
		if err != nil {
			return fmt.Errorf("Telegram proxy: %w", err)
		}
		contextDialer, ok := dialer.(proxy.ContextDialer)
		if !ok {
			return errors.New("Telegram proxy does not support cancellation")
		}
		options.Resolver = dcs.Plain(dcs.PlainOptions{Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return contextDialer.DialContext(ctx, network, address)
		}})
	}
	client := telegram.NewClient(account.APIID, account.apiHash, options)
	return client.Run(ctx, func(ctx context.Context) error { return fn(ctx, client) })
}
