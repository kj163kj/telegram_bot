package store

import (
	"context"
	"errors"
	"os"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/configuration"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"testing"
	"time"
)

func TestMySQLBulkConfigurationRollback(t *testing.T) {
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
	ids := []int64{-986101, -986102}
	versions := map[int64]int64{}
	for _, id := range ids {
		defer db.ExecContext(ctx, "DELETE FROM group_settings WHERE chat_id=?", id)
		if err := s.UpdateGroupSettings(ctx, id, map[string]string{"notice_content": "custom"}); err != nil {
			t.Fatal(err)
		}
		_, _, version, err := s.VersionedSettings(ctx, &id)
		if err != nil {
			t.Fatal(err)
		}
		versions[id] = version
	}
	_, _, defaultsVersion, err := s.VersionedSettings(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	stale := map[int64]int64{ids[0]: versions[ids[0]], ids[1]: versions[ids[1]] - 1}
	if err := s.RestoreGroupsAtVersion(ctx, stale, defaultsVersion, []string{"notice_content"}); !errors.Is(err, configuration.ErrConflict) {
		t.Fatalf("stale preview err=%v", err)
	}
	for _, id := range ids {
		values, overrides, version, err := s.VersionedSettings(ctx, &id)
		if err != nil || values["notice_content"] != "custom" || !overrides["notice_content"] || version != versions[id] {
			t.Fatalf("partial batch saved: %d %v %v %v", id, values, overrides, err)
		}
	}
	if err := s.RestoreGroupsAtVersion(ctx, versions, defaultsVersion, []string{"notice_content"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		_, overrides, version, err := s.VersionedSettings(ctx, &id)
		if err != nil || overrides["notice_content"] || version != versions[id]+1 {
			t.Fatalf("batch failed: %d %v %v", id, overrides, err)
		}
	}
}
