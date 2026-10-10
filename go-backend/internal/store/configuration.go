package store

import (
	"context"
	"database/sql"
	"fmt"

	"telegram-verify/go-backend/internal/configuration"
)

func (s *Store) VersionedSettings(ctx context.Context, chatID *int64) (map[string]string, map[string]bool, int64, error) {
	resource := "settings"
	if chatID != nil {
		resource = fmt.Sprintf("group:%d", *chatID)
		if err := s.SeedGroupSettings(ctx, *chatID); err != nil {
			return nil, nil, 0, err
		}
	}
	values, overrides := map[string]string{}, map[string]bool{}
	version, err := configuration.Read(ctx, s.db, resource, chatID != nil, func(tx *sql.Tx) error {
		query := "SELECT `key`,value,1 FROM settings"
		var args []any
		if chatID != nil {
			query = "SELECT g.`key`,CASE WHEN g.is_override=1 THEN g.value ELSE COALESCE(s.value,g.value) END,g.is_override FROM group_settings g LEFT JOIN settings s ON s.`key`=g.`key` WHERE g.chat_id=?"
			args = append(args, *chatID)
		}
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key, value string
			var override bool
			if err := rows.Scan(&key, &value, &override); err != nil {
				return err
			}
			values[key] = value
			overrides[key] = override
		}
		return rows.Err()
	})
	return values, overrides, version, err
}

func (s *Store) UpdateSettingsAtVersion(ctx context.Context, values map[string]string, expected *int64) (int64, error) {
	version, err := configuration.Write(ctx, s.db, "settings", false, expected, func(tx *sql.Tx) error {
		if err := validateMergedSettings(ctx, tx, nil, values, nil); err != nil {
			return err
		}
		for key, value := range values {
			if _, err := tx.ExecContext(ctx, "INSERT INTO settings (`key`,value) VALUES (?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)", key, value); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		s.InvalidateAll()
	}
	return version, err
}

func (s *Store) UpdateGroupSettingsAtVersion(ctx context.Context, chatID int64, values map[string]string, inherit []string, expected *int64) (int64, error) {
	version, err := configuration.Write(ctx, s.db, fmt.Sprintf("group:%d", chatID), true, expected, func(tx *sql.Tx) error {
		if err := validateMergedSettings(ctx, tx, &chatID, values, inherit); err != nil {
			return err
		}
		for key, value := range values {
			if _, err := tx.ExecContext(ctx, "INSERT INTO group_settings (chat_id,`key`,value,is_override) VALUES (?,?,?,1) ON DUPLICATE KEY UPDATE value=VALUES(value),is_override=1", chatID, key, value); err != nil {
				return err
			}
		}
		for _, key := range inherit {
			if _, err := tx.ExecContext(ctx, "UPDATE group_settings SET is_override=0 WHERE chat_id=? AND `key`=?", chatID, key); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		s.InvalidateGroup(chatID)
	}
	return version, err
}

func validateMergedSettings(ctx context.Context, tx *sql.Tx, chatID *int64, patch map[string]string, inherit []string) error {
	values := map[string]string{}
	rows, err := tx.QueryContext(ctx, "SELECT `key`,value FROM settings")
	if err != nil {
		return err
	}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			rows.Close()
			return err
		}
		values[key] = value
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if chatID != nil {
		defaults := make(map[string]string, len(values))
		for k, v := range values {
			defaults[k] = v
		}
		rows, err = tx.QueryContext(ctx, "SELECT `key`,value FROM group_settings WHERE chat_id=? AND is_override=1", *chatID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var key, value string
			if err := rows.Scan(&key, &value); err != nil {
				rows.Close()
				return err
			}
			values[key] = value
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, key := range inherit {
			values[key] = defaults[key]
		}
	}
	for key, value := range patch {
		values[key] = value
	}
	if chatID == nil {
		rows, err := tx.QueryContext(ctx, "SELECT chat_id,`key`,value FROM group_settings WHERE is_override=1")
		if err != nil {
			return err
		}
		groups := map[int64]map[string]string{}
		for rows.Next() {
			var id int64
			var key, value string
			if err := rows.Scan(&id, &key, &value); err != nil {
				rows.Close()
				return err
			}
			if groups[id] == nil {
				groups[id] = map[string]string{}
			}
			groups[id][key] = value
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for id, overrides := range groups {
			merged := map[string]string{}
			for k, v := range values {
				merged[k] = v
			}
			for k, v := range overrides {
				merged[k] = v
			}
			if err := configuration.Validate(merged); err != nil {
				return fmt.Errorf("%w: group %d: %v", configuration.ErrInvalid, id, err)
			}
		}
	}
	if err := configuration.Validate(values); err != nil {
		return fmt.Errorf("%w: %v", configuration.ErrInvalid, err)
	}
	return nil
}
