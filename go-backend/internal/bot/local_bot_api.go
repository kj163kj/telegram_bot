package bot

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

// The bot can run Telegram's own Bot API server (telegram-bot-api) next to
// itself. That server talks MTProto straight to the data centre the bot
// belongs to, instead of every request and update going through the cloud
// server api.telegram.org. It is off until a super administrator saves an
// api_id and api_hash in the admin panel; clearing them, or switching it
// off, moves the bot back to the cloud server.
//
// Telegram requires a bot to log out of the cloud server before a local
// server serves it, and then refuses it on the cloud server for ten
// minutes. The switch therefore goes: check the api_id and api_hash with
// Telegram, start the local server, log out of the cloud server, log in on
// the local server and point its webhook at the bot. Both the bot and the
// API send their requests to the server telegram_transport_state names.

// cloudLoginLockout is how long the cloud server refuses a bot after logOut.
const cloudLoginLockout = 10 * time.Minute

// botAPIProcess is a running local Bot API server.
type botAPIProcess interface {
	// Done is closed when the process has exited.
	Done() <-chan struct{}
	// Stop ends the process and waits for it.
	Stop()
}

type botAPIStarter func(ctx context.Context, apiID int, apiHash string) (botAPIProcess, error)

type localBotAPI struct {
	r        *Runtime
	url      string
	start    botAPIStarter
	validate func(ctx context.Context, apiID int, apiHash string) error
	// readyTimeout bounds the wait for a started server to answer HTTP and
	// for the bot to log in on it.
	readyTimeout time.Duration

	transport atomic.Value // store.TransportCloud or store.TransportLocal

	mu    sync.Mutex
	proc  botAPIProcess
	creds string
}

func newLocalBotAPI(r *Runtime) *localBotAPI {
	l := &localBotAPI{r: r, url: r.cfg.TelegramLocalAPIURL, readyTimeout: 60 * time.Second}
	l.transport.Store(store.TransportCloud)
	l.start = l.startProcess
	l.validate = func(ctx context.Context, apiID int, apiHash string) error {
		if r.mtproto == nil {
			return errors.New("Telegram MTProto client unavailable")
		}
		return r.mtproto.ValidateAppCredentials(ctx, apiID, apiHash)
	}
	return l
}

// TelegramEndpoint sends the bot's requests to the local server while it is
// the transport.
func (l *localBotAPI) TelegramEndpoint(context.Context) (string, error) {
	if l.mode() == store.TransportLocal {
		return l.url, nil
	}
	return "", nil
}

func (l *localBotAPI) mode() string {
	return l.transport.Load().(string)
}

type localBotAPIConfig struct {
	enabled bool
	apiID   int
	apiHash string
}

func (c localBotAPIConfig) wanted() bool {
	return c.enabled && c.apiID > 0 && c.apiHash != ""
}

func (l *localBotAPI) config(ctx context.Context) (localBotAPIConfig, error) {
	settings, err := l.r.store.Settings(ctx)
	if err != nil {
		return localBotAPIConfig{}, err
	}
	// The Telegram app is shared with the cleanup account (系统配置 ->
	// Telegram API).
	id, _ := strconv.Atoi(strings.TrimSpace(settings["telegram_api_id"]))
	return localBotAPIConfig{enabled: settings["local_bot_api_enabled"] == "1", apiID: id, apiHash: strings.TrimSpace(settings["telegram_api_hash"])}, nil
}

// retiredSettings held the local Bot API's own api_id and api_hash before
// the cleanup account shared them. Migration 055 copied them and left them
// for the previous bot, which reads them until it stops. Nothing reads them
// once this bot runs.
const retiredSettings = "DELETE FROM settings WHERE `key` IN ('local_bot_api_id','local_bot_api_hash')"

// startup restores the transport after a restart, before the bot configures
// its webhook: a local transport needs its server running first.
func (l *localBotAPI) startup(ctx context.Context) error {
	if _, err := l.r.db.ExecContext(ctx, retiredSettings); err != nil {
		slog.Warn("retired local Bot API settings not removed", "error", err)
	}
	var transport string
	if err := l.r.db.QueryRowContext(ctx, "SELECT transport FROM telegram_transport_state WHERE id=1").Scan(&transport); err != nil {
		return err
	}
	if transport != store.TransportLocal {
		return nil
	}
	l.transport.Store(store.TransportLocal)
	config, err := l.config(ctx)
	if err != nil {
		return err
	}
	if !config.wanted() {
		// Switched off while the bot was down: go back to the cloud server.
		return l.switchToCloud(ctx)
	}
	if err := l.ensureProcess(ctx, config); err != nil {
		l.recordError(ctx, err)
		return err
	}
	return nil
}

