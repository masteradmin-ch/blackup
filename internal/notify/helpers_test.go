package notify

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"
)

type clock struct{ t time.Time }

func newClock() *clock                   { return &clock{t: time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)} }
func (c *clock) Now() time.Time          { return c.t }
func (c *clock) Advance(d time.Duration) { c.t = c.t.Add(d) }
func quiet() *slog.Logger                { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// sink records messages (as a Sender) and can act as a Channel.
type sink struct {
	mu   sync.Mutex
	name string
	msgs []Message
	fail bool
}

func (s *sink) Enqueue(m Message) { s.mu.Lock(); s.msgs = append(s.msgs, m); s.mu.Unlock() }
func (s *sink) Name() string      { return s.name }
func (s *sink) Send(_ context.Context, m Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return errors.New(s.name + " is down")
	}
	s.msgs = append(s.msgs, m)
	return nil
}
func (s *sink) titles() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, m := range s.msgs {
		out = append(out, string(m.Kind)+":"+m.Title)
	}
	return out
}

func seqIDs() func() string {
	n := 0
	return func() string { n++; return []string{"aaaa0001", "aaaa0002", "bbbb0003", "bbbb0004", "cccc0005"}[n-1] }
}
