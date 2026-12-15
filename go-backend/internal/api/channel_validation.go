package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/telegram"
	webutil "telegram-verify/go-backend/internal/web"
)

func channelTarget(raw string) any {
	raw = strings.TrimSpace(raw)
	if id, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return id
	}
	return raw
}

// Compare Telegram's stable IDs, so a username and a numeric ID for the
// same channel are interchangeable. A standalone verification may still
// target a supergroup.
func (s *Server) verificationChannel(ctx context.Context, raw string) (int64, error) {
	target := channelTarget(raw)
	chat, err := s.telegram.GetChat(ctx, target)
	if err != nil {
		return 0, errors.New("无法读取验证频道，请检查目标和 Bot 权限")
	}
	if chat["type"] != "channel" && chat["type"] != "supergroup" {
		return 0, errors.New("验证目标必须是频道或超级群组")
	}
	me, err := s.telegram.GetMe(ctx)
	if err != nil {
		return 0, errors.New("无法确认 Bot 身份")
	}
	id := telegram.Int64(chat["id"])
	if id == 0 {
		return 0, errors.New("无法识别验证频道 ID")
	}
	member, err := s.telegram.GetChatMember(ctx, id, telegram.Int64(me["id"]))
	if err != nil || member["status"] != "administrator" && member["status"] != "creator" {
		return 0, errors.New("Bot 必须是验证频道的管理员才能可靠核验成员")
	}
	return id, nil
}

// Serialize link changes with verification edits (including inherited
// settings) across API instances, without holding a transaction during RPCs.
func (s *Server) lockChannels(w http.ResponseWriter, r *http.Request) (func(), bool) {
	release, err := s.store.DB().AcquireLock(r.Context(), "nmverify_channel_settings", 0)
	if errors.Is(err, database.ErrLockUnavailable) {
		webutil.Detail(w, 409, "正在更新频道设置，请稍后重试")
		return nil, false
	}
	if err != nil {
		internalError(w, err)
		return nil, false
	}
	return release, true
}

func touchesChannel(patch map[string]string, inherit []string) bool {
	_, enabled := patch["require_channel_join"]
	_, target := patch["required_channel_chat_id"]
	for _, key := range inherit {
		if key == "require_channel_join" || key == "required_channel_chat_id" {
			return true
		}
	}
	return enabled || target
}

func (s *Server) validateChannelPatch(ctx context.Context, chatID *int64, patch map[string]string, inherit []string) error {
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
	oldEnabled, oldTarget := values["require_channel_join"], values["required_channel_chat_id"]
	for key, value := range patch {
		values[key] = value
	}
	enabled, target := values["require_channel_join"], values["required_channel_chat_id"]
	var required int64
	if truthy(enabled) {
		required, err = s.verificationChannel(ctx, target)
		if err != nil {
			return err
		}
		if chatID != nil && *chatID != 0 {
			return s.checkLinkedChannel(ctx, *chatID, required)
		}
	}
	if chatID != nil || (enabled == oldEnabled && target == oldTarget) {
		return nil
	}

	// Defaults can change only half of the pair (e.g. a group overrides
	// the switch but inherits the target). Include unseeded groups too.
	groups, err := s.store.QueryMaps(ctx, "SELECT g.chat_id, enabled.value AS enabled, target.value AS target FROM `groups` g "+
		"LEFT JOIN group_settings enabled ON enabled.chat_id=g.chat_id AND enabled.`key`='require_channel_join' AND enabled.is_override=1 "+
		"LEFT JOIN group_settings target ON target.chat_id=g.chat_id AND target.`key`='required_channel_chat_id' AND target.is_override=1 "+
		"WHERE g.chat_id<0 AND COALESCE(g.chat_type,'') IN ('','supergroup')")
	if err != nil {
		return err
	}
	resolved := map[string]int64{target: required}
	for _, g := range groups {
		groupEnabled, groupTarget := enabled, target
		if g["enabled"] != nil {
			groupEnabled = stringValue(g["enabled"])
		}
		if g["target"] != nil {
			groupTarget = stringValue(g["target"])
		}
		switchChanged := g["enabled"] == nil && enabled != oldEnabled
		targetChanged := g["target"] == nil && target != oldTarget
		if !truthy(groupEnabled) || (!switchChanged && !targetChanged) {
			continue
		}
		id := telegram.Int64(g["chat_id"])
		if resolved[groupTarget] == 0 {
			resolved[groupTarget], err = s.verificationChannel(ctx, groupTarget)
			if err != nil {
				return fmt.Errorf("群 %d：%w", id, err)
			}
		}
		if err := s.checkLinkedChannel(ctx, id, resolved[groupTarget]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) checkLinkedChannel(ctx context.Context, groupID, required int64) error {
	group, err := s.telegram.GetChat(ctx, groupID)
	if err != nil {
		return fmt.Errorf("无法读取群 %d 的联动频道，请检查 Bot 权限", groupID)
	}
	if linked := telegram.Int64(group["linked_chat_id"]); linked != 0 && linked != required {
		return fmt.Errorf("群 %d 已联动频道 %d，入群验证必须使用该频道", groupID, linked)
	}
	return nil
}
