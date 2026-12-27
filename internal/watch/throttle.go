package watch

import (
	"context"
	"sync"
	"time"
)

// Throttled holds a value that is expensive to compute (e.g. a walk of all
// pool folders). Poke asks for a fresh one; Run computes it in the
// background at most once per min interval, so watch evaluations only ever
// read the cached value (Phase-4 spec §4.1: no file system walk in the
// evaluation). A failed load keeps the previous value.
type Throttled[T any] struct {
	load    func(context.Context) (T, error)
	min     time.Duration
	changed func()
	poke    chan struct{}
	refresh chan struct{}

	mu  sync.Mutex
	val T
	ok  bool
}

// NewThrottled: changed (may be nil) is called after every successful load.
func NewThrottled[T any](load func(context.Context) (T, error), min time.Duration, changed func()) *Throttled[T] {
	return &Throttled[T]{load: load, min: min, changed: changed, poke: make(chan struct{}, 1), refresh: make(chan struct{}, 1)}
}

// Poke asks for a fresh value; it never blocks, and pokes while a load runs
// or during the pause after it fold into one.
func (t *Throttled[T]) Poke() {
	select {
	case t.poke <- struct{}{}:
	default:
	}
}

// Refresh asks for a fresh value that Run loads next, without waiting for the
// minimum interval (for a change the caller just made itself, e.g. a
// resolved conflict). It never blocks and is safe beside Run and Poke;
// repeated refreshes before the load fold into one.
func (t *Throttled[T]) Refresh() {
	select {
	case t.refresh <- struct{}{}:
	default:
	}
}

// Value is the last loaded value; ok is false before the first load.
func (t *Throttled[T]) Value() (T, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.val, t.ok
}

// Run loads on pokes, pausing min after every load (a Refresh ends the pause
// at once), until ctx ends.
func (t *Throttled[T]) Run(ctx context.Context) {
	refreshed := false
	for {
		if !refreshed {
			select {
			case <-ctx.Done():
				return
			case <-t.poke:
			case <-t.refresh:
			}
		}
		refreshed = false
		// This load serves every request made so far.
		select {
		case <-t.poke:
		default:
		}
		if v, err := t.load(ctx); err == nil {
			t.mu.Lock()
			t.val, t.ok = v, true
			t.mu.Unlock()
			if t.changed != nil {
				t.changed()
			}
		}
		pause := time.NewTimer(t.min)
		select {
		case <-ctx.Done():
			pause.Stop()
			return
		case <-pause.C:
		case <-t.refresh:
			pause.Stop()
			refreshed = true
		}
	}
}
