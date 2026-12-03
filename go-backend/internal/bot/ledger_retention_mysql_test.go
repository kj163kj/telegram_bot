package bot

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

// Old successful verification steps are kept while their token or completion
// is unfinished and removed otherwise; the guards use primary-key lookups.
func TestMySQLLedgerRetentionVerificationGuards(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("r%x", time.Now().UnixNano())
	token := func(name string) string { return prefix + name }
	events := map[string]bool{ // event key -> kept
		"verify:" + token("quiz"):                 true,  // unused quiz token
		"verify:" + token("comp") + ":completion": true,  // unfinished completion
		"verify:" + token("comp"):                 true,  // same completion, base key
		"verify:" + token("done") + ":completion": false, // finished completion
		"verify:" + token("gone"):                 false, // nothing depends on it
		"verify:" + token("quiz") + ":completion": false, // quiz guard covers the base key only
	}
	t.Cleanup(func() {
		bg := context.Background()
		for key := range events {
			db.ExecContext(bg, "DELETE FROM action_ledger WHERE event_key=?", key)
		}
		db.ExecContext(bg, "DELETE FROM quiz_tokens WHERE token=?", token("quiz"))
		db.ExecContext(bg, "DELETE FROM verification_completions WHERE token IN (?,?)", token("comp"), token("done"))
	})
	if _, err := db.ExecContext(ctx, "INSERT INTO quiz_tokens (token,user_id,chat_id,tg_user_chat_id,group_message_id,expires_at,used) VALUES (?,1,-970801,1,1,UTC_TIMESTAMP()+INTERVAL 5 MINUTE,0)", token("quiz")); err != nil {
		t.Fatal(err)
	}
	for name, status := range map[string]string{"comp": "pending", "done": "done"} {
		if _, err := db.ExecContext(ctx, "INSERT INTO verification_completions (token,payload_json,status) VALUES (?,'{}',?)", token(name), status); err != nil {
			t.Fatal(err)
		}
	}
	for key := range events {
		if _, err := db.ExecContext(ctx, "INSERT INTO action_ledger (event_key,step_key,method,status,updated_at) VALUES (?,'retention-step','sendMessage','succeeded',UTC_TIMESTAMP()-INTERVAL 100 DAY)", key); err != nil {
			t.Fatal(err)
		}
	}
	runtime := NewRuntime(cfg, db, store.New(db, time.Second))
	if err := runtime.retentionMaintenance(ctx); err != nil {
		t.Fatal(err)
	}
	for key, kept := range events {
		var n int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM action_ledger WHERE event_key=?", key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if (n == 1) != kept {
			t.Errorf("%s: present=%v, want kept=%v", key, n == 1, kept)
		}
	}
}
