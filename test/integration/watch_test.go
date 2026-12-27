//go:build integration

package integration

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// watcher follows a node's /v1/watch until the test ends or the stream
// ends (finished is closed then, err says why).
type watcher struct {
	evs      chan model.WatchEvent
	finished chan struct{}
	mu       sync.Mutex
	err      error
	last     model.WatchEvent
}

func watchNode(t *testing.T, n *Node) *watcher {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	w := &watcher{evs: make(chan model.WatchEvent, 1024), finished: make(chan struct{})}
	c := api.NewClient(filepath.Join(n.Home, "blackup.sock"))
	go func() {
		err := c.Watch(ctx, func(e model.WatchEvent) error {
			select {
			case w.evs <- e:
				return nil
			default:
				return errors.New("test is not reading the events")
			}
		})
		w.mu.Lock()
		w.err = err
		w.mu.Unlock()
		close(w.finished)
	}()
	t.Cleanup(func() { cancel(); <-w.finished })
	return w
}

func (w *watcher) endErr() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

// take records e as the latest event. Within one boot the revisions must
// only grow.
func (w *watcher) take(t *testing.T, e model.WatchEvent) {
	t.Helper()
	if w.last.Boot == e.Boot && e.Rev <= w.last.Rev {
		t.Fatalf("revision went from %d to %d within boot %s", w.last.Rev, e.Rev, e.Boot)
	}
	w.last = e
}

// next returns the first event that meets cond within timeout.
func (w *watcher) next(t *testing.T, timeout time.Duration, what string, cond func(model.WatchEvent) bool) model.WatchEvent {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case e := <-w.evs:
			w.take(t, e)
			if cond(e) {
				return e
			}
		case <-w.finished:
			t.Fatalf("watch ended while waiting for %s: %v", what, w.endErr())
		case <-deadline:
			t.Fatalf("no event with %s within %v (last: %+v)", what, timeout, w.last)
		}
	}
}

// drainQuiet is how long the stream must stay silent for drain: longer
// than a reconcile tick of the harness (2 s) plus the coalescing window
// (0.5 s), so a change already under way has been pushed.
const drainQuiet = 3 * time.Second

// drain reads and drops events until the stream has been silent for
// drainQuiet, and returns the latest event (the state the stream shows
// now). Events that a later step waits for are then pushed after it.
func (w *watcher) drain(t *testing.T) model.WatchEvent {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case e := <-w.evs:
			w.take(t, e)
		case <-time.After(drainQuiet):
			return w.last
		case <-w.finished:
			t.Fatalf("watch ended while draining: %v", w.endErr())
		case <-deadline:
			t.Fatalf("the stream did not go quiet within 30s (last: %+v)", w.last)
		}
	}
}

// settled drains and returns the state the stream shows now if it meets
// cond, or else the next event that does.
func (w *watcher) settled(t *testing.T, timeout time.Duration, what string, cond func(model.WatchEvent) bool) model.WatchEvent {
	t.Helper()
	if e := w.drain(t); cond(e) {
		return e
	}
	return w.next(t, timeout, what, cond)
}

func inSync(e model.WatchEvent) bool {
	return e.Summary.Overall == model.OverallOK && e.Summary.Pools == 1 && e.Summary.SyncingPools == 0
}