// reconcile moves the bot to the transport the settings ask for and keeps
// the local server running while it is used. It runs every few seconds.
func (l *localBotAPI) reconcile(ctx context.Context) error {
	config, err := l.config(ctx)
	if err != nil {
		return err
	}
	if config.wanted() {
		switching := l.mode() == store.TransportCloud
		// The pair is checked before anything starts: the admin panel checks
		// it on save, but Telegram may have revoked it since.
		if switching {
			if err := l.validate(ctx, config.apiID, config.apiHash); err != nil {
				err = fmt.Errorf("api_id/api_hash 校验失败：%w", err)
				l.recordError(ctx, err)
				return err
			}
		}
		if err := l.ensureProcess(ctx, config); err != nil {
			l.recordError(ctx, err)
			return err
		}
		if switching {
			if err := l.switchToLocal(ctx); err != nil {
				l.recordError(ctx, err)
				return err
			}
		}
		return nil
	}
	if l.mode() == store.TransportLocal {
		if err := l.switchToCloud(ctx); err != nil {
			l.recordError(ctx, err)
			return err
		}
	}
	l.stopProcess()
	return nil
}

func (l *localBotAPI) switchToLocal(ctx context.Context) error {
	// The cloud server lets go of the bot first. A logout from an earlier
	// attempt still holds for ten minutes and is not repeated.
	var loggedOut sql.NullTime
	if err := l.r.db.QueryRowContext(ctx, "SELECT cloud_logged_out_at FROM telegram_transport_state WHERE id=1").Scan(&loggedOut); err != nil {
		return err
	}
	if !loggedOut.Valid || time.Since(loggedOut.Time.UTC()) >= cloudLoginLockout {
		if err := l.r.tg.Call(ctx, "logOut", nil, nil); err != nil {
			return fmt.Errorf("退出官方 Bot API 服务器失败：%w", err)
		}
		if _, err := l.r.db.ExecContext(ctx, "UPDATE telegram_transport_state SET cloud_logged_out_at=UTC_TIMESTAMP() WHERE id=1"); err != nil {
			return err
		}
	}
	if err := l.startQueueEpoch(ctx); err != nil {
		return err
	}
	if err := l.setTransport(ctx, store.TransportLocal); err != nil {
		return err
	}
	slog.Info("Telegram transport switched to the local Bot API server")
	// The local server logs the bot in on its first request.
	if err := l.waitLogin(ctx); err != nil {
		return err
	}
	l.r.forgetTelegramConfig()
	return l.r.configureTelegram(ctx)
}

func (l *localBotAPI) switchToCloud(ctx context.Context) error {
	if l.processRunning() {
		// The local server lets go of the bot so it does not keep a
		// session that competes with the cloud server.
		if err := l.r.tg.Call(ctx, "deleteWebhook", map[string]any{"drop_pending_updates": false}, nil); err != nil {
			slog.Warn("delete the local Bot API webhook", "error", err)
		}
		if err := l.r.tg.Call(ctx, "logOut", nil, nil); err != nil {
			slog.Warn("log out of the local Bot API server", "error", err)
		}
	}
	if err := l.startQueueEpoch(ctx); err != nil {
		return err
	}
	if err := l.setTransport(ctx, store.TransportCloud); err != nil {
		return err
	}
	slog.Info("Telegram transport switched to the cloud Bot API server")
	l.stopProcess()
	// The cloud server may refuse the bot for up to ten minutes after the
	// switch to the local one; the config loop retries until it accepts.
	l.r.forgetTelegramConfig()
	if err := l.r.configureTelegram(ctx); err != nil {
		slog.Warn("configure the cloud Bot API server; retrying", "error", err)
	}
	return nil
}

// queueDrainWait bounds the wait for updates from the old server.
var queueDrainWait = 30 * time.Second

