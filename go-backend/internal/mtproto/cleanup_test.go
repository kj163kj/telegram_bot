package mtproto

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// fakeGroup is what the account reads: the members and the removed users.
type fakeGroup struct {
	members  []fakeMember
	removed  []fakeMember
	pageSize int
	listErr  error
}

type fakeMember struct {
	user  tg.User
	admin bool
}

func (g *fakeGroup) ChannelsGetParticipants(ctx context.Context, request *tg.ChannelsGetParticipantsRequest) (tg.ChannelsChannelParticipantsClass, error) {
	if g.listErr != nil {
		return nil, g.listErr
	}
	_, kicked := request.Filter.(*tg.ChannelParticipantsKicked)
	list := g.members
	if kicked {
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
		case kicked:
			page.Participants = append(page.Participants, &tg.ChannelParticipantBanned{Peer: &tg.PeerUser{UserID: user.ID}, BannedRights: tg.ChatBannedRights{ViewMessages: true}})
		case member.admin:
			page.Participants = append(page.Participants, &tg.ChannelParticipantAdmin{UserID: user.ID})
		default:
			page.Participants = append(page.Participants, &tg.ChannelParticipant{UserID: user.ID})
		}
	}
	return page, nil
}

func (g *fakeGroup) ChannelsGetMessages(context.Context, *tg.ChannelsGetMessagesRequest) (tg.MessagesMessagesClass, error) {
	return nil, errors.New("not used by the cleanup")
}

func (g *fakeGroup) MessagesSearch(context.Context, *tg.MessagesSearchRequest) (tg.MessagesMessagesClass, error) {
	return nil, errors.New("not used by the cleanup")
}

// cleanGroup runs both halves of a group's cleanup, as RunDue does: the
// account lists, then the bot removes.
func cleanGroup(ctx context.Context, api groupAPI, channel tg.InputChannelClass, chatID int64, remover Remover, record func(action) error) (outcome, error) {
	found, err := listDeleted(ctx, api, channel)
	if err != nil {
		return outcome{RemovedChecked: found.removedChecked, MembersChecked: found.membersChecked}, err
	}
	found.chatID = chatID
	return removeDeleted(ctx, found, remover, record)
}

// fakeRemover stands for the bot: it records each removal it is asked for.
type fakeRemover struct {
	calls []removal
	fail  map[int64]error
	// onRemove, when set, changes the group as the bot's action would.
	onRemove func(kind string, userID int64)
}

type removal struct {
	kind           string
	chatID, userID int64
}

func (r *fakeRemover) Unban(ctx context.Context, chatID, userID int64) error {
	return r.do(ActionUnban, chatID, userID)
}

func (r *fakeRemover) Kick(ctx context.Context, chatID, userID int64) error {
	return r.do(ActionKick, chatID, userID)
}

func (r *fakeRemover) do(kind string, chatID, userID int64) error {
	r.calls = append(r.calls, removal{kind, chatID, userID})
	if err := r.fail[userID]; err != nil {
		return err
	}
	if r.onRemove != nil {
		r.onRemove(kind, userID)
	}
	return nil
}

func person(id int64, deleted bool) fakeMember {
	return fakeMember{user: tg.User{ID: id, AccessHash: id * 10, Deleted: deleted, FirstName: "User"}}
}

func noPause(t *testing.T) {
	previous := actionPause
	actionPause = 0
	t.Cleanup(func() { actionPause = previous })
}

