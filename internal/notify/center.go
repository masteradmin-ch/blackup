package notify

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/model"
)

type Alarm struct {
	ID       string    `json:"id"`
	Key      string    `json:"key"`
	Severity string    `json:"severity"`
	Title    string    `json:"title"`
	Text     string    `json:"text,omitempty"`
	PoolID   string    `json:"pool_id,omitempty"`
	Raised   time.Time `json:"raised"`
	Acked    time.Time `json:"acked,omitzero"`
	Resolved time.Time `json:"resolved,omitzero"`
	Reminded time.Time `json:"reminded,omitzero"`
	Since    time.Time `json:"since,omitzero"` // when the problem began (AlarmCondition.Since)

	Code string            `json:"code,omitempty"`
	Args map[string]string `json:"args,omitempty"`
}

func (a Alarm) Active() bool { return a.Resolved.IsZero() }

// Condition is what a checker reports to keep a as it is.
func (a Alarm) Condition() model.AlarmCondition {
	return model.AlarmCondition{Severity: a.Severity, Title: a.Title, Text: a.Text, PoolID: a.PoolID, Since: a.Since, Code: a.Code, Args: a.Args}
}

type record struct {
	Op    string    `json:"op"`
	Alarm *Alarm    `json:"alarm,omitempty"`
	ID    string    `json:"id,omitempty"`
	At    time.Time `json:"at,omitzero"`
	Text  string    `json:"text,omitempty"`
	// update: the new Text and Since (an update from before G13 has no
	// Since, its alarm had none)
	Since time.Time `json:"since,omitzero"`
	// update: the new ones; an update by a daemon before v0.8.1 has none, and
	// then the old ones no longer fit the text
	Code string            `json:"code,omitempty"`
	Args map[string]string `json:"args,omitempty"`
	// notified: ID = alarm, Event = raised|resolved|reminded, Channel, At = time
	// of the event that was delivered (not of the delivery).
	Event   string `json:"event,omitempty"`
	Channel string `json:"channel,omitempty"`
}

// Alarm events a notification can belong to (Message.Event).
const (
	eventRaised   = "raised"
	eventResolved = "resolved"
	eventReminded = "reminded"
)

type deliveryKey struct{ id, event, channel string }

func randomID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

var newID = randomID

const keepResolved = 365 * 24 * time.Hour

// Center holds this device's alarms (spec §6.4).
type Center struct {
	mu     sync.Mutex
	path   string
	now    func() time.Time
	out    Sender
	log    *slog.Logger
	remind time.Duration
	alarms map[string]*Alarm
	active map[string]string // key -> ID
	// delivered holds, per alarm event and channel, the event time of the
	// newest message the channel accepted.
	delivered map[deliveryKey]time.Time
	needNL    bool // the file lacks a final newline: start the next append with one
	// checked is, per Sync prefix, when its checker last reported (in
	// memory only; for "last check" in the alarm display, spec §6.4).
	checked map[string]time.Time
	// onChange is called after every recorded change (see SetOnChange).
	onChange func()
}

// newCenter is an empty Center that appends to path without reading it.
func newCenter(path string, now func() time.Time, out Sender, log *slog.Logger) *Center {
	return &Center{path: path, now: now, out: out, log: log, alarms: map[string]*Alarm{}, active: map[string]string{},
		delivered: map[deliveryKey]time.Time{}, checked: map[string]time.Time{}}
}

func OpenCenter(path string, now func() time.Time, out Sender, log *slog.Logger) (*Center, error) {
	c := newCenter(path, now, out, log)
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		var r record
		if json.Unmarshal(sc.Bytes(), &r) != nil {
			continue
		}
		c.apply(r)
	}
	if err := sc.Err(); err != nil {
		log.Error("alarm log is damaged, later records are ignored", "path", path, "err", err)
	}
	c.needNL = len(b) > 0 && b[len(b)-1] != '\n'
	cut := now().Add(-keepResolved)
	dropped := false
	for id, a := range c.alarms {
		if !a.Active() && a.Resolved.Before(cut) {
			delete(c.alarms, id)
			for k := range c.delivered {
				if k.id == id {
					delete(c.delivered, k)
				}
			}
			dropped = true
		}
	}
	if dropped {
		if err := c.rewrite(); err != nil {
			log.Error("cannot compact the alarm log, keeping it as it is", "path", path, "err", err)
		}
	}
	return c, nil
}

