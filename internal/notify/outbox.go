package notify

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// Message is one notification. AlarmID and Event tie it to an alarm event
// ("raised", "resolved", "reminded"; empty for tests) so the Center can record
// its delivery (see Center.Notified).
type Message struct {
	Kind    Kind
	Title   string
	Text    string
	At      time.Time
	AlarmID string
	Event   string
}

type Channel interface {
	Name() string
	Send(ctx context.Context, m Message) error
}

// Route sends the given kinds (empty: all) to a channel.
type Route struct {
	Channel Channel
	Kinds   []Kind
}

func (r Route) wants(k Kind) bool {
	return k == KindTest || len(r.Kinds) == 0 || slices.Contains(r.Kinds, k)
}

type ChannelState struct {
	Name        string    `json:"name"`
	LastOK      time.Time `json:"last_ok,omitzero"`
	LastErrorAt time.Time `json:"last_error_at,omitzero"`
	LastError   string    `json:"last_error,omitempty"`
	Pending     int       `json:"pending"`
	Dropped     int       `json:"dropped"`
}

// Sender takes messages to deliver (implemented by *Outbox).
type Sender interface{ Enqueue(m Message) }

type item struct {
	channel  string
	msg      Message
	first    time.Time
	attempts int
	next     time.Time
	lastErr  string
}

const sendTimeout = 30 * time.Second

// maxPending bounds each channel's queue (Task 103, security review I3): a
// flood of hints to a channel that is down must not grow without limit.
// Beyond it the oldest hint is dropped, then the oldest other non-alarm;
// alarms are never dropped.
const maxPending = 500

// retryAfter is the wait after the n-th failed attempt (spec §6.2).
func retryAfter(n int) time.Duration {
	switch n {
	case 1:
		return time.Minute
	case 2:
		return 5 * time.Minute
	case 3:
		return 15 * time.Minute
	}
	return time.Hour
}

// Outbox delivers messages per channel with retries; a failing channel
// never delays another (spec §6.2).
type Outbox struct {
	mu      sync.Mutex
	flushMu sync.Mutex
	now     func() time.Time
	log     *slog.Logger
	routes  map[string]Route
	order   []string
	queue   []*item
	state   map[string]*ChannelState
	timeout time.Duration
	deliver func(m Message, channel string)
}

func NewOutbox(now func() time.Time, log *slog.Logger) *Outbox {
	// UTC: the channel times reach --json (final review minor 6)
	utc := func() time.Time { return now().UTC() }
	return &Outbox{now: utc, log: log, routes: map[string]Route{}, state: map[string]*ChannelState{}, timeout: sendTimeout}
}

// SetOnDelivered registers fn, called (without internal locks held) after a
// channel has accepted a message. The service wires Center.Notified here.
func (o *Outbox) SetOnDelivered(fn func(m Message, channel string)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.deliver = fn
}

// Channels lists the names of the currently routed channels.
func (o *Outbox) Channels() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.order)
}

// EnqueueFor queues m for one channel only (if routed and subscribed to the
// kind). The 24h give-up clock starts at m.At, so a re-sent message does not
// get a fresh day (see Center.Resend). It is idempotent: a message with the
// same AlarmID, Event and At that is already queued for the channel is not
// queued twice.
func (o *Outbox) EnqueueFor(channel string, m Message) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r, ok := o.routes[channel]
	if !ok || !r.wants(m.Kind) {
		return
	}
	if m.AlarmID != "" && slices.ContainsFunc(o.queue, func(it *item) bool {
		return it.channel == channel && it.msg.AlarmID == m.AlarmID && it.msg.Event == m.Event && it.msg.At.Equal(m.At)
	}) {
		return
	}
	now := o.now()
	first := m.At
	if first.IsZero() {
		first, m.At = now, now
	}
	o.queue = append(o.queue, &item{channel: channel, msg: m, first: first, next: now})
	o.bound(channel)
}

// bound drops items of channel beyond maxPending (see maxPending). o.mu is
// held.
func (o *Outbox) bound(channel string) {
	for {
		n, hint, other := 0, -1, -1
		for i, it := range o.queue {
			if it.channel != channel {
				continue
			}
			n++
			switch {
			case it.msg.Kind == KindHint && hint < 0:
				hint = i
			case it.msg.Kind != KindAlarm && it.msg.Kind != KindHint && other < 0:
				other = i
			}
		}
		drop := hint
		if drop < 0 {
			drop = other
		}
		if n <= maxPending || drop < 0 {
			return
		}
		it := o.queue[drop]
		o.queue = slices.Delete(o.queue, drop, drop+1)
		if st := o.state[channel]; st != nil {
			st.Dropped++
			st.LastErrorAt, st.LastError = o.now(), "queue full: dropped the oldest notice"
		}
		o.log.Warn("notification dropped: queue full", "channel", channel, "title", it.msg.Title)
	}
}

