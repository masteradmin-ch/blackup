// Package pause keeps whether this device is paused. It only stores and
// tells; what a pause stops is up to those who ask.
package pause

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// state is pause.json: its own file, because config.json rejects unknown
// fields and would stop an older daemon after a rollback.
type state struct {
	Since     time.Time `json:"since,omitzero"` // set while paused
	Until     time.Time `json:"until,omitzero"` // zero: until resumed
	ResumedAt time.Time `json:"resumed_at,omitzero"`
}

// Store holds the pause of this device and keeps it across restarts.
type Store struct {
	file string
	now  func() time.Time
	log  *slog.Logger

	mu    sync.Mutex
	st    state
	ended bool // a pause ran out and Expire has not told yet
}

// Open reads the stored pause. A broken file counts as not paused: syncing
// too much is safer than a device that stays silent for no visible reason.
func Open(file string, now func() time.Time, log *slog.Logger) *Store {
	// Wall clock only: the monotonic part stands still while the device sleeps.
	s := &Store{file: file, now: func() time.Time { return now().Round(0) }, log: log}
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, &s.st)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Warn("ignoring the stored pause, not paused", "err", err)
		}
		s.st = state{}
	}
	return s
}

// correct moves a pause that began in the future to now: the clock was wrong
// then or was set back since. Otherwise its age would not count, and a timed
// one, which keeps its length, would last too long. The caller holds mu.
func (s *Store) correct(now time.Time) {
	ahead := s.st.Since.Sub(now)
	if s.st.Since.IsZero() || ahead <= 0 {
		return
	}
	s.st.Since = now
	if !s.st.Until.IsZero() {
		s.st.Until = s.st.Until.Add(-ahead)
	}
	if err := s.write(s.st); err != nil {
		s.log.Warn("cannot store the corrected pause", "err", err)
	}
}

// Pause pauses until the given time, nil: until resumed. While paused it
// only replaces the end.
func (s *Store) Pause(until *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.correct(now)
	next := state{Since: now, ResumedAt: s.st.ResumedAt}
	if s.active(now) {
		next.Since = s.st.Since
	}
	if until != nil {
		if !until.After(now) {
			return model.Errorf(model.KindUsage, "the end of the pause must be in the future")
		}
		next.Until = until.Round(0)
	}
	if err := s.write(next); err != nil {
		return err
	}
	s.st, s.ended = next, false // an end not yet told is over
	return nil
}

// Resume ends the pause; without one it does nothing.
func (s *Store) Resume() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.Since.IsZero() {
		return nil
	}
	next := state{ResumedAt: s.now()}
	if err := s.write(next); err != nil {
		return err
	}
	s.st = next
	return nil
}

// View is the pause as it is now.
func (s *Store) View() model.PauseView {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.correct(now)
	if !s.active(now) {
		return model.PauseView{}
	}
	since := s.st.Since
	v := model.PauseView{Paused: true, Since: &since}
	if until := s.st.Until; !until.IsZero() {
		v.Until = &until
	}
	return v
}

// Active reports whether the device is paused now.
func (s *Store) Active() bool { return s.View().Paused }

// ResumedAt is when the last pause ended, zero if none has. An end that has
// passed counts at once, also before Expire was called.
func (s *Store) ResumedAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settle()
	return s.st.ResumedAt
}

// RanOut reports whether the end of the stored pause has passed. Unlike
// Expire it saves nothing, so whoever dies after asking finds the same again.
func (s *Store) RanOut() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.st.Since.IsZero() && !s.active(s.now())
}

// Expire ends a pause whose end has passed and reports that once.
func (s *Store) Expire() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settle()
	ended := s.ended
	s.ended = false
	return ended
}

// settle stores the end of a pause that has run out. The caller holds mu.
func (s *Store) settle() {
	now := s.now()
	s.correct(now)
	if s.st.Since.IsZero() || s.active(now) {
		return
	}
	s.st, s.ended = state{ResumedAt: now}, true
	if err := s.write(s.st); err != nil { // the next start finds the end passed again
		s.log.Warn("cannot store the end of the pause", "err", err)
	}
}

func (s *Store) active(now time.Time) bool {
	return !s.st.Since.IsZero() && (s.st.Until.IsZero() || now.Before(s.st.Until))
}

func (s *Store) write(st state) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(s.file, append(b, '\n'), 0o600)
}

// Service is the Store as the API serves it (api.PauseService). Changed is
// called after every change and makes it take effect before the answer,
// which is View, or what the Store says if that is nil.
type Service struct {
	Store   *Store
	View    func() model.PauseView
	Changed func(ctx context.Context)
}

func (s Service) Pause(ctx context.Context, until *time.Time) (model.PauseView, error) {
	return s.done(ctx, s.Store.Pause(until))
}

func (s Service) Resume(ctx context.Context) (model.PauseView, error) {
	return s.done(ctx, s.Store.Resume())
}

func (s Service) done(ctx context.Context, err error) (model.PauseView, error) {
	if err != nil {
		return model.PauseView{}, err
	}
	s.Changed(ctx)
	if s.View != nil {
		return s.View(), nil
	}
	return s.Store.View(), nil
}
