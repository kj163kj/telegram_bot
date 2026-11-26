package bot

import (
	"context"
	"sync"
)

// Member lookups on the message and command paths.
//
// Authoritative checks, made inside member-operation locks before Telegram
// mutations, always query Telegram afresh. Advisory checks made before any
// lock is taken may share one lookup per update: they only decide whether to
// start an operation, and the locked recheck confirms that decision.

type precheckMembersKey struct{}

type precheckMembers struct {
	mu    sync.Mutex
	items map[[2]int64]map[string]any
}

func withPrecheckMembers(ctx context.Context) context.Context {
	if _, ok := ctx.Value(precheckMembersKey{}).(*precheckMembers); ok {
		return ctx
	}
	return context.WithValue(ctx, precheckMembersKey{}, &precheckMembers{items: map[[2]int64]map[string]any{}})
}

// precheckMember returns this update's shared lookup of a member, fetching it
// on first use. Failed lookups are not shared, so a later precheck retries.
func (r *Runtime) precheckMember(ctx context.Context, chatID, userID int64) (map[string]any, error) {
	memo, _ := ctx.Value(precheckMembersKey{}).(*precheckMembers)
	key := [2]int64{chatID, userID}
	if memo != nil {
		memo.mu.Lock()
		member, ok := memo.items[key]
		memo.mu.Unlock()
		if ok {
			return member, nil
		}
	}
	member, err := r.tg.GetChatMember(ctx, chatID, userID)
	if err == nil && memo != nil {
		memo.mu.Lock()
		memo.items[key] = member
		memo.mu.Unlock()
	}
	return member, err
}

func (r *Runtime) freshMember(ctx context.Context, chatID, userID int64) (map[string]any, error) {
	return r.tg.GetChatMember(ctx, chatID, userID)
}

func chatAdminStatus(member map[string]any) bool {
	status := stringValue(member["status"])
	return status == "creator" || status == "administrator"
}

// concurrently runs independent read-only lookups and waits for all of them.
// A panic is re-raised on the calling goroutine, where handlers recover it.
func concurrently(tasks ...func()) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var recovered any
	run := func(task func()) {
		defer func() {
			if value := recover(); value != nil {
				mu.Lock()
				if recovered == nil {
					recovered = value
				}
				mu.Unlock()
			}
		}()
		task()
	}
	for _, task := range tasks[1:] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			run(task)
		}()
	}
	run(tasks[0])
	wg.Wait()
	if recovered != nil {
		panic(recovered)
	}
}
