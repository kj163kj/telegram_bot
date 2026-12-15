package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/cache"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/mtproto"
	"telegram-verify/go-backend/internal/store"
	"telegram-verify/go-backend/internal/telegram"
	webutil "telegram-verify/go-backend/internal/web"
)

type Server struct {
	cfg           config.Config
	store         *store.Store
	auth          *auth.Service
	telegram      *telegram.Client
	web           *webutil.Middleware
	http          *http.Client
	captchaSeen   *cache.TTL[string, bool]
	captchaChecks atomic.Uint64
	loginMu       sync.Mutex
	loginAttempts map[string]loginWindow

	quizMu           sync.Mutex
	quizIPAttempts   map[string]quizIPWindow
	quizUserAttempts map[string]loginWindow

	// validateAppCredentials checks an api_id and api_hash with Telegram;
	// tests replace it.
	validateAppCredentials func(ctx context.Context, apiID int, apiHash string) error
	// mtproto is the shared Telegram user account; nil
	// without JWT_SECRET, which keys its encryption.
	mtproto            *mtproto.Service
	setDiscussionGroup func(context.Context, int64, int64, bool) error
}

func New(cfg config.Config, data *store.Store) *Server {
	authService := auth.New(cfg.JWTSecret, data)
	server := &Server{
		cfg:      cfg,
		store:    data,
		auth:     authService,
		telegram: telegram.NewClientWithProxy(cfg.TelegramAPIBaseURL, data, cfg.HTTPTimeout, data),
		web:      &webutil.Middleware{Origin: cfg.FrontendOrigin},
		http: &http.Client{
			Timeout: cfg.HTTPTimeout,
			Transport: &http.Transport{
				MaxIdleConns:        256,
				MaxIdleConnsPerHost: 128,
				IdleConnTimeout:     90 * time.Second,
				ForceAttemptHTTP2:   true,
			},
		},
		captchaSeen: cache.NewTTL[string, bool](24 * time.Hour),
	}
	if data != nil {
		if service, err := mtproto.New(data.DB(), cfg.JWTSecret, server.proxySetting); err == nil {
			server.mtproto = service
			server.setDiscussionGroup = service.SetDiscussion
		}
		// While the bot uses its local Bot API server, the API sends its
		// requests there too: the cloud server has logged the bot out.
		server.telegram.UseEndpoints(localBotAPIEndpoint{store: data, url: cfg.TelegramLocalAPIURL})
	}
	server.validateAppCredentials = func(ctx context.Context, apiID int, apiHash string) error {
		if server.mtproto == nil {
			return errors.New("Telegram MTProto client unavailable")
		}
		return server.mtproto.ValidateAppCredentials(ctx, apiID, apiHash)
	}
	return server
}

// localBotAPIEndpoint routes the API's Bot API requests like the bot's.
type localBotAPIEndpoint struct {
	store *store.Store
	url   string
}

func (e localBotAPIEndpoint) TelegramEndpoint(ctx context.Context) (string, error) {
	transport, err := e.store.TelegramTransport(ctx)
	if err != nil || transport != store.TransportLocal {
		return "", err
	}
	return e.url, nil
}

func (s *Server) Handler() http.Handler {
	return s.web.Handler(s.routes())
}