func (c *Center) apply(r record) {
	switch r.Op {
	case "raise", "snapshot":
		if r.Alarm == nil {
			return
		}
		a := *r.Alarm
		c.alarms[a.ID] = &a
		if a.Active() {
			c.active[a.Key] = a.ID
		}
	case "update":
		if a := c.alarms[r.ID]; a != nil {
			a.Text, a.Since, a.Code, a.Args = r.Text, r.Since, r.Code, r.Args
		}
	case "ack":
		if a := c.alarms[r.ID]; a != nil {
			a.Acked = r.At
		}
	case "remind":
		if a := c.alarms[r.ID]; a != nil {
			a.Reminded = r.At
		}
	case "resolve":
		if a := c.alarms[r.ID]; a != nil {
			a.Resolved = r.At
			delete(c.active, a.Key)
		}
	case "notified":
		if c.alarms[r.ID] != nil {
			k := deliveryKey{r.ID, r.Event, r.Channel}
			if r.At.After(c.delivered[k]) {
				c.delivered[k] = r.At
			}
		}
	}
}

// record applies r and appends it to the file. The caller holds mu.
func (c *Center) record(r record) {
	c.apply(r)
	line, _ := json.Marshal(r)
	line = append(line, '\n')
	if c.needNL {
		line = append([]byte{'\n'}, line...)
	}
	f, err := os.OpenFile(c.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err == nil {
		_, err = f.Write(line)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err == nil {
		c.needNL = false
	} else {
		c.log.Error("cannot write the alarm log", "path", c.path, "err", err)
	}
	if c.onChange != nil { // also after a failed write: the change is in memory
		c.onChange()
	}
}

func (c *Center) rewrite() error {
	var buf bytes.Buffer
	ids := make([]string, 0, len(c.alarms))
	for id := range c.alarms {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int { return c.alarms[a].Raised.Compare(c.alarms[b].Raised) })
	for _, id := range ids {
		line, _ := json.Marshal(record{Op: "snapshot", Alarm: c.alarms[id]})
		buf.Write(append(line, '\n'))
	}
	keys := make([]deliveryKey, 0, len(c.delivered))
	for k := range c.delivered {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b deliveryKey) int {
		return strings.Compare(a.id+"|"+a.event+"|"+a.channel, b.id+"|"+b.event+"|"+b.channel)
	})
	for _, k := range keys {
		line, _ := json.Marshal(record{Op: "notified", ID: k.id, Event: k.event, Channel: k.channel, At: c.delivered[k]})
		buf.Write(append(line, '\n'))
	}
	if err := fsutil.WriteFileAtomic(c.path, buf.Bytes(), 0o600); err != nil {
		return err
	}
	c.needNL = false
	return nil
}

func (c *Center) SetRemind(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.remind = d
}

// SetOnChange registers fn, called after every change the Center records
// (raise, update, resolve, ack, delivery). fn is called with the Center's
// lock held: it must not block or call back into the Center (watch.Hub's
// Trigger does neither).
func (c *Center) SetOnChange(fn func()) {
	c.mu.Lock()
	c.onChange = fn
	c.mu.Unlock()
}

func kindOf(sev string) Kind {
	if sev == model.SeverityHint {
		return KindHint
	}
	return KindAlarm
}

// messageText is an alarm's text for the channels: a known start comes
// first, in UTC with the zone spelled out (a mail is read anywhere, and the
// daemon's own zone may be a server's), like ntfy's time (G13).
func messageText(a *Alarm) string {
	if a.Since.IsZero() {
		return a.Text
	}
	since := "since " + a.Since.UTC().Format("2006-01-02 15:04") + " UTC"
	if a.Text == "" {
		return since
	}
	return since + ": " + a.Text
}

// message builds the notification for an alarm event; ok is false when that
// event is never announced (e.g. a hint resolving).
func message(a *Alarm, event string) (m Message, ok bool) {
	text := messageText(a)
	switch event {
	case eventRaised:
		return Message{Kind: kindOf(a.Severity), Title: a.Title, Text: text, At: a.Raised, AlarmID: a.ID, Event: event}, true
	case eventResolved:
		if a.Severity != model.SeverityAlarm {
			return Message{}, false
		}
		return Message{Kind: KindRecovery, Title: "Resolved: " + a.Title, Text: text, At: a.Resolved, AlarmID: a.ID, Event: event}, true
	default:
		if a.Severity != model.SeverityAlarm {
			return Message{}, false
		}
		return Message{Kind: KindAlarm, Title: "Reminder: " + a.Title, Text: text, At: a.Reminded, AlarmID: a.ID, Event: event}, true
	}
}

// Sync makes the alarms under prefix match active (see plan Task 61). A
// severity other than alarm/hint is treated as alarm.
func (c *Center) Sync(prefix string, active map[string]model.AlarmCondition) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now().UTC()
	c.checked[prefix] = now
	keys := sortedKeys(active)
	for _, k := range keys {
		cond := active[k]
		if id, ok := c.active[k]; ok {
			if a := c.alarms[id]; a.Text != cond.Text || !a.Since.Equal(cond.Since) || a.Code != cond.Code || !maps.Equal(a.Args, cond.Args) {
				c.record(record{Op: "update", ID: id, Text: cond.Text, Since: cond.Since, Code: cond.Code, Args: cond.Args})
			}
			continue
		}
		if cond.Severity != model.SeverityAlarm && cond.Severity != model.SeverityHint {
			c.log.Warn("unknown alarm severity, treating it as alarm", "key", k, "severity", cond.Severity)
			cond.Severity = model.SeverityAlarm
		}
		a := &Alarm{ID: newID(), Key: k, Severity: cond.Severity, Title: cond.Title, Text: cond.Text, PoolID: cond.PoolID, Raised: now, Since: cond.Since,
			Code: cond.Code, Args: cond.Args}
		c.record(record{Op: "raise", Alarm: a})
		c.log.Warn("alarm raised", "id", a.ID, "key", k, "title", a.Title)
		m, _ := message(a, eventRaised)
		c.out.Enqueue(m)
	}
	var gone []string
	for k := range c.active {
		if _, still := active[k]; strings.HasPrefix(k, prefix) && !still {
			gone = append(gone, k)
		}
	}
	slices.Sort(gone)
	for _, k := range gone {
		id := c.active[k]
		c.record(record{Op: "resolve", ID: id, At: now})
		c.log.Info("alarm resolved", "id", id, "key", k)
		if m, ok := message(c.alarms[id], eventResolved); ok {
			c.out.Enqueue(m)
		}
	}
}

