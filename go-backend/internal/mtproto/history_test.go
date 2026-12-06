package mtproto

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// fakeHistory is a group's messages as the account reads them: the
// sender's message IDs, newest first, behind Telegram's paging.
type fakeHistory struct {
	fakeGroup
	sender   tg.User
	present  map[int]bool // messages that still exist
	sent     []int        // the sender's message IDs, newest first
	searches []*tg.MessagesSearchRequest
	floods   int
}

func (h *fakeHistory) ChannelsGetMessages(ctx context.Context, request *tg.ChannelsGetMessagesRequest) (tg.MessagesMessagesClass, error) {
	id := request.ID[0].(*tg.InputMessageID).ID
	if !h.present[id] {
		return &tg.MessagesChannelMessages{Messages: []tg.MessageClass{&tg.MessageEmpty{ID: id}}}, nil
	}
	sender := h.sender
	return &tg.MessagesChannelMessages{Messages: []tg.MessageClass{&tg.Message{ID: id}}, Users: []tg.UserClass{&sender}}, nil
}

func (h *fakeHistory) MessagesSearch(ctx context.Context, request *tg.MessagesSearchRequest) (tg.MessagesMessagesClass, error) {
	h.searches = append(h.searches, request)
	if h.floods > 0 {
		h.floods--
		return nil, tgerr.New(420, "FLOOD_WAIT_1")
	}
	from := request.FromID.(*tg.InputPeerUser)
	if from.UserID != h.sender.ID || from.AccessHash != h.sender.AccessHash {
		return &tg.MessagesChannelMessages{}, nil
	}
	page := &tg.MessagesChannelMessages{Count: len(h.sent)}
	for _, id := range h.sent {
		if request.OffsetID != 0 && id >= request.OffsetID {
			continue
		}
		if len(page.Messages) == request.Limit {
			break
		}
		page.Messages = append(page.Messages, &tg.Message{ID: id})
	}
	return page, nil
}

func newHistory(count int) *fakeHistory {
	h := &fakeHistory{sender: tg.User{ID: 77, AccessHash: 7700}, present: map[int]bool{}}
	for id := count; id >= 1; id-- {
		h.sent = append(h.sent, id*10)
		h.present[id*10] = true
	}
	return h
}

var testChannel = &tg.InputChannel{ChannelID: 9, AccessHash: 90}

func TestSearchFromPagesNewestFirst(t *testing.T) {
	h := newHistory(250)
	sender, err := messageSender(context.Background(), h, testChannel, 2500, 77)
	if err != nil || sender.AccessHash != 7700 {
		t.Fatalf("sender %+v err %v", sender, err)
	}
	ids, err := searchFrom(context.Background(), h, testChannel, sender, MaxHistory)
	if err != nil || len(ids) != 250 || ids[0] != 2500 || ids[249] != 10 {
		t.Fatalf("all: %d ids, first %v err %v", len(ids), ids[:1], err)
	}
	if len(h.searches) != 3 || h.searches[1].OffsetID != 1510 {
		t.Fatalf("pages: %d, second offset %d", len(h.searches), h.searches[1].OffsetID)
	}
	h.searches = nil
	ids, err = searchFrom(context.Background(), h, testChannel, sender, 5)
	if err != nil || len(ids) != 5 || ids[4] != 2460 || len(h.searches) != 1 || h.searches[0].Limit != 5 {
		t.Fatalf("latest 5: %v err %v searches %d", ids, err, len(h.searches))
	}
}

func TestSearchFromWaitsOutAShortFloodWait(t *testing.T) {
	h := newHistory(3)
	h.floods = 1
	ids, err := searchFrom(context.Background(), h, testChannel, &tg.InputPeerUser{UserID: 77, AccessHash: 7700}, MaxHistory)
	if err != nil || len(ids) != 3 {
		t.Fatalf("ids %v err %v", ids, err)
	}
}

func TestMessageSenderNeedsTheRepliedMessage(t *testing.T) {
	h := newHistory(3)
	h.present[30] = false
	_, err := messageSender(context.Background(), h, testChannel, 30, 77)
	var unavailable ErrHistoryUnavailable
	if !errors.As(err, &unavailable) {
		t.Fatalf("a deleted message cannot identify the sender: %v", err)
	}
	if _, err := messageSender(context.Background(), h, testChannel, 20, 78); !errors.As(err, &unavailable) {
		t.Fatalf("another sender must not match: %v", err)
	}
}
