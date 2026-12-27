package notify

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestOutboxRoutesByKind(t *testing.T) {
	c := newClock()
	o := NewOutbox(c.Now, quiet())
	ntfy, mail := &sink{name: "ntfy"}, &sink{name: "mail"}
	o.SetRoutes([]Route{{Channel: ntfy}, {Channel: mail, Kinds: []Kind{KindAlarm}}})
	o.Enqueue(Message{Kind: KindAlarm, Title: "a"})
	o.Enqueue(Message{Kind: KindHint, Title: "h"})
	o.Flush(context.Background())
	if !slices.Equal(ntfy.titles(), []string{"alarm:a", "hint:h"}) || !slices.Equal(mail.titles(), []string{"alarm:a"}) {
		t.Fatalf("%q %q", ntfy.titles(), mail.titles())
	}
}

func TestOutboxIsolatesChannelsAndGivesUp(t *testing.T) {
	c := newClock()
	o := NewOutbox(c.Now, quiet())
	ntfy, mail := &sink{name: "ntfy"}, &sink{name: "mail", fail: true}
	o.SetRoutes([]Route{{Channel: ntfy}, {Channel: mail}})
	o.Enqueue(Message{Kind: KindAlarm, Title: "a"})
	o.Flush(context.Background())
	if len(ntfy.titles()) != 1 {
		t.Fatal("ntfy must get the alarm at once")
	}
	state := func(name string) ChannelState {
		for _, s := range o.States() {
			if s.Name == name {
				return s
			}
		}
		t.Fatalf("no state %s", name)
		return ChannelState{}
	}
	if s := state("mail"); s.Pending != 1 || s.LastError != "mail is down" {
		t.Fatalf("%+v", s)
	}
	attempts := 1
	for _, step := range []time.Duration{59 * time.Second, time.Second, 5 * time.Minute, 15 * time.Minute, time.Hour} {
		c.Advance(step)
		before := state("mail").LastErrorAt
		o.Flush(context.Background())
		if !state("mail").LastErrorAt.Equal(before) {
			attempts++
		}
	}
	if attempts != 5 { // t=0, 1m, 6m, 21m, 81m
		t.Fatalf("attempts = %d", attempts)
	}
	mail.fail = false
	c.Advance(23 * time.Hour)
	o.Flush(context.Background())
	if s := state("mail"); s.Pending != 0 || s.Dropped != 1 {
		t.Fatalf("must give up after 24h: %+v", s)
	}
	if len(mail.titles()) != 0 {
		t.Fatal("dropped, not sent")
	}
}

func TestOutboxSetRoutesDropsRemovedChannels(t *testing.T) {
	c := newClock()
	o := NewOutbox(c.Now, quiet())
	mail := &sink{name: "mail", fail: true}
	o.SetRoutes([]Route{{Channel: mail}})
	o.Enqueue(Message{Kind: KindAlarm, Title: "a"})
	o.Flush(context.Background())
	if s := o.States(); len(s) != 1 || s[0].Pending != 1 {
		t.Fatalf("precondition: one pending item, got %+v", s)
	}
	o.SetRoutes(nil)
	if s := o.States(); len(s) != 0 {
		t.Fatalf("removed channel still listed: %+v", s)
	}
	o.SetRoutes([]Route{{Channel: mail}}) // the channel returns: its old items must be gone
	s := o.States()
	if len(s) != 1 || s[0].Pending != 0 {
		t.Fatalf("queued items of the removed channel survived: %+v", s)
	}
	if s[0].LastError != "mail is down" {
		t.Fatalf("channel state is kept by name: %+v", s[0])
	}
}

// hanging blocks in Send until its context ends.
type hanging struct {
	mu    sync.Mutex
	calls int
}

func (h *hanging) Name() string { return "mail" }
func (h *hanging) Send(ctx context.Context, _ Message) error {
	h.mu.Lock()
	h.calls++
	h.mu.Unlock()
	<-ctx.Done()
	return ctx.Err()
}

