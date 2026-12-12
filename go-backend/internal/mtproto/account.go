// Package mtproto runs the Telegram user account (MTProto) that finds
// deleted accounts in groups: its login, from the admin panel, and the
// periodic cleanup, from the bot. Bots cannot list a group's members or its
// removed users; a user account that administers the group can. The account
// only reads: the bot removes what it finds, through the Bot API.
package mtproto

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gotd/td/session"

	"telegram-verify/go-backend/internal/database"
)

// Account status values.
const (
	StatusLoggedOut      = "logged_out"
	StatusCodeSent       = "code_sent"
	StatusPasswordNeeded = "password_needed"
	StatusActive         = "active"
)

// lockName serializes every use of the account: two connections writing the
// same session would overwrite each other.
const lockName = "nmverify_mtproto_account"

// ErrBusy means the account is in use (a cleanup or another login step).
var ErrBusy = errors.New("Telegram 用户账号正在执行其他操作，请稍后再试")

// Account is the stored account without its secrets. APIID and apiHash
// are the Telegram app the account connects with: the one shared with the
// local Bot API server (settings telegram_api_id and telegram_api_hash).
type Account struct {
	APIID      int
	Phone      string
	Status     string
	UserID     int64
	Name       string
	LastError  string
	UpdatedAt  time.Time
	apiHash    string
	codeHash   string
	hasSession bool
	configured bool
}

// Configured reports whether the shared api_id and api_hash are set.
func (a Account) Configured() bool { return a.configured }

// usable reports whether the account can connect: logged in, and the
// shared app is set.
func (a Account) usable() bool { return a.Status == StatusActive && a.configured }

// ErrNoAppCredentials means the shared Telegram app is not set yet.
var ErrNoAppCredentials = LoginError{"请先在 系统配置 → Telegram API 中填写 api_id 和 api_hash"}

// sealer encrypts the account secrets with a key derived from JWT_SECRET.
type sealer struct{ aead cipher.AEAD }

func newSealer(secret string) (sealer, error) {
	if secret == "" {
		return sealer{}, errors.New("JWT_SECRET is required to protect the Telegram user account")
	}
	key := sha256.Sum256([]byte("nmverify:mtproto-account:" + secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return sealer{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return sealer{}, err
	}
	return sealer{aead}, nil
}

func (s sealer) seal(plain []byte) (string, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, nil)), nil
}

func (s sealer) open(text string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(raw) < s.aead.NonceSize() {
		return nil, errors.New("stored Telegram account data is unreadable")
	}
	plain, err := s.aead.Open(nil, raw[:s.aead.NonceSize()], raw[s.aead.NonceSize():], nil)
	if err != nil {
		// A changed JWT_SECRET makes the stored login unusable: log in again.
		return nil, errors.New("stored Telegram account data cannot be decrypted; log in again")
	}
	return plain, nil
}

// accountStore reads and writes the single account row.
type accountStore struct {
	db     *database.DB
	sealer sealer
}

func newStore(db *database.DB, secret string) (*accountStore, error) {
	s, err := newSealer(secret)
	if err != nil {
		return nil, err
	}
	return &accountStore{db: db, sealer: s}, nil
}

func (s *accountStore) load(ctx context.Context) (Account, error) {
	apiID, apiHash, err := s.appCredentials(ctx)
	if err != nil {
		return Account{}, err
	}
	account := Account{Status: StatusLoggedOut}
	var codeHash, sessionText, lastError sql.NullString
	var userID sql.NullInt64
	err = s.db.QueryRowContext(ctx, "SELECT phone,phone_code_hash,session,status,account_user_id,account_name,last_error,updated_at FROM mtproto_account WHERE id=1").
		Scan(&account.Phone, &codeHash, &sessionText, &account.Status, &userID, &account.Name, &lastError, &account.UpdatedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Account{}, err
	}
	account.APIID, account.apiHash = apiID, apiHash
	account.configured = apiID > 0 && apiHash != ""
	account.UserID, account.LastError = userID.Int64, lastError.String
	account.hasSession = sessionText.Valid && sessionText.String != ""
	if codeHash.Valid && codeHash.String != "" {
		plain, err := s.sealer.open(codeHash.String)
		if err != nil {
			return Account{}, err
		}
		account.codeHash = string(plain)
	}
	return account, nil
}

