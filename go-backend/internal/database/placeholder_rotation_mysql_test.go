package database

import (
	"testing"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/config"
)

// Accounts still carrying the old published placeholder are given a random
// password once at startup; other accounts are untouched.
func TestMySQLPlaceholderPasswordsRotatedOnce(t *testing.T) {
	db, ctx := bootstrapTestDB(t)
	placeholder, err := auth.HashPassword(telegramPlaceholderPassword)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := auth.HashPassword("owner-strong-password-1234")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		name, hash, role string
		completed        int
	}{
		{"owner", owner, "super_admin", 1},
		{"tg_1001", placeholder, "group_admin", 0},
		{"promoted", placeholder, "super_admin", 1},
	} {
		if _, err := db.ExecContext(ctx, "INSERT INTO admins (username,password_hash,role,active,first_login_completed) VALUES (?,?,?,1,?)", row.name, row.hash, row.role, row.completed); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Load()
	if err := Bootstrap(ctx, db, cfg); err != nil {
		t.Fatal(err)
	}
	hashes := map[string]string{}
	rows, err := db.QueryContext(ctx, "SELECT username,password_hash FROM admins")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name, hash string
		if err := rows.Scan(&name, &hash); err != nil {
			t.Fatal(err)
		}
		hashes[name] = hash
	}
	rows.Close()
	if hashes["owner"] != owner {
		t.Fatal("an account with its own password was changed")
	}
	for _, name := range []string{"tg_1001", "promoted"} {
		if hashes[name] == placeholder || auth.VerifyPassword(telegramPlaceholderPassword, hashes[name]) {
			t.Fatalf("%s still accepts the published placeholder", name)
		}
	}
	var logged int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_logs WHERE event_type='placeholder_password_rotated'").Scan(&logged); err != nil || logged != 2 {
		t.Fatalf("rotation audit rows=%d err=%v, want 2", logged, err)
	}

	// The marker makes later startups skip the check.
	if _, err := db.ExecContext(ctx, "UPDATE admins SET password_hash=? WHERE username='tg_1001'", placeholder); err != nil {
		t.Fatal(err)
	}
	if err := Bootstrap(ctx, db, cfg); err != nil {
		t.Fatal(err)
	}
	var again string
	if err := db.QueryRowContext(ctx, "SELECT password_hash FROM admins WHERE username='tg_1001'").Scan(&again); err != nil || again != placeholder {
		t.Fatalf("a completed rotation ran again: err=%v", err)
	}
}
