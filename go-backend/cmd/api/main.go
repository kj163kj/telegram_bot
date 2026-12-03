package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	apihttp "telegram-verify/go-backend/internal/api"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg := config.Load()
	if err := cfg.ValidateJWTSecret(); err != nil {
		slog.Error("invalid configuration", "error", err)
		os.Exit(1)
	}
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

	data := store.New(db, cfg.CacheTTL)
	if err := apihttp.New(cfg, data).Run(ctx); err != nil {
		slog.Error("run API", "error", err)
		os.Exit(1)
	}
}
