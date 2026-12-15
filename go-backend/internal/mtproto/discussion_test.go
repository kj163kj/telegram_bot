package mtproto

import (
	"context"
	"testing"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

type fakeDiscussion struct {
	links   map[int64]int64
	hidden  bool
	request *tg.ChannelsSetDiscussionGroupRequest
	err     error
}

func (f *fakeDiscussion) ChannelsGetFullChannel(_ context.Context, peer tg.InputChannelClass) (*tg.MessagesChatFull, error) {
	id := peer.(*tg.InputChannel).ChannelID
	return &tg.MessagesChatFull{FullChat: &tg.ChannelFull{LinkedChatID: f.links[id], HiddenPrehistory: id == 1 && f.hidden}}, nil
}

func (f *fakeDiscussion) ChannelsSetDiscussionGroup(_ context.Context, req *tg.ChannelsSetDiscussionGroupRequest) (bool, error) {
	f.request = req
	return f.err == nil, f.err
}

func TestChangeDiscussion(t *testing.T) {
	channels := map[int64]int64{1: 11, 2: 22}
	for _, tc := range []struct {
		name   string
		api    fakeDiscussion
		unlink bool
		want   error
	}{
		{"link", fakeDiscussion{}, false, nil},
		{"unlink", fakeDiscussion{links: map[int64]int64{1: 2, 2: 1}}, true, nil},
		{"stale unlink", fakeDiscussion{links: map[int64]int64{1: 2, 2: 3}}, true, ErrDiscussionConflict},
		{"channel taken", fakeDiscussion{links: map[int64]int64{2: 3}}, false, ErrDiscussionConflict},
		{"group taken", fakeDiscussion{links: map[int64]int64{1: 3}}, false, ErrDiscussionConflict},
		{"hidden history", fakeDiscussion{hidden: true}, false, ErrDiscussionHistory},
		{"no permission", fakeDiscussion{err: tgerr.New(400, "CHAT_ADMIN_REQUIRED")}, false, ErrDiscussionAdmin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := changeDiscussion(t.Context(), &tc.api, channels, -1000000000001, -1000000000002, tc.unlink)
			if err != tc.want {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			req := tc.api.request
			if err != nil && tc.api.err == nil {
				if req != nil {
					t.Fatal("attempted unsafe binding")
				}
				return
			}
			if req == nil || req.Broadcast.(*tg.InputChannel).AccessHash != 22 {
				t.Fatal("wrong broadcast")
			}
			if tc.unlink {
				if _, ok := req.Group.(*tg.InputChannelEmpty); !ok {
					t.Fatal("group must be empty to unlink")
				}
			} else if req.Group.(*tg.InputChannel).AccessHash != 11 {
				t.Fatal("wrong group")
			}
		})
	}
}