func TestCleanGroupHasTheBotClearDeletedAccounts(t *testing.T) {
	noPause(t)
	group := &fakeGroup{pageSize: 2}
	group.removed = []fakeMember{person(1, true), person(2, false), person(3, true), person(4, false), person(5, true)}
	deletedAdmin := person(13, true)
	deletedAdmin.admin = true
	group.members = []fakeMember{person(11, false), person(12, true), deletedAdmin, person(14, true)}
	// Unbanning shrinks the removed users list as Telegram would: the list
	// was read in full first, so no deleted account is skipped.
	remover := &fakeRemover{onRemove: func(kind string, userID int64) {
		if kind != ActionUnban {
			return
		}
		for i, member := range group.removed {
			if member.user.ID == userID {
				group.removed = append(group.removed[:i], group.removed[i+1:]...)
				return
			}
		}
	}}
	var recorded []action
	result, err := cleanGroup(context.Background(), group, &tg.InputChannel{ChannelID: 9}, -1000000000009, remover, func(item action) error {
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
	wantCalls := []removal{{ActionUnban, -1000000000009, 1}, {ActionUnban, -1000000000009, 3}, {ActionUnban, -1000000000009, 5}, {ActionKick, -1000000000009, 12}, {ActionKick, -1000000000009, 14}}
	if len(remover.calls) != len(wantCalls) {
		t.Fatalf("removals %+v", remover.calls)
	}
	for i := range wantCalls {
		if remover.calls[i] != wantCalls[i] {
			t.Fatalf("removal %d = %+v, want %+v", i, remover.calls[i], wantCalls[i])
		}
	}
	if len(recorded) != 5 || recorded[0].Kind != ActionUnban || recorded[4].Kind != ActionKick || recorded[4].UserID != 14 {
		t.Fatalf("recorded %+v", recorded)
	}
}

func TestCleanGroupGoesOnAfterOneUserIsRefused(t *testing.T) {
	noPause(t)
	group := &fakeGroup{}
	group.removed = []fakeMember{person(1, true), person(2, true)}
	remover := &fakeRemover{fail: map[int64]error{1: errors.New("Bad Request: PARTICIPANT_ID_INVALID")}}
	var recorded []action
	result, err := cleanGroup(context.Background(), group, &tg.InputChannel{}, -1, remover, func(item action) error {
		recorded = append(recorded, item)
		return nil
	})
	if err != nil || result.Unbanned != 1 || len(recorded) != 2 || recorded[0].Err == nil || recorded[1].Err != nil {
		t.Fatalf("result %+v err %v recorded %+v", result, err, recorded)
	}
}

func TestCleanGroupStopsWhenTheBotCannotBan(t *testing.T) {
	noPause(t)
	group := &fakeGroup{}
	group.removed = []fakeMember{person(1, true), person(2, true)}
	denied := StopGroupError{errors.New("Bad Request: not enough rights")}
	remover := &fakeRemover{fail: map[int64]error{1: denied}}
	calls := 0
	_, err := cleanGroup(context.Background(), group, &tg.InputChannel{}, -1, remover, func(action) error { calls++; return nil })
	var stop StopGroupError
	if !errors.As(err, &stop) || calls != 1 || len(remover.calls) != 1 {
		t.Fatalf("err %v calls %d removals %+v", err, calls, remover.calls)
	}
}

func TestCleanGroupStopsWhenTheAccountCannotRead(t *testing.T) {
	noPause(t)
	group := &fakeGroup{listErr: tgerr.New(400, "CHAT_ADMIN_REQUIRED")}
	remover := &fakeRemover{}
	_, err := cleanGroup(context.Background(), group, &tg.InputChannel{}, -1, remover, func(action) error { return nil })
	if !tgerr.Is(err, "CHAT_ADMIN_REQUIRED") || len(remover.calls) != 0 {
		t.Fatalf("err %v removals %+v", err, remover.calls)
	}
}

func TestCleanGroupStopsOnARecordingFailure(t *testing.T) {
	noPause(t)
	group := &fakeGroup{}
	group.removed = []fakeMember{person(1, true), person(2, true)}
	remover := &fakeRemover{}
	stop := errors.New("database down")
	_, err := cleanGroup(context.Background(), group, &tg.InputChannel{}, -1, remover, func(action) error { return stop })
	if !errors.Is(err, stop) || len(remover.calls) != 1 {
		t.Fatalf("err %v removals %+v", err, remover.calls)
	}
}

func TestTruncateKeepsWholeCharacters(t *testing.T) {
	if got := truncate("验证码不正确", 4); got != "验" {
		t.Fatalf("truncate = %q", got)
	}
}
