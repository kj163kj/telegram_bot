package bot

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-telegram/bot/models"

	"telegram-verify/go-backend/internal/cache"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/groupguard"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/mtproto"
	"telegram-verify/go-backend/internal/safehttp"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
)

type Runtime struct {
	cfg                 config.Config
	db                  *database.DB
	store               *store.Store
	tg                  *telegram.Client
	queue               *Queue
	http                *http.Client
	aiHTTP              *http.Client
	messageControlCache *cache.TTL[int64, []map[string]any]
	keywordReplyCache   *cache.TTL[int64, []map[string]any]
	keywordRuleCache    *cache.TTL[int64, []map[string]any]
	spamSettingsCache   *cache.TTL[int64, map[string]string]
	spamRulesCache      *cache.TTL[int64, []map[string]any]
	moderationCache     *cache.TTL[int64, map[string]string]
	configMu            sync.Mutex
	configuredToken     string
	configuredSite      string
	configuredTransport string
	// Ticket states whose notices show the outcome (syncReviewNotices).
	noticeSyncMu  sync.Mutex
	noticesSynced map[string]bool
	groupTouchMu  sync.Mutex
	groupTouches  map[int64]time.Time
	identity      botIdentity
	// mtproto cleans deleted accounts out of groups; nil without JWT_SECRET.
	mtproto *mtproto.Service
	// history finds a member's messages for /dban N and /dban all.
	history historyFinder
	// botAPI runs the local Bot API server when one is configured.
	botAPI *localBotAPI
}

func NewRuntime(cfg config.Config, db *database.DB, data *store.Store) *Runtime {
	tg := telegram.NewClientWithProxy(cfg.TelegramAPIBaseURL, data, cfg.HTTPTimeout, data)
	transport := &http.Transport{
		MaxIdleConns:        256,
		MaxIdleConnsPerHost: 128,
		IdleConnTimeout:     90 * time.Second,
		ForceAttemptHTTP2:   true,
	}
	runtime := &Runtime{
		cfg:                 cfg,
		db:                  db,
		store:               data,
		tg:                  tg,
		http:                &http.Client{Timeout: cfg.HTTPTimeout, Transport: transport},
		aiHTTP:              safehttp.NewClient(cfg.AIAllowedHosts, cfg.HTTPTimeout),
		messageControlCache: cache.NewTTL[int64, []map[string]any](cfg.CacheTTL),
		keywordReplyCache:   cache.NewTTL[int64, []map[string]any](cfg.CacheTTL),
		keywordRuleCache:    cache.NewTTL[int64, []map[string]any](cfg.CacheTTL),
		spamSettingsCache:   cache.NewTTL[int64, map[string]string](cfg.CacheTTL),
		spamRulesCache:      cache.NewTTL[int64, []map[string]any](cfg.CacheTTL),
		moderationCache:     cache.NewTTL[int64, map[string]string](cfg.CacheTTL),
		groupTouches:        map[int64]time.Time{},
	}
	runtime.botAPI = newLocalBotAPI(runtime)
	tg.UseEndpoints(runtime.botAPI)
	if service, err := mtproto.New(db, cfg.JWTSecret, func(ctx context.Context) (string, error) {
		return data.Setting(ctx, "telegram_proxy_url", "")
	}); err == nil {
		runtime.mtproto = service
		runtime.history = service
	}
	runtime.queue = NewQueue(db.DB, tg, HandlerFunc(runtime.handle), QueueConfig{
		ShardCount:      envInt("BOT_SHARDS", 32),
		ShardQueueSize:  envInt("BOT_QUEUE_SIZE", 256),
		PollBatchSize:   envInt("BOT_QUEUE_POLL_BATCH", 128),
		MaxAttempts:     envInt("BOT_UPDATE_MAX_ATTEMPTS", 8),
		Retention:       envDuration("BOT_UPDATE_RETENTION", 24*time.Hour),
		PollInterval:    100 * time.Millisecond,
		HandlerTimeout:  envDuration("BOT_HANDLER_TIMEOUT", 45*time.Second),
		ShutdownTimeout: envDuration("BOT_SHUTDOWN_TIMEOUT", 25*time.Second),
	})
	return runtime
}

