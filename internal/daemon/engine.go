package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

var (
	// pauseCheckEvery is how often the engine looks by the wall clock
	// whether a pause has run out, and tries again to start Syncthing. A
	// timer for the end alone is not enough: it stands still while the
	// device sleeps. A var only for tests.
	pauseCheckEvery = 30 * time.Second
	// settleTimeout is how long a pause or resume request waits for
	// Syncthing. A var only for tests.
	settleTimeout = 10 * time.Second
)

// startExits is how often Syncthing may exit during a start before the start
// counts as failed, a few seconds with the supervisor's back-off. A slow start
// does not exit.
const startExits = 3

// errWrongDevice: the API answered as another device than this home's
// certificate says. That process must not sync.
var errWrongDevice = errors.New("a different process may be listening on the GUI socket")

type engineState int

const (
	engineChanging engineState = iota
	engineReady                // Syncthing runs, is checked and may be asked
	engineStopped              // no Syncthing process is left
)

// engine keeps Syncthing running, or stopped while this device is paused.
// One goroutine (run) does both, one after the other, so pauses and resumes
// in quick succession cannot overlap: it always goes for what paused says
// now. While Syncthing is not ready the client is blocked, so that nobody
// waits for it or mistakes its silence for an answer.
type engine struct {
	bin, home string
	sup       *syncthing.Supervisor
	client    *syncthing.Client // everyone's
	options   map[string]any
	paused    func() bool
	until     func() *time.Time // when the pause ends; nil: not by itself, or not paused
	expire    func() bool       // whether a pause has run out since the last call
	before    func()            // called before Syncthing is started after a pause
	started   func()            // Syncthing runs again after a pause; nobody has asked it yet
	changed   func()            // something may be different now
	log       *slog.Logger

	self string        // this device; set before run
	poke chan struct{} // look at paused now
	done chan struct{} // run has ended

	mu     sync.Mutex
	state  engineState
	since  time.Time     // when Syncthing last started again after a pause
	err    error         // why the last start failed; nil while there is no reason yet
	change chan struct{} // closed when settle should look again
}

func newEngine(e *engine) *engine {
	e.poke, e.done, e.change = make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
	e.client.Block(syncthing.ErrSuspended)
	return e
}

func (e *engine) set(s engineState, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state, e.err = s, err
	e.wakeLocked()
}

// wake lets settle look again.
func (e *engine) wake() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.wakeLocked()
}

func (e *engine) wakeLocked() {
	close(e.change)
	e.change = make(chan struct{})
}

func (e *engine) get() (engineState, <-chan struct{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state, e.change
}

// connect waits until the started Syncthing answers, checks that it is this
// home's and sets blackup's options. It uses a client of its own: the shared
// one is blocked until this has succeeded.
func (e *engine) connect(ctx context.Context) error {
	c := syncthing.NewUnixClient(e.sup.GUISocket(), e.sup.APIKey)
	if err := syncthing.WaitReady(ctx, c, syncthingReadyTimeout); err != nil {
		state := e.sup.State()
		last := state.LastError
		if last == "" {
			last = "none"
		}
		return fmt.Errorf("%w (syncthing restarts=%d, last error: %s)", err, state.Restarts, last)
	}
	got, err := c.MyID(ctx)
	if err != nil {
		return err
	}
	// Do not trust whoever answered first: the expected device ID comes from
	// the home directory's own certificate, never from the network. The
	// shared client is pinned to it (ExpectDeviceID), but that alone would
	// only refuse single answers, not this process.
	if e.self == "" {
		if e.self, err = syncthing.DeviceIDOf(ctx, e.bin, e.home); err != nil {
			return fmt.Errorf("verify syncthing device id: %w", err)
		}
	}
	if got != e.self {
		return fmt.Errorf("syncthing API answered as device %q, but this home's certificate is device %q (%w)", got, e.self, errWrongDevice)
	}
	if err := c.SetOptions(ctx, e.options); err != nil {
		return fmt.Errorf("configure syncthing: %w", err)
	}
	return nil
}

// open lets everyone ask Syncthing, after connect has succeeded.
func (e *engine) open() {
	e.client.ExpectDeviceID(e.self)
	e.client.Unblock()
	e.set(engineReady, nil)
}

// back notes that Syncthing runs again after a pause.
func (e *engine) back() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.since = time.Now().Round(0) // wall clock, as the end of the pause
}

func (e *engine) syncingSince() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.since
}

// later is the later of resumed, when the last pause ended, and syncingSince:
// only from then on can this device have heard the others.
func (e *engine) later(resumed time.Time) time.Time {
	if since := e.syncingSince(); since.After(resumed) {
		return since
	}
	return resumed
}

