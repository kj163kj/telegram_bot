package store

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/configuration"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
)

func TestMySQLVersionedConfiguration(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, config.Load())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	s := New(db, time.Second)
	chatID := int64(-950991)
	defer db.ExecContext(ctx, "DELETE FROM group_settings WHERE chat_id=?", chatID)
	if _, err := s.UpdateGroupSettingsAtVersion(ctx, chatID, map[string]string{"quiz_count": "10", "required_correct_count": "9"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	original, err := s.Setting(ctx, "notice_content", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.UpdateSettings(ctx, map[string]string{"notice_content": original})
	values, _, v, err := s.VersionedSettings(ctx, &chatID)
	if err != nil {
		t.Fatal(err)
	}
	var successes, conflicts atomic.Int32
	var wg sync.WaitGroup
	for _, text := range []string{"first", "second"} {
		wg.Add(1)
		go func(value string) {
			defer wg.Done()
			_, err := s.UpdateGroupSettingsAtVersion(ctx, chatID, map[string]string{"notice_content": value}, nil, &v)
			if err == nil {
				successes.Add(1)
			} else if errors.Is(err, configuration.ErrConflict) {
				conflicts.Add(1)
			} else {
				t.Error(err)
			}
		}(text)
	}
	wg.Wait()
	if successes.Load() != 1 || conflicts.Load() != 1 {
		t.Fatalf("successes=%d conflicts=%d", successes.Load(), conflicts.Load())
	}
	_, _, v, err = s.VersionedSettings(ctx, &chatID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSettings(ctx, map[string]string{"notice_content": "new default"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateGroupSettingsAtVersion(ctx, chatID, nil, []string{"notice_content"}, &v); !errors.Is(err, configuration.ErrConflict) {
		t.Fatalf("default change did not conflict: %v", err)
	}
	_, _, v, err = s.VersionedSettings(ctx, &chatID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateGroupSettingsAtVersion(ctx, chatID, nil, []string{"notice_content"}, &v); err != nil {
		t.Fatal(err)
	}
	values, overrides, v, err := s.VersionedSettings(ctx, &chatID)
	if err != nil {
		t.Fatal(err)
	}
	if overrides["notice_content"] || values["notice_content"] != "new default" {
		t.Fatalf("inheritance failed: %v %v", values, overrides)
	}
	if _, err := s.UpdateGroupSettingsAtVersion(ctx, chatID, map[string]string{"required_correct_count": "11"}, nil, &v); !errors.Is(err, configuration.ErrInvalid) {
		t.Fatalf("invalid merged setting accepted: %v", err)
	}
	_, _, after, err := s.VersionedSettings(ctx, &chatID)
	if err != nil || after != v {
		t.Fatalf("invalid write changed version: %d %d %v", v, after, err)
	}
}
