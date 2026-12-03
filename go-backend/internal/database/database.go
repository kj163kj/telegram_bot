package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	mysql "github.com/go-sql-driver/mysql"

	"telegram-verify/go-backend/internal/config"
)

var ErrLockUnavailable = errors.New("database lock unavailable")

type DB struct {
	*sql.DB
	SlowQuery   time.Duration
	lockMu      sync.Mutex
	lockConn    *sql.Conn
	locks       map[string]bool
	lockFailure error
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
	deadline := time.Now().Add(wait)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		db.lockMu.Lock()
		if db.lockFailure != nil {
			err := db.lockFailure
			db.lockMu.Unlock()
			return nil, err
		}
		if !db.locks[name] {
			// MySQL 8 supports multiple named locks on one session. Serialize
			// nonblocking lock calls; local contenders never reserve SQL conns.
			if db.lockConn == nil {
				conn, err := db.Conn(ctx)
				if err != nil {
					db.lockMu.Unlock()
					return nil, err
				}
				db.lockConn = conn
			}
			var acquired sql.NullInt64
			// Cancelling an HTTP request must not close the shared lock session
			// (and implicitly release every other operation's named lock).
			lockCtx, cancelLock := context.WithTimeout(context.Background(), 3*time.Second)
			err := db.lockConn.QueryRowContext(lockCtx, "SELECT GET_LOCK(?,0)", name).Scan(&acquired)
			cancelLock()
			if err != nil || !acquired.Valid {
				if err == nil {
					err = errors.New("GET_LOCK returned NULL")
				}
				db.lockFailure = fmt.Errorf("lock session unavailable; restart service: %w", err)
				failure := db.lockFailure
				db.lockMu.Unlock()
				return nil, failure
			}
			if acquired.Int64 == 1 {
				if db.locks == nil {
					db.locks = map[string]bool{}
				}
				db.locks[name] = true
				db.lockMu.Unlock()
				if err := ctx.Err(); err != nil {
					db.releaseLock(name)
					return nil, err
				}
				var once sync.Once
				return func() { once.Do(func() { db.releaseLock(name) }) }, nil
			}
			if len(db.locks) == 0 {
				_ = db.lockConn.Close()
				db.lockConn = nil
			}
		}
		db.lockMu.Unlock()
		if wait <= 0 || !time.Now().Before(deadline) {
			return nil, ErrLockUnavailable
		}
		delay := min(25*time.Millisecond, time.Until(deadline))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func (db *DB) LockHealth() error {
	db.lockMu.Lock()
	defer db.lockMu.Unlock()
	return db.lockFailure
}

// WatchLockHealth reports, once, that the lock session failed. A failed
// session never recovers in-process (named locks it held may have been
// released by MySQL), so services exit on it and let Docker restart them.
func (db *DB) WatchLockHealth(ctx context.Context, interval time.Duration) <-chan error {
	failed := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := db.probeLockSession(); err != nil {
					failed <- err
					return
				}
			}
		}
	}()
	return failed
}

// probeLockSession checks an open lock session directly, so a session that
// died while idle (MySQL restarted, connection killed) is noticed without
// waiting for the next lock operation to fail on it.
func (db *DB) probeLockSession() error {
	db.lockMu.Lock()
	defer db.lockMu.Unlock()
	if db.lockFailure != nil || db.lockConn == nil {
		return db.lockFailure
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var one int
	if err := db.lockConn.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
		db.lockFailure = fmt.Errorf("lock session lost; restart service: %w", err)
		_ = db.lockConn.Raw(func(any) error { return driver.ErrBadConn })
	}
	return db.lockFailure
}

func (db *DB) releaseLock(name string) {
	db.lockMu.Lock()
	defer db.lockMu.Unlock()
	if db.lockConn == nil {
		delete(db.locks, name)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var released sql.NullInt64
	err := db.lockConn.QueryRowContext(ctx, "SELECT RELEASE_LOCK(?)", name).Scan(&released)
	if err != nil || !released.Valid || released.Int64 != 1 {
		db.lockFailure = fmt.Errorf("lock session lost; restart service: %v", err)
		// Discard this SQL session instead of returning possibly held locks to
		// the query pool. Future lock acquisitions fail closed until restart.
		_ = db.lockConn.Raw(func(any) error { return driver.ErrBadConn })
	}
	delete(db.locks, name)
	if len(db.locks) == 0 {
		_ = db.lockConn.Close()
		db.lockConn = nil
	}
}

func (db *DB) Close() error {
	db.lockMu.Lock()
	if db.lockConn != nil {
		_ = db.lockConn.Raw(func(any) error { return driver.ErrBadConn })
		_ = db.lockConn.Close()
		db.lockConn = nil
	}
	db.lockMu.Unlock()
	return db.DB.Close()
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