func (s *Server) routes() chi.Router {
	router := chi.NewRouter()
	router.Get("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		webutil.JSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	router.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		webutil.JSON(w, http.StatusOK, map[string]any{"ok": true, "service": "go-api"})
	})
	router.Get("/metrics", s.web.Metrics)
	router.Get("/health/ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if s.store.DB().PingContext(ctx) != nil {
			webutil.JSON(w, 503, map[string]any{"ok": false, "database": "unavailable"})
			return
		}
		if s.store.DB().LockHealth() != nil {
			webutil.JSON(w, 503, map[string]any{"ok": false, "database": "ready", "locks": "unavailable"})
			return
		}
		webutil.JSON(w, 200, map[string]any{"ok": true, "database": "ready"})
	})
	if s.cfg.EnablePprof {
		router.HandleFunc("/debug/pprof/", pprof.Index)
		router.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		router.HandleFunc("/debug/pprof/profile", pprof.Profile)
		router.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		router.HandleFunc("/debug/pprof/trace", pprof.Trace)
	}
	uploads := http.FileServer(filesOnly{http.Dir(s.cfg.UploadDir)})
	router.Handle("/uploads/*", http.StripPrefix("/uploads/", uploads))
	router.Handle("/api/uploads/*", http.StripPrefix("/api/uploads/", uploads))

	router.Route("/api/quiz", s.quizRoutes)
	router.Route("/api/admin", func(admin chi.Router) {
		admin.Post("/login", s.login)
		admin.Post("/telegram-login", s.telegramLogin)
		admin.Post("/passkey-login/options", s.passkeyLoginOptions)
		admin.Post("/passkey-login/verify", s.passkeyLoginVerify)
		admin.Group(func(protected chi.Router) {
			protected.Use(s.auth.Middleware)
			protected.Use(s.botCacheInvalidationMiddleware)
			s.protectedAdminRoutes(protected)
		})
	})
	return router
}

// filesOnly serves uploaded files but never lists a directory's contents.
type filesOnly struct{ http.FileSystem }

func (fs filesOnly) Open(name string) (http.File, error) {
	file, err := fs.FileSystem.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		_ = file.Close()
		return nil, os.ErrNotExist
	}
	return file, nil
}

type responseStatus struct {
	http.ResponseWriter
	status int
}

func (w *responseStatus) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (s *Server) botCacheInvalidationMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wrapped := &responseStatus{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(wrapped, r)
		if r.Method == http.MethodGet || r.Method == http.MethodHead || wrapped.status < 200 || wrapped.status >= 300 || strings.HasSuffix(r.URL.Path, "/internal/cache/invalidate") {
			return
		}
		go s.notifyBotCache()
	})
}

func (s *Server) notifyBotCache() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]any{"chat_id": 0})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.BotInternalURL+"/internal/cache/invalidate", bytes.NewReader(body))
	if err != nil {
		return
	}
	request.Header.Set("Authorization", "Bearer "+s.cfg.InternalToken)
	request.Header.Set("Content-Type", "application/json")
	response, err := s.http.Do(request)
	if err != nil {
		slog.Debug("Bot cache invalidation deferred to TTL", "error", err)
		return
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		slog.Warn("Bot cache invalidation rejected", "status", response.StatusCode)
	}
}

func (s *Server) protectedAdminRoutes(router chi.Router) {
	router.Get("/setup-status", s.setupStatus)
	router.Post("/initial-setup", s.initialSetup)
	router.Get("/me", s.me)
	router.Post("/logout", s.logout)
	router.Post("/reauthenticate", s.reauthenticate)
	router.Post("/change-password", s.changePassword)
	router.Post("/change-username", s.changeUsername)
	router.Post("/complete-first-login", s.completeFirstLogin)
	router.Get("/passkeys", s.listPasskeys)
	router.Post("/passkeys/register/options", s.passkeyRegistrationOptions)
	router.Post("/passkeys/register/verify", s.passkeyRegistrationVerify)
	router.Delete("/passkeys/{passkeyID}", s.deletePasskey)
	router.Get("/settings", s.getSettings)
	router.Get("/telegram-transport", s.telegramTransport)
	router.Put("/settings", s.saveSettings)
	router.Get("/groups", s.listGroups)
	router.Post("/groups/settings/preview", s.previewBulkSettings)
	router.Post("/groups/settings/apply", s.applyBulkSettings)
	router.Get("/groups/{chatID}/settings", s.getGroupSettings)
	router.Put("/groups/{chatID}/settings", s.saveGroupSettings)
	router.Get("/groups/{chatID}/discussion", s.getDiscussion)
	router.Post("/groups/{chatID}/discussion", s.setDiscussion)
	router.Patch("/groups/{chatID}/status", s.setGroupStatus)
	router.Post("/groups/{chatID}/leave", s.leaveGroup)
	router.Get("/groups/{chatID}/deleted-cleanup", s.deletedCleanupOverview)
	router.Post("/groups/{chatID}/deleted-cleanup/run", s.runDeletedCleanup)
	router.Get("/mtproto", s.mtprotoAccount)
	router.Post("/mtproto/code", s.mtprotoSendCode)
	router.Post("/mtproto/sign-in", s.mtprotoSignIn)
	router.Post("/mtproto/password", s.mtprotoPassword)
	router.Post("/mtproto/logout", s.mtprotoLogout)
	s.registerQuestionRoutes(router)
	s.registerRuleRoutes(router)
	s.reviewRoutes(router)
	s.taskRoutes(router)
	s.registerManagementRoutes(router)
	router.Get("/logs", s.logs)
	router.Get("/stats", s.stats)
	router.Get("/pending", s.pending)
	router.Post("/approve/{userID}", s.approve)
	router.Post("/decline/{userID}", s.decline)
	router.Get("/group-guard", s.groupGuardOverview)
	router.Put("/group-guard/mode", s.saveGroupGuardMode)
	router.Post("/group-guard/requests/{requestID}/approve", s.approveGroupGuardRequest)
	router.Post("/group-guard/requests/{requestID}/deny", s.denyGroupGuardRequest)
	router.Post("/uploads/appearance", s.uploadAppearance)
	router.Post("/internal/cache/invalidate", s.invalidateCache)
}

