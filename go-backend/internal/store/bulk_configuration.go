package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	"telegram-verify/go-backend/internal/configuration"
)

// One transaction prevents a stale preview from changing only part of a batch.
func (s *Store) RestoreGroupsAtVersion(ctx context.Context, versions map[int64]int64, defaultsVersion int64, keys []string) error {
	ids := make([]int64, 0, len(versions))
	for id := range versions {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		var defaults int64
		if err := tx.QueryRowContext(ctx, "SELECT version FROM configuration_versions WHERE resource='settings' FOR UPDATE").Scan(&defaults); err != nil {
			return err
		}
		if defaults != defaultsVersion {
			return configuration.ErrConflict
		}
		for _, id := range ids {
			resource := fmt.Sprintf("group:%d", id)
			if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO configuration_versions (resource) VALUES (?)", resource); err != nil {
				return err
			}
			var version int64
			if err := tx.QueryRowContext(ctx, "SELECT version FROM configuration_versions WHERE resource=? FOR UPDATE", resource).Scan(&version); err != nil {
				return err
			}
			if version+defaults != versions[id] {
				return configuration.ErrConflict
			}
			if err := validateMergedSettings(ctx, tx, &id, nil, keys); err != nil {
				return err
			}
			for _, key := range keys {
				if _, err := tx.ExecContext(ctx, "UPDATE group_settings SET is_override=0 WHERE chat_id=? AND `key`=?", id, key); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE configuration_versions SET version=version+1 WHERE resource=?", resource); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		for _, id := range ids {
			s.InvalidateGroup(id)
		}
	}
	return err
}
