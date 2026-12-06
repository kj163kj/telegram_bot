package mtproto

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/query"
	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"telegram-verify/go-backend/internal/store"
)

// groupAPI is the part of the Telegram API the account uses. It only reads:
// a group's lists for the cleanup, and a member's messages for /dban.
// *tg.Client implements it; tests use a fake.
type groupAPI interface {
	ChannelsGetParticipants(ctx context.Context, request *tg.ChannelsGetParticipantsRequest) (tg.ChannelsChannelParticipantsClass, error)
	ChannelsGetMessages(ctx context.Context, request *tg.ChannelsGetMessagesRequest) (tg.MessagesMessagesClass, error)
	MessagesSearch(ctx context.Context, request *tg.MessagesSearchRequest) (tg.MessagesMessagesClass, error)
}

// Remover carries out the removals through the bot (Bot API), so the user
// account never changes a group. An error ends that one user's removal,
// unless wrapped by StopGroup or StopRun.
type Remover interface {
	// Unban lifts a ban, which clears the account from the removed users list.
	Unban(ctx context.Context, chatID, userID int64) error
	// Kick removes a member without leaving it in the removed users list.
	Kick(ctx context.Context, chatID, userID int64) error
}

// StopGroupError ends a group's cleanup, for example without ban rights.
type StopGroupError struct{ Err error }

func (e StopGroupError) Error() string { return e.Err.Error() }
func (e StopGroupError) Unwrap() error { return e.Err }

// StopRunError ends the whole run, for example on a rate limit.
type StopRunError struct{ Err error }

func (e StopRunError) Error() string { return e.Err.Error() }
func (e StopRunError) Unwrap() error { return e.Err }

// Cleanup actions.
const (
	ActionUnban = "unban" // a deleted account cleared from the removed users list
	ActionKick  = "kick"  // a deleted account removed from the members
)

const (
	pageSize = 200
	// runTimeout bounds one cleanup run across all due groups.
	runTimeout = 30 * time.Minute
	// failedRetry is how soon a failed group is tried again.
	failedRetry = time.Hour
)

// actionPause spaces the removals, as the reference script spaces its
// requests, so a long list stays clear of Telegram's limits.
var actionPause = 500 * time.Millisecond

type action struct {
	UserID int64
	Kind   string
	Err    error
}

type outcome struct {
	RemovedChecked, MembersChecked, Unbanned, Kicked int
}

type listed struct {
	user  *tg.User
	admin bool
}

// listing is what the account found in one group: the deleted accounts in
// its removed users list and among its members (administrators excluded).
type listing struct {
	chatID                         int64
	removedChecked, membersChecked int
	removed, members               []int64
	err                            error
}

// listDeleted reads a supergroup's removed users and members and keeps the
// deleted accounts. Each list is read in full before anything changes it:
// removals shift the paging offsets.
func listDeleted(ctx context.Context, api groupAPI, channel tg.InputChannelClass) (listing, error) {
	var result listing
	removed, err := listParticipants(ctx, api, channel, &tg.ChannelParticipantsKicked{})
	if err != nil {
		return result, err
	}
	result.removedChecked = len(removed)
	for _, item := range removed {
		if item.user.Deleted {
			result.removed = append(result.removed, item.user.ID)
		}
	}
	members, err := listParticipants(ctx, api, channel, &tg.ChannelParticipantsRecent{})
	if err != nil {
		return result, err
	}
	result.membersChecked = len(members)
	for _, item := range members {
		if item.user.Deleted && !item.admin {
			result.members = append(result.members, item.user.ID)
		}
	}
	return result, nil
}

// removeDeleted has the bot lift the ban of the deleted removed users and
// remove the deleted members the account found. Each removal is passed to
// record. A failure about one user is recorded and the cleanup goes on.
func removeDeleted(ctx context.Context, found listing, remover Remover, record func(action) error) (outcome, error) {
	result := outcome{RemovedChecked: found.removedChecked, MembersChecked: found.membersChecked}
	for _, userID := range found.removed {
		if err := sleep(ctx, actionPause); err != nil {
			return result, err
		}
		err := remover.Unban(ctx, found.chatID, userID)
		if err := settle(record, action{userID, ActionUnban, err}); err != nil {
			return result, err
		}
		if err == nil {
			result.Unbanned++
		}
	}
	for _, userID := range found.members {
		if err := sleep(ctx, actionPause); err != nil {
			return result, err
		}
		err := remover.Kick(ctx, found.chatID, userID)
		if err := settle(record, action{userID, ActionKick, err}); err != nil {
			return result, err
		}
		if err == nil {
			result.Kicked++
		}
	}
	return result, nil
}

// settle records an action and decides whether its failure stops the run.
func settle(record func(action) error, item action) error {
	if err := record(item); err != nil {
		return err
	}
	var group StopGroupError
	var run StopRunError
	if errors.As(item.Err, &group) || errors.As(item.Err, &run) || errors.Is(item.Err, context.Canceled) || errors.Is(item.Err, context.DeadlineExceeded) {
		return item.Err
	}
	return nil
}