// run follows paused until ctx ends. A failed start is no reason to stop:
// it is reported like any Syncthing that is down, and tried again.
func (e *engine) run(ctx context.Context) {
	defer close(e.done)
	tick := time.NewTicker(pauseCheckEvery)
	defer tick.Stop()
	for ctx.Err() == nil {
		if e.expire() {
			e.log.Info("the pause has run out")
			e.changed()
		}
		switch state, _ := e.get(); {
		case e.paused():
			if state != engineStopped {
				e.stop(ctx)
				continue // that may have taken longer than the pause
			}
		case state != engineReady:
			e.start(ctx)
		}
		e.wake() // the pause may have changed back to what the state already was
		var end <-chan time.Time
		if until := e.until(); until != nil {
			end = time.After(time.Until(*until))
		}
		select {
		case <-ctx.Done():
		case <-e.poke:
		case <-end:
		case <-tick.C:
		}
	}
}

func (e *engine) stop(ctx context.Context) {
	e.log.Info("paused, stopping syncthing")
	e.set(engineChanging, nil)
	e.client.Block(syncthing.ErrSuspended) // first, so that nobody sees it go down
	if e.sup.Suspend(ctx) != nil {
		return // the daemon stops
	}
	e.set(engineStopped, nil)
	e.log.Info("syncthing stopped until syncing is resumed")
	e.changed()
}

// start starts Syncthing and returns when it is ready, has failed or is not
// wanted any more.
func (e *engine) start(ctx context.Context) {
	e.log.Info("resuming, starting syncthing")
	e.mu.Lock()
	err := e.err // stays until the start succeeds
	e.mu.Unlock()
	e.set(engineChanging, err) // from here on a pause has something to stop
	e.before()
	before := e.sup.State().Restarts
	e.sup.Resume()
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	res := make(chan error, 1)
	go func() { res <- e.connect(cctx) }()
	exits := time.NewTicker(200 * time.Millisecond)
	defer exits.Stop()
	for {
		select {
		case <-exits.C:
			if s := e.sup.State(); s.Restarts-before >= startExits {
				cancel()
				<-res
				e.fail(ctx, fmt.Errorf("syncthing keeps exiting (last error: %s)", s.LastError))
				return
			}
		case <-e.poke:
			if e.paused() {
				cancel()
				<-res
				nudge(e.poke) // for run
				return
			}
		case err := <-res:
			switch {
			case ctx.Err() != nil:
			case err != nil:
				e.fail(ctx, err)
			default:
				e.started()
				e.back()
				e.open()
				e.log.Info("syncing again")
				e.changed()
			}
			return
		}
	}
}

func (e *engine) fail(ctx context.Context, err error) {
	e.log.Error("cannot start syncthing after the pause, will retry", "err", err)
	if errors.Is(err, errWrongDevice) {
		e.sup.Suspend(ctx)
	} // otherwise it goes on: it may only be slow, e.g. after an update
	e.set(engineChanging, err)
	e.client.Block(e.ready())
	e.changed()
}

// pauseView adds to v, the pause as it is wanted, what Syncthing still has
// to do for it.
func (e *engine) pauseView(v model.PauseView) model.PauseView {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case v.Paused && e.state != engineStopped:
		v.Change = model.PauseStopping
	case v.Paused || e.state == engineReady:
	case e.err != nil:
		v.Change, v.Error = model.PauseFailed, e.err.Error()
	default:
		v.Change = model.PauseStarting
	}
	return v
}

// ready is nil when Syncthing may be asked, else what to tell a user who
// wants something that needs it. The pause itself is not its business.
func (e *engine) ready() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.state == engineReady:
		return nil
	case e.err != nil:
		return model.ErrorWithCode(model.KindConflict, model.CodeSyncthingNotReady, "Syncthing does not start: %v", e.err)
	}
	return model.ErrSyncthingStarting
}

// settle makes a change of the pause take effect and returns once Syncthing
// has really stopped, is ready again or could not start. After
// settleTimeout, or when ctx ends, it goes on without the caller.
func (e *engine) settle(ctx context.Context) {
	nudge(e.poke)
	ctx, cancel := context.WithTimeout(ctx, settleTimeout)
	defer cancel()
	for {
		_, change := e.get()
		if v := e.pauseView(model.PauseView{Paused: e.paused()}); v.Change == "" || v.Change == model.PauseFailed {
			return
		}
		select {
		case <-change:
		case <-ctx.Done():
			return
		case <-e.done:
			return
		}
	}
}

// view is Syncthing as the status shows it. Being stopped by a pause is no
// error; an older one is not news then.
func (e *engine) view(version string) model.SyncthingView {
	s := e.sup.State()
	v := model.SyncthingView{Running: s.Running, PID: s.PID, Restarts: s.Restarts, LastError: s.LastError, Version: version}
	e.mu.Lock()
	err := e.err
	e.mu.Unlock()
	switch {
	case e.paused():
		v.LastError = ""
	case err != nil:
		v.Running, v.PID, v.LastError = false, 0, err.Error()
	}
	return v
}

// perRun calls f for every stretch in which Syncthing can be asked, with a
// context that ends with it. In between it only waits. The event watchers
// need this because every new process counts its events from 1 again: each
// f starts with a fresh cursor, and none of its requests reaches a later
// process.
func perRun(ctx context.Context, client *syncthing.Client, f func(ctx context.Context)) {
	for {
		rctx, end, err := client.Session(ctx)
		if err != nil {
			return
		}
		f(rctx)
		end()
	}
}
