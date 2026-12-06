package bot

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/mtproto"
)

func TestDBanScope(t *testing.T) {
	for _, test := range []struct {
		reason        string
		count         int
		all           bool
		rest, problem string
	}{
		{"", 0, false, "", ""},
		{"spam", 0, false, "spam", ""},
		{"5", 5, false, "", ""},
		{"5 广告 引流", 5, false, "广告 引流", ""},
		{"all", 0, true, "", ""},
		{"ALL 广告", 0, true, "广告", ""},
		{"5x spam", 0, false, "5x spam", ""},
		{"0", 0, false, "", "删除条数需为 1 至 20000，或使用 /dban all"},
		{"-3", 0, false, "", "删除条数需为 1 至 20000，或使用 /dban all"},
		{"20001", 0, false, "", "删除条数需为 1 至 20000，或使用 /dban all"},
	} {
		count, all, rest, problem := dbanScope(test.reason)
		if count != test.count || all != test.all || problem != test.problem || problem == "" && rest != test.rest {
			t.Errorf("dbanScope(%q) = %d %v %q %q", test.reason, count, all, rest, problem)
		}
	}
}

// fakeHistory stands for the Telegram user account.
type fakeHistory struct {
	mu       sync.Mutex
	active   bool
	ids      []int64
	err      error
	requests []int
}

func (h *fakeHistory) Active(context.Context) (bool, error) { return h.active, nil }

func (h *fakeHistory) UserMessages(ctx context.Context, chatID, userID, messageID int64, limit int) ([]int64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.requests = append(h.requests, limit)
	if h.err != nil {
		return nil, h.err
	}
	ids := h.ids
	if limit > 0 && limit < len(ids) {
		ids = ids[:limit]
	}
	return ids, nil
}

