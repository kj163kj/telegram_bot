package bot

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

// fakeBotAPI is a Bot API server that records the methods it was asked.
type fakeBotAPI struct {
	mu       sync.Mutex
	calls    []string
	webhooks []string
	server   *httptest.Server
}

func newFakeBotAPI() *fakeBotAPI {
	f := &fakeBotAPI{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		f.mu.Lock()
		if r.URL.Path != "/" {
			f.calls = append(f.calls, method)
		}
		if method == "setWebhook" {
			url, _ := payload["url"].(string)
			f.webhooks = append(f.webhooks, url)
		}
		f.mu.Unlock()
		result := any(true)
		if method == "getMe" {
			result = map[string]any{"id": 4242, "is_bot": true, "username": "fixture_bot"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	return f
}

func (f *fakeBotAPI) count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if call == method {
			n++
		}
	}
	return n
}

func (f *fakeBotAPI) lastWebhook() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.webhooks) == 0 {
		return ""
	}
	return f.webhooks[len(f.webhooks)-1]
}

type fakeProcess struct {
	once sync.Once
	done chan struct{}
}

func (p *fakeProcess) Done() <-chan struct{} { return p.done }
func (p *fakeProcess) Stop()                 { p.once.Do(func() { close(p.done) }) }

// The bot moves to its local Bot API server when one is configured, in
// Telegram's order (check the credentials, start the server, log out of the
// cloud server, log in locally, move the webhook), and back when it is
// switched off. A wrong api_id/api_hash or a server that does not start
// never logs the bot out of the cloud server.
func TestMySQLLocalBotAPISwitchesTransport(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// Closed after every other cleanup, which still needs it.
	t.Cleanup(func() { db.Close() })
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	data := store.New(db, time.Millisecond)
	cloud, local := newFakeBotAPI(), newFakeBotAPI()
	defer cloud.server.Close()
	defer local.server.Close()
	cfg.TelegramAPIBaseURL = cloud.server.URL
	cfg.TelegramLocalAPIURL = local.server.URL
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	reset := func() {
		for _, query := range []string{
			"UPDATE telegram_transport_state SET transport='cloud',cloud_logged_out_at=NULL,local_started_at=NULL,switched_at=NULL,last_error=NULL WHERE id=1",
			"UPDATE settings SET value='0' WHERE `key`='local_bot_api_enabled'",
			"UPDATE settings SET value='' WHERE `key` IN ('telegram_api_id','telegram_api_hash')",
		} {
			if _, err := db.ExecContext(context.Background(), query); err != nil {
				t.Error(err)
			}
		}
	}
	reset()
	t.Cleanup(reset)
	if err := data.UpdateSettings(ctx, map[string]string{"bot_token": "123:local-bot-api", "site_url": "https://bot.example.test"}); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO telegram_queue_group_order (group_id,last_update_id) VALUES (-975001,900000000) ON DUPLICATE KEY UPDATE last_update_id=900000000,epoch_started_at=NULL")
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM telegram_queue_group_order WHERE group_id=-975001")
	})

	previousWait := queueDrainWait
	queueDrainWait = time.Second
	t.Cleanup(func() { queueDrainWait = previousWait })

	runtime := NewRuntime(cfg, db, data)
	api := runtime.botAPI
	api.readyTimeout = 5 * time.Second
	var validateErr, startErr error
	var started []*fakeProcess
	api.validate = func(context.Context, int, string) error { return validateErr }
	api.start = func(context.Context, int, string) (botAPIProcess, error) {
		if startErr != nil {
			return nil, startErr
		}
		proc := &fakeProcess{done: make(chan struct{})}
		started = append(started, proc)
		return proc, nil
	}
	enable := func(on string) {
		t.Helper()
		if err := data.UpdateSettings(ctx, map[string]string{"local_bot_api_enabled": on, "telegram_api_id": "12345", "telegram_api_hash": "0123456789abcdef0123456789abcdef"}); err != nil {
			t.Fatal(err)
		}
	}
	state := func() (transport, lastError string, loggedOut bool) {
		t.Helper()
		var out *time.Time
		var errText *string
		if err := db.QueryRowContext(ctx, "SELECT transport,last_error,cloud_logged_out_at FROM telegram_transport_state WHERE id=1").Scan(&transport, &errText, &out); err != nil {
			t.Fatal(err)
		}
		if errText != nil {
			lastError = *errText
		}
		return transport, lastError, out != nil
	}

	// Off by default: nothing starts, nothing switches.
	if err := api.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if len(started) != 0 || cloud.count("logOut") != 0 {
		t.Fatalf("disabled server: started=%d cloud logOut=%d", len(started), cloud.count("logOut"))
	}

	// A wrong api_id/api_hash: the bot stays on the cloud server.
	enable("1")
	validateErr = errors.New("API_ID_INVALID")
	if err := api.reconcile(ctx); err == nil {
		t.Fatal("a rejected api_id/api_hash switched the transport")
	}
	if transport, lastError, loggedOut := state(); transport != "cloud" || loggedOut || !strings.Contains(lastError, "API_ID_INVALID") || cloud.count("logOut") != 0 {
		t.Fatalf("after a rejected pair: transport=%s loggedOut=%v error=%q cloud logOut=%d", transport, loggedOut, lastError, cloud.count("logOut"))
	}
	validateErr = nil

	// A server that does not start: still on the cloud server.
	startErr = errors.New("no such binary")
	if err := api.reconcile(ctx); err == nil {
		t.Fatal("a server that did not start switched the transport")
	}
	if transport, _, loggedOut := state(); transport != "cloud" || loggedOut || cloud.count("logOut") != 0 {
		t.Fatalf("after a failed start: transport=%s loggedOut=%v cloud logOut=%d", transport, loggedOut, cloud.count("logOut"))
	}
	startErr = nil

	// The switch.
	if err := api.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if transport, lastError, loggedOut := state(); transport != "local" || !loggedOut || lastError != "" {
		t.Fatalf("after the switch: transport=%s loggedOut=%v error=%q", transport, loggedOut, lastError)
	}
	if cloud.count("logOut") != 1 || local.count("getMe") == 0 {
		t.Fatalf("cloud logOut=%d local getMe=%d", cloud.count("logOut"), local.count("getMe"))
	}
	if got, want := local.lastWebhook(), "http://127.0.0.1:8443/webhook/telegram"; got != want {
		t.Fatalf("local webhook=%q, want %q", got, want)
	}
	var lastUpdate int64
	var epoch *time.Time
	if err := db.QueryRowContext(ctx, "SELECT last_update_id,epoch_started_at FROM telegram_queue_group_order WHERE group_id=-975001").Scan(&lastUpdate, &epoch); err != nil || lastUpdate != 0 || epoch == nil {
		t.Fatalf("queue order after the switch: last_update_id=%d epoch=%v err=%v", lastUpdate, epoch, err)
	}
	// The bot's requests and the API's now go to the local server.
	before := local.count("getMe")
	if err := runtime.tg.Call(ctx, "getMe", nil, nil); err != nil {
		t.Fatal(err)
	}
	if local.count("getMe") != before+1 {
		t.Fatal("the bot still calls the cloud server")
	}
	if transport, err := data.TelegramTransport(ctx); err != nil || transport != store.TransportLocal {
		t.Fatalf("API transport=%s err=%v", transport, err)
	}
	// Steady state: no second logout or restart.
	if err := api.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if cloud.count("logOut") != 1 || len(started) != 1 {
		t.Fatalf("steady state: cloud logOut=%d started=%d", cloud.count("logOut"), len(started))
	}
	// A crashed server is started again.
	started[0].Stop()
	if err := api.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if len(started) != 2 || cloud.count("logOut") != 1 {
		t.Fatalf("after a crash: started=%d cloud logOut=%d", len(started), cloud.count("logOut"))
	}

	// Switched off: back to the cloud server.
	enable("0")
	if err := api.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if transport, _, _ := state(); transport != "cloud" {
		t.Fatalf("after switching off: transport=%s", transport)
	}
	if local.count("deleteWebhook") != 1 || local.count("logOut") != 1 {
		t.Fatalf("local deleteWebhook=%d logOut=%d", local.count("deleteWebhook"), local.count("logOut"))
	}
	if !exited(started[1]) {
		t.Fatal("the local server kept running")
	}
	if got, want := cloud.lastWebhook(), "https://bot.example.test/webhook/telegram"; got != want {
		t.Fatalf("cloud webhook=%q, want %q", got, want)
	}

	// Within ten minutes of the logout a new switch does not log out again.
	enable("1")
	if err := api.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if transport, _, _ := state(); transport != "local" || cloud.count("logOut") != 1 {
		t.Fatalf("second switch: transport=%s cloud logOut=%d", transport, cloud.count("logOut"))
	}

	// After a restart the bot restores the local transport before anything
	// else, and goes back to the cloud server when switched off meanwhile.
	// It also removes the local Bot API's own api_id and api_hash rows,
	// which the previous release read.
	exec("INSERT INTO settings (`key`,value) VALUES ('local_bot_api_id','12345'),('local_bot_api_hash','0123456789abcdef0123456789abcdef') ON DUPLICATE KEY UPDATE value=VALUES(value)")
	restarted := NewRuntime(cfg, db, data)
	restarted.botAPI.readyTimeout = 5 * time.Second
	restarted.botAPI.validate = api.validate
	restarted.botAPI.start = api.start
	if err := restarted.botAPI.startup(ctx); err != nil {
		t.Fatal(err)
	}
	if restarted.botAPI.mode() != store.TransportLocal || len(started) != 4 {
		t.Fatalf("restart: mode=%s started=%d", restarted.botAPI.mode(), len(started))
	}
	var retired int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM settings WHERE `key` IN ('local_bot_api_id','local_bot_api_hash')").Scan(&retired); err != nil || retired != 0 {
		t.Fatalf("retired settings left: %d %v", retired, err)
	}
	restarted.botAPI.stopProcess()
	enable("0")
	again := NewRuntime(cfg, db, data)
	again.botAPI.start = api.start
	if err := again.botAPI.startup(ctx); err != nil {
		t.Fatal(err)
	}
	if transport, _, _ := state(); transport != "cloud" || again.botAPI.mode() != store.TransportCloud {
		t.Fatalf("restart after switching off: transport=%s mode=%s", transport, again.botAPI.mode())
	}
	api.stopProcess()
}