func (r *Runtime) Run(ctx context.Context) error {
	release, err := r.db.AcquireLock(ctx, "nmverify_single_bot_instance", 0)
	if err != nil {
		return fmt.Errorf("another Bot instance is running: %w", err)
	}
	defer release()
	if len(r.cfg.WebhookSecret) < 32 || len(r.cfg.WebhookSecret) > 256 || strings.IndexFunc(r.cfg.WebhookSecret, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-')
	}) >= 0 {
		return errors.New("a strong TELEGRAM_WEBHOOK_SECRET or JWT_SECRET is required")
	}
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	// The single-instance lock above lives on the lock session for the whole
	// run. If that session is lost every later lock fails, so stop and let the
	// container restart instead of failing every update until someone notices.
	lockLost := r.db.WatchLockHealth(runCtx, lockHealthInterval)
	go func() {
		select {
		case failure := <-lockLost:
			slog.Error("database lock session lost; stopping so the service restarts", "error", failure)
			cancelRun()
		case <-runCtx.Done():
		}
	}()
	if err := r.waitForRuntimeConfig(runCtx); err != nil {
		return err
	}
	defer r.botAPI.stopProcess()
	// A local Bot API server must be running before the webhook points at
	// it. One that cannot start sends the bot back to the cloud server
	// rather than keeping it offline.
	if err := r.botAPI.startup(runCtx); err != nil {
		slog.Error("local Bot API server unavailable; using the cloud server", "error", err)
		if err := r.botAPI.switchToCloud(runCtx); err != nil {
			return fmt.Errorf("restore the cloud Bot API server: %w", err)
		}
	}
	if err := r.configureTelegram(runCtx); err != nil {
		return fmt.Errorf("configure Telegram: %w", err)
	}
	if _, err := r.db.ExecContext(runCtx, "UPDATE telegram_update_queue SET status='pending',available_at=UTC_TIMESTAMP() WHERE status='processing' AND (lease_until IS NULL OR lease_until<UTC_TIMESTAMP())"); err != nil {
		return fmt.Errorf("recover Telegram queue: %w", err)
	}
	if err := r.initializeVerificationExpiry(runCtx); err != nil {
		return fmt.Errorf("initialize verification expiry: %w", err)
	}
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		r.queue.Run(runCtx)
	}()
	go func() {
		defer workers.Done()
		r.runTasks(runCtx)
	}()
	server := &http.Server{
		Addr:              r.cfg.BotListenAddr,
		Handler:           r.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	go func() {
		<-runCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	slog.Info("Go Telegram Bot listening", "address", r.cfg.BotListenAddr, "webhook", r.cfg.WebhookPath)
	err = server.ListenAndServe()
	cancelRun()
	workers.Wait()
	if failure := r.db.LockHealth(); failure != nil {
		return fmt.Errorf("database lock session lost: %w", failure)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// lockHealthInterval is how often a running service checks its lock session.
var lockHealthInterval = 5 * time.Second

func (r *Runtime) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"service":"go-bot"}`))
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, req *http.Request) {
		stats := r.db.Stats()
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = fmt.Fprintf(w, "nmverify_db_open_connections %d\nnmverify_db_in_use_connections %d\nnmverify_db_idle_connections %d\n", stats.OpenConnections, stats.InUse, stats.Idle)
		r.businessMetrics(w, req)
	})
	mux.HandleFunc("/health/ready", r.businessHealth)
	mux.HandleFunc("/internal/cache/invalidate", r.handleCacheInvalidation)
	mux.HandleFunc("/internal/ai/test", r.handleModelTest)
	if r.cfg.EnablePprof {
		mux.HandleFunc("/debug/pprof/", pprof.Index)
		mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	}
	mux.HandleFunc(r.cfg.WebhookPath, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		provided := req.Header.Values("X-Telegram-Bot-Api-Secret-Token")
		if r.cfg.WebhookSecret == "" || len(provided) != 1 || subtle.ConstantTimeCompare([]byte(provided[0]), []byte(r.cfg.WebhookSecret)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body := make([]byte, 0, 4096)
		decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, 2<<20))
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			http.Error(w, "invalid Telegram update", http.StatusBadRequest)
			return
		}
		var update models.Update
		if err := json.Unmarshal(raw, &update); err != nil || update.ID <= 0 {
			http.Error(w, "invalid Telegram update", http.StatusBadRequest)
			return
		}
		body = append(body, raw...)
		if err := r.queue.Enqueue(req.Context(), update.ID, body); err != nil {
			slog.Error("enqueue Telegram update", "update_id", update.ID, "error", err)
			http.Error(w, "queue unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	return mux
}

func (r *Runtime) handleCacheInvalidation(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	provided := strings.TrimSpace(strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "))
	if subtle.ConstantTimeCompare([]byte(provided), []byte(r.cfg.InternalToken)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var payload struct {
		ChatID int64 `json:"chat_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 16<<10)).Decode(&payload); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	r.invalidateCaches(payload.ChatID)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func (r *Runtime) invalidateCaches(chatID int64) {
	if chatID == 0 {
		r.store.InvalidateAll()
		r.messageControlCache.Clear()
		r.keywordReplyCache.Clear()
		r.keywordRuleCache.Clear()
		r.spamSettingsCache.Clear()
		r.spamRulesCache.Clear()
		r.moderationCache.Clear()
		return
	}
	r.store.InvalidateGroup(chatID)
	r.messageControlCache.Delete(chatID)
	r.keywordReplyCache.Delete(chatID)
	r.keywordRuleCache.Delete(chatID)
	r.spamSettingsCache.Delete(chatID)
	r.spamRulesCache.Delete(chatID)
	r.moderationCache.Delete(chatID)
}

func (r *Runtime) waitForRuntimeConfig(ctx context.Context) error {
	for {
		token, tokenErr := r.store.Setting(ctx, "bot_token", "")
		site, siteErr := r.store.Setting(ctx, "site_url", "")
		if tokenErr == nil && siteErr == nil && strings.TrimSpace(token) != "" && strings.TrimSpace(site) != "" {
			return nil
		}
		r.store.InvalidateGroup(0)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

func (r *Runtime) configureTelegram(ctx context.Context) error {
	token, err := r.store.Setting(ctx, "bot_token", "")
	if err != nil {
		return err
	}
	site, err := r.store.Setting(ctx, "site_url", "")
	if err != nil {
		return err
	}
	transport := r.botAPI.mode()
	webhookURL := r.webhookURL(site, transport)
	// One connection makes Telegram deliver updates in order. With parallel
	// delivery a later update of a group could start first and the earlier
	// one is then refused as late (see claimGroupOrder).
	if err := r.tg.Call(ctx, "setWebhook", map[string]any{
		"url":                  webhookURL,
		"secret_token":         r.cfg.WebhookSecret,
		"drop_pending_updates": false,
		"max_connections":      webhookMaxConnections,
		"allowed_updates":      []string{"message", "edited_message", "channel_post", "callback_query", "chat_join_request", "chat_member", "my_chat_member"},
	}, nil); err != nil {
		return err
	}
	commands := []map[string]string{
		{"command": "mute", "description": "禁言回复的用户"}, {"command": "warn", "description": "警告回复的用户"},
		{"command": "ban", "description": "封禁回复的用户"}, {"command": "dban", "description": "封禁回复的用户并删除该消息，加数字或 all 可删除其历史消息"},
		{"command": "kick", "description": "踢出回复的用户"}, {"command": "unmute", "description": "解除用户禁言"},
		{"command": "unban", "description": "解除用户封禁"}, {"command": "unwarn", "description": "解除用户最近一次警告"},
		{"command": "report", "description": "举报回复的消息"},
	}
	if err := r.tg.Call(ctx, "setMyCommands", map[string]any{"commands": commands, "scope": map[string]string{"type": "all_chat_administrators"}}, nil); err != nil {
		return err
	}
	if err := r.tg.Call(ctx, "setMyCommands", map[string]any{"commands": []map[string]string{{"command": "report", "description": "举报回复的消息"}}, "scope": map[string]string{"type": "all_group_chats"}}, nil); err != nil {
		return err
	}
	if err := r.tg.Call(ctx, "setMyCommands", map[string]any{"commands": []map[string]string{{"command": "penalties", "description": "查询处罚记录"}, {"command": "appeal", "description": "提交处罚申诉"}}, "scope": map[string]string{"type": "all_private_chats"}}, nil); err != nil {
		return err
	}
	if err := r.tg.Call(ctx, "deleteMyCommands", map[string]any{"scope": map[string]string{"type": "default"}}, nil); err != nil {
		return err
	}
	r.configMu.Lock()
	r.configuredToken = token
	r.configuredSite = site
	r.configuredTransport = transport
	r.configMu.Unlock()
	// A new token can belong to a different Bot; resolve the username again.
	r.forgetBotIdentity()
	return nil
}

const webhookMaxConnections = 1

// webhookURL is where Telegram delivers updates: the public site through
// the cloud server, or the bot's own listener through the local server.
func (r *Runtime) webhookURL(site, transport string) string {
	if transport == store.TransportLocal {
		return r.localWebhookURL()
	}
	return strings.TrimRight(site, "/") + r.cfg.WebhookPath
}

// forgetTelegramConfig makes the config loop set the webhook again, after a
// switch of Bot API server.
func (r *Runtime) forgetTelegramConfig() {
	r.configMu.Lock()
	r.configuredToken = ""
	r.configMu.Unlock()
}

func (r *Runtime) runTasks(ctx context.Context) {
	var workers sync.WaitGroup
	start := func(task func(context.Context)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			task(ctx)
		}()
	}
	start(r.messageDeleteLoop)
	start(func(ctx context.Context) { r.runInterval(ctx, 5*time.Second, "notifications", r.processNotifications) })
	start(r.verificationExpiryLoop)
	start(r.scheduledRestrictionsLoop)
	start(r.adminSyncLoop)
	start(r.telegramConfigLoop)
	start(func(ctx context.Context) { r.runInterval(ctx, 10*time.Minute, "retention", r.retentionMaintenance) })
	start(func(ctx context.Context) {
		r.runInterval(ctx, 10*time.Minute, "task_backlog", r.taskBacklogMaintenance)
	})
	start(func(ctx context.Context) { r.runInterval(ctx, time.Minute, "webhook", r.checkWebhook) })
	start(func(ctx context.Context) { r.runInterval(ctx, aiProbeInterval, "ai_probe", r.probeAIModels) })
	start(func(ctx context.Context) { r.runInterval(ctx, 10*time.Minute, "chat_types", r.resolveChatTypes) })
	start(func(ctx context.Context) { r.runInterval(ctx, 10*time.Second, "local_bot_api", r.botAPI.reconcile) })
	start(func(ctx context.Context) { r.runInterval(ctx, 3*time.Second, "dban_history", r.processDBanHistory) })
	start(func(ctx context.Context) {
		r.runInterval(ctx, time.Minute, "deleted_account_cleanup", func(ctx context.Context) error {
			if r.mtproto == nil {
				return nil
			}
			return r.mtproto.RunDue(ctx, r.store, deletedCleanupRemover{r})
		})
	})
	start(func(ctx context.Context) { r.runInterval(ctx, 5*time.Second, "warning_recovery", r.recoverWarnings) })
	start(func(ctx context.Context) {
		r.runInterval(ctx, 5*time.Second, "review_decisions", r.processReviewDecisions)
	})
	for i := 0; i < contentWorkerCount(); i++ {
		index := i
		start(func(ctx context.Context) { r.contentWorker(ctx, index) })
	}
	start(func(ctx context.Context) {
		r.runInterval(ctx, 5*time.Second, "guard_leave", func(ctx context.Context) error {
			items, err := r.queryMaps(ctx, "SELECT chat_id FROM group_join_requests WHERE leave_status='pending' AND (leave_retry_at IS NULL OR leave_retry_at<=UTC_TIMESTAMP()) ORDER BY updated_at LIMIT 25")
			if err != nil {
				return err
			}
			for _, item := range items {
				if err := groupguard.RecoverLeave(ctx, r.db, r.tg, telegram.Int64(item["chat_id"])); err != nil {
					slog.Warn("group leave recovery failed", "chat_id", item["chat_id"], "error", err)
				}
			}
			return nil
		})
	})
	workers.Wait()
}

func (r *Runtime) messageDeleteLoop(ctx context.Context) {
	r.runInterval(ctx, 5*time.Second, "message_delete", r.processMessageDeletes)
}

func (r *Runtime) verificationExpiryLoop(ctx context.Context) {
	r.runInterval(ctx, 5*time.Second, "verification_expiry", r.processExpiredTokens)
}

func (r *Runtime) scheduledRestrictionsLoop(ctx context.Context) {
	r.runInterval(ctx, 30*time.Second, "scheduled_restrictions", r.processScheduledRestrictions)
}

func (r *Runtime) adminSyncLoop(ctx context.Context) {
	r.runInterval(ctx, 10*time.Minute, "admin_sync", r.syncAdministrators)
}

func (r *Runtime) telegramConfigLoop(ctx context.Context) {
	r.runInterval(ctx, 10*time.Second, "telegram_config", func(ctx context.Context) error {
		token, err := r.store.Setting(ctx, "bot_token", "")
		if err != nil {
			return err
		}
		site, err := r.store.Setting(ctx, "site_url", "")
		if err != nil {
			return err
		}
		r.configMu.Lock()
		unchanged := token == r.configuredToken && site == r.configuredSite && r.botAPI.mode() == r.configuredTransport
		r.configMu.Unlock()
		if unchanged || strings.TrimSpace(token) == "" || strings.TrimSpace(site) == "" {
			return nil
		}
		return r.configureTelegram(ctx)
	})
}

func (r *Runtime) runInterval(ctx context.Context, interval time.Duration, taskName string, fn func(context.Context) error) {
	var lastBeat time.Time
	for {
		err := runTaskSafely(ctx, fn)
		if err != nil {
			slog.Warn("Go Bot background task failed", "task", taskName, "error", err)
		}
		var detail any
		if err != nil {
			detail = truncate(err.Error(), 2000)
		}
		if err != nil || time.Since(lastBeat) > 30*time.Second {
			_, saveErr := r.db.ExecContext(ctx, "INSERT INTO task_heartbeats (task_name,heartbeat_at,success_at,last_error,failures) VALUES (?,UTC_TIMESTAMP(),IF(? IS NULL,UTC_TIMESTAMP(),NULL),?,?) ON DUPLICATE KEY UPDATE heartbeat_at=UTC_TIMESTAMP(),success_at=IF(VALUES(last_error) IS NULL,UTC_TIMESTAMP(),success_at),last_error=VALUES(last_error),failures=failures+VALUES(failures)", taskName, detail, detail, boolInt(err != nil))
			if saveErr != nil && ctx.Err() == nil {
				slog.Warn("task heartbeat failed", "task", taskName, "error", saveErr)
			}
			if saveErr == nil {
				lastBeat = time.Now()
			}
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func runTaskSafely(ctx context.Context, fn func(context.Context) error) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("background task panic: %v", value)
		}
	}()
	return fn(ctx)
}

func envInt(key string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}
func envDuration(key string, fallback time.Duration) time.Duration {
	value, err := time.ParseDuration(strings.TrimSpace(os.Getenv(key)))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}
func truthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func Main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		slog.Error("open database", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		slog.Error("run migrations", "error", err)
		os.Exit(1)
	}
	if err := database.Bootstrap(ctx, db, cfg); err != nil {
		slog.Error("bootstrap database", "error", err)
		os.Exit(1)
	}
	runtime := NewRuntime(cfg, db, store.New(db, cfg.CacheTTL))
	if err := runtime.Run(ctx); err != nil {
		slog.Error("run Bot", "error", err)
		os.Exit(1)
	}
}
