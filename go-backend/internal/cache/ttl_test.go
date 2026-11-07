package cache

import (
	"errors"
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

type loadOutcome struct {
	value string
	err   error
}

func awaitLoad(t *testing.T, done <-chan loadOutcome) loadOutcome {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("load did not finish independently of the invalidated loader")
		return loadOutcome{}
	}
}

func TestTTLInvalidationDuringLoad(t *testing.T) {
	for _, invalidate := range []struct {
		name string
		run  func(*TTL[string, string])
	}{
		{"delete", func(c *TTL[string, string]) { c.Delete("key") }},
		{"clear", func(c *TTL[string, string]) { c.Clear() }},
	} {
		for _, oldErr := range []error{nil, errors.New("obsolete loader failed")} {
			name := invalidate.name + "/value"
			if oldErr != nil {
				name = invalidate.name + "/error"
			}
			t.Run(name, func(t *testing.T) {
				c := NewTTL[string, string](time.Minute)
				started, resume := make(chan struct{}), make(chan struct{})
				var release sync.Once
				unblock := func() { release.Do(func() { close(resume) }) }
				t.Cleanup(unblock)
				oldDone := make(chan loadOutcome, 1)
				go func() {
					value, err := c.Load("key", func() (string, error) {
						close(started)
						<-resume
						return "old", oldErr
					})
					oldDone <- loadOutcome{value, err}
				}()
				select {
				case <-started:
				case <-time.After(2 * time.Second):
					t.Fatal("old loader did not start")
				}

				invalidate.run(c)
				freshDone := make(chan loadOutcome, 1)
				go func() {
					value, err := c.Load("key", func() (string, error) { return "new", nil })
					freshDone <- loadOutcome{value, err}
				}()
				if result := awaitLoad(t, freshDone); result.err != nil || result.value != "new" {
					t.Fatalf("load after invalidation = %+v", result)
				}

				unblock()
				if result := awaitLoad(t, oldDone); result.err != nil || result.value != "new" {
					t.Fatalf("invalidated load published obsolete result: %+v", result)
				}
				if value, ok := c.Get("key"); !ok || value != "new" {
					t.Fatalf("late loader overwrote cache: value=%q present=%v", value, ok)
				}
			})
		}
	}
}

func TestTTLSetDuringLoad(t *testing.T) {
	c := NewTTL[string, string](time.Minute)
	started, resume := make(chan struct{}), make(chan struct{})
	var release sync.Once
	unblock := func() { release.Do(func() { close(resume) }) }
	t.Cleanup(unblock)
	done := make(chan loadOutcome, 1)
	go func() {
		value, err := c.Load("key", func() (string, error) {
			close(started)
			<-resume
			return "old", nil
		})
		done <- loadOutcome{value, err}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("loader did not start")
	}
	c.Set("key", "explicit")
	unblock()
	if result := awaitLoad(t, done); result.err != nil || result.value != "explicit" {
		t.Fatalf("load overwrote explicit Set: %+v", result)
	}
	if value, ok := c.Get("key"); !ok || value != "explicit" {
		t.Fatalf("cached value=%q present=%v", value, ok)
	}
}