// appCredentials reads the shared Telegram app. It is read on every use,
// not cached, so a change in 系统配置 applies at once in both processes.
func (s *accountStore) appCredentials(ctx context.Context) (int, string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT `key`,value FROM settings WHERE `key` IN ('telegram_api_id','telegram_api_hash')")
	if err != nil {
		return 0, "", err
	}
	defer rows.Close()
	var apiID int
	var apiHash string
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return 0, "", err
		}
		if key == "telegram_api_id" {
			apiID, _ = strconv.Atoi(strings.TrimSpace(value))
		} else {
			apiHash = strings.TrimSpace(value)
		}
	}
	return apiID, apiHash, rows.Err()
}

// begin starts a new login: no session. api_id records the app the login
// is made with. The api_hash column is no longer written: the hash lives in
// the shared settings.
func (s *accountStore) begin(ctx context.Context, apiID int, phone string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO mtproto_account (id,api_id,api_hash,phone,phone_code_hash,session,status,account_user_id,account_name,last_error)
VALUES (1,?,NULL,?,NULL,NULL,?,NULL,'',NULL)
ON DUPLICATE KEY UPDATE api_id=VALUES(api_id),api_hash=NULL,phone=VALUES(phone),phone_code_hash=NULL,session=NULL,status=VALUES(status),account_user_id=NULL,account_name='',last_error=NULL`, apiID, phone, StatusLoggedOut)
	return err
}

func (s *accountStore) codeSent(ctx context.Context, codeHash string) error {
	sealed, err := s.sealer.seal([]byte(codeHash))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "UPDATE mtproto_account SET phone_code_hash=?,status=?,last_error=NULL WHERE id=1", sealed, StatusCodeSent)
	return err
}

func (s *accountStore) setStatus(ctx context.Context, status string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE mtproto_account SET status=?,last_error=NULL WHERE id=1", status)
	return err
}

func (s *accountStore) activate(ctx context.Context, userID int64, name string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE mtproto_account SET status=?,account_user_id=?,account_name=?,phone_code_hash=NULL,last_error=NULL WHERE id=1", StatusActive, userID, name)
	return err
}

func (s *accountStore) fail(ctx context.Context, message string) {
	_, _ = s.db.ExecContext(ctx, "UPDATE mtproto_account SET last_error=? WHERE id=1", truncate(message, 2000))
}

// signedOut forgets the session, keeping the credentials for the next login.
func (s *accountStore) signedOut(ctx context.Context, reason string) error {
	var detail any
	if reason != "" {
		detail = truncate(reason, 2000)
	}
	_, err := s.db.ExecContext(ctx, "UPDATE mtproto_account SET session=NULL,phone_code_hash=NULL,status=?,account_user_id=NULL,account_name='',last_error=? WHERE id=1", StatusLoggedOut, detail)
	return err
}

// sessionStorage is the gotd session kept, encrypted, in the account row.
type sessionStorage struct{ store *accountStore }

var _ session.Storage = sessionStorage{}

func (s sessionStorage) LoadSession(ctx context.Context) ([]byte, error) {
	var text sql.NullString
	err := s.store.db.QueryRowContext(ctx, "SELECT session FROM mtproto_account WHERE id=1").Scan(&text)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (!text.Valid || text.String == "") {
		return nil, session.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.store.sealer.open(text.String)
}

func (s sessionStorage) StoreSession(ctx context.Context, data []byte) error {
	sealed, err := s.store.sealer.seal(data)
	if err != nil {
		return err
	}
	result, err := s.store.db.ExecContext(ctx, "UPDATE mtproto_account SET session=? WHERE id=1", sealed)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		var exists int
		if err := s.store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mtproto_account WHERE id=1").Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("Telegram account row is missing")
		}
	}
	return nil
}

// truncate shortens text to at most limit bytes without splitting a character.
func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}
