package mtproto

import (
	"context"
	"errors"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// ErrHistoryUnavailable means the account cannot look the history up: it
// is not logged in, not in the group, or cannot tell who sent the message.
// The message says why, for the reply in the group.
type ErrHistoryUnavailable struct{ Reason string }

func (e ErrHistoryUnavailable) Error() string { return e.Reason }

const (
	// MaxHistory caps one lookup, so /dban all on a very active member
	// cannot run for hours; another /dban all continues from there.
	MaxHistory = 20000
	// historyPage is the most messages Telegram returns per search.
	historyPage = 100
	// historyLockWait is how long a lookup waits for the account, e.g. while
	// a cleanup reads a group's lists.
	historyLockWait = 60 * time.Second
	// historyTimeout bounds one lookup, connection included.
	historyTimeout = 10 * time.Minute
)

// Active reports whether the account is logged in and the shared Telegram
// app is set. It reads only the database, for a quick answer while a
// command runs.
func (s *Service) Active(ctx context.Context) (bool, error) {
	account, err := s.store.load(ctx)
	return err == nil && account.usable(), err
}

// UserMessages returns the IDs of the latest messages the sender of the
// given message has in a supergroup, newest first: up to limit, or all of
// them (up to MaxHistory) when limit is 0. The account only reads; the
// caller deletes. The message identifies the sender to the account, so it
// must still exist.
func (s *Service) UserMessages(ctx context.Context, chatID, userID, messageID int64, limit int) ([]int64, error) {
	if limit <= 0 || limit > MaxHistory {
		limit = MaxHistory
	}
	release, err := s.lock(ctx, historyLockWait)
	if err != nil {
		return nil, err
	}
	defer release()
	account, err := s.store.load(ctx)
	if err != nil {
		return nil, err
	}
	if account.Status != StatusActive {
		return nil, ErrHistoryUnavailable{"清理账号未登录"}
	}
	if !account.Configured() {
		return nil, ErrHistoryUnavailable{"系统配置中未填写 Telegram API"}
	}
	ctx, cancel := context.WithTimeout(ctx, historyTimeout)
	defer cancel()
	var ids []int64
	err = s.accountConn(ctx, account, func(ctx context.Context, api groupAPI, channels map[int64]int64) error {
		channel, err := channelOf(chatID, channels)
		if err != nil {
			return ErrHistoryUnavailable{"清理账号不在本群"}
		}
		sender, err := messageSender(ctx, api, channel, messageID, userID)
		if err != nil {
			return err
		}
		ids, err = searchFrom(ctx, api, channel, sender, limit)
		return err
	})
	var unavailable ErrHistoryUnavailable
	if errors.As(err, &unavailable) {
		return nil, unavailable
	}
	return ids, err
}

// messageSender finds the sender of a message as the account sees them: an
// account needs a user's access hash to search for their messages.
func messageSender(ctx context.Context, api groupAPI, channel *tg.InputChannel, messageID, userID int64) (*tg.InputPeerUser, error) {
	response, err := api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: channel, ID: []tg.InputMessageClass{&tg.InputMessageID{ID: int(messageID)}}})
	if err != nil {
		return nil, err
	}
	for _, item := range usersOf(response) {
		if user, ok := item.(*tg.User); ok && user.ID == userID {
			return &tg.InputPeerUser{UserID: user.ID, AccessHash: user.AccessHash}, nil
		}
	}
	return nil, ErrHistoryUnavailable{"被回复的消息已不存在，无法定位该用户的历史消息"}
}

// searchFrom pages through a sender's messages in the group, newest first.
func searchFrom(ctx context.Context, api groupAPI, channel *tg.InputChannel, sender *tg.InputPeerUser, limit int) ([]int64, error) {
	peer := &tg.InputPeerChannel{ChannelID: channel.ChannelID, AccessHash: channel.AccessHash}
	var ids []int64
	offsetID := 0
	for len(ids) < limit {
		page := historyPage
		if left := limit - len(ids); left < page {
			page = left
		}
		request := &tg.MessagesSearchRequest{Peer: peer, FromID: sender, Filter: &tg.InputMessagesFilterEmpty{}, OffsetID: offsetID, Limit: page}
		response, err := api.MessagesSearch(ctx, request)
		if wait, flood := tgerr.AsFloodWait(err); flood && wait <= 30*time.Second {
			if err := sleep(ctx, wait+time.Second); err != nil {
				return nil, err
			}
			response, err = api.MessagesSearch(ctx, request)
		}
		if err != nil {
			return nil, err
		}
		messages := messagesOf(response)
		for _, message := range messages {
			if _, empty := message.(*tg.MessageEmpty); !empty {
				ids = append(ids, int64(message.GetID()))
			}
		}
		if len(messages) < page {
			break
		}
		offsetID = messages[len(messages)-1].GetID()
	}
	if len(ids) > limit {
		ids = ids[:limit]
	}
	return ids, nil
}

func messagesOf(response tg.MessagesMessagesClass) []tg.MessageClass {
	switch r := response.(type) {
	case *tg.MessagesChannelMessages:
		return r.Messages
	case *tg.MessagesMessagesSlice:
		return r.Messages
	case *tg.MessagesMessages:
		return r.Messages
	}
	return nil
}

func usersOf(response tg.MessagesMessagesClass) []tg.UserClass {
	switch r := response.(type) {
	case *tg.MessagesChannelMessages:
		return r.Users
	case *tg.MessagesMessagesSlice:
		return r.Users
	case *tg.MessagesMessages:
		return r.Users
	}
	return nil
}