// W1: the stream reports a new pool, a new member and the sync state,
// without any polling by the client.
func TestW1WatchPushesPoolsAndSyncState(t *testing.T) {
	c := NewCluster(t, 2)
	A, B := c.Node(0), c.Node(1)
	c.StartAll()
	wA := watchNode(t, A)
	first := wA.next(t, 15*time.Second, "the first event", func(model.WatchEvent) bool { return true })
	if !slices.Equal(first.Topics, model.AllTopics) || len(first.Boot) != 16 || first.Summary.Pools != 0 ||
		first.Summary.Overall != model.OverallOK || first.Summary.Problems == nil {
		t.Fatalf("first event: %+v", first)
	}
	dirA, code := c.CreatePool(A, "w")
	wA.next(t, 30*time.Second, "topic pools with one pool", func(e model.WatchEvent) bool {
		return slices.Contains(e.Topics, model.TopicPools) && e.Summary.Pools == 1
	})
	wB := watchNode(t, B)
	if e := wB.next(t, 15*time.Second, "B's first event", func(model.WatchEvent) bool { return true }); e.Summary.Pools != 0 {
		t.Fatalf("B's first event: %+v", e)
	}
	// From here on every event of B is a push caused by the join.
	wB.drain(t)

	// The cut keeps B "joining" until its stream has shown it.
	c.Link(0, 1).Cut()
	dirB := c.Join(B, code, "w")
	syncing := wB.next(t, 30*time.Second, "B syncing the joined pool", func(e model.WatchEvent) bool {
		return e.Summary.Pools == 1 && e.Summary.SyncingPools == 1 && e.Summary.Overall == model.OverallSyncing
	})
	// While the link is still cut A cannot learn of B, so its pools state is
	// stable: every pools event of A after this drain is caused by the
	// restore and B's admission.
	beforeAdmission := wA.drain(t)
	c.Link(0, 1).Restore()
	WaitMembers(t, []*Node{A, B}, "w", 2, 90*time.Second)
	wA.next(t, 30*time.Second, "topic pools pushed for the restored link and B's admission", func(e model.WatchEvent) bool {
		return slices.Contains(e.Topics, model.TopicPools) && e.Rev > beforeAdmission.Rev
	})
	joined := wB.next(t, 90*time.Second, "B in sync after the join", inSync)
	if joined.Rev <= syncing.Rev || joined.Boot != syncing.Boot {
		t.Fatalf("B: %+v after %+v", joined, syncing)
	}

	// After a file went from A to B, the end state both streams show is in
	// sync (a check of the end state, not a proof of a push: settled
	// accepts the state already shown).
	WriteFile(t, filepath.Join(dirA, "a.txt"), "hello")
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
	if e := wA.settled(t, 60*time.Second, "A's end state in sync", inSync); e.Boot != first.Boot {
		t.Fatalf("A: %+v, first %+v", e, first)
	}
	wB.settled(t, 60*time.Second, "B's end state in sync", inSync)
}

// W2: a daemon that stops ends the stream at once (open streams must not
// delay its shutdown); after the restart the stream has a new boot.
func TestW2WatchEndsAndNewBootAfterRestart(t *testing.T) {
	c := NewCluster(t, 1)
	A := c.Node(0)
	c.StartAll()
	w := watchNode(t, A)
	first := w.next(t, 15*time.Second, "the first event", func(model.WatchEvent) bool { return true })
	// The stream must end well before the API's shutdown timeout (5 s),
	// which is what an open stream would otherwise cost: measured while
	// Stop still waits for the daemon.
	ended := make(chan time.Duration, 1)
	start := time.Now()
	go func() { <-w.finished; ended <- time.Since(start) }()
	A.Stop() // SIGTERM at once, then waits for the exit
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("shutdown took %v with an open watch stream", d)
	}
	select {
	case d := <-ended:
		if d > 2*time.Second {
			t.Fatalf("the stream ended %v after SIGTERM, want at most 2s", d)
		}
		if err := w.endErr(); !errors.Is(err, api.ErrUnreachable) {
			t.Fatalf("the end of the stream must be reported as unreachable: %v", err)
		}
		t.Logf("stream ended %v after SIGTERM", d)
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not end with the daemon")
	}
	A.Start()
	w2 := watchNode(t, A)
	e := w2.next(t, 15*time.Second, "the first event after the restart", func(model.WatchEvent) bool { return true })
	if e.Boot == first.Boot || len(e.Boot) != 16 || !slices.Equal(e.Topics, model.AllTopics) {
		t.Fatalf("after restart: %+v, before: %+v", e, first)
	}
	t.Logf("boots: %s -> %s", first.Boot, e.Boot)
}
