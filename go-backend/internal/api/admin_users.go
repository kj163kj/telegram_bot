package api

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strings"

	"telegram-verify/go-backend/internal/auth"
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
}

func (s *Server) listAdminUsers(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	items, err := s.store.QueryMaps(r.Context(), `
SELECT a.id, a.username, a.role, a.telegram_user_id, COALESCE(a.display_name, '') AS display_name,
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
	if creating && payload.Password != "" && len(payload.Password) < 6 {
		return errors.New("password must contain at least 6 characters")
	}
	if payload.Password != "" && len(payload.Password) < 6 {
		return errors.New("password must contain at least 6 characters")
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
	password := payload.Password
	if password == "" {
		buffer := make([]byte, 24)
		_, _ = rand.Read(buffer)
		password = hex.EncodeToString(buffer)
	}
	hash, _ := auth.HashPassword(password)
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
		webutil.Detail(w, http.StatusBadRequest, "用户名或 Telegram ID 已存在")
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
	var exists int
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM admins WHERE id = ?", id).Scan(&exists); err != nil {
		internalError(w, err)
		return
	}
	if exists == 0 {
		webutil.Detail(w, http.StatusNotFound, "Admin user not found")
		return
	}
	err := s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		var err error
		if payload.Password != "" {
			hash, _ := auth.HashPassword(payload.Password)
			_, err = tx.ExecContext(r.Context(), "UPDATE admins SET username=?, password_hash=?, role=?, telegram_user_id=?, display_name=?, active=?, first_login_completed=? WHERE id=?", payload.Username, hash, payload.Role, payload.TelegramUserID, payload.DisplayName, boolInt(payload.Active != 0), boolInt(payload.FirstLoginCompleted != 0), id)
		} else {
			_, err = tx.ExecContext(r.Context(), "UPDATE admins SET username=?, role=?, telegram_user_id=?, display_name=?, active=?, first_login_completed=? WHERE id=?", payload.Username, payload.Role, payload.TelegramUserID, payload.DisplayName, boolInt(payload.Active != 0), boolInt(payload.FirstLoginCompleted != 0), id)
		}
		if err != nil {
			return err
		}
		return replacePermissions(r.Context(), tx, id, payload.ChatIDs)
	})
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, "用户名或 Telegram ID 已存在")
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) deleteAdminUser(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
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
		if _, err := tx.ExecContext(r.Context(), "DELETE FROM admin_group_permissions WHERE admin_id = ?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), "DELETE FROM admin_passkeys WHERE admin_id = ?", id); err != nil {
			return err
		}
		_, err := tx.ExecContext(r.Context(), "DELETE FROM admins WHERE id = ?", id)
		return err
	})
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}