func TestOutboxHangingChannelDoesNotDelayOthers(t *testing.T) {
	c := newClock()
	o := NewOutbox(c.Now, quiet())
	o.timeout = 2 * time.Second
	ntfy, mail := &sink{name: "ntfy"}, &hanging{}
	o.SetRoutes([]Route{{Channel: mail}, {Channel: ntfy}})
	o.Enqueue(Message{Kind: KindAlarm, Title: "a"})
	o.Enqueue(Message{Kind: KindAlarm, Title: "b"})
	done := make(chan struct{})
	go func() { o.Flush(context.Background()); close(done) }()
	deadline := time.Now().Add(1500 * time.Millisecond)
	for len(ntfy.titles()) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("ntfy waited for the hanging channel")
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case <-done:
		t.Fatal("Flush returned before the hanging Send timed out (test is void)")
	default:
	}
	<-done
	mail.mu.Lock()
	defer mail.mu.Unlock()
	if mail.calls != 1 {
		t.Fatalf("a failing channel must stop after its first failure, got %d sends", mail.calls)
	}
	for _, s := range o.States() {
		if s.Name == "mail" && s.Pending != 2 {
			t.Fatalf("both items stay queued: %+v", s)
		}
	}
}

func TestOutboxSkippedItemsKeepOwnRetryTimeWithoutAttempt(t *testing.T) {
	c := newClock()
	o := NewOutbox(c.Now, quiet())
	mail := &sink{name: "mail", fail: true}
	o.SetRoutes([]Route{{Channel: mail}})
	o.Enqueue(Message{Kind: KindAlarm, Title: "a"})
	o.Enqueue(Message{Kind: KindAlarm, Title: "b"})
	o.Flush(context.Background()) // a fails (attempt 1); b is skipped, no attempt
	mail.fail = false
	o.Flush(context.Background()) // a is not due yet; b is due now
	if got := mail.titles(); !slices.Equal(got, []string{"alarm:b"}) {
		t.Fatalf("b must go out at the next Flush: %q", got)
	}
	c.Advance(time.Minute)
	o.Flush(context.Background())
	if got := mail.titles(); !slices.Equal(got, []string{"alarm:b", "alarm:a"}) {
		t.Fatalf("%q", got)
	}
}

// pickyChannel rejects one title forever.
type pickyChannel struct {
	sink
	bad string
}

func (p *pickyChannel) Send(ctx context.Context, m Message) error {
	if m.Title == p.bad {
		return errors.New("rejected")
	}
	return p.sink.Send(ctx, m)
}

func TestOutboxRejectedMessageDoesNotBlockLaterOnes(t *testing.T) {
	c := newClock()
	o := NewOutbox(c.Now, quiet())
	ntfy := &pickyChannel{sink: sink{name: "ntfy"}, bad: "bad"}
	o.SetRoutes([]Route{{Channel: ntfy}})
	o.Enqueue(Message{Kind: KindAlarm, Title: "bad"})
	o.Flush(context.Background())
	o.Enqueue(Message{Kind: KindAlarm, Title: "good"})
	o.Flush(context.Background()) // bad is not due yet, good goes out
	if got := ntfy.titles(); !slices.Equal(got, []string{"alarm:good"}) {
		t.Fatalf("%q", got)
	}
	for range 30 { // bad keeps failing without ever blocking the channel
		c.Advance(30 * time.Minute)
		o.Enqueue(Message{Kind: KindAlarm, Title: "later"})
		o.Flush(context.Background())
	}
	if n := len(ntfy.titles()); n != 31 {
		t.Fatalf("later messages were blocked: %d delivered", n)
	}
}