// LastCheck is when the checker of key (the Sync with the longest prefix of
// key) last reported; zero if it has not since this start.
func (c *Center) LastCheck(key string) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	best, at := -1, time.Time{}
	for p, t := range c.checked {
		if strings.HasPrefix(key, p) && len(p) > best {
			best, at = len(p), t
		}
	}
	return at
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Notified records that channel accepted m, so a restart does not send it
// again. The service wires it as Outbox.SetOnDelivered(center.Notified).
// Messages without an alarm (tests) are ignored.
func (c *Center) Notified(m Message, channel string) {
	if m.AlarmID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.alarms[m.AlarmID] == nil {
		return
	}
	c.record(record{Op: "notified", ID: m.AlarmID, Event: m.Event, Channel: channel, At: m.At})
}

// Resend queues, for every channel of o, the alarm messages younger than 24h
// that this channel has not accepted yet. The service calls it once after
// Outbox.SetRoutes at start, so a restart neither loses a pending message nor
// repeats a delivered one (spec §6.4 "notified"). Messages that were never
// routed to a channel (kind not subscribed) are skipped by the outbox.
// Call it right after SetRoutes/SetOnDelivered, before the first Sync, Tick
// and Flush; EnqueueFor ignores messages that are already queued, but a message
// whose send is in flight and not yet recorded would still be repeated.
func (c *Center) Resend(o *Outbox) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now().UTC()
	channels := o.Channels()
	for _, snap := range c.sorted(func(*Alarm) bool { return true }, false) {
		a := c.alarms[snap.ID]
		events := []string{eventRaised}
		if !a.Reminded.IsZero() && a.Active() {
			events = append(events, eventReminded)
		}
		if !a.Resolved.IsZero() {
			events = append(events, eventResolved)
		}
		for _, ev := range events {
			m, ok := message(a, ev)
			if !ok || now.Sub(m.At) >= 24*time.Hour {
				continue
			}
			for _, ch := range channels {
				if c.delivered[deliveryKey{a.ID, ev, ch}].Before(m.At) {
					o.EnqueueFor(ch, m)
				}
			}
		}
	}
}

