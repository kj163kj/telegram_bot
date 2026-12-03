package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	mysql "github.com/go-sql-driver/mysql"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/configuration"
	webutil "telegram-verify/go-backend/internal/web"
)

type adminUserInput struct {
	Username            string  `json:"username"`
	Password            string  `json:"password"`
	Role                string  `json:"role"`
	TelegramUserID      *int64  `json:"telegram_user_id"`
	DisplayName         string  `json:"display_name"`
	Active              int     `json:"active"`
	FirstLoginCompleted int     `json:"first_login_completed"`
	ChatIDs             []int64 `json:"chat_ids"`
	ExpectedVersion     *int64  `json:"expected_version"`
}

func (s *Server) listAdminUsers(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	items, err := s.store.QueryMaps(r.Context(), `
SELECT a.id, a.version, a.username, a.role, a.telegram_user_id, COALESCE(a.display_name, '') AS display_name,
       a.active, a.first_login_completed, a.created_at, a.updated_at,
       GROUP_CONCAT(CAST(p.chat_id AS CHAR) ORDER BY p.chat_id SEPARATOR ',') AS group_ids
FROM admins a LEFT JOIN admin_group_permissions p ON p.admin_id = a.id
GROUP BY a.id ORDER BY FIELD(a.role, 'super_admin', 'group_admin'), a.id ASC`)
	if err != nil {
		internalError(w, err)
		return
	}
	for _, item := range items {
		chatIDs := []int64{}
		for _, value := range strings.Split(stringValue(item["group_ids"]), ",") {
			if id := telegramInt(value); id != 0 {
				chatIDs = append(chatIDs, id)
			}
		}
		item["chat_ids"] = chatIDs
		delete(item, "group_ids")
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items, "roles": []string{"group_admin", "super_admin"}})
}

func normalizeAdminInput(payload *adminUserInput, creating bool) error {
	payload.Username = strings.TrimSpace(payload.Username)
	payload.DisplayName = strings.TrimSpace(payload.DisplayName)
	if len(payload.Username) < 2 {
		return errors.New("username must contain at least 2 characters")
	}
	if payload.Role == "" {
		payload.Role = "group_admin"
	}
	if payload.Role != "group_admin" && payload.Role != "super_admin" {
		return errors.New("Invalid admin role")
	}
	if payload.Password != "" && (len(payload.Password) < 16 || len(payload.Password) > 72) {
		return errors.New("password must contain 16 to 72 bytes")
	}
	unique := make(map[int64]bool)
	chatIDs := make([]int64, 0, len(payload.ChatIDs))
	for _, id := range payload.ChatIDs {
		if !unique[id] {
			unique[id] = true
			chatIDs = append(chatIDs, id)
		}
	}
	sort.Slice(chatIDs, func(i, j int) bool { return chatIDs[i] < chatIDs[j] })
	if payload.Role == "super_admin" {
		chatIDs = []int64{}
	}
	payload.ChatIDs = chatIDs
	return nil
}

