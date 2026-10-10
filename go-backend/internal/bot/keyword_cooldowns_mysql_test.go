package bot

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

func TestMySQLReplyCooldownAllowsSameEventRecovery(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	cfg := config.Load()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(cfg, db, store.New(db, time.Second))
	message := &Message{Chat: Chat{ID: -970501}, From: &User{ID: time.Now().UnixNano()}}
	event := actions.WithEvent(ctx, db, fmt.Sprint(message.From.ID))
	for i := 0; i < 2; i++ {
		allowed, release, err := runtime.claimReplyCooldown(event, message, 1, 60)
		if err != nil || !allowed {
			t.Fatalf("recovery=%v err=%v", allowed, err)
		}
		release()
	}
	other := actions.WithEvent(ctx, db, "other")
	allowed, release, err := runtime.claimReplyCooldown(other, message, 1, 60)
	defer release()
	if err != nil || allowed {
		t.Fatalf("other=%v err=%v", allowed, err)
	}
}