func TestOutboxEnqueueForIsIdempotent(t *testing.T) {
	c := newClock()
	o := NewOutbox(c.Now, quiet())
	mail := &sink{name: "mail"}
	o.SetRoutes([]Route{{Channel: mail}})
	m := Message{Kind: KindAlarm, Title: "a", AlarmID: "aaaa0001", Event: "raised", At: c.Now()}
	o.Enqueue(m)
	o.EnqueueFor("mail", m)
	o.EnqueueFor("mail", m)
	o.Flush(context.Background())
	if len(mail.titles()) != 1 {
		t.Fatalf("%q", mail.titles())
	}
}

func TestOutboxStopsOnCancelWithoutCountingFailures(t *testing.T) {
	c := newClock()
	o := NewOutbox(c.Now, quiet())
	mail := &sink{name: "mail"}
	o.SetRoutes([]Route{{Channel: mail}})
	o.Enqueue(Message{Kind: KindAlarm, Title: "a"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	o.Flush(ctx)
	s := o.States()[0]
	if s.Pending != 1 || s.LastError != "" || !s.LastErrorAt.IsZero() || len(mail.titles()) != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestOutboxGiveUpKeepsLastError(t *testing.T) {
	c := newClock()
	o := NewOutbox(c.Now, quiet())
	o.SetRoutes([]Route{{Channel: &sink{name: "mail", fail: true}}})
	o.Enqueue(Message{Kind: KindAlarm, Title: "a"})
	o.Flush(context.Background())
	c.Advance(25 * time.Hour)
	o.Flush(context.Background())
	if s := o.States()[0]; s.Dropped != 1 || s.LastError != "gave up after 24h: mail is down" {
		t.Fatalf("%+v", s)
	}
}

// Channel times are UTC like every other time in --json (final review
// minor 6), also with a local clock.
func TestOutboxStateTimesAreUTC(t *testing.T) {
	c := newClock()
	c.t = c.t.In(time.FixedZone("CEST", 2*3600))
	o := NewOutbox(c.Now, quiet())
	ok, bad := &sink{name: "ntfy"}, &sink{name: "mail", fail: true}
	o.SetRoutes([]Route{{Channel: ok}, {Channel: bad}})
	o.Enqueue(Message{Kind: KindAlarm, Title: "a"})
	o.Flush(context.Background())
	for _, s := range o.States() {
		for _, at := range []time.Time{s.LastOK, s.LastErrorAt} {
			if !at.IsZero() && at.Location() != time.UTC {
				t.Fatalf("%s: %v", s.Name, at)
			}
		}
	}
}

// Task 103 (security review I3): a channel's queue is bounded; the oldest
// hints go first, alarms are never dropped.
func TestOutboxQueueIsBoundedAndKeepsAlarms(t *testing.T) {
	c := newClock()
	o := NewOutbox(c.Now, quiet())
	ntfy, mail := &sink{name: "ntfy"}, &sink{name: "mail"}
	o.SetRoutes([]Route{{Channel: ntfy}, {Channel: mail, Kinds: []Kind{KindAlarm}}})
	for range 10 {
		o.Enqueue(Message{Kind: KindAlarm, Title: "a"})
	}
	for i := range maxPending + 100 {
		o.Enqueue(Message{Kind: KindHint, Title: "h" + string(rune('0'+i%10))})
	}
	st := o.States()
	if st[0].Pending != maxPending || st[0].Dropped != 110 || st[1].Pending != 10 || st[1].Dropped != 0 {
		t.Fatalf("%+v", st)
	}
	// only alarms over the bound: kept all the same
	for range maxPending + 5 {
		o.EnqueueFor("ntfy", Message{Kind: KindAlarm, Title: "b"})
	}
	o.Flush(context.Background())
	alarms := 0
	for _, s := range ntfy.titles() {
		if s == "alarm:a" || s == "alarm:b" {
			alarms++
		}
	}
	if alarms != 10+maxPending+5 {
		t.Fatalf("alarms delivered: %d of %d", alarms, 10+maxPending+5)
	}
}