func (s *Server) createAdminUser(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var payload adminUserInput
	if !decode(w, r, &payload) {
		return
	}
	if err := normalizeAdminInput(&payload, true); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	var hash string
	var hashErr error
	if payload.Password == "" {
		hash, hashErr = auth.UnusablePasswordHash()
	} else {
		hash, hashErr = auth.HashPassword(payload.Password)
	}
	if hashErr != nil {
		internalError(w, hashErr)
		return
	}
	var id int64
	err := s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), `
INSERT INTO admins (username, password_hash, role, telegram_user_id, display_name, active, first_login_completed)
VALUES (?, ?, ?, ?, ?, ?, ?)`, payload.Username, hash, payload.Role, payload.TelegramUserID, payload.DisplayName, boolInt(payload.Active != 0), boolInt(payload.FirstLoginCompleted != 0))
		if err != nil {
			return err
		}
		id, err = result.LastInsertId()
		if err != nil {
			return err
		}
		return replacePermissions(r.Context(), tx, id, payload.ChatIDs)
	})
	if err != nil {
		if duplicateKey(err) {
			webutil.Detail(w, http.StatusBadRequest, "用户名或 Telegram ID 已存在")
		} else {
			internalError(w, err)
		}
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *Server) updateAdminUser(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	id, ok := pathInt64(w, r, "adminID")
	if !ok {
		return
	}
	var payload adminUserInput
	if !decode(w, r, &payload) {
		return
	}
	if err := normalizeAdminInput(&payload, false); err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	if payload.ExpectedVersion == nil || *payload.ExpectedVersion < 1 {
		webutil.Detail(w, http.StatusPreconditionRequired, "expected_version is required")
		return
	}
	release, err := s.store.DB().AcquireLock(r.Context(), "nmverify_admin_account_changes", 5*time.Second)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	defer release()
	var version int64
	err = s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		// The version covers the account and its grants, including changes from
		// Telegram synchronization and group migration (see migration 037).
		if err := tx.QueryRowContext(r.Context(), "SELECT version FROM admins WHERE id=? FOR UPDATE", id).Scan(&version); err != nil {
			return err
		}
		if version != *payload.ExpectedVersion {
			return configuration.ErrConflict
		}
		if payload.Role != "super_admin" || payload.Active == 0 {
			if err := protectLastSuper(r.Context(), tx, id); err != nil {
				return err
			}
		}
		var err error
		if payload.Password != "" {
			hash, hashErr := auth.HashPassword(payload.Password)
			if hashErr != nil {
				return hashErr
			}
			_, err = tx.ExecContext(r.Context(), "UPDATE admins SET username=?, password_hash=?, role=?, telegram_user_id=?, display_name=?, active=?, first_login_completed=? WHERE id=?", payload.Username, hash, payload.Role, payload.TelegramUserID, payload.DisplayName, boolInt(payload.Active != 0), boolInt(payload.FirstLoginCompleted != 0), id)
		} else {
			_, err = tx.ExecContext(r.Context(), "UPDATE admins SET username=?, role=?, telegram_user_id=?, display_name=?, active=?, first_login_completed=? WHERE id=?", payload.Username, payload.Role, payload.TelegramUserID, payload.DisplayName, boolInt(payload.Active != 0), boolInt(payload.FirstLoginCompleted != 0), id)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), "UPDATE admins SET authorization_source='manual' WHERE id=?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), "UPDATE admin_sessions SET revoked_at=UTC_TIMESTAMP() WHERE admin_id=?", id); err != nil {
			return err
		}
		if err := replacePermissions(r.Context(), tx, id, payload.ChatIDs); err != nil {
			return err
		}
		return tx.QueryRowContext(r.Context(), "SELECT version FROM admins WHERE id=?", id).Scan(&version)
	})
	if err != nil {
		switch {
		case errors.Is(err, configuration.ErrConflict):
			webutil.Detail(w, http.StatusConflict, "管理员信息或授权已更新，请重新加载后核对再保存")
		case errors.Is(err, sql.ErrNoRows):
			webutil.Detail(w, http.StatusNotFound, "Admin user not found")
		case errors.Is(err, errLastSuper):
			webutil.Detail(w, http.StatusBadRequest, errLastSuper.Error())
		case duplicateKey(err):
			webutil.Detail(w, http.StatusBadRequest, "用户名或 Telegram ID 已存在")
		default:
			internalError(w, err)
		}
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true, "version": version})
}

func (s *Server) deleteAdminUser(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	release, lockErr := s.store.DB().AcquireLock(r.Context(), "nmverify_admin_account_changes", 5*time.Second)
	if lockErr != nil {
		writeAPIError(w, lockErr)
		return
	}
	defer release()
	id, ok := pathInt64(w, r, "adminID")
	if !ok {
		return
	}
	if id == currentAdmin(r).ID {
		webutil.Detail(w, http.StatusBadRequest, "不能删除当前登录账号")
		return
	}
	var role string
	err := s.store.DB().QueryRowContext(r.Context(), "SELECT role FROM admins WHERE id = ?", id).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		webutil.Detail(w, http.StatusNotFound, "Admin user not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	if role == "super_admin" {
		var count int
		if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM admins WHERE role='super_admin' AND active=1").Scan(&count); err != nil {
			internalError(w, err)
			return
		}
		if count <= 1 {
			webutil.Detail(w, http.StatusBadRequest, "至少保留一个启用的超级管理员")
			return
		}
	}
	err = s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		if err := protectLastSuper(r.Context(), tx, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), "DELETE FROM admin_sessions WHERE admin_id=?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), "DELETE FROM admin_group_permissions WHERE admin_id = ?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), "DELETE FROM admin_passkeys WHERE admin_id = ?", id); err != nil {
			return err
		}
		_, err := tx.ExecContext(r.Context(), "DELETE FROM admins WHERE id = ?", id)
		return err
	})
	if errors.Is(err, errLastSuper) {
		webutil.Detail(w, http.StatusBadRequest, errLastSuper.Error())
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

var errLastSuper = errors.New("至少保留一个启用的超级管理员")

// duplicateKey reports a unique-key violation (MySQL 1062), the only error
// that means a username or Telegram ID is already taken.
func duplicateKey(err error) bool {
	var mysqlErr *mysql.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1062
}

func protectLastSuper(ctx context.Context, tx *sql.Tx, targetID int64) error {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM admins WHERE role='super_admin' AND active=1 FOR UPDATE")
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	targetActive := false
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		count++
		targetActive = targetActive || id == targetID
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if targetActive && count <= 1 {
		return errLastSuper
	}
	return nil
}
