package migrate

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	mysql "github.com/go-sql-driver/mysql"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type migration struct {
	version int64
	name    string
	sql     string
}

type migrationRunner interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func Run(ctx context.Context, db *sql.DB) error {
	lockCtx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	lockConn, err := db.Conn(lockCtx)
	if err != nil {
		return fmt.Errorf("open migration lock connection: %w", err)
	}
	defer lockConn.Close()
	var acquired int
	if err := lockConn.QueryRowContext(lockCtx, "SELECT GET_LOCK('nmverify_schema_migrations', 60)").Scan(&acquired); err != nil || acquired != 1 {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	defer lockConn.ExecContext(context.Background(), "SELECT RELEASE_LOCK('nmverify_schema_migrations')")

	if _, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version BIGINT PRIMARY KEY,
    name VARCHAR(255) NOT NULL,
    applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	migrations, err := load()
	if err != nil {
		return err
	}
	return applyPending(ctx, db, migrations)
}

func applyPending(ctx context.Context, db migrationRunner, migrations []migration) error {
	for _, item := range migrations {
		var exists int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations WHERE version = ?", item.version).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		if err := apply(ctx, db, item); err != nil {
			return fmt.Errorf("migration %s: %w", item.name, err)
		}
	}
	return nil
}

func load() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	items := make([]migration, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			return nil, fmt.Errorf("invalid migration filename %q", entry.Name())
		}
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid migration version %q: %w", prefix, err)
		}
		body, err := migrationFiles.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return nil, err
		}
		items = append(items, migration{version: version, name: entry.Name(), sql: string(body)})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].version < items[j].version })
	return items, nil
}

func apply(ctx context.Context, db migrationRunner, item migration) error {
	for _, statement := range splitStatements(item.sql) {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			if !ignorableDDLConflict(err) {
				return err
			}
		}
	}
	_, err := db.ExecContext(
		ctx,
		"INSERT INTO schema_migrations (version, name) VALUES (?, ?)",
		item.version,
		item.name,
	)
	return err
}

func ignorableDDLConflict(err error) bool {
	var mysqlErr *mysql.MySQLError
	if !errors.As(err, &mysqlErr) {
		return false
	}
	return mysqlErr.Number == 1050 || mysqlErr.Number == 1060 || mysqlErr.Number == 1061
}

func splitStatements(script string) []string {
	statements := make([]string, 0, 32)
	var current strings.Builder
	inSingle := false
	inDouble := false
	escaped := false
	for _, char := range script {
		if escaped {
			current.WriteRune(char)
			escaped = false
			continue
		}
		if char == '\\' && (inSingle || inDouble) {
			current.WriteRune(char)
			escaped = true
			continue
		}
		if char == '\'' && !inDouble {
			inSingle = !inSingle
		}
		if char == '"' && !inSingle {
			inDouble = !inDouble
		}
		if char == ';' && !inSingle && !inDouble {
			if value := strings.TrimSpace(current.String()); value != "" {
				statements = append(statements, value)
			}
			current.Reset()
			continue
		}
		current.WriteRune(char)
	}
	if value := strings.TrimSpace(current.String()); value != "" {
		statements = append(statements, value)
	}
	return statements
}
