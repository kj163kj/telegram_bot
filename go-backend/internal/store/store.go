package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/cache"
	"telegram-verify/go-backend/internal/database"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	db            *database.DB
	settings      *cache.TTL[string, string]
	groupSettings *cache.TTL[int64, map[string]string]
	groupEnabled  *cache.TTL[int64, bool]
}

func New(db *database.DB, ttl time.Duration) *Store {
	return &Store{
		db:            db,
		settings:      cache.NewTTL[string, string](ttl),
		groupSettings: cache.NewTTL[int64, map[string]string](ttl),
		groupEnabled:  cache.NewTTL[int64, bool](ttl),
	}
}

func (s *Store) DB() *database.DB { return s.db }

func (s *Store) AdminByID(ctx context.Context, id int64) (*auth.Admin, error) {
	return s.admin(ctx, "WHERE id = ?", id)
}

func (s *Store) AdminByUsername(ctx context.Context, username string) (*auth.Admin, error) {
	return s.admin(ctx, "WHERE username = ?", strings.TrimSpace(username))
}

func (s *Store) AdminByTelegramID(ctx context.Context, telegramID int64) (*auth.Admin, error) {
	return s.admin(ctx, "WHERE telegram_user_id = ?", telegramID)
}

func (s *Store) admin(ctx context.Context, where string, argument any) (*auth.Admin, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT id, username, password_hash, COALESCE(role, 'group_admin'), telegram_user_id,
       COALESCE(display_name, ''), COALESCE(active, 0), COALESCE(first_login_completed, 0),authorization_source
FROM admins `+where+` LIMIT 1`, argument)
	var item auth.Admin
	var telegramID sql.NullInt64
	var active, firstLogin int
	if err := row.Scan(&item.ID, &item.Username, &item.PasswordHash, &item.Role, &telegramID, &item.DisplayName, &active, &firstLogin, &item.AuthorizationSource); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if telegramID.Valid {
		value := telegramID.Int64
		item.TelegramUserID = &value
	}
	item.Active = active != 0
	item.FirstLoginCompleted = firstLogin != 0
	return &item, nil
}

func (s *Store) AllowedChatIDs(ctx context.Context, admin auth.Admin) ([]int64, error) {
	if admin.Role == "super_admin" {
		return nil, nil
	}
	query := "SELECT p.chat_id FROM admin_group_permissions p WHERE p.admin_id=?"
	args := []any{admin.ID}
	if admin.AuthorizationSource == "telegram" && admin.TelegramUserID != nil {
		query += " AND EXISTS (SELECT 1 FROM group_bot_admins b WHERE b.chat_id=p.chat_id AND b.user_id=? AND b.active=1 AND b.backend_authorized=1 AND (b.source='manual' OR b.telegram_present=1))"
		args = append(args, *admin.TelegramUserID)
	}
	rows, err := s.db.Query(ctx, query+" ORDER BY p.chat_id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]int64, 0)
	for rows.Next() {
		var chatID int64
		if err := rows.Scan(&chatID); err != nil {
			return nil, err
		}
		result = append(result, chatID)
	}
	return result, rows.Err()
}

func (s *Store) CanAccessChat(ctx context.Context, admin auth.Admin, chatID int64) (bool, error) {
	if admin.Role == "super_admin" {
		return true, nil
	}
	var found int
	query := "SELECT COUNT(*) FROM admin_group_permissions p WHERE p.admin_id=? AND p.chat_id=?"
	args := []any{admin.ID, chatID}
	if admin.AuthorizationSource == "telegram" && admin.TelegramUserID != nil {
		query += " AND EXISTS (SELECT 1 FROM group_bot_admins b WHERE b.chat_id=p.chat_id AND b.user_id=? AND b.active=1 AND b.backend_authorized=1 AND (b.source='manual' OR b.telegram_present=1))"
		args = append(args, *admin.TelegramUserID)
	}
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&found)
	return found > 0, err
}

func (s *Store) BotToken(ctx context.Context) (string, error) {
	return s.Setting(ctx, "bot_token", "")
}

func (s *Store) TelegramProxyURL(ctx context.Context) (string, error) {
	// API and Bot have separate caches. Both must pick up the saved route
	// before sending their next Telegram request.
	return s.readSetting(ctx, "telegram_proxy_url", "")
}

// Telegram transports: the cloud Bot API server, or the local one the bot
// runs when the owner configures it.
const (
	TransportCloud = "cloud"
	TransportLocal = "local"
)

// TelegramTransport reads where Bot API requests go now. It is read on
// every request, without the cache, so the API follows a switch at once.
func (s *Store) TelegramTransport(ctx context.Context) (string, error) {
	var transport string
	err := s.db.QueryRowContext(ctx, "SELECT transport FROM telegram_transport_state WHERE id=1").Scan(&transport)
	if errors.Is(err, sql.ErrNoRows) {
		return TransportCloud, nil
	}
	return transport, err
}

func (s *Store) Setting(ctx context.Context, key, fallback string) (string, error) {
	return s.settings.Load(key, func() (string, error) {
		return s.readSetting(ctx, key, fallback)
	})
}

func (s *Store) readSetting(ctx context.Context, key, fallback string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE `key` = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	}
	return value, err
}

func (s *Store) Settings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.Query(ctx, "SELECT `key`, value FROM settings ORDER BY `key`")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]string)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		result[key] = value
	}
	return result, rows.Err()
}

func (s *Store) UpdateSettings(ctx context.Context, values map[string]string) error {
	_, err := s.UpdateSettingsAtVersion(ctx, values, nil)
	return err
}

func (s *Store) GroupSettings(ctx context.Context, chatID int64) (map[string]string, error) {
	values, err := s.groupSettings.Load(chatID, func() (map[string]string, error) {
		if err := s.SeedGroupSettings(ctx, chatID); err != nil {
			return nil, err
		}
		rows, err := s.db.Query(ctx, "SELECT g.`key`,CASE WHEN g.is_override=1 THEN g.value ELSE COALESCE(s.value,g.value) END FROM group_settings g LEFT JOIN settings s ON s.`key`=g.`key` WHERE g.chat_id = ? ORDER BY g.`key`", chatID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		result := make(map[string]string)
		for rows.Next() {
			var key, value string
			if err := rows.Scan(&key, &value); err != nil {
				return nil, err
			}
			result[key] = value
		}
		return result, rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return cloneStrings(values), nil
}

func (s *Store) GroupSetting(ctx context.Context, chatID int64, key, fallback string) (string, error) {
	settings, err := s.GroupSettings(ctx, chatID)
	if err != nil {
		return "", err
	}
	if value, ok := settings[key]; ok {
		return value, nil
	}
	return s.Setting(ctx, key, fallback)
}

func (s *Store) SeedGroupSettings(ctx context.Context, chatID int64) error {
	keys := database.GroupDefaultKeys()
	placeholders := strings.TrimRight(strings.Repeat("?,", len(keys)), ",")
	arguments := make([]any, 0, len(keys)+1)
	arguments = append(arguments, chatID)
	for _, key := range keys {
		arguments = append(arguments, key)
	}
	_, err := s.db.Exec(ctx, `
INSERT INTO group_settings (chat_id, `+"`key`"+`, value)
SELECT ?, `+"`key`"+`, value FROM settings WHERE `+"`key`"+` IN (`+placeholders+`)
ON DUPLICATE KEY UPDATE chat_id = chat_id`, arguments...)
	return err
}

func (s *Store) UpdateGroupSettings(ctx context.Context, chatID int64, values map[string]string) error {
	_, err := s.UpdateGroupSettingsAtVersion(ctx, chatID, values, nil, nil)
	return err
}

func (s *Store) GroupEnabled(ctx context.Context, chatID int64) (bool, error) {
	return s.groupEnabled.Load(chatID, func() (bool, error) {
		var enabled int
		err := s.db.QueryRowContext(ctx, "SELECT enabled FROM `groups` WHERE chat_id = ?", chatID).Scan(&enabled)
		if errors.Is(err, sql.ErrNoRows) {
			return true, nil
		}
		return enabled != 0, err
	})
}

func (s *Store) InvalidateGroup(chatID int64) {
	s.groupSettings.Delete(chatID)
	s.groupEnabled.Delete(chatID)
}

func (s *Store) InvalidateAll() {
	s.settings.Clear()
	s.groupSettings.Clear()
	s.groupEnabled.Clear()
}

func (s *Store) QueryMaps(ctx context.Context, query string, args ...any) ([]map[string]any, error) {
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0)
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for index := range values {
			pointers[index] = &values[index]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		item := make(map[string]any, len(columns))
		for index, column := range columns {
			item[column] = normalize(values[index])
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) QueryMap(ctx context.Context, query string, args ...any) (map[string]any, error) {
	items, err := s.QueryMaps(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}
	return items[0], nil
}

func normalize(value any) any {
	switch item := value.(type) {
	case []byte:
		return string(item)
	case time.Time:
		return item.UTC().Format("2006-01-02T15:04:05")
	default:
		return item
	}
}

func cloneStrings(values map[string]string) map[string]string {
	result := make(map[string]string, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}

func StringMap(value map[string]any) map[string]string {
	result := make(map[string]string, len(value))
	for key, item := range value {
		switch typed := item.(type) {
		case string:
			result[key] = typed
		case json.Number:
			result[key] = typed.String()
		case float64:
			result[key] = strconv.FormatFloat(typed, 'f', -1, 64)
		case bool:
			if typed {
				result[key] = "1"
			} else {
				result[key] = "0"
			}
		default:
			result[key] = fmt.Sprint(item)
		}
	}
	return result
}
