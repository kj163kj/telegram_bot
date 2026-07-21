package cache

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTTLExpiresAndPrunes(t *testing.T) {
	cache := NewTTL[string, int](5 * time.Millisecond)
	cache.Set("expired", 1)
	time.Sleep(10 * time.Millisecond)
	if _, ok := cache.Get("expired"); ok {
		t.Fatal("expired value was returned")
	}
	cache.Set("another", 2)
	time.Sleep(10 * time.Millisecond)
	if removed := cache.PruneExpired(); removed != 1 {
		t.Fatalf("removed=%d, want 1", removed)
	}
}

func TestTTLLoadUsesSingleflight(t *testing.T) {
	cache := NewTTL[string, int](time.Minute)
	var calls atomic.Int32
	loader := func() (int, error) {
		calls.Add(1)
		time.Sleep(10 * time.Millisecond)
		return 42, nil
	}
	var workers sync.WaitGroup
	for i := 0; i < 20; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			value, err := cache.Load("same-key", loader)
			if err != nil || value != 42 {
				t.Errorf("value=%d err=%v", value, err)
			}
		}()
	}
	workers.Wait()
	if calls.Load() != 1 {
		t.Fatalf("loader calls=%d, want 1", calls.Load())
	}
}