func (o *Outbox) SetRoutes(rs []Route) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.routes, o.order = map[string]Route{}, nil
	for _, r := range rs {
		n := r.Channel.Name()
		o.routes[n] = r
		o.order = append(o.order, n)
		if o.state[n] == nil {
			o.state[n] = &ChannelState{Name: n}
		}
	}
	o.queue = slices.DeleteFunc(o.queue, func(it *item) bool { _, ok := o.routes[it.channel]; return !ok })
}

func (o *Outbox) Enqueue(m Message) {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := o.now()
	if m.At.IsZero() {
		m.At = now
	}
	for _, n := range o.order {
		if o.routes[n].wants(m.Kind) {
			o.queue = append(o.queue, &item{channel: n, msg: m, first: now, next: now})
			o.bound(n)
		}
	}
}

// Flush sends everything that is due. Only one Flush runs at a time. Each
// channel is served by its own goroutine, so a hanging channel never delays
// another (spec §6.2). A channel stops after its first failure in a Flush: its
// other due items are skipped for this Flush, keep their own retry time and
// count no attempt (so one always-rejected message cannot block later ones).
func (o *Outbox) Flush(ctx context.Context) {
	o.flushMu.Lock()
	defer o.flushMu.Unlock()
	o.mu.Lock()
	now := o.now()
	byChannel := map[string][]*item{}
	var names []string
	for _, it := range o.queue {
		if !now.Before(it.next) {
			if byChannel[it.channel] == nil {
				names = append(names, it.channel)
			}
			byChannel[it.channel] = append(byChannel[it.channel], it)
		}
	}
	o.mu.Unlock()
	var wg sync.WaitGroup
	for _, n := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o.flushChannel(ctx, now, byChannel[n])
		}()
	}
	wg.Wait()
}

func (o *Outbox) flushChannel(ctx context.Context, now time.Time, items []*item) {
	failed := false // after the first failure the channel's other items wait for their own retry time
	for _, it := range items {
		if ctx.Err() != nil {
			return
		}
		o.mu.Lock()
		r, ok := o.routes[it.channel]
		o.mu.Unlock()
		if !ok {
			continue
		}
		if now.Sub(it.first) >= 24*time.Hour {
			why := "gave up after 24h"
			if it.lastErr != "" {
				why += ": " + it.lastErr
			}
			o.finish(it, false, why)
			continue
		}
		if failed {
			continue
		}
		sctx, cancel := context.WithTimeout(ctx, o.timeout)
		err := r.Channel.Send(sctx, it.msg)
		cancel()
		if err != nil && ctx.Err() != nil {
			return // shutting down: not the channel's fault
		}
		o.mu.Lock()
		st := o.state[it.channel]
		if err != nil {
			it.attempts++
			it.next = o.now().Add(retryAfter(it.attempts))
			failed = true
			it.lastErr = err.Error()
			st.LastErrorAt, st.LastError = o.now(), it.lastErr
			o.mu.Unlock()
			o.log.Warn("notification failed, will retry", "channel", it.channel, "title", it.msg.Title, "attempt", it.attempts, "err", err)
			continue
		}
		st.LastOK = o.now()
		fn := o.deliver
		o.mu.Unlock()
		o.finish(it, true, "")
		if fn != nil {
			fn(it.msg, it.channel)
		}
	}
}

func (o *Outbox) finish(it *item, sent bool, why string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.queue = slices.DeleteFunc(o.queue, func(x *item) bool { return x == it })
	if !sent {
		st := o.state[it.channel]
		st.Dropped++
		st.LastErrorAt, st.LastError = o.now(), why
		o.log.Error("notification dropped", "channel", it.channel, "title", it.msg.Title, "reason", why)
	}
}

func (o *Outbox) States() []ChannelState {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := []ChannelState{}
	for _, n := range o.order {
		st := *o.state[n]
		for _, it := range o.queue {
			if it.channel == n {
				st.Pending++
			}
		}
		out = append(out, st)
	}
	return out
}
