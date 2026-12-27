package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/syncthing/stfake"
)

type countTicker struct{ n atomic.Int32 }

func (c *countTicker) Tick(context.Context) error { c.n.Add(1); return nil }

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestRunLoopTicksAtStartOnIntervalAndDebouncesKicks(t *testing.T) {
	ct := &countTicker{}
	kick := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { RunLoop(ctx, ct, kick, time.Hour, 50*time.Millisecond, quiet()); close(done) }()
	time.Sleep(20 * time.Millisecond)
	if ct.n.Load() != 1 {
		t.Fatalf("initial ticks = %d", ct.n.Load())
	}
	for i := 0; i < 5; i++ { // burst of kicks -> one tick
		select {
		case kick <- struct{}{}:
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	if n := ct.n.Load(); n != 2 {
		t.Fatalf("ticks after burst = %d, want 2", n)
	}
	cancel()
	<-done
}

func TestRunLoopInterval(t *testing.T) {
	ct := &countTicker{}
	ctx, cancel := context.WithTimeout(context.Background(), 130*time.Millisecond)
	defer cancel()
	RunLoop(ctx, ct, make(chan struct{}), 40*time.Millisecond, 10*time.Millisecond, quiet())
	if n := ct.n.Load(); n < 3 {
		t.Fatalf("ticks = %d, want >= 3", n)
	}
}

type eventFake struct {
	*stfake.Fake
	calls atomic.Int32
}

func (e *eventFake) Events(ctx context.Context, since int, _ []string, _ time.Duration) ([]syncthing.Event, error) {
	n := e.calls.Add(1)
	if n == 1 {
		return []syncthing.Event{{ID: 7, Type: "DeviceConnected"}}, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestWatchEventsKicks(t *testing.T) {
	f := &eventFake{Fake: stfake.New("SELF")}
	kick := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchEvents(ctx, f, kick, nil, quiet())
	select {
	case <-kick:
	case <-time.After(time.Second):
		t.Fatal("no kick after event")
	}
}

// scriptedEvents answers each Events call with the next scripted reply and
// reports the since cursor it was called with.
type scriptedEvents struct {
	*stfake.Fake
	replies chan eventReply
	sinces  chan int
}

type eventReply struct {
	evs []syncthing.Event
	err error
}

func newScriptedEvents() *scriptedEvents {
	return &scriptedEvents{Fake: stfake.New("SELF"), replies: make(chan eventReply), sinces: make(chan int, 16)}
}

func (s *scriptedEvents) Events(ctx context.Context, since int, _ []string, _ time.Duration) ([]syncthing.Event, error) {
	s.sinces <- since
	select {
	case r := <-s.replies:
		return r.evs, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *scriptedEvents) nextSince(t *testing.T) int {
	t.Helper()
	select {
	case v := <-s.sinces:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not poll again")
		return 0
	}
}

func TestWatchEventsResetsCursorWhenSyncthingRestarts(t *testing.T) {
	s := newScriptedEvents()
	var restarts atomic.Int32
	kick := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchEvents(ctx, s, kick, func() int { return int(restarts.Load()) }, quiet())

	if got := s.nextSince(t); got != 0 {
		t.Fatalf("first since = %d", got)
	}
	s.replies <- eventReply{evs: []syncthing.Event{{ID: 40, Type: "StateChanged"}}}
	if got := s.nextSince(t); got != 40 {
		t.Fatalf("since after events = %d, want 40", got)
	}
	<-kick
	// Syncthing restarts while the long poll is idle; its event IDs start
	// over, so waiting for IDs > 40 would miss everything until they catch up.
	restarts.Store(1)
	s.replies <- eventReply{} // long poll timed out without events
	if got := s.nextSince(t); got != 0 {
		t.Fatalf("since after restart = %d, want 0", got)
	}
	select {
	case <-kick: // a restart may have changed everything: reconcile
	case <-time.After(time.Second):
		t.Fatal("no kick after syncthing restart")
	}
	s.replies <- eventReply{evs: []syncthing.Event{{ID: 3, Type: "DeviceConnected"}}}
	if got := s.nextSince(t); got != 3 {
		t.Fatalf("since after new events = %d, want 3", got)
	}
}

func TestWatchEventsResetsCursorAfterError(t *testing.T) {
	s := newScriptedEvents()
	kick := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchEvents(ctx, s, kick, nil, quiet())
	s.nextSince(t)
	s.replies <- eventReply{evs: []syncthing.Event{{ID: 9, Type: "StateChanged"}}}
	if got := s.nextSince(t); got != 9 {
		t.Fatalf("since = %d, want 9", got)
	}
	s.replies <- eventReply{err: errors.New("connection refused")}
	if got := s.nextSince(t); got != 0 {
		t.Fatalf("since after error = %d, want 0", got)
	}
}

func TestWatchEventsStopsOnCancel(t *testing.T) {
	s := newScriptedEvents()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { WatchEvents(ctx, s, make(chan struct{}, 1), nil, quiet()); close(done) }()
	s.nextSince(t)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("WatchEvents did not return after cancel")
	}
}

func TestSyncthingOptions(t *testing.T) {
	cfg, _ := config.Load("/nonexistent")
	cfg.DisableRelays = true
	cfg.ReconnectIntervalS = 2
	cfg.ListenAddresses = []string{"tcp://127.0.0.1:1234"}
	o := SyncthingOptions(cfg)
	if o["relaysEnabled"] != false || o["globalAnnounceEnabled"] != true || o["urAccepted"] != -1 ||
		o["autoUpgradeIntervalH"] != 0 || o["reconnectionIntervalS"] != 2 || o["startBrowser"] != false {
		t.Fatalf("options = %+v", o)
	}
	if o["localAnnounceEnabled"] != true || o["natEnabled"] != true || o["crashReportingEnabled"] != false {
		t.Fatalf("options = %+v", o)
	}
	if l := o["listenAddresses"].([]string); l[0] != "tcp://127.0.0.1:1234" {
		t.Fatalf("listen = %v", l)
	}
	// QUIC is preferred over TCP on LAN and WAN (lower value wins) so a peer
	// whose address changes reconnects in seconds instead of minutes.
	priorities := map[string]int{
		"connectionPriorityQuicLan":          5,
		"connectionPriorityTcpLan":           10,
		"connectionPriorityQuicWan":          15,
		"connectionPriorityTcpWan":           30,
		"connectionPriorityUpgradeThreshold": 0,
	}
	for k, want := range priorities {
		if o[k] != want {
			t.Errorf("%s = %v, want %d", k, o[k], want)
		}
	}
	cfg.ReconnectIntervalS = 0
	cfg.DisableGlobalDiscovery, cfg.DisableLocalDiscovery, cfg.DisableNAT = true, true, true
	o = SyncthingOptions(cfg)
	if _, ok := o["reconnectionIntervalS"]; ok {
		t.Fatal("zero reconnect interval must keep Syncthing's default")
	}
	if o["globalAnnounceEnabled"] != false || o["localAnnounceEnabled"] != false || o["natEnabled"] != false {
		t.Fatalf("options = %+v", o)
	}
}

// TestIsControlFolder documents the folder-name convention relevantEvent
// filters on (global-constraints.md: data bk-<id>, ctl bk-<id>-ctl, join
// offer bk-<id>-join; the removal notice folder is bk-<id>-removed).
func TestIsControlFolder(t *testing.T) {
	cases := map[string]bool{
		"bk-abc123":         false,
		"bk-abc123-ctl":     true,
		"bk-abc123-join":    true,
		"bk-abc123-removed": true,
		"":                  false,
	}
	for id, want := range cases {
		if got := isControlFolder(id); got != want {
			t.Errorf("isControlFolder(%q) = %v, want %v", id, got, want)
		}
	}
}

// TestWatchEventsIgnoresDataFolderIndexEvents covers minor finding 15: a
// LocalIndexUpdated/ItemFinished burst for the plain data folder (as a large
// sync produces many times per second) must not kick the reconcile loop.
func TestWatchEventsIgnoresDataFolderIndexEvents(t *testing.T) {
	s := newScriptedEvents()
	kick := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchEvents(ctx, s, kick, nil, quiet())
	s.nextSince(t)
	s.replies <- eventReply{evs: []syncthing.Event{
		{ID: 1, Type: "LocalIndexUpdated", Data: json.RawMessage(`{"folder":"bk-abc123"}`)},
		{ID: 2, Type: "ItemFinished", Data: json.RawMessage(`{"folder":"bk-abc123"}`)},
		{ID: 3, Type: "RemoteIndexUpdated", Data: json.RawMessage(`{"folder":"bk-abc123"}`)},
		{ID: 4, Type: "StateChanged", Data: json.RawMessage(`{"folder":"bk-abc123"}`)},
	}}
	select {
	case <-kick:
		t.Fatal("data-folder index/state events must not kick")
	case <-time.After(200 * time.Millisecond):
	}
	if got := s.nextSince(t); got != 4 {
		t.Fatalf("since after events = %d, want 4 (cursor must still advance)", got)
	}
}

// TestWatchEventsKicksOnControlFolderIndexEvents is the flip side: the same
// event types for a ctl/join/removed folder must still kick promptly.
func TestWatchEventsKicksOnControlFolderIndexEvents(t *testing.T) {
	s := newScriptedEvents()
	kick := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchEvents(ctx, s, kick, nil, quiet())
	s.nextSince(t)
	s.replies <- eventReply{evs: []syncthing.Event{
		{ID: 5, Type: "LocalIndexUpdated", Data: json.RawMessage(`{"folder":"bk-abc123-ctl"}`)},
	}}
	select {
	case <-kick:
	case <-time.After(time.Second):
		t.Fatal("control-folder LocalIndexUpdated must kick")
	}
}

// TestWatchEventsKicksOnFolderErrorsRegardlessOfFolder: FolderErrors is a
// real problem worth reconciling promptly even for a data folder.
func TestWatchEventsKicksOnFolderErrorsRegardlessOfFolder(t *testing.T) {
	s := newScriptedEvents()
	kick := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchEvents(ctx, s, kick, nil, quiet())
	s.nextSince(t)
	s.replies <- eventReply{evs: []syncthing.Event{
		{ID: 6, Type: "FolderErrors", Data: json.RawMessage(`{"folder":"bk-abc123"}`)},
	}}
	select {
	case <-kick:
	case <-time.After(time.Second):
		t.Fatal("FolderErrors must kick even for a data folder")
	}
}

type errTicker struct{ n int }

func (e *errTicker) Tick(context.Context) error { e.n++; return errors.New("syncthing away") }

func TestAfterTickRunsHookAlsoOnError(t *testing.T) {
	inner, hooked := &errTicker{}, 0
	a := afterTick{Ticker: inner, after: func() { hooked++ }}
	if err := a.Tick(context.Background()); err == nil {
		t.Fatal("error swallowed")
	}
	if inner.n != 1 || hooked != 1 {
		t.Fatalf("ticks=%d hooks=%d", inner.n, hooked)
	}
}
