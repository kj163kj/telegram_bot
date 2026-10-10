package api

import (
	"context"
	"fmt"
	"strconv"
	"telegram-verify/go-backend/internal/telegram"
)

func (s *Server) validateChannel(ctx context.Context, values map[string]string) error {
	if !truthy(values["require_channel_join"]) {
		return nil
	}
	var target any = values["required_channel_chat_id"]
	if id, err := strconv.ParseInt(values["required_channel_chat_id"], 10, 64); err == nil {
		target = id
	}
	chat, err := s.telegram.GetChat(ctx, target)
	if err != nil {
		return fmt.Errorf("无法读取验证频道，请检查目标和 Bot 权限")
	}
	if chat["type"] != "channel" && chat["type"] != "supergroup" {
		return fmt.Errorf("验证目标必须是频道或超级群组")
	}
	me, err := s.telegram.GetMe(ctx)
	if err != nil {
		return fmt.Errorf("无法确认 Bot 身份")
	}
	member, err := s.telegram.GetChatMember(ctx, target, telegram.Int64(me["id"]))
	if err != nil || member["status"] != "administrator" && member["status"] != "creator" {
		return fmt.Errorf("Bot 必须是验证频道的管理员才能可靠核验成员")
	}
	return nil
}

func (s *Server) validateChannelPatch(ctx context.Context, chatID *int64, patch map[string]string, inherit []string) error {
	_, enabled := patch["require_channel_join"]
	_, target := patch["required_channel_chat_id"]
	for _, key := range inherit {
		enabled = enabled || key == "require_channel_join"
		target = target || key == "required_channel_chat_id"
	}
	if !enabled && !target {
		return nil
	}
	values, _, _, err := s.store.VersionedSettings(ctx, chatID)
	if err != nil {
		return err
	}
	if len(inherit) > 0 {
		defaults, _, _, err := s.store.VersionedSettings(ctx, nil)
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
	return s.validateChannel(ctx, values)
}
