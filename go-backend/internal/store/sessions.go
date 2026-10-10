package store

import (
	"context"
	"time"
)

func (s *Store) CreateSession(ctx context.Context, id string, adminID int64, fingerprint string, authenticated, expires time.Time) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO admin_sessions (id,admin_id,password_fingerprint,authenticated_at,expires_at) VALUES (?,?,?,?,?)", id, adminID, fingerprint, authenticated, expires)
	return err
}
func (s *Store) SessionValid(ctx context.Context, id string, adminID int64, fingerprint string) (bool, error) {
	if id == "" {
		return false, nil
	}
	var count int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_sessions WHERE id=? AND admin_id=? AND password_fingerprint=? AND revoked_at IS NULL AND expires_at>UTC_TIMESTAMP()", id, adminID, fingerprint).Scan(&count)
	return count == 1, err
}
func (s *Store) RevokeSession(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE admin_sessions SET revoked_at=UTC_TIMESTAMP() WHERE id=?", id)
	return err
}