func listParticipants(ctx context.Context, api groupAPI, channel tg.InputChannelClass, filter tg.ChannelParticipantsFilterClass) ([]listed, error) {
	var result []listed
	for offset := 0; ; {
		response, err := api.ChannelsGetParticipants(ctx, &tg.ChannelsGetParticipantsRequest{Channel: channel, Filter: filter, Offset: offset, Limit: pageSize})
		if err != nil {
			return nil, err
		}
		page, ok := response.(*tg.ChannelsChannelParticipants)
		if !ok {
			return result, nil
		}
		users := make(map[int64]*tg.User, len(page.Users))
		for _, item := range page.Users {
			if user, ok := item.(*tg.User); ok {
				users[user.ID] = user
			}
		}
		for _, participant := range page.Participants {
			id, admin := participantUser(participant)
			if user := users[id]; user != nil {
				result = append(result, listed{user, admin})
			}
		}
		offset += len(page.Participants)
		if len(page.Participants) == 0 || offset >= page.Count {
			return result, nil
		}
	}
}

func participantUser(participant tg.ChannelParticipantClass) (int64, bool) {
	switch p := participant.(type) {
	case *tg.ChannelParticipant:
		return p.UserID, false
	case *tg.ChannelParticipantSelf:
		return p.UserID, false
	case *tg.ChannelParticipantCreator:
		return p.UserID, true
	case *tg.ChannelParticipantAdmin:
		return p.UserID, true
	case *tg.ChannelParticipantBanned:
		if peer, ok := p.Peer.(*tg.PeerUser); ok {
			return peer.UserID, false
		}
	case *tg.ChannelParticipantLeft:
		if peer, ok := p.Peer.(*tg.PeerUser); ok {
			return peer.UserID, false
		}
	}
	return 0, false
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// accountConn connects the account and runs fn with the API and the
// supergroups the account belongs to (channel ID -> access hash).
type accountConn func(ctx context.Context, account Account, fn func(ctx context.Context, api groupAPI, channels map[int64]int64) error) error

func (s *Service) connectAccount(ctx context.Context, account Account, fn func(context.Context, groupAPI, map[int64]int64) error) error {
	return s.dial(ctx, account, func(ctx context.Context, client *telegram.Client) error {
		channels, err := dialogChannels(ctx, client.API())
		if err != nil {
			return err
		}
		return fn(ctx, client.API(), channels)
	})
}

// dialogChannels maps the supergroups in the account's chat list, archived
// ones included, to their access hashes.
func dialogChannels(ctx context.Context, api *tg.Client) (map[int64]int64, error) {
	channels := map[int64]int64{}
	collect := func(ctx context.Context, elem dialogs.Elem) error {
		if peer, ok := elem.Peer.(*tg.InputPeerChannel); ok {
			channels[peer.ChannelID] = peer.AccessHash
		}
		return nil
	}
	if err := query.NewQuery(api).Dialogs().GetDialogs().BatchSize(100).ForEach(ctx, collect); err != nil {
		return nil, err
	}
	if err := query.NewQuery(api).Dialogs().GetDialogs().FolderID(1).BatchSize(100).ForEach(ctx, collect); err != nil {
		return nil, err
	}
	return channels, nil
}

// RunDue cleans every group whose cleanup is due. It returns at once when
// no group is due, the account is not logged in, or it is busy. The account
// is held only while it reads the lists; the bot's removals follow after it
// is released, so a /dban history lookup does not wait for them.
func (s *Service) RunDue(ctx context.Context, data *store.Store, remover Remover) error {
	due, err := s.dueGroups(ctx, data)
	if err != nil || len(due) == 0 {
		return err
	}
	runCtx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	found, err := s.listDue(runCtx, due)
	if err != nil || found == nil {
		return err
	}
	for _, group := range found {
		if err := s.finishGroup(runCtx, group, remover); err != nil {
			return err
		}
	}
	return nil
}

// listDue reads every due group's lists under the account lock. A nil
// result means the account is busy or not logged in.
func (s *Service) listDue(ctx context.Context, due []int64) ([]listing, error) {
	release, err := s.lock(ctx, 0)
	if errors.Is(err, ErrBusy) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer release()
	account, err := s.store.load(ctx)
	if err != nil || account.Status != StatusActive {
		return nil, err
	}
	var found []listing
	err = s.accountConn(ctx, account, func(ctx context.Context, api groupAPI, channels map[int64]int64) error {
		for _, chatID := range due {
			if _, err := s.db.ExecContext(ctx, `INSERT INTO deleted_cleanup_runs (chat_id,started_at,status) VALUES (?,UTC_TIMESTAMP(),'running')
ON DUPLICATE KEY UPDATE started_at=UTC_TIMESTAMP(),status='running',requested_at=NULL`, chatID); err != nil {
				return err
			}
			group := listing{chatID: chatID}
			channel, err := channelOf(chatID, channels)
			if err == nil {
				group, err = listDeleted(ctx, api, channel)
				group.chatID = chatID
			}
			// Telegram limits, a lost login or a lost connection stop the run;
			// anything else concerns this group only.
			if _, flood := tgerr.AsFloodWait(err); flood || auth.IsUnauthorized(err) || ctx.Err() != nil {
				found = append(found, listing{chatID: chatID, err: err})
				return err
			}
			group.err = err
			found = append(found, group)
		}
		return nil
	})
	if auth.IsUnauthorized(err) {
		return found, s.store.signedOut(ctx, "Telegram 用户账号的登录已失效（可能已在其他设备上被移除），请在总设置中重新登录")
	}
	if err != nil {
		s.store.fail(ctx, describe(err))
		// Groups listed before the failure are still cleaned; the one that
		// failed is recorded as failed.
		if len(found) == 0 || found[len(found)-1].err == nil {
			return found, err
		}
	}
	return found, nil
}

// channelOf turns a supergroup's chat ID (-100 followed by the channel ID)
// into the channel the account knows, if it is in the group.
func channelOf(chatID int64, channels map[int64]int64) (*tg.InputChannel, error) {
	channelID := -chatID - 1_000_000_000_000
	if channelID <= 0 {
		return nil, ErrHistoryUnavailable{"只有超级群可以使用"}
	}
	accessHash, ok := channels[channelID]
	if !ok {
		return nil, ErrHistoryUnavailable{"Telegram 用户账号不在这个群里，请把它拉进群并设为管理员（查看已移除用户需要管理员身份）"}
	}
	return &tg.InputChannel{ChannelID: channelID, AccessHash: accessHash}, nil
}

// finishGroup has the bot remove what was found in one group and records
// the run. It returns an error only when the run cannot go on.
func (s *Service) finishGroup(ctx context.Context, found listing, remover Remover) error {
	finish := func(result outcome, failure error) error {
		status, detail := "done", any(nil)
		if failure != nil {
			status, detail = "failed", truncate(describe(failure), 2000)
		}
		_, err := s.db.ExecContext(ctx, "UPDATE deleted_cleanup_runs SET finished_at=UTC_TIMESTAMP(),status=?,removed_checked=?,members_checked=?,unbanned=?,kicked=?,last_error=? WHERE chat_id=?",
			status, result.RemovedChecked, result.MembersChecked, result.Unbanned, result.Kicked, detail, found.chatID)
		return err
	}
	if found.err != nil {
		return finish(outcome{RemovedChecked: found.removedChecked, MembersChecked: found.membersChecked}, found.err)
	}
	record := func(item action) error {
		status, detail := "done", any(nil)
		if item.Err != nil {
			status, detail = "failed", truncate(describe(item.Err), 2000)
		}
		_, err := s.db.ExecContext(ctx, "INSERT INTO deleted_account_cleanups (chat_id,user_id,action,status,error) VALUES (?,?,?,?,?)", found.chatID, item.UserID, item.Kind, status, detail)
		return err
	}
	result, err := removeDeleted(ctx, found, remover, record)
	if finishErr := finish(result, err); finishErr != nil {
		return finishErr
	}
	if err == nil {
		slog.Info("deleted account cleanup finished", "chat_id", found.chatID, "unbanned", result.Unbanned, "kicked", result.Kicked)
		return nil
	}
	// The bot's missing rights in one group do not stop the others; its rate
	// limits or a lost connection stop the run.
	var run StopRunError
	if errors.As(err, &run) || ctx.Err() != nil {
		return err
	}
	return nil
}

// dueGroups lists the enabled groups with the cleanup on whose next run is
// due: requested now, never run, failed an hour ago, or past the interval.
func (s *Service) dueGroups(ctx context.Context, data *store.Store) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.chat_id,r.requested_at IS NOT NULL,COALESCE(r.status,''),
	COALESCE(TIMESTAMPDIFF(SECOND,COALESCE(r.finished_at,r.started_at),UTC_TIMESTAMP()),-1)
FROM `+"`groups`"+` g LEFT JOIN deleted_cleanup_runs r ON r.chat_id=g.chat_id WHERE g.enabled=1 AND g.chat_id<0 ORDER BY g.chat_id`)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		chatID    int64
		requested bool
		status    string
		age       int64
	}
	var candidates []candidate
	for rows.Next() {
		var item candidate
		if err := rows.Scan(&item.chatID, &item.requested, &item.status, &item.age); err != nil {
			rows.Close()
			return nil, err
		}
		candidates = append(candidates, item)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	var due []int64
	for _, item := range candidates {
		settings, err := data.GroupSettings(ctx, item.chatID)
		if err != nil {
			return nil, err
		}
		if !truthy(settings["deleted_cleanup_enabled"]) {
			continue
		}
		hours, _ := strconv.Atoi(settings["deleted_cleanup_interval_hours"])
		if hours <= 0 {
			hours = 24
		}
		interval := time.Duration(hours) * time.Hour
		if item.status == "failed" && interval > failedRetry {
			interval = failedRetry
		}
		if item.requested || item.age < 0 || time.Duration(item.age)*time.Second >= interval {
			due = append(due, item.chatID)
		}
	}
	return due, nil
}

func truthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

