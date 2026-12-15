// Package discussion holds Bot API automation for a Telegram discussion pair.
package discussion

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"unicode/utf8"

	"telegram-verify/go-backend/internal/configuration"
	"telegram-verify/go-backend/internal/database"
)

type Button struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

type Settings struct {
	Enabled         bool     `json:"enabled"`
	CommentsEnabled bool     `json:"comments_enabled"`
	AutoPin         bool     `json:"auto_pin"`
	ButtonsEnabled  bool     `json:"buttons_enabled"`
	Columns         int      `json:"button_columns"`
	Buttons         []Button `json:"buttons"`
}

func (s *Settings) Validate() error {
	if s.Columns < 1 || s.Columns > 4 {
		return errors.New("每行应显示 1 至 4 个按钮")
	}
	if s.Buttons == nil {
		s.Buttons = []Button{}
	}
	if len(s.Buttons) > 8 || (s.ButtonsEnabled && len(s.Buttons) == 0) {
		return errors.New("最多配置 8 个按钮，开启时至少需要 1 个")
	}
	for i := range s.Buttons {
		b := &s.Buttons[i]
		b.Text, b.URL = strings.TrimSpace(b.Text), strings.TrimSpace(b.URL)
		if b.Text == "" || utf8.RuneCountInString(b.Text) > 64 || strings.ContainsAny(b.Text, "\r\n") {
			return errors.New("按钮文字应为 1 至 64 个字符，不能换行")
		}
		u, err := url.Parse(b.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || len(b.URL) > 2048 || strings.ContainsAny(b.URL, " \r\n\t") || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "tg") {
			return errors.New("请填写有效的 https://、http:// 或 tg:// 按钮链接")
		}
	}
	return nil
}

func (s Settings) Keyboard() [][]Button {
	var rows [][]Button
	if s.Columns < 1 {
		return nil
	}
	for rest := s.Buttons; len(rest) > 0; {
		n := min(s.Columns, len(rest))
		rows = append(rows, rest[:n])
		rest = rest[n:]
	}
	return rows
}

func Load(ctx context.Context, db *database.DB, group, channel int64) (Settings, int64, error) {
	var s Settings
	var raw []byte
	var version int64
	err := db.QueryRowContext(ctx, `SELECT enabled,comments_enabled,auto_pin,buttons_enabled,button_columns,buttons,version FROM discussion_settings WHERE chat_id=? AND channel_id=?`, group, channel).Scan(&s.Enabled, &s.CommentsEnabled, &s.AutoPin, &s.ButtonsEnabled, &s.Columns, &raw, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{CommentsEnabled: true, AutoPin: true, Columns: 2, Buttons: []Button{}}, 0, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &s.Buttons)
	}
	return s, version, err
}

// A version of zero means no administrator has saved this pair yet.
func Save(ctx context.Context, db *database.DB, group, channel, expected, actor int64, s Settings) error {
	raw, err := json.Marshal(s.Buttons)
	if err != nil {
		return err
	}
	return db.InTx(ctx, func(tx *sql.Tx) error {
		var result sql.Result
		var err error
		if expected == 0 {
			result, err = tx.ExecContext(ctx, `INSERT IGNORE INTO discussion_settings (chat_id,channel_id,enabled,comments_enabled,auto_pin,buttons_enabled,button_columns,buttons,updated_at) VALUES (?,?,?,?,?,?,?,?,UTC_TIMESTAMP())`, group, channel, s.Enabled, s.CommentsEnabled, s.AutoPin, s.ButtonsEnabled, s.Columns, string(raw))
		} else {
			result, err = tx.ExecContext(ctx, `UPDATE discussion_settings SET enabled=?,comments_enabled=?,auto_pin=?,buttons_enabled=?,button_columns=?,buttons=?,updated_at=UTC_TIMESTAMP(),version=version+1 WHERE chat_id=? AND channel_id=? AND version=?`, s.Enabled, s.CommentsEnabled, s.AutoPin, s.ButtonsEnabled, s.Columns, string(raw), group, channel, expected)
		}
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return configuration.ErrConflict
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO admin_logs (category,event_type,chat_id,actor_user_id,details_json) VALUES ('maintenance','discussion_settings',?,?,JSON_OBJECT('channel_id',?,'enabled',?,'comments_enabled',?,'auto_pin',?,'buttons_enabled',?,'button_count',?))`, group, actor, channel, s.Enabled, s.CommentsEnabled, s.AutoPin, s.ButtonsEnabled, len(s.Buttons))
		return err
	})
}
