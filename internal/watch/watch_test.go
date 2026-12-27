package watch

import (
	"context"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// fakeSource returns a settable snapshot and counts evaluations.
type fakeSource struct {
	mu    sync.Mutex
	fps   map[string]string
	sum   model.WatchSummary
	err   error
	calls int
}

func newFake() *fakeSource {
	f := &fakeSource{fps: map[string]string{}, sum: model.WatchSummary{Overall: model.OverallOK, Problems: []model.WatchProblem{}}}
	for _, t := range model.AllTopics {
		f.fps[t] = "0"
	}
	return f
}

func (f *fakeSource) set(topic, fp string) { f.mu.Lock(); f.fps[topic] = fp; f.mu.Unlock() }
func (f *fakeSource) setOverall(o string)  { f.mu.Lock(); f.sum.Overall = o; f.mu.Unlock() }
func (f *fakeSource) fail(err error)       { f.mu.Lock(); f.err = err; f.mu.Unlock() }
func (f *fakeSource) count() int           { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }

func (f *fakeSource) src(context.Context) (Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return Snapshot{}, f.err
	}
	return Snapshot{Summary: f.sum, Fingerprints: maps.Clone(f.fps)}, nil
}

const fast = 20 * time.Millisecond

func start(t *testing.T, f *fakeSource, o Options) *Hub {
	t.Helper()
	if o.Coalesce == 0 {
		o.Coalesce = fast
	}
	h := New(f.src, o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return h
}

// waitCount polls until the source has been evaluated at least n times.
func waitCount(t *testing.T, f *fakeSource, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for f.count() < n {
		if time.Now().After(deadline) {
			t.Fatalf("source evaluated %d times, want %d", f.count(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func next(t *testing.T, s *Subscription) model.WatchEvent {
	t.Helper()
	select {
	case _, ok := <-s.Ready():
		if !ok {
			t.Fatal("subscription ended")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event within 2s")
	}
	ev, ok := s.Take()
	if !ok {
		t.Fatal("Ready fired but nothing to take")
	}
	return ev
}

func none(t *testing.T, s *Subscription) {
	t.Helper()
	select {
	case _, ok := <-s.Ready():
		if ok {
			if ev, ok := s.Take(); ok {
				t.Fatalf("unexpected event %+v", ev)
			}
		}
	case <-time.After(10 * fast):
	}
}

func subscribe(t *testing.T, h *Hub) *Subscription {
	t.Helper()
	s, err := h.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestSubscribeBeforeFirstEvaluationGetsAllTopics(t *testing.T) {
	f := newFake()
	h := New(f.src, Options{Coalesce: fast})
	s := subscribe(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)
	ev := next(t, s)
	if !slices.Equal(ev.Topics, model.AllTopics) || ev.Rev != 1 || ev.Boot != h.Boot() || ev.Summary.Overall != model.OverallOK {
		t.Fatalf("first event = %+v", ev)
	}
}

func TestLateSubscriberGetsCurrentStateWithAllTopics(t *testing.T) {
	f := newFake()
	h := start(t, f, Options{})
	early := subscribe(t, h)
	next(t, early) // rev 1
	f.set(model.TopicPools, "1")
	h.Trigger()
	if ev := next(t, early); ev.Rev != 2 {
		t.Fatalf("rev = %d", ev.Rev)
	}
	late := subscribe(t, h)
	ev := next(t, late)
	if ev.Rev != 2 || !slices.Equal(ev.Topics, model.AllTopics) {
		t.Fatalf("late subscriber got %+v", ev)
	}
}

func TestRevisionOnlyOnChange(t *testing.T) {
	f := newFake()
	h := start(t, f, Options{})
	s := subscribe(t, h)
	next(t, s)
	h.Trigger()
	none(t, s)
	f.set(model.TopicAlarms, "x")
	h.Trigger()
	ev := next(t, s)
	if ev.Rev != 2 || !slices.Equal(ev.Topics, []string{model.TopicAlarms}) {
		t.Fatalf("event = %+v", ev)
	}
	f.setOverall(model.OverallSyncing) // summary alone changed (topic list may be empty)
	h.Trigger()
	ev = next(t, s)
	if ev.Rev != 3 || ev.Topics == nil || ev.Summary.Overall != model.OverallSyncing {
		t.Fatalf("summary-only change = %+v", ev)
	}
}

func TestTriggersCoalesce(t *testing.T) {
	f := newFake()
	h := start(t, f, Options{Coalesce: 100 * time.Millisecond})
	s := subscribe(t, h)
	next(t, s)
	before := f.count()
	for range 50 {
		h.Trigger()
	}
	waitCount(t, f, before+1)
	time.Sleep(3 * 100 * time.Millisecond) // absence check: no further evaluation follows
	if n := f.count() - before; n < 1 || n > 2 {
		t.Fatalf("%d evaluations for one burst of triggers, want 1 (2 at most)", n)
	}
}

func TestSlowSubscriberGetsMergedTopics(t *testing.T) {
	f := newFake()
	h := start(t, f, Options{})
	s := subscribe(t, h)
	next(t, s)
	probe := subscribe(t, h) // a fast reader that tells when rev 3 is published
	next(t, probe)
	f.set(model.TopicAlarms, "1")
	h.Trigger()
	for ev := next(t, probe); ev.Rev < 2; ev = next(t, probe) {
	}
	f.set(model.TopicPools, "1")
	f.setOverall(model.OverallProblem)
	h.Trigger()
	for ev := next(t, probe); ev.Rev < 3; ev = next(t, probe) {
	}
	subscribe(t, h) // takes the hub lock: the evaluation has offered to everyone
	ev, ok := s.Take()
	if !ok {
		t.Fatal("nothing pending")
	}
	if ev.Rev != 3 || !slices.Equal(ev.Topics, []string{model.TopicPools, model.TopicAlarms}) || ev.Summary.Overall != model.OverallProblem {
		t.Fatalf("merged event = %+v", ev)
	}
	if _, ok := s.Take(); ok {
		t.Fatal("second Take must be empty")
	}
}

func TestSubscriberLimit(t *testing.T) {
	h := start(t, newFake(), Options{MaxSubscribers: 2})
	a := subscribe(t, h)
	subscribe(t, h)
	if _, err := h.Subscribe(); model.KindOf(err) != model.KindConflict {
		t.Fatalf("third subscriber: %v", err)
	}
	a.Close()
	if _, err := h.Subscribe(); err != nil {
		t.Fatalf("after one left: %v", err)
	}
}

func TestCloseEndsSubscriptions(t *testing.T) {
	f := newFake()
	h := start(t, f, Options{})
	s := subscribe(t, h)
	next(t, s)
	h.Close()
	select {
	case _, ok := <-s.Ready():
		if ok {
			t.Fatal("Ready must be closed, not signalled")
		}
	case <-time.After(time.Second):
		t.Fatal("Ready not closed")
	}
	if _, err := h.Subscribe(); model.KindOf(err) != model.KindConflict {
		t.Fatalf("subscribe after Close: %v", err)
	}
	f.set(model.TopicPools, "after")
	c := f.count()
	h.Trigger() // must not panic on closed subscriptions
	waitCount(t, f, c+1)
	s.Close() // idempotent
}

func TestRunEndClosesSubscriptions(t *testing.T) {
	h := New(newFake().src, Options{Coalesce: fast})
	s := subscribe(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	next(t, s)
	cancel()
	<-done
	if _, ok := <-s.Ready(); ok {
		t.Fatal("subscription still open after Run ended")
	}
}

func TestBoot(t *testing.T) {
	a, b := New(newFake().src, Options{}), New(newFake().src, Options{})
	if len(a.Boot()) != 16 || a.Boot() == b.Boot() {
		t.Fatalf("boots %q %q", a.Boot(), b.Boot())
	}
	if _, err := hex.DecodeString(a.Boot()); err != nil {
		t.Fatalf("boot not hex: %v", err)
	}
	if c := New(newFake().src, Options{Boot: "fixed"}); c.Boot() != "fixed" {
		t.Fatalf("Options.Boot ignored: %q", c.Boot())
	}
}

func TestSourceErrorChangesNothing(t *testing.T) {
	f := newFake()
	h := start(t, f, Options{})
	s := subscribe(t, h)
	next(t, s)
	f.fail(errors.New("syncthing away"))
	h.Trigger()
	none(t, s)
	f.fail(nil) // same fingerprints as before the error
	h.Trigger()
	none(t, s)
}

func TestConcurrentUse(t *testing.T) {
	f := newFake()
	h := start(t, f, Options{MaxSubscribers: 64})
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			s, err := h.Subscribe()
			if err != nil {
				t.Error(err)
				return
			}
			defer s.Close()
			for j := range 20 {
				f.set(model.TopicPools, string(rune('a'+i))+string(rune('a'+j)))
				h.Trigger()
				s.Take()
			}
		})
	}
	wg.Wait()
}

func TestFingerprint(t *testing.T) {
	a := Fingerprint(map[string]int{"x": 1, "y": 2})
	b := Fingerprint(map[string]int{"y": 2, "x": 1})
	if a != b || len(a) != 64 {
		t.Fatalf("map order changed the fingerprint: %s %s", a, b)
	}
	if Fingerprint([]string{"a"}) == Fingerprint([]string{"b"}) {
		t.Fatal("different values, same fingerprint")
	}
	if Fingerprint(func() {}) == "" {
		t.Fatal("an unmarshalable value still needs a fingerprint")
	}
}
