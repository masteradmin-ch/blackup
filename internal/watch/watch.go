// Package watch tells subscribers when the daemon's state changed (Phase-4
// spec §4.1). The daemon triggers it after anything that may have changed
// the state; the Hub evaluates a Source at most once per coalescing window,
// compares a fingerprint per topic and sends an event naming the changed
// topics. Subscribers that read slowly lose nothing: their one pending event
// accumulates topics.
package watch

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// Snapshot is one evaluation: the summary and a fingerprint per topic
// (every entry of model.AllTopics).
type Snapshot struct {
	Summary      model.WatchSummary
	Fingerprints map[string]string
}

// Source evaluates the current state. It must be cheap: no file system walk,
// no request to another machine.
type Source func(ctx context.Context) (Snapshot, error)

type Options struct {
	Coalesce       time.Duration // 0: 500ms
	MaxSubscribers int           // 0: 8
	Boot           string        // "": 16 random hex characters
	Log            *slog.Logger  // nil: discard
}

// Hub evaluates the Source and feeds the subscriptions.
//
// Locking: mu protects everything below it; a Subscription's own mu is taken
// only inside h.mu or alone (never the other way round).
type Hub struct {
	src  Source
	o    Options
	trig chan struct{}

	mu     sync.Mutex
	closed bool
	subs   map[*Subscription]struct{}
	have   bool // at least one successful evaluation
	rev    uint64
	fps    map[string]string
	sumFP  string
	sum    model.WatchSummary
}

func New(src Source, o Options) *Hub {
	if o.Coalesce <= 0 {
		o.Coalesce = 500 * time.Millisecond
	}
	if o.MaxSubscribers <= 0 {
		o.MaxSubscribers = 8
	}
	if o.Boot == "" {
		b := make([]byte, 8)
		rand.Read(b)
		o.Boot = hex.EncodeToString(b)
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Hub{src: src, o: o, trig: make(chan struct{}, 1), subs: map[*Subscription]struct{}{}}
}

// Boot identifies this daemon start in every event.
func (h *Hub) Boot() string { return h.o.Boot }

// Trigger asks for an evaluation; it never blocks. Triggers during the
// coalescing window are folded into one evaluation.
func (h *Hub) Trigger() {
	select {
	case h.trig <- struct{}{}:
	default:
	}
}

// Run evaluates once, then once per burst of triggers, until ctx ends; it
// closes every subscription before returning.
func (h *Hub) Run(ctx context.Context) {
	defer h.Close()
	h.evaluate(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.trig:
		}
		t := time.NewTimer(h.o.Coalesce)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		select { // a trigger that came during the wait is part of this evaluation
		case <-h.trig:
		default:
		}
		h.evaluate(ctx)
	}
}

func (h *Hub) evaluate(ctx context.Context) {
	snap, err := h.src(ctx)
	if err != nil {
		if ctx.Err() == nil {
			h.o.Log.Warn("cannot evaluate the state for watchers", "err", err)
		}
		return
	}
	sumFP := Fingerprint(snap.Summary)
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := []string{}
	for _, t := range model.AllTopics {
		if !h.have || h.fps[t] != snap.Fingerprints[t] {
			changed = append(changed, t)
		}
	}
	if h.have && len(changed) == 0 && sumFP == h.sumFP {
		return
	}
	h.have, h.rev, h.fps, h.sumFP, h.sum = true, h.rev+1, maps.Clone(snap.Fingerprints), sumFP, snap.Summary
	ev := model.WatchEvent{Boot: h.o.Boot, Rev: h.rev, Topics: changed, Summary: snap.Summary}
	for s := range h.subs {
		s.offer(ev)
	}
}

// Subscribe adds a subscription; it gets the current state with all topics
// at once if there is one. Refused (KindConflict) when MaxSubscribers are
// reached or the hub is closed.
func (h *Hub) Subscribe() (*Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, model.Errorf(model.KindConflict, "the daemon is shutting down")
	}
	if len(h.subs) >= h.o.MaxSubscribers {
		return nil, model.Errorf(model.KindConflict, "too many watchers (at most %d at a time)", h.o.MaxSubscribers)
	}
	s := &Subscription{hub: h, ready: make(chan struct{}, 1)}
	h.subs[s] = struct{}{}
	if h.have {
		s.offer(model.WatchEvent{Boot: h.o.Boot, Rev: h.rev, Topics: slices.Clone(model.AllTopics), Summary: h.sum})
	}
	return s, nil
}

// Close ends every subscription and refuses new ones.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.subs {
		s.end()
	}
	clear(h.subs)
}

func (h *Hub) remove(s *Subscription) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
}

// Subscription is one watcher's queue of at most one pending event.
type Subscription struct {
	hub   *Hub
	ready chan struct{} // cap 1; closed when the subscription ends

	mu      sync.Mutex
	pending *model.WatchEvent
	closed  bool
}

// Ready receives a value when an event may be pending; it is closed when the
// subscription ends. A value can be left over from an event that was
// already taken, so Take may then report none: the reader just waits again.
func (s *Subscription) Ready() <-chan struct{} { return s.ready }

// Take returns the pending event, if any.
func (s *Subscription) Take() (model.WatchEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		return model.WatchEvent{}, false
	}
	ev := *s.pending
	s.pending = nil
	return ev, true
}

// Close ends the subscription; calling it again does nothing.
func (s *Subscription) Close() {
	s.hub.remove(s)
	s.end()
}

func (s *Subscription) offer(ev model.WatchEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if s.pending != nil {
		ev.Topics = mergeTopics(s.pending.Topics, ev.Topics)
	}
	s.pending = &ev
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

func (s *Subscription) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.ready)
	}
}

// mergeTopics is the union of a and b in model.AllTopics order.
func mergeTopics(a, b []string) []string {
	out := []string{}
	for _, t := range model.AllTopics {
		if slices.Contains(a, t) || slices.Contains(b, t) {
			out = append(out, t)
		}
	}
	return out
}

// Fingerprint is the hex SHA-256 of v's JSON (maps marshal with sorted keys,
// so equal values give equal fingerprints). A value that cannot be
// marshalled is fingerprinted by its error text.
func Fingerprint(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		b = []byte("unmarshalable: " + err.Error())
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