func TestMySQLDBanDeletesTheTargetsHistoryThroughTheBot(t *testing.T) {
	f := newCommandPathFixture(t, 0)
	previous := deletePause
	deletePause = 0
	t.Cleanup(func() { deletePause = previous })
	clean := func() { f.exec(t, "DELETE FROM dban_history_jobs WHERE chat_id=?", latencyChatID) }
	clean()
	t.Cleanup(clean)
	history := &fakeHistory{active: true}
	f.runtime.history = history
	admin := &User{ID: latencyActorID, FirstName: "Admin"}
	updateID, messageID := int64(9374000), int64(8000)
	replyText := func(calls []latencyCall, id int64) string {
		for _, call := range calls {
			if replyTo, _ := call.Payload["reply_to_message_id"].(float64); call.Method == "sendMessage" && int64(replyTo) == id {
				text, _ := call.Payload["text"].(string)
				return text
			}
		}
		return ""
	}
	deletions := func(calls []latencyCall) (batches [][]int64, single []int64) {
		for _, call := range calls {
			switch call.Method {
			case "deleteMessages":
				var batch []int64
				for _, id := range call.Payload["message_ids"].([]any) {
					batch = append(batch, int64(id.(float64)))
				}
				batches = append(batches, batch)
			case "deleteMessage":
				single = append(single, int64(call.Payload["message_id"].(float64)))
			}
		}
		return batches, single
	}
	summary := func(calls []latencyCall) string {
		for _, call := range calls {
			if text, _ := call.Payload["text"].(string); call.Method == "sendMessage" && strings.Contains(text, "已删除消息") {
				return text
			}
		}
		return ""
	}
	run := func(text string) []latencyCall {
		t.Helper()
		f.reset(t)
		updateID++
		messageID += 2
		started := time.Now()
		if err := f.runtime.handle(f.ctx, f.command(updateID, messageID, text, admin, nil, latencyTargetID)); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		return f.fake.callsSince(started)
	}
	process := func() []latencyCall {
		t.Helper()
		started := time.Now()
		if err := f.runtime.processDBanHistory(f.ctx); err != nil {
			t.Fatal(err)
		}
		return f.fake.callsSince(started)
	}
	job := func() (status string, requested, deleted, attempts int) {
		t.Helper()
		if err := f.db.QueryRowContext(f.ctx, "SELECT status,requested,deleted,attempts FROM dban_history_jobs WHERE chat_id=? ORDER BY id DESC LIMIT 1", latencyChatID).Scan(&status, &requested, &deleted, &attempts); err != nil {
			t.Fatal(err)
		}
		return
	}

	// /dban 3: ban now, delete the latest three messages in the background.
	calls := run("/dban 3 spam")
	reply := replyText(calls, messageID)
	if !strings.Contains(reply, "🚫 <b>已封禁</b>") || !strings.Contains(reply, "原因：<i>spam</i>") || !strings.Contains(reply, "正在删除该用户最近 3 条消息") {
		t.Fatalf("reply %q", reply)
	}
	if batches, single := deletions(calls); len(batches) != 0 || len(single) != 0 {
		t.Fatalf("deleted before the lookup: %v %v", batches, single)
	}
	if status, requested, _, _ := job(); status != "pending" || requested != 3 {
		t.Fatalf("job %s %d", status, requested)
	}
	replied := messageID - 1
	history.ids = []int64{replied, 7990, 7980, 7970}
	calls = process()
	batches, _ := deletions(calls)
	if len(batches) != 1 || fmt.Sprint(batches[0]) != fmt.Sprint([]int64{replied, 7990, 7980}) {
		t.Fatalf("deleted %v", batches)
	}
	if got := summary(calls); !strings.Contains(got, "已删除：<b>3</b> 条") {
		t.Fatalf("summary %q", got)
	}
	if status, _, deleted, _ := job(); status != "done" || deleted != 3 {
		t.Fatalf("job %s deleted %d", status, deleted)
	}

	// /dban all: every message, 100 per deleteMessages call; the replied
	// message is deleted even when the lookup did not return it.
	calls = run("/dban all")
	if reply := replyText(calls, messageID); !strings.Contains(reply, "正在删除该用户在本群的全部消息") {
		t.Fatalf("reply %q", reply)
	}
	history.ids = nil
	for id := int64(5000); id > 4750; id-- {
		history.ids = append(history.ids, id)
	}
	calls = process()
	batches, _ = deletions(calls)
	if len(batches) != 3 || len(batches[0]) != 100 || len(batches[2]) != 51 || batches[0][0] != messageID-1 {
		t.Fatalf("batches %d sizes %d/%d", len(batches), len(batches[0]), len(batches[len(batches)-1]))
	}
	if history.requests[len(history.requests)-1] != 0 {
		t.Fatal("/dban all must not limit the lookup")
	}

	// The account not in the group: only the replied message goes.
	run("/dban 5")
	history.err = mtproto.ErrHistoryUnavailable{Reason: "清理账号不在本群"}
	calls = process()
	batches, _ = deletions(calls)
	if len(batches) != 1 || fmt.Sprint(batches[0]) != fmt.Sprint([]int64{messageID - 1}) || !strings.Contains(summary(calls), "清理账号不在本群，只删除了被回复的消息") {
		t.Fatalf("unavailable: %v %q", batches, summary(calls))
	}

	// The account busy: the job waits for a later run.
	run("/dban 5")
	history.err = mtproto.ErrBusy
	calls = process()
	if batches, _ := deletions(calls); len(batches) != 0 {
		t.Fatalf("deleted while busy: %v", batches)
	}
	if status, _, _, attempts := job(); status != "pending" || attempts != 1 {
		t.Fatalf("busy job %s attempts %d", status, attempts)
	}
	if calls := process(); len(calls) != 0 {
		t.Fatal("a job waiting to retry ran again at once")
	}
	history.err = nil

	// Without a logged-in account /dban N deletes only the replied message.
	history.active = false
	calls = run("/dban 5")
	reply = replyText(calls, messageID)
	_, single := deletions(calls)
	if !strings.Contains(reply, "清理账号未登录，未删除历史消息") || !strings.Contains(reply, "已删除被回复的消息") || len(single) != 1 || single[0] != messageID-1 {
		t.Fatalf("inactive: %q %v", reply, single)
	}
	var jobs int
	if err := f.db.QueryRowContext(f.ctx, "SELECT COUNT(*) FROM dban_history_jobs WHERE chat_id=? AND reply_message_id=?", latencyChatID, messageID-1).Scan(&jobs); err != nil || jobs != 0 {
		t.Fatalf("a job without an account: %d %v", jobs, err)
	}

	// An out-of-range count is refused before anything happens.
	calls = run("/dban 0")
	if reply := replyText(calls, messageID); !strings.HasPrefix(reply, "删除条数需为") {
		t.Fatalf("count 0: %q", reply)
	}
	for _, call := range calls {
		if call.Method == "banChatMember" {
			t.Fatal("/dban 0 banned")
		}
	}
}
