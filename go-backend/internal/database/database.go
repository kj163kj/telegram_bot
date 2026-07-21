package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	mysql "github.com/go-sql-driver/mysql"

	"telegram-verify/go-backend/internal/config"
)

var ErrLockUnavailable = errors.New("database lock unavailable")

type DB struct {
	*sql.DB
	SlowQuery time.Duration
}

func Open(ctx context.Context, cfg config.Config) (*DB, error) {
	dsn := mysql.NewConfig()
	dsn.User = cfg.MySQLUser
	dsn.Passwd = cfg.MySQLPassword
	dsn.Net = "tcp"
	dsn.Addr = fmt.Sprintf("%s:%d", cfg.MySQLHost, cfg.MySQLPort)
	dsn.DBName = cfg.MySQLDatabase
	dsn.Collation = "utf8mb4_unicode_ci"
	dsn.ParseTime = true
	dsn.Loc = time.UTC
	dsn.Timeout = 5 * time.Second
	dsn.ReadTimeout = 10 * time.Second
	dsn.WriteTimeout = 10 * time.Second
	dsn.Params = map[string]string{
		"charset":   cfg.MySQLCharset,
		"time_zone": "'+00:00'",
	}

	raw, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		return nil, err
	}
	raw.SetMaxOpenConns(cfg.MySQLMaxOpenConns)
	raw.SetMaxIdleConns(cfg.MySQLMaxIdleConns)
	raw.SetConnMaxLifetime(cfg.MySQLConnMaxLifetime)
	raw.SetConnMaxIdleTime(cfg.MySQLConnMaxIdleTime)

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := raw.PingContext(pingCtx); err != nil {
		raw.Close()
		return nil, err
	}
	return &DB{DB: raw, SlowQuery: 200 * time.Millisecond}, nil
}

func (db *DB) InTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (db *DB) AcquireLock(ctx context.Context, name string, wait time.Duration) (func(), error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	waitSeconds := int64(wait / time.Second)
	var acquired int
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", name, waitSeconds).Scan(&acquired); err != nil || acquired != 1 {
		_ = conn.Close()
		if err != nil {
			return nil, err
		}
		return nil, ErrLockUnavailable
	}
	release := func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(releaseCtx, "SELECT RELEASE_LOCK(?)", name)
		_ = conn.Close()
	}
	return release, nil
}

func ScopedLockName(namespace, key string) string {
	digest := sha256.Sum256([]byte(key))
	return namespace + "_" + hex.EncodeToString(digest[:])[:52]
}

func (db *DB) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	started := time.Now()
	result, err := db.ExecContext(ctx, query, args...)
	db.logSlow("exec", started, query, err)
	return result, err
}

func (db *DB) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	started := time.Now()
	rows, err := db.QueryContext(ctx, query, args...)
	db.logSlow("query", started, query, err)
	return rows, err
}

func (db *DB) logSlow(operation string, started time.Time, query string, err error) {
	duration := time.Since(started)
	if duration < db.SlowQuery && err == nil {
		return
	}
	slog.Warn("database operation", "operation", operation, "duration", duration, "error", err, "query", query)
}
