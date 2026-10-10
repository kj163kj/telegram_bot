package bot

import (
	"context"
	"fmt"
	"time"

	"telegram-verify/go-backend/internal/database"
)

type memberOperationKey struct{}
type memberOperation struct{ chatID, userID int64 }
type groupOperationKey struct{}

func (r *Runtime) lockGroupOperation(ctx context.Context, chatID int64) (context.Context, func(), error) {
	if ctx.Value(groupOperationKey{}) == chatID {
		return ctx, func() {}, nil
	}
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("groupop", fmt.Sprint(chatID)), 5*time.Second)
	if err != nil {
		return ctx, nil, err
	}
	return context.WithValue(ctx, groupOperationKey{}, chatID), release, nil
}

// Keep evidence checks, Telegram mutations and penalty records in one member order.
func (r *Runtime) lockMemberOperation(ctx context.Context, chatID, userID int64) (context.Context, func(), error) {
	scope := memberOperation{chatID, userID}
	if ctx.Value(memberOperationKey{}) == scope {
		return ctx, func() {}, nil
	}
	ctx, groupRelease, err := r.lockGroupOperation(ctx, chatID)
	if err != nil {
		return ctx, nil, err
	}
	release, err := r.db.AcquireLock(ctx, database.ScopedLockName("memberop", fmt.Sprintf("%d:%d", chatID, userID)), 5*time.Second)
	if err != nil {
		groupRelease()
		return ctx, nil, err
	}
	return context.WithValue(ctx, memberOperationKey{}, scope), func() { release(); groupRelease() }, nil
}
