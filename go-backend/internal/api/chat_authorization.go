package api

import (
	"context"
	"net/http"

	"telegram-verify/go-backend/internal/auth"
	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) chatAuthorization(ctx context.Context, admin auth.Admin, chatID int64) (bool, error) {
	allowed, err := s.store.CanAccessChat(ctx, admin, chatID)
	if err != nil || !allowed {
		return allowed, err
	}
	if admin.Role == "super_admin" || admin.AuthorizationSource != "telegram" || admin.TelegramUserID == nil {
		return true, nil
	}
	var source string
	if err := s.store.DB().QueryRowContext(ctx, "SELECT source FROM group_bot_admins WHERE chat_id=? AND user_id=? AND active=1 AND backend_authorized=1", chatID, *admin.TelegramUserID).Scan(&source); err != nil {
		return false, err
	}
	if source == "manual" {
		return true, nil
	}
	member, err := s.telegram.GetChatMember(ctx, chatID, *admin.TelegramUserID)
	if err != nil {
		return false, webutil.Error{Status: http.StatusServiceUnavailable, Detail: "Telegram permissions unavailable"}
	}
	status := stringValue(member["status"])
	return status == "administrator" || status == "creator", nil
}

func (s *Server) authorizedChatIDs(ctx context.Context, admin auth.Admin) ([]int64, error) {
	ids, err := s.store.AllowedChatIDs(ctx, admin)
	if err != nil || ids == nil {
		return ids, err
	}
	result := make([]int64, 0, len(ids))
	for _, id := range ids {
		allowed, err := s.chatAuthorization(ctx, admin, id)
		if err != nil {
			return nil, err
		}
		if allowed {
			result = append(result, id)
		}
	}
	return result, nil
}
