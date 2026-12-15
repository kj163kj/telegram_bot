package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"telegram-verify/go-backend/internal/configuration"
	"telegram-verify/go-backend/internal/mtproto"
	"telegram-verify/go-backend/internal/telegram"
	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) discussionGroup(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, id) {
		return 0, false
	}
	var exists bool
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM `groups` WHERE chat_id=?)", id).Scan(&exists); err != nil {
		internalError(w, err)
		return 0, false
	}
	if id >= 0 || !exists {
		webutil.Detail(w, 404, "请先选择已管理的超级群")
		return 0, false
	}
	return id, true
}

func (s *Server) getDiscussion(w http.ResponseWriter, r *http.Request) {
	id, ok := s.discussionGroup(w, r)
	if !ok {
		return
	}
	group, err := s.telegram.GetChat(r.Context(), id)
	if err != nil {
		webutil.Detail(w, 502, "无法读取群组，请检查 Bot 权限")
		return
	}
	if group["type"] != "supergroup" {
		webutil.Detail(w, 400, "只有超级群可以作为频道评论区，请先在 Telegram 中升级群组")
		return
	}
	channelID := telegram.Int64(group["linked_chat_id"])
	result := map[string]any{"channel_id": channelID}
	if channelID != 0 {
		if channel, err := s.telegram.GetChat(r.Context(), channelID); err == nil {
			result["title"] = channel["title"]
			result["username"] = channel["username"]
		}
	}
	webutil.JSON(w, 200, result)
}

func (s *Server) setDiscussion(w http.ResponseWriter, r *http.Request) {
	// The shared account may administer channels outside a group admin's scope.
	if !requireSuper(w, r) {
		return
	}
	id, ok := s.discussionGroup(w, r)
	if !ok {
		return
	}
	var p struct {
		Channel         string `json:"channel"`
		Unlink          bool   `json:"unlink"`
		ExpectedVersion *int64 `json:"expected_version"`
	}
	if !decode(w, r, &p) {
		return
	}
	target := strings.TrimSpace(p.Channel)
	if p.ExpectedVersion == nil || target == "" || len(target) > 64 {
		webutil.Detail(w, 400, "请提供频道 ID 或 @用户名及当前配置版本")
		return
	}
	release, ok := s.lockChannels(w, r)
	if !ok {
		return
	}
	defer release()
	ctx := r.Context()
	values, _, version, err := s.store.VersionedSettings(ctx, &id)
	if err != nil {
		internalError(w, err)
		return
	}
	if version != *p.ExpectedVersion {
		configurationError(w, configuration.ErrConflict)
		return
	}
	channelID, err := s.discussionTarget(ctx, id, target, p.Unlink, values)
	if err != nil {
		webutil.Detail(w, 400, err.Error())
		return
	}
	if s.setDiscussionGroup == nil {
		webutil.Detail(w, 503, "Telegram 用户账号不可用，请检查系统配置")
		return
	}
	err = s.setDiscussionGroup(ctx, id, channelID, p.Unlink)
	result := "success"
	if err != nil {
		result = "failed"
	}
	_, _ = s.store.DB().ExecContext(ctx, "INSERT INTO admin_logs (category,event_type,chat_id,actor_user_id,result,details_json) VALUES ('maintenance','channel_discussion',?,?,?,?)", id, currentAdmin(r).ID, result, mustJSON(map[string]any{"channel_id": channelID, "unlink": p.Unlink}))
	for _, known := range []error{mtproto.ErrBusy, mtproto.ErrDiscussionAdmin, mtproto.ErrDiscussionLogin, mtproto.ErrDiscussionHistory, mtproto.ErrDiscussionConflict} {
		if errors.Is(err, known) {
			webutil.Detail(w, 409, known.Error())
			return
		}
	}
	if err != nil {
		webutil.Detail(w, 502, "Telegram 未确认操作结果，请刷新联动状态并检查账号权限")
		return
	}
	webutil.JSON(w, 200, map[string]any{"success": true})
}

func (s *Server) discussionTarget(ctx context.Context, id int64, target string, unlink bool, values map[string]string) (int64, error) {
	group, err := s.telegram.GetChat(ctx, id)
	if err != nil || group["type"] != "supergroup" {
		return 0, errors.New("请确认本群是超级群且 Bot 可以访问")
	}
	linked := telegram.Int64(group["linked_chat_id"])
	if unlink {
		if linked == 0 || target != strconv.FormatInt(linked, 10) {
			return 0, mtproto.ErrDiscussionConflict
		}
		return linked, nil
	}
	if linked != 0 {
		return 0, mtproto.ErrDiscussionConflict
	}
	channel, err := s.telegram.GetChat(ctx, channelTarget(target))
	channelID := telegram.Int64(channel["id"])
	if err != nil || channel["type"] != "channel" || channelID >= 0 {
		return 0, errors.New("请填写有效的频道 ID 或 @用户名，确保 Bot 可以访问频道")
	}
	if telegram.Int64(channel["linked_chat_id"]) != 0 {
		return 0, mtproto.ErrDiscussionConflict
	}
	if truthy(values["require_channel_join"]) {
		required, err := s.verificationChannel(ctx, values["required_channel_chat_id"])
		if err != nil {
			return 0, err
		}
		if required != channelID {
			return 0, fmt.Errorf("已开启加入频道验证，联动频道必须与验证目标 %s 一致", values["required_channel_chat_id"])
		}
	}
	return channelID, nil
}
