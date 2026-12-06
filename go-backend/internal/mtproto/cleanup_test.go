package mtproto

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// fakeGroup is a supergroup: who is a member, who is in the removed users
// list, and every ban change made to it.
type fakeGroup struct {
	members  []fakeMember
	removed  []fakeMember
	edits    []fakeEdit
	failEdit map[int64]error
	floods   int // flood waits to answer before the next edit succeeds
	pageSize int
}

type fakeMember struct {
	user  tg.User
	admin bool
}

type fakeEdit struct {
	userID int64
	hash   int64
	banned bool
}

func (g *fakeGroup) ChannelsGetParticipants(ctx context.Context, request *tg.ChannelsGetParticipantsRequest) (tg.ChannelsChannelParticipantsClass, error) {
	list := g.members
	if _, ok := request.Filter.(*tg.ChannelParticipantsKicked); ok {
		list = g.removed
	}
	limit := request.Limit
	if g.pageSize > 0 && g.pageSize < limit {
		limit = g.pageSize
	}
	page := &tg.ChannelsChannelParticipants{Count: len(list)}
	for i := request.Offset; i < len(list) && i < request.Offset+limit; i++ {
		member := list[i]
		user := member.user
		page.Users = append(page.Users, &user)
		switch {
		case request.Filter.TypeID() == (&tg.ChannelParticipantsKicked{}).TypeID():
			page.Participants = append(page.Participants, &tg.ChannelParticipantBanned{Peer: &tg.PeerUser{UserID: user.ID}, BannedRights: tg.ChatBannedRights{ViewMessages: true}})
		case member.admin:
			page.Participants = append(page.Participants, &tg.ChannelParticipantAdmin{UserID: user.ID})
		default:
			page.Participants = append(page.Participants, &tg.ChannelParticipant{UserID: user.ID})
		}
	}
	return page, nil
}

func (g *fakeGroup) ChannelsEditBanned(ctx context.Context, request *tg.ChannelsEditBannedRequest) (tg.UpdatesClass, error) {
	peer := request.Participant.(*tg.InputPeerUser)
	if g.floods > 0 {
		g.floods--
		return nil, tgerr.New(420, "FLOOD_WAIT_1")
	}
	if err := g.failEdit[peer.UserID]; err != nil {
		return nil, err
	}
	g.edits = append(g.edits, fakeEdit{peer.UserID, peer.AccessHash, request.BannedRights.ViewMessages})
	return &tg.Updates{}, nil
}

func person(id int64, deleted bool) fakeMember {
	return fakeMember{user: tg.User{ID: id, AccessHash: id * 10, Deleted: deleted, FirstName: "User"}}
}

func noPause(t *testing.T) {
	previous := actionPause
	actionPause = 0
	t.Cleanup(func() { actionPause = previous })
}

func TestCleanGroupClearsDeletedAccountsFromBothLists(t *testing.T) {
	noPause(t)
	group := &fakeGroup{pageSize: 2}
	group.removed = []fakeMember{person(1, true), person(2, false), person(3, true), person(4, false), person(5, true)}
	deletedAdmin := person(13, true)
	deletedAdmin.admin = true
	group.members = []fakeMember{person(11, false), person(12, true), deletedAdmin, person(14, true)}
	var recorded []action
	result, err := cleanGroup(context.Background(), group, &tg.InputChannel{ChannelID: 9}, func(item action) error {
		recorded = append(recorded, item)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := outcome{RemovedChecked: 5, MembersChecked: 4, Unbanned: 3, Kicked: 2}
	if result != want {
		t.Fatalf("outcome %+v, want %+v", result, want)
	}
	// Every removed deleted account is unbanned, though unbanning shifts the
	// pages: the list was read in full first. Deleted members are banned then
	// unbanned; a deleted administrator is left alone.
	wantEdits := []fakeEdit{{1, 10, false}, {3, 30, false}, {5, 50, false}, {12, 120, true}, {12, 120, false}, {14, 140, true}, {14, 140, false}}
	if len(group.edits) != len(wantEdits) {
		t.Fatalf("edits %+v", group.edits)
	}
	for i := range wantEdits {
		if group.edits[i] != wantEdits[i] {
			t.Fatalf("edit %d = %+v, want %+v", i, group.edits[i], wantEdits[i])
		}
	}
	if len(recorded) != 5 || recorded[0].Kind != ActionUnban || recorded[4].Kind != ActionKick || recorded[4].UserID != 14 {
		t.Fatalf("recorded %+v", recorded)
	}
}

func TestCleanGroupGoesOnAfterOneUserIsRefused(t *testing.T) {
	noPause(t)
	group := &fakeGroup{failEdit: map[int64]error{1: tgerr.New(400, "USER_ADMIN_INVALID")}}
	group.removed = []fakeMember{person(1, true), person(2, true)}
	var recorded []action
	result, err := cleanGroup(context.Background(), group, &tg.InputChannel{}, func(item action) error {
		recorded = append(recorded, item)
		return nil
	})
	if err != nil || result.Unbanned != 1 || len(recorded) != 2 || recorded[0].Err == nil || recorded[1].Err != nil {
		t.Fatalf("result %+v err %v recorded %+v", result, err, recorded)
	}
}

func TestCleanGroupStopsWithoutBanRights(t *testing.T) {
	noPause(t)
	group := &fakeGroup{failEdit: map[int64]error{1: tgerr.New(400, "CHAT_ADMIN_REQUIRED")}}
	group.removed = []fakeMember{person(1, true), person(2, true)}
	calls := 0
	_, err := cleanGroup(context.Background(), group, &tg.InputChannel{}, func(action) error { calls++; return nil })
	if !tgerr.Is(err, "CHAT_ADMIN_REQUIRED") || calls != 1 || len(group.edits) != 0 {
		t.Fatalf("err %v calls %d edits %+v", err, calls, group.edits)
	}
}

func TestCleanGroupWaitsOutAShortFloodWait(t *testing.T) {
	previous := actionPause
	actionPause = time.Millisecond
	t.Cleanup(func() { actionPause = previous })
	group := &fakeGroup{floods: 1}
	group.removed = []fakeMember{person(1, true)}
	started := time.Now()
	result, err := cleanGroup(context.Background(), group, &tg.InputChannel{}, func(action) error { return nil })
	if err != nil || result.Unbanned != 1 {
		t.Fatalf("result %+v err %v", result, err)
	}
	if time.Since(started) < time.Second {
		t.Fatal("the flood wait was not obeyed")
	}
}

func TestCleanGroupStopsOnARecordingFailure(t *testing.T) {
	noPause(t)
	group := &fakeGroup{}
	group.removed = []fakeMember{person(1, true), person(2, true)}
	stop := errors.New("database down")
	_, err := cleanGroup(context.Background(), group, &tg.InputChannel{}, func(action) error { return stop })
	if !errors.Is(err, stop) || len(group.edits) != 1 {
		t.Fatalf("err %v edits %+v", err, group.edits)
	}
}

func TestTruncateKeepsWholeCharacters(t *testing.T) {
	if got := truncate("验证码不正确", 4); got != "验" {
		t.Fatalf("truncate = %q", got)
	}
}
