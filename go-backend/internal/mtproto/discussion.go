package mtproto

import (
	"context"
	"errors"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// A discussion link is a Telegram setting. Telegram itself forwards and pins
// posts, preserving the original comment threads even when the bot is offline.
func (s *Service) SetDiscussion(ctx context.Context, groupID, channelID int64, unlink bool) error {
	release, err := s.lock(ctx, 0)
	if err != nil {
		return err
	}
	defer release()
	account, err := s.store.load(ctx)
	if err != nil {
		return err
	}
	if !account.usable() {
		return ErrDiscussionLogin
	}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	return s.dial(ctx, account, func(ctx context.Context, client *telegram.Client) error {
		channels, err := dialogChannels(ctx, client.API())
		if err != nil {
			return err
		}
		return changeDiscussion(ctx, client.API(), channels, groupID, channelID, unlink)
	})
}

var (
	ErrDiscussionLogin    = errors.New("请先在总设置 → 系统配置 → 清理账号登录 Telegram 用户账号")
	ErrDiscussionAdmin    = errors.New("请确认清理账号已加入频道和超级群，并在两边拥有管理权限")
	ErrDiscussionHistory  = errors.New("请先在 Telegram 中将群聊历史设置为对新成员可见")
	ErrDiscussionConflict = errors.New("频道或群组的讨论绑定已变化，请刷新后重试，已有绑定需先解除")
)

type discussionAPI interface {
	ChannelsGetFullChannel(context.Context, tg.InputChannelClass) (*tg.MessagesChatFull, error)
	ChannelsSetDiscussionGroup(context.Context, *tg.ChannelsSetDiscussionGroupRequest) (bool, error)
}

func changeDiscussion(ctx context.Context, api discussionAPI, channels map[int64]int64, groupID, channelID int64, unlink bool) error {
	group, err := channelOf(groupID, channels)
	if err != nil {
		return ErrDiscussionAdmin
	}
	channel, err := channelOf(channelID, channels)
	if err != nil {
		return ErrDiscussionAdmin
	}
	// Recheck both ends with the logged-in account immediately before the
	// mutation. Never silently replace an existing discussion group.
	for _, pair := range [][2]*tg.InputChannel{{channel, group}, {group, channel}} {
		result, err := api.ChannelsGetFullChannel(ctx, pair[0])
		if err != nil {
			return discussionError(err)
		}
		info, ok := result.FullChat.(*tg.ChannelFull)
		if !ok || (!unlink && info.LinkedChatID != 0) || (unlink && info.LinkedChatID != pair[1].ChannelID) {
			return ErrDiscussionConflict
		}
		if !unlink && pair[0] == group && info.HiddenPrehistory {
			return ErrDiscussionHistory
		}
	}
	req := &tg.ChannelsSetDiscussionGroupRequest{Broadcast: channel, Group: group}
	if unlink {
		req.Group = &tg.InputChannelEmpty{}
	}
	ok, err := api.ChannelsSetDiscussionGroup(ctx, req)
	if err != nil {
		return discussionError(err)
	}
	if !ok {
		return ErrDiscussionConflict
	}
	return nil
}

func discussionError(err error) error {
	switch {
	case tgerr.Is(err, "CHAT_ADMIN_REQUIRED", "CHAT_WRITE_FORBIDDEN", "CHANNEL_PRIVATE"):
		return ErrDiscussionAdmin
	case tgerr.Is(err, "MEGAGROUP_PREHISTORY_HIDDEN"):
		return ErrDiscussionHistory
	case tgerr.Is(err, "LINK_NOT_MODIFIED"):
		return ErrDiscussionConflict
	}
	return err
}
