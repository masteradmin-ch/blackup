package watch

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// The pacing (at most one load per interval) is covered by the daemon's
// TestConflictCountsThrottled; these tests cover the value and its errors.

func TestThrottledLoadsOnFirstPokeAndReportsChange(t *testing.T) {
	var loads atomic.Int32
	changed := make(chan struct{}, 4)
	th := NewThrottled(func(context.Context) (int, error) { return int(loads.Add(1)), nil }, time.Hour, func() { changed <- struct{}{} })
	if _, ok := th.Value(); ok {
		t.Fatal("value before the first load")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go th.Run(ctx)
	th.Poke()
	select {
	case <-changed:
	case <-time.After(2 * time.Second):
		t.Fatal("no load after the first poke")
	}
	if v, ok := th.Value(); !ok || v != 1 {
		t.Fatalf("value = %d %v", v, ok)
	}
}

func TestThrottledKeepsValueOnError(t *testing.T) {
	// Load 2 fails; once load 3 has started, Run has handled load 2's
	// result (loads run one after another), so Value shows what that did.
	entered := make(chan int32, 4)
	var calls atomic.Int32
	th := NewThrottled(func(ctx context.Context) (string, error) {
		n := calls.Add(1)
		entered <- n
		switch n {
		case 1:
			return "ok", nil
		case 2:
			return "", errors.New("disk away")
		}
		<-ctx.Done()
		return "late", nil
	}, time.Millisecond, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go th.Run(ctx)
	for want := int32(1); want <= 3; want++ {
		th.Poke()
		select {
		case n := <-entered:
			if n != want {
				t.Fatalf("load %d started, want %d", n, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("load %d did not start", want)
		}
	}
	if v, ok := th.Value(); !ok || v != "ok" {
		t.Fatalf("value after a failed load = %q %v", v, ok)
	}
}

func TestThrottledRefreshBypassesInterval(t *testing.T) {
	var loads atomic.Int32
	changed := make(chan struct{}, 4)
	th := NewThrottled(func(context.Context) (int, error) { return int(loads.Add(1)), nil }, time.Hour, func() { changed <- struct{}{} })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go th.Run(ctx)
	wait := func(what string) {
		t.Helper()
		select {
		case <-changed:
		case <-time.After(2 * time.Second):
			t.Fatal("no load after " + what)
		}
	}
	th.Poke()
	wait("the poke")
	th.Poke() // inside the pause: must not load
	select {
	case <-changed:
		t.Fatal("a poke loaded inside the interval")
	case <-time.After(50 * time.Millisecond):
	}
	th.Refresh()
	wait("the refresh")
	if v, _ := th.Value(); v != 2 {
		t.Fatalf("value = %d, want 2", v)
	}
	th.Refresh()
	wait("the second refresh")
	if v, _ := th.Value(); v != 3 {
		t.Fatalf("value = %d, want 3", v)
	}
}
