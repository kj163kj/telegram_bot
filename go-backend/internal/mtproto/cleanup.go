package mtproto

import (
	"context"
	"errors"
	"fmt"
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

// groupAPI is the part of the Telegram API the cleanup uses. *tg.Client
// implements it; tests use a fake.
type groupAPI interface {
	ChannelsGetParticipants(ctx context.Context, request *tg.ChannelsGetParticipantsRequest) (tg.ChannelsChannelParticipantsClass, error)
	ChannelsEditBanned(ctx context.Context, request *tg.ChannelsEditBannedRequest) (tg.UpdatesClass, error)
}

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
	// longestFloodSleep is the longest Telegram wait obeyed in place.
	longestFloodSleep = time.Minute
)

// actionPause spaces the changes the cleanup makes, as the reference script
// does, so a long list does not run into Telegram's flood limits.
var actionPause = time.Second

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

// cleanGroup clears deleted accounts out of a supergroup: from its removed
// users (lifting the ban, as the reference script does) and from its members
// (removing them). Each change is passed to record. A failure that concerns
// one user is recorded and the cleanup goes on; anything else stops it.
func cleanGroup(ctx context.Context, api groupAPI, channel tg.InputChannelClass, record func(action) error) (outcome, error) {
	var result outcome
	// Each list is read in full before changing it: lifting a ban or
	// removing a member shifts the paging offsets.
	removed, err := listParticipants(ctx, api, channel, &tg.ChannelParticipantsKicked{})
	if err != nil {
		return result, err
	}
	result.RemovedChecked = len(removed)
	for _, item := range removed {
		if !item.user.Deleted {
			continue
		}
		err := editBanned(ctx, api, channel, item.user, tg.ChatBannedRights{})
		if err := settle(record, action{item.user.ID, ActionUnban, err}); err != nil {
			return result, err
		}
		if err == nil {
			result.Unbanned++
		}
	}
	members, err := listParticipants(ctx, api, channel, &tg.ChannelParticipantsRecent{})
	if err != nil {
		return result, err
	}
	result.MembersChecked = len(members)
	for _, item := range members {
		if !item.user.Deleted || item.admin {
			continue
		}
		// Ban, then lift the ban: the account leaves the group without
		// staying in its removed users list.
		err := editBanned(ctx, api, channel, item.user, tg.ChatBannedRights{ViewMessages: true})
		if err == nil {
			err = editBanned(ctx, api, channel, item.user, tg.ChatBannedRights{})
		}
		if err := settle(record, action{item.user.ID, ActionKick, err}); err != nil {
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
	if item.Err != nil && !perUserFailure(item.Err) {
		return item.Err
	}
	return nil
}

// perUserFailure is a refusal about this one user; the cleanup goes on.
func perUserFailure(err error) bool {
	if _, ok := tgerr.AsFloodWait(err); ok || auth.IsUnauthorized(err) {
		return false
	}
	if tgerr.Is(err, "CHAT_ADMIN_REQUIRED", "CHANNEL_PRIVATE", "CHANNEL_INVALID", "CHAT_WRITE_FORBIDDEN", "RIGHT_FORBIDDEN") {
		return false
	}
	_, ok := tgerr.As(err)
	return ok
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

func editBanned(ctx context.Context, api groupAPI, channel tg.InputChannelClass, user *tg.User, rights tg.ChatBannedRights) error {
	request := &tg.ChannelsEditBannedRequest{Channel: channel, Participant: &tg.InputPeerUser{UserID: user.ID, AccessHash: user.AccessHash}, BannedRights: rights}
	for attempt := 0; ; attempt++ {
		if err := sleep(ctx, actionPause); err != nil {
			return err
		}
		_, err := api.ChannelsEditBanned(ctx, request)
		wait, flood := tgerr.AsFloodWait(err)
		if !flood || attempt > 0 || wait > longestFloodSleep {
			return err
		}
		if err := sleep(ctx, wait+time.Second); err != nil {
			return err
		}
	}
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

// cleanupConn connects the account and runs fn with the API and the
// supergroups the account belongs to (channel ID -> access hash).
type cleanupConn func(ctx context.Context, account Account, fn func(ctx context.Context, api groupAPI, channels map[int64]int64) error) error

func (s *Service) connectForCleanup(ctx context.Context, account Account, fn func(context.Context, groupAPI, map[int64]int64) error) error {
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
// no group is due, the account is not logged in, or it is busy.
func (s *Service) RunDue(ctx context.Context, data *store.Store) error {
	due, err := s.dueGroups(ctx, data)
	if err != nil || len(due) == 0 {
		return err
	}
	release, err := s.lock(ctx, 0)
	if errors.Is(err, ErrBusy) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	account, err := s.store.load(ctx)
	if err != nil || account.Status != StatusActive {
		return err
	}
	runCtx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	err = s.cleanupConn(runCtx, account, func(ctx context.Context, api groupAPI, channels map[int64]int64) error {
		for _, chatID := range due {
			if err := s.cleanChat(ctx, api, channels, chatID); err != nil {
				return err
			}
		}
		return nil
	})
	if auth.IsUnauthorized(err) {
		return s.store.signedOut(ctx, "Telegram 用户账号的登录已失效（可能已在其他设备上被移除），请在总设置中重新登录")
	}
	if err != nil {
		s.store.fail(ctx, describe(err))
	}
	return err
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

// cleanChat runs one group's cleanup and records it. It returns an error
// only when the run cannot go on (Telegram limits or a lost login).
func (s *Service) cleanChat(ctx context.Context, api groupAPI, channels map[int64]int64, chatID int64) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO deleted_cleanup_runs (chat_id,started_at,status) VALUES (?,UTC_TIMESTAMP(),'running')
ON DUPLICATE KEY UPDATE started_at=UTC_TIMESTAMP(),status='running',requested_at=NULL`, chatID); err != nil {
		return err
	}
	finish := func(result outcome, failure error) error {
		status, detail := "done", any(nil)
		if failure != nil {
			status, detail = "failed", truncate(describe(failure), 2000)
		}
		_, err := s.db.ExecContext(ctx, "UPDATE deleted_cleanup_runs SET finished_at=UTC_TIMESTAMP(),status=?,removed_checked=?,members_checked=?,unbanned=?,kicked=?,last_error=? WHERE chat_id=?",
			status, result.RemovedChecked, result.MembersChecked, result.Unbanned, result.Kicked, detail, chatID)
		return err
	}
	// Supergroup IDs are -100 followed by the channel ID.
	channelID := -chatID - 1_000_000_000_000
	if channelID <= 0 {
		return finish(outcome{}, errors.New("只有超级群可以清理"))
	}
	accessHash, ok := channels[channelID]
	if !ok {
		return finish(outcome{}, errors.New("Telegram 用户账号不在这个群里，请把它拉进群并设为有“封禁用户”权限的管理员"))
	}
	record := func(item action) error {
		status, detail := "done", any(nil)
		if item.Err != nil {
			status, detail = "failed", truncate(describe(item.Err), 2000)
		}
		_, err := s.db.ExecContext(ctx, "INSERT INTO deleted_account_cleanups (chat_id,user_id,action,status,error) VALUES (?,?,?,?,?)", chatID, item.UserID, item.Kind, status, detail)
		return err
	}
	result, err := cleanGroup(ctx, api, &tg.InputChannel{ChannelID: channelID, AccessHash: accessHash}, record)
	if finishErr := finish(result, err); finishErr != nil {
		return finishErr
	}
	if err == nil {
		slog.Info("deleted account cleanup finished", "chat_id", chatID, "unbanned", result.Unbanned, "kicked", result.Kicked)
		return nil
	}
	// One group's missing rights do not stop the others; Telegram limits,
	// a lost login or a lost connection do.
	if _, flood := tgerr.AsFloodWait(err); flood || auth.IsUnauthorized(err) || ctx.Err() != nil {
		return err
	}
	if _, rpc := tgerr.As(err); !rpc {
		return fmt.Errorf("deleted account cleanup of %d: %w", chatID, err)
	}
	return nil
}

func truthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

