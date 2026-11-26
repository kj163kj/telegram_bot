package bot

import (
	"context"
	"sync"
	"time"
)

// botIdentityTTL bounds how long a cached Bot username is trusted. The
// identity is fixed per token, and configureTelegram clears it on a change.
const botIdentityTTL = 10 * time.Minute

type botIdentity struct {
	mu        sync.Mutex
	username  string
	fetchedAt time.Time
}

// botUsername resolves the Bot username used to match /command@bot addresses
// without a getMe round trip on every addressed command.
func (r *Runtime) botUsername(ctx context.Context) (string, error) {
	r.identity.mu.Lock()
	if r.identity.username != "" && time.Since(r.identity.fetchedAt) < botIdentityTTL {
		username := r.identity.username
		r.identity.mu.Unlock()
		return username, nil
	}
	r.identity.mu.Unlock()
	me, err := r.tg.GetMe(ctx)
	if err != nil {
		return "", err
	}
	username := stringValue(me["username"])
	if username != "" {
		r.identity.mu.Lock()
		r.identity.username, r.identity.fetchedAt = username, time.Now()
		r.identity.mu.Unlock()
	}
	return username, nil
}

func (r *Runtime) forgetBotIdentity() {
	r.identity.mu.Lock()
	r.identity.username, r.identity.fetchedAt = "", time.Time{}
	r.identity.mu.Unlock()
}