func (c *Center) find(ref string) (*Alarm, error) {
	if a := c.alarms[ref]; a != nil {
		return a, nil
	}
	if len(ref) < 4 {
		return nil, nil
	}
	var hit *Alarm
	for id, a := range c.alarms {
		if strings.HasPrefix(id, ref) {
			if hit != nil {
				return nil, fmt.Errorf("alarm id %q is ambiguous", ref)
			}
			hit = a
		}
	}
	return hit, nil
}

// Ack marks an unresolved alarm as read; it stays visible until resolved.
// Unknown and already resolved alarms give false.
func (c *Center) Ack(ref string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.find(ref)
	if err != nil || a == nil || !a.Active() {
		return false, err
	}
	if a.Acked.IsZero() {
		c.record(record{Op: "ack", ID: a.ID, At: c.now().UTC()})
	}
	return true, nil
}

func (c *Center) AckAll() (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, id := range c.active {
		if a := c.alarms[id]; a.Acked.IsZero() {
			c.record(record{Op: "ack", ID: id, At: c.now().UTC()})
			n++
		}
	}
	return n, nil
}

func (c *Center) sorted(keep func(*Alarm) bool, newestFirst bool) []Alarm {
	out := []Alarm{}
	for _, a := range c.alarms {
		if keep(a) {
			out = append(out, *a)
		}
	}
	slices.SortFunc(out, func(a, b Alarm) int {
		c := a.Raised.Compare(b.Raised)
		if c == 0 {
			c = strings.Compare(a.ID, b.ID) // stable order for alarms raised together
		}
		if newestFirst {
			return -c
		}
		return c
	})
	return out
}

// Active lists unresolved alarms, oldest first.
func (c *Center) Active() []Alarm {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sorted(func(a *Alarm) bool { return a.Active() }, false)
}

// History lists all alarms raised since then, newest first.
func (c *Center) History(since time.Time) []Alarm {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sorted(func(a *Alarm) bool { return !a.Raised.Before(since) }, true)
}

// Oldest is the oldest unresolved alarm of severity alarm (for Kuma).
func (c *Center) Oldest() (Alarm, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	as := c.sorted(func(a *Alarm) bool { return a.Active() && a.Severity == model.SeverityAlarm }, false)
	if len(as) == 0 {
		return Alarm{}, false
	}
	return as[0], true
}

// Tick sends reminders for unacknowledged alarms (off unless SetRemind).
func (c *Center) Tick() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.remind <= 0 {
		return
	}
	now := c.now().UTC()
	for _, a := range c.sorted(func(a *Alarm) bool { return a.Active() && a.Acked.IsZero() && a.Severity == model.SeverityAlarm }, false) {
		last := a.Raised
		if a.Reminded.After(last) {
			last = a.Reminded
		}
		if now.Sub(last) >= c.remind {
			c.record(record{Op: "remind", ID: a.ID, At: now})
			m, _ := message(c.alarms[a.ID], eventReminded)
			c.out.Enqueue(m)
		}
	}
}