// startQueueEpoch prepares the update queue for the other server's update
// IDs. Each Bot API server numbers updates from its own random start, so
// the next server's IDs may be lower than the last ones seen, which the
// queue would refuse as late. After the updates the old server delivered
// have been handled, every group starts a new epoch, as after Telegram
// restarts its numbering; an update the old server delivered that is still
// waiting then is refused for manual review, never replayed out of order.
func (l *localBotAPI) startQueueEpoch(ctx context.Context) error {
	deadline := time.Now().Add(queueDrainWait)
	for {
		var waiting int
		if err := l.r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM telegram_update_queue WHERE status IN ('pending','processing') AND available_at<=UTC_TIMESTAMP()+INTERVAL 30 SECOND").Scan(&waiting); err != nil {
			return err
		}
		if waiting == 0 || time.Now().After(deadline) {
			if waiting > 0 {
				slog.Warn("updates from the previous Bot API server still waiting at the switch", "count", waiting)
			}
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	_, err := l.r.db.ExecContext(ctx, "UPDATE telegram_queue_group_order SET last_update_id=0,last_received_at=UTC_TIMESTAMP(),epoch_started_at=UTC_TIMESTAMP()")
	return err
}

func (l *localBotAPI) setTransport(ctx context.Context, transport string) error {
	if _, err := l.r.db.ExecContext(ctx, "UPDATE telegram_transport_state SET transport=?,switched_at=UTC_TIMESTAMP(),last_error=NULL WHERE id=1", transport); err != nil {
		return err
	}
	l.transport.Store(transport)
	return nil
}

func (l *localBotAPI) recordError(ctx context.Context, cause error) {
	if _, err := l.r.db.ExecContext(context.WithoutCancel(ctx), "UPDATE telegram_transport_state SET last_error=? WHERE id=1", truncate(cause.Error(), 2000)); err != nil {
		slog.Warn("record local Bot API error", "error", err)
	}
}

// waitLogin waits for the bot to log in on the local server.
func (l *localBotAPI) waitLogin(ctx context.Context) error {
	deadline := time.Now().Add(l.readyTimeout)
	for {
		var me map[string]any
		err := l.r.tg.Call(ctx, "getMe", nil, &me)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Bot 未能登录本地 Bot API 服务器：%w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// ensureProcess keeps a local server running with the configured api_id
// and api_hash, starting or restarting it as needed.
func (l *localBotAPI) ensureProcess(ctx context.Context, config localBotAPIConfig) error {
	creds := strconv.Itoa(config.apiID) + ":" + config.apiHash
	l.mu.Lock()
	running := l.proc != nil && !exited(l.proc)
	same := l.creds == creds
	l.mu.Unlock()
	if running && same {
		return nil
	}
	l.stopProcess()
	proc, err := l.start(ctx, config.apiID, config.apiHash)
	if err != nil {
		return fmt.Errorf("启动本地 Bot API 服务器失败：%w", err)
	}
	l.mu.Lock()
	l.proc, l.creds = proc, creds
	l.mu.Unlock()
	if err := l.waitHTTP(ctx, proc); err != nil {
		l.stopProcess()
		return err
	}
	if _, err := l.r.db.ExecContext(ctx, "UPDATE telegram_transport_state SET local_started_at=UTC_TIMESTAMP() WHERE id=1"); err != nil {
		return err
	}
	return nil
}

// waitHTTP waits for a started server to answer HTTP requests.
func (l *localBotAPI) waitHTTP(ctx context.Context, proc botAPIProcess) error {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(l.readyTimeout)
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.url+"/", nil)
		if err != nil {
			return err
		}
		if response, err := client.Do(req); err == nil {
			_ = response.Body.Close()
			return nil
		}
		if exited(proc) {
			return errors.New("本地 Bot API 服务器启动后立即退出，请查看机器人日志")
		}
		if time.Now().After(deadline) {
			return errors.New("本地 Bot API 服务器启动超时")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (l *localBotAPI) processRunning() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.proc != nil && !exited(l.proc)
}

func (l *localBotAPI) stopProcess() {
	l.mu.Lock()
	proc := l.proc
	l.proc, l.creds = nil, ""
	l.mu.Unlock()
	if proc != nil {
		proc.Stop()
	}
}

func exited(proc botAPIProcess) bool {
	select {
	case <-proc.Done():
		return true
	default:
		return false
	}
}

// localProcess is telegram-bot-api run as a child of the bot.
type localProcess struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func (p *localProcess) Done() <-chan struct{} { return p.done }

func (p *localProcess) Stop() {
	select {
	case <-p.done:
		return
	default:
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// startProcess starts telegram-bot-api in local mode, listening on the port
// of TelegramLocalAPIURL for the bot and the API. The api_id and api_hash
// go in its environment, not on its command line.
func (l *localBotAPI) startProcess(_ context.Context, apiID int, apiHash string) (botAPIProcess, error) {
	parsed, err := url.Parse(l.url)
	if err != nil {
		return nil, err
	}
	port := parsed.Port()
	if port == "" {
		return nil, fmt.Errorf("TELEGRAM_LOCAL_API_URL needs a port: %s", l.url)
	}
	dir := l.r.cfg.LocalBotAPIDir
	temp := dir + "/tmp"
	if err := os.MkdirAll(temp, 0o700); err != nil {
		return nil, err
	}
	cmd := exec.Command(l.r.cfg.LocalBotAPIBinary,
		"--local",
		"--http-port="+port,
		"--http-ip-address=0.0.0.0",
		"--dir="+dir,
		"--temp-dir="+temp,
		"--verbosity=1",
	)
	cmd.Env = append(os.Environ(), "TELEGRAM_API_ID="+strconv.Itoa(apiID), "TELEGRAM_API_HASH="+apiHash)
	output, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	proc := &localProcess{cmd: cmd, done: make(chan struct{})}
	go logBotAPIOutput(output)
	go func() {
		err := cmd.Wait()
		slog.Warn("local Bot API server exited", "error", err)
		close(proc.done)
	}()
	slog.Info("local Bot API server started", "port", port)
	return proc, nil
}

// logBotAPIOutput copies the server's own log lines into the bot's log.
func logBotAPIOutput(output io.Reader) {
	scanner := bufio.NewScanner(output)
	for scanner.Scan() {
		slog.Info("local Bot API server", "line", truncate(scanner.Text(), 500))
	}
}

// localWebhookURL is where the local server delivers updates: straight to
// the bot's own listener, in the same container.
func (r *Runtime) localWebhookURL() string {
	_, port, err := net.SplitHostPort(r.cfg.BotListenAddr)
	if err != nil || port == "" {
		port = "8443"
	}
	return "http://127.0.0.1:" + port + r.cfg.WebhookPath
}

var _ telegram.EndpointLoader = (*localBotAPI)(nil)
