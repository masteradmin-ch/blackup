package update

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"os"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/model"
)

const (
	checkEvery  = 24 * time.Hour
	checkJitter = time.Hour
	firstMin    = time.Minute
	firstMax    = time.Hour
	// tickEvery: the due time is compared with the clock this often, since
	// a long timer stands still while the device sleeps.
	tickEvery = time.Minute
)

// CheckerDeps are what a Checker works with.
type CheckerDeps struct {
	Current string // version.Version
	File    string // <state>/update.json: the last result
	Source  Source
	Log     *slog.Logger
	// Enabled and SetEnabled are the setting update_check.
	Enabled    func() bool
	SetEnabled func(bool) error
	// Managed names what this installation is updated with instead, "" for
	// a client that updates itself.
	Managed func() string
	// OnChange is called after a check that found another latest release.
	OnChange func()

	now  func() time.Time
	rand func(max time.Duration) time.Duration // in [0, max)
}

type checkState struct {
	Latest    string    `json:"latest,omitempty"`
	CheckedAt time.Time `json:"checked_at,omitzero"`
	// TriedAt is the last attempt, successful or not: restarts must not
	// make an installation that gets errors ask more often.
	TriedAt time.Time `json:"tried_at,omitzero"`
}

// Checker asks once a day, and on request, whether there is a new release.
// It implements api.UpdateService.
type Checker struct {
	d CheckerDeps

	checking sync.Mutex // one request at a time

	mu   sync.Mutex
	last checkState
	due  time.Time
}

func NewChecker(d CheckerDeps) *Checker {
	if d.now == nil {
		d.now = time.Now
	}
	if d.rand == nil {
		d.rand = func(m time.Duration) time.Duration { return rand.N(m) }
	}
	// Wall clock only: the monotonic part stands still while the device sleeps.
	clock := d.now
	d.now = func() time.Time { return clock().Round(0) }
	c := &Checker{d: d}
	b, err := os.ReadFile(d.File)
	if err == nil {
		err = json.Unmarshal(b, &c.last)
	}
	now := d.now()
	if err != nil || c.last.CheckedAt.After(now) || c.last.TriedAt.After(now) { // broken, or the clock was wrong
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			d.Log.Warn("ignoring the stored result of the last update check", "err", err)
		}
		c.last = checkState{}
	}
	c.due = now.Add(firstMin + d.rand(firstMax-firstMin))
	if next := c.next(c.last.TriedAt); !c.last.TriedAt.IsZero() && next.After(c.due) {
		c.due = next
	}
	return c
}

// next is a day after t, an hour more or less.
func (c *Checker) next(t time.Time) time.Time {
	return t.Add(checkEvery - checkJitter + c.d.rand(2*checkJitter))
}

// UpdateInfo is the last result; it asks nobody.
func (c *Checker) UpdateInfo(context.Context) (model.UpdateView, error) { return c.view(), nil }

func (c *Checker) view() model.UpdateView {
	c.mu.Lock()
	last := c.last
	c.mu.Unlock()
	v := model.UpdateView{Enabled: c.d.Enabled(), Current: c.d.Current, Latest: last.Latest, Available: Newer(c.d.Current, last.Latest)}
	if !last.CheckedAt.IsZero() {
		v.CheckedAt = &last.CheckedAt
	}
	if c.d.Managed != nil {
		v.Managed = c.d.Managed()
	}
	return v
}

// UpdateCheck asks now, also when the daily check is off. On an error the
// last result stays as it was.
func (c *Checker) UpdateCheck(ctx context.Context) (model.UpdateView, error) {
	if err := c.check(ctx); err != nil {
		return model.UpdateView{}, model.Errorf(model.KindInternal, "cannot check for a new version: %v", err)
	}
	return c.view(), nil
}

// UpdateSettings switches the daily check on or off.
func (c *Checker) UpdateSettings(_ context.Context, req model.UpdateSettingsRequest) (model.UpdateView, error) {
	if err := c.d.SetEnabled(req.Enabled); err != nil {
		return model.UpdateView{}, err
	}
	return c.view(), nil
}

func (c *Checker) check(ctx context.Context) error {
	c.checking.Lock()
	defer c.checking.Unlock()
	latest, err := c.d.Source.Latest(ctx)
	now := c.d.now()
	c.mu.Lock()
	c.due = c.next(now) // after a failure too: no hurry, no hammering
	changed := err == nil && latest != c.last.Latest
	c.last.TriedAt = now
	if err == nil {
		c.last.Latest, c.last.CheckedAt = latest, now
	}
	state := c.last
	c.mu.Unlock()
	b, werr := json.Marshal(state)
	if werr == nil {
		werr = fsutil.WriteFileAtomic(c.d.File, append(b, '\n'), 0o600)
	}
	if werr != nil { // the result counts all the same, until the next start
		c.d.Log.Warn("cannot store the result of the update check", "err", werr)
	}
	if err != nil {
		return err
	}
	if changed && c.d.OnChange != nil {
		c.d.OnChange()
	}
	return nil
}

// tick makes the daily check if it is on and due. Being offline is normal:
// it is only logged for debugging.
func (c *Checker) tick(ctx context.Context) {
	c.mu.Lock()
	now := c.d.now()
	if c.due.Sub(now) > checkEvery+checkJitter { // the clock was set back
		c.due = now.Add(firstMin + c.d.rand(firstMax-firstMin))
	}
	due := !now.Before(c.due)
	c.mu.Unlock()
	if !due || !c.d.Enabled() {
		return
	}
	if err := c.check(ctx); err != nil && ctx.Err() == nil {
		c.d.Log.Debug("update check failed", "err", err)
	}
}

// Run makes the daily checks until ctx ends.
func (c *Checker) Run(ctx context.Context) {
	c.d.Log.Info("looking for new versions", "daily", c.d.Enabled())
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.tick(ctx)
		}
	}
}