func (s *Server) Run(ctx context.Context) error {
	server := &http.Server{
		Addr:              s.cfg.APIListenAddr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	// A lost lock session never recovers in-process and every locked
	// operation (quiz answers, account changes) would fail: exit and let the
	// container restart.
	lockLost := s.store.DB().WatchLockHealth(runCtx, lockHealthInterval)
	go func() {
		select {
		case failure := <-lockLost:
			slog.Error("database lock session lost; stopping so the service restarts", "error", failure)
			cancelRun()
		case <-runCtx.Done():
		}
	}()
	go func() {
		<-runCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	slog.Info("Go API listening", "address", s.cfg.APIListenAddr)
	err := server.ListenAndServe()
	if failure := s.store.DB().LockHealth(); failure != nil {
		return fmt.Errorf("database lock session lost: %w", failure)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// lockHealthInterval is how often the running API checks its lock session.
var lockHealthInterval = 5 * time.Second

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := webutil.DecodeJSON(r, target); err != nil {
		var apiErr webutil.Error
		if errors.As(err, &apiErr) {
			webutil.Detail(w, apiErr.Status, apiErr.Detail)
		} else {
			webutil.Detail(w, http.StatusUnprocessableEntity, "Invalid request body")
		}
		return false
	}
	return true
}

func currentAdmin(r *http.Request) auth.Admin {
	admin, _ := auth.AdminFromContext(r.Context())
	return admin
}

func requireSuper(w http.ResponseWriter, r *http.Request) bool {
	if currentAdmin(r).Role != "super_admin" {
		webutil.Detail(w, http.StatusForbidden, "Super administrator access required")
		return false
	}
	return true
}

func (s *Server) requireChat(w http.ResponseWriter, r *http.Request, chatID int64) bool {
	admin := currentAdmin(r)
	allowed, err := s.chatAuthorization(r.Context(), admin, chatID)
	if err != nil {
		writeAPIError(w, err)
		return false
	}
	if !allowed {
		webutil.Detail(w, http.StatusForbidden, "Group access denied")
		return false
	}
	return true
}

func pathInt64(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	value, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	if err != nil {
		webutil.Detail(w, http.StatusUnprocessableEntity, "Invalid path parameter")
		return 0, false
	}
	return value, true
}

func queryInt64(r *http.Request, name string, fallback int64) int64 {
	value, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	if err != nil {
		return fallback
	}
	return value
}

func internalError(w http.ResponseWriter, err error) {
	slog.Error("api request failed", "error", err)
	webutil.Detail(w, http.StatusInternalServerError, "Internal server error")
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func truthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func ensureUploadDir(path string) error {
	return os.MkdirAll(filepath.Clean(path), 0o755)
}
