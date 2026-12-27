package daemon

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/syncthing/stfake"
)

type recorder struct {
	mu   sync.Mutex
	ids  []int
	gaps []string
}

func (r *recorder) RecordChanges(evs []syncthing.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range evs {
		r.ids = append(r.ids, e.ID)
	}
}

func (r *recorder) RecordGap(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gaps = append(r.gaps, reason)
}

func (r *recorder) snapshot() ([]int, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int(nil), r.ids...), append([]string(nil), r.gaps...)
}

func TestChangeWatcherNoDuplicatesAfterError(t *testing.T) {
	s := newScriptedEvents()
	rec := &recorder{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchChanges(ctx, s, rec, nil, quiet())
	s.nextSince(t)
	s.replies <- eventReply{evs: []syncthing.Event{{ID: 5}, {ID: 7}}}
	if got := s.nextSince(t); got != 7 {
		t.Fatalf("since = %d", got)
	}
	s.replies <- eventReply{err: errors.New("timeout")}
	if got := s.nextSince(t); got != 7 {
		t.Fatalf("since after error = %d, want 7 (no re-read, no duplicates)", got)
	}
	s.replies <- eventReply{evs: []syncthing.Event{{ID: 9}}}
	s.nextSince(t)
	ids, gaps := rec.snapshot()
	if !slices.Equal(ids, []int{5, 7, 9}) || len(gaps) != 0 {
		t.Fatalf("ids %v gaps %v", ids, gaps)
	}
}

// TestChangeWatcherGapOnSyncthingRestart: a normal start (whatever the
// restart count is at that time) is no gap; an unexpected restart later is
// one gap, and the cursor starts over without re-recording anything.
func TestChangeWatcherGapOnSyncthingRestart(t *testing.T) {
	s := newScriptedEvents()
	rec := &recorder{}
	var restarts atomic.Int32
	restarts.Store(2) // crashes before the watcher started do not count
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchChanges(ctx, s, rec, func() int { return int(restarts.Load()) }, quiet())
	if got := s.nextSince(t); got != 0 {
		t.Fatalf("first since = %d", got)
	}
	s.replies <- eventReply{evs: []syncthing.Event{{ID: 40}}}
	s.nextSince(t)
	if _, gaps := rec.snapshot(); len(gaps) != 0 {
		t.Fatalf("gap on normal start: %v", gaps)
	}
	restarts.Store(3)
	// Whatever arrives with the restart may come from either process:
	// dropped, the cursor starts over at 0 and re-reads the new process.
	s.replies <- eventReply{evs: []syncthing.Event{{ID: 41}}}
	if got := s.nextSince(t); got != 0 {
		t.Fatalf("since after restart = %d", got)
	}
	if _, gaps := rec.snapshot(); len(gaps) != 1 {
		t.Fatalf("gaps = %v", gaps)
	}
	s.replies <- eventReply{evs: []syncthing.Event{{ID: 1}, {ID: 2}}}
	if got := s.nextSince(t); got != 2 {
		t.Fatalf("since after new events = %d", got)
	}
	ids, gaps := rec.snapshot()
	if !slices.Equal(ids, []int{40, 1, 2}) || len(gaps) != 1 {
		t.Fatalf("ids %v gaps %v", ids, gaps)
	}
}

func TestChangeWatcherGapOnFullBuffer(t *testing.T) {
	old := gapBatchSize
	gapBatchSize = 3
	defer func() { gapBatchSize = old }()
	s := newScriptedEvents()
	rec := &recorder{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchChanges(ctx, s, rec, nil, quiet())
	s.nextSince(t)
	s.replies <- eventReply{evs: []syncthing.Event{{ID: 1}, {ID: 2}}}
	s.nextSince(t) // recorded before the next poll
	if _, gaps := rec.snapshot(); len(gaps) != 0 {
		t.Fatalf("gap below the buffer size: %v", gaps)
	}
	s.replies <- eventReply{evs: []syncthing.Event{{ID: 3}, {ID: 4}, {ID: 5}}}
	s.nextSince(t)
	ids, gaps := rec.snapshot()
	if len(gaps) != 1 || !slices.Equal(ids, []int{1, 2, 3, 4, 5}) {
		t.Fatalf("ids %v gaps %v", ids, gaps)
	}
}

func TestGapBatchSizeIsSyncthingsBuffer(t *testing.T) {
	if gapBatchSize != 1000 { // spike, Phase-2 spec §9
		t.Fatalf("gapBatchSize = %d", gapBatchSize)
	}
}

// typesEvents records the event types of every Events call.
type typesEvents struct {
	*stfake.Fake
	types chan []string
}

func (s *typesEvents) Events(ctx context.Context, _ int, types []string, _ time.Duration) ([]syncthing.Event, error) {
	s.types <- append([]string(nil), types...)
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestChangeWatcherQueriesExactlyTheDiskEventMask guards spec §9.1 (F19):
// any other event list would make Syncthing create a new, empty
// subscription on the first request and lose earlier changes.
func TestChangeWatcherQueriesExactlyTheDiskEventMask(t *testing.T) {
	s := &typesEvents{Fake: stfake.New("SELF"), types: make(chan []string, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { WatchChanges(ctx, s, &recorder{}, nil, quiet()); close(done) }()
	select {
	case got := <-s.types:
		if !slices.Equal(got, []string{"LocalChangeDetected", "RemoteChangeDetected"}) {
			t.Fatalf("events parameter = %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not poll")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not stop")
	}
}
