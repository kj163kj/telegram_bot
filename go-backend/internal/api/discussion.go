package api

import (
	"context"
	"net/http"
	"strings"

	"telegram-verify/go-backend/internal/discussion"
	"telegram-verify/go-backend/internal/telegram"
	webutil "telegram-verify/go-backend/internal/web"
)

// Telegram owns the relationship. Read linked_chat_id on every request
// so a change in the client never needs a second binding in our database.
func (s *Server) discussionPair(w http.ResponseWriter, r *http.Request) (int64, int64, bool) {
	id, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, id) {
		return 0, 0, false
	}
	var exists bool
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM `groups` WHERE chat_id=?)", id).Scan(&exists); err != nil {
		internalError(w, err)
		return 0, 0, false
	}
	if id >= 0 || !exists {
		webutil.Detail(w, 404, "请先选择已管理的超级群")
		return 0, 0, false
	}
	group, err := s.telegram.GetChat(r.Context(), id)
	if err != nil {
		webutil.Detail(w, 502, "无法读取群组，请检查 Bot 权限")
		return 0, 0, false
	}
	if group["type"] != "supergroup" {
		webutil.Detail(w, 400, "只有超级群可以作为频道评论区，请先在 Telegram 中升级群组")
		return 0, 0, false
	}
	return id, telegram.Int64(group["linked_chat_id"]), true
}

func (s *Server) getDiscussion(w http.ResponseWriter, r *http.Request) {
	id, channelID, ok := s.discussionPair(w, r)
	if !ok {
		return
	}
	values, _, _, err := s.store.VersionedSettings(r.Context(), &id)
	if err != nil {
		internalError(w, err)
		return
	}
	required := truthy(values["require_channel_join"])
	result := map[string]any{"channel_id": channelID, "require_channel_join": required}
	if required {
		target := strings.TrimSpace(values["required_channel_chat_id"])
		result["required_channel_chat_id"] = target
		if channelID != 0 {
			// Omit the comparison when Telegram cannot resolve a username.
			if numeric, ok := channelTarget(target).(int64); ok {
				result["verification_matches"] = numeric == channelID
			} else if chat, err := s.telegram.GetChat(r.Context(), target); err == nil {
				result["verification_matches"] = telegram.Int64(chat["id"]) == channelID
			}
		}
	}
	if channelID != 0 {
		options, version, err := discussion.Load(r.Context(), s.store.DB(), id, channelID)
		if err != nil {
			internalError(w, err)
			return
		}
		result["settings"], result["version"] = options, version
		if channel, err := s.telegram.GetChat(r.Context(), channelID); err == nil {
			result["title"] = channel["title"]
			result["username"] = channel["username"]
		}
	}
	webutil.JSON(w, 200, result)
}

// A group-only administrator has no implied right to edit the linked
// channel's posts. Never accept a target channel supplied by the browser.
func (s *Server) saveDiscussion(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var p struct {
		ChannelID              int64                `json:"channel_id"`
		ConfirmDisableComments bool                 `json:"confirm_disable_comments"`
		Version                *int64               `json:"expected_version"`
		Settings               *discussion.Settings `json:"settings"`
	}
	// Older clients omit comments_enabled. Omission must never trigger a deletion.
	p.Settings = &discussion.Settings{CommentsEnabled: true}
	if !decode(w, r, &p) {
		return
	}
	if p.ChannelID >= 0 || p.Version == nil || *p.Version < 0 || p.Settings == nil {
		webutil.Detail(w, 400, "请刷新并提交完整的频道联动设置")
		return
	}
	if err := p.Settings.Validate(); err != nil {
		webutil.Detail(w, 400, err.Error())
		return
	}
	id, channelID, ok := s.discussionPair(w, r)
	if !ok {
		return
	}
	if channelID != p.ChannelID {
		webutil.Detail(w, 409, "Telegram 关联频道已变化，请刷新联动状态")
		return
	}
	if p.Settings.Enabled && !p.Settings.CommentsEnabled && !p.ConfirmDisableComments {
		current, version, err := discussion.Load(r.Context(), s.store.DB(), id, channelID)
		if err != nil {
			internalError(w, err)
			return
		}
		if version != *p.Version {
			webutil.Detail(w, 409, "配置已被修改，请刷新后重新提交")
			return
		}
		if !current.Enabled || current.CommentsEnabled {
			webutil.Detail(w, 400, "关闭评论会删除新帖在群内的自动转发副本，请先确认")
			return
		}
	}
	if p.Settings.Enabled {
		if msg := s.discussionPermissionError(r.Context(), id, channelID, *p.Settings); msg != "" {
			webutil.Detail(w, 400, msg)
			return
		}
	}
	if err := discussion.Save(r.Context(), s.store.DB(), id, channelID, *p.Version, currentAdmin(r).ID, *p.Settings); err != nil {
		configurationError(w, err)
		return
	}
	webutil.JSON(w, 200, map[string]any{"settings": p.Settings, "version": *p.Version + 1})
}

func (s *Server) discussionPermissionError(ctx context.Context, groupID, channelID int64, options discussion.Settings) string {
	if options.CommentsEnabled && !options.ButtonsEnabled && options.AutoPin {
		return ""
	}
	me, err := s.telegram.GetMe(ctx)
	if err != nil || telegram.Int64(me["id"]) == 0 {
		return "无法确认 Bot 身份"
	}
	has := func(id int64, right string) bool {
		member, err := s.telegram.GetChatMember(ctx, id, telegram.Int64(me["id"]))
		return err == nil && (member["status"] == "creator" || member["status"] == "administrator" && member[right] == true)
	}
	if !options.CommentsEnabled && !has(groupID, "can_delete_messages") {
		return "关闭新帖评论需要 Bot 在群内拥有删除消息权限"
	}
	if options.CommentsEnabled && !options.AutoPin && !has(groupID, "can_pin_messages") {
		return "取消自动置顶需要 Bot 在群内拥有置顶消息权限"
	}
	if options.ButtonsEnabled && !has(channelID, "can_edit_messages") {
		return "添加帖子按钮需要 Bot 在频道拥有编辑消息权限"
	}
	return ""
}
