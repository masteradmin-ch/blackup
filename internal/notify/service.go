package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// Devices is pool.Manager: the other members and when they were last seen.
type Devices interface {
	DevicesSeen(ctx context.Context) ([]model.SeenDevice, error)
}

type Deps struct {
	Dir        string                                                          // notify/: notify.json, alarms.jsonl (0700)
	DeviceName string                                                          // this device, in alarm titles
	Devices    Devices                                                         // nil: no "not seen" hints
	Pause      func() model.PauseView                                          // nil: never paused
	ResumedAt  func() time.Time                                                // since when this device can hear the others again after a pause; nil: never paused
	DiskPaths  func(ctx context.Context) []string                              // nil: no disk check
	Aside      func(context.Context) (sets []model.AsideSet, unknown []string) // files that were kept, and the IDs of pools nobody can tell it of now; nil: no hints
	StatDisk   func(string) (Disk, error)                                      // nil: StatDisk
	ReadSecret func(string) ([]byte, error)                                    // nil: ReadSecret
	HTTP       *http.Client                                                    // nil: 30s default client
	MailTLS    *tls.Config                                                     // nil: system roots
	Now        func() time.Time
	Log        *slog.Logger
	// Hub asks this device's hub (spec §6.4 "Vom Client"); configured is
	// false (or Hub nil) where no hub is set up.
	Hub func(ctx context.Context, req model.RemoteRequest, w io.Writer) (configured bool, err error)
}

// checkTimeout bounds each check that asks Syncthing (pool paths, devices),
// so a hung Syncthing cannot stall the outbox and Kuma.
const checkTimeout = 30 * time.Second

// statTimeout bounds one statfs: a dead network mount must not stall the
// tick (statfs itself cannot be cancelled).
const statTimeout = 10 * time.Second

// Service is the notification side of the daemon (spec §6): it runs the
// checks, delivers the alarms through the outbox and pushes Kuma.
//
// It never stops the daemon over its own files: with a broken notify.json it
// runs without channels (ConfigErr says why, alarm "notify:config-file");
// an unreadable alarms.jsonl is moved aside and a fresh one started (hint
// "notify:alarm-log").
//
// Locking: ctl serializes config changes: apply, and NotifySet from reading
// the config to applying the changed one.
// pushMu serializes Kuma pushes, so two never overlap; apply never takes it,
// so a config change never waits for Kuma (a push in flight finishes with
// the config it started with). mu protects cfg, problems and the Kuma
// fields; it is never held while sending or while calling into the Center
// or the Outbox. Order: ctl or pushMu before mu. diskMu protects the statfs
// bookkeeping.
type Service struct {
	d         Deps
	ctl       sync.Mutex
	pushMu    sync.Mutex
	mu        sync.Mutex
	cfg       Config
	out       *Outbox
	center    *Center
	kuma      *Kuma
	kumaLast  time.Time
	kumaUp    *bool // state of the last successful push; nil: none yet
	kumaState ChannelState
	problems  map[string]string
	cfgErr    error                           // notify.json could not be loaded (fixed at start)
	selfConds map[string]model.AlarmCondition // the service's own problems ("notify:" keys)

	waiting time.Time // when Tick first saw Syncthing not back after a pause; zero: it is

	asideBusy atomic.Bool               // still asking for the sets of files that were moved aside
	hinted    map[string]model.AsideSet // alarm ID -> set, see noteHinted; only for Tick

	statTimeout time.Duration
	diskMu      sync.Mutex
	diskLast    map[string]Disk // last answer per path
	diskBusy    map[string]bool // statfs still running (hung) per path
}

func (s *Service) configPath() string { return filepath.Join(s.d.Dir, "notify.json") }

// NewService loads notify.json and the alarm log from d.Dir and queues again
// what a channel has not accepted before the last stop (spec §6.4).
func NewService(d Deps) (*Service, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.StatDisk == nil {
		d.StatDisk = StatDisk
	}
	if d.ReadSecret == nil {
		d.ReadSecret = ReadSecret
	}
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(d.Dir, 0o700); err != nil {
		return nil, err
	}
	s := &Service{d: d, out: NewOutbox(d.Now, d.Log), kumaState: ChannelState{Name: "kuma"}, selfConds: map[string]model.AlarmCondition{},
		statTimeout: statTimeout, diskLast: map[string]Disk{}, diskBusy: map[string]bool{}}
	cfg, err := LoadConfig(s.configPath())
	if err == nil {
		if verr := cfg.Validate(); verr != nil { // hand-edited values count as broken too
			err = fmt.Errorf("%s: %w", s.configPath(), verr)
		}
	}
	if err != nil {
		d.Log.Error("notifications are off: cannot load the notification settings", "err", err)
		s.cfgErr = model.Errorf(model.KindConflict, "notify.json is invalid: %v; fix or move it, then restart the blackup daemon", err)
		s.selfConds["notify:config-file"] = model.AlarmCondition{Severity: model.SeverityAlarm,
			Title: "Notifications are off: the notification settings file is invalid", Code: model.AlarmNotifyConfig, Text: s.cfgErr.Error()}
		cfg = DefaultConfig() // all channels off
	}
	s.center = s.openCenter(filepath.Join(d.Dir, "alarms.jsonl"))
	// Order matters (F4): routes first, so Resend knows the channels; the
	// delivery callback before Resend, so a resent message is recorded; and
	// Resend once, before the first Sync, Tick and Flush.
	s.apply(cfg)
	s.out.SetOnDelivered(s.center.Notified)
	s.center.Resend(s.out)
	return s, nil
}

// openCenter opens the alarm log. One that cannot be read is moved aside, so
// that new alarms are stored in a fresh one; if even that fails they are kept
// in memory (and still sent).
func (s *Service) openCenter(path string) *Center {
	c, err := OpenCenter(path, s.d.Now, s.out, s.d.Log)
	if err == nil {
		return c
	}
	aside := path + ".unreadable-" + s.d.Now().UTC().Format("20060102T150405Z")
	if rerr := os.Rename(path, aside); rerr != nil {
		s.d.Log.Error("cannot read or move the alarm log; new alarms are kept in memory only", "path", path, "err", err, "move_err", rerr)
		s.selfConds["notify:alarm-log"] = model.AlarmCondition{Severity: model.SeverityAlarm,
			Title: "The alarm log cannot be used", Code: model.AlarmLog, Text: fmt.Sprintf("%v; new alarms are kept in memory only until the daemon restarts", err)}
	} else {
		s.d.Log.Error("cannot read the alarm log; moved it aside and started a new one", "path", path, "moved_to", aside, "err", err)
		s.selfConds["notify:alarm-log"] = model.AlarmCondition{Severity: model.SeverityHint,
			Title: "The alarm log could not be read; earlier alarms are not shown", Code: model.AlarmLogRead, Text: fmt.Sprintf("%v; moved to %s", err, aside)}
	}
	return newCenter(path, s.d.Now, s.out, s.d.Log)
}

// ConfigErr is why notify.json could not be loaded (nil if it could). While
// it is set the service runs without channels; the notify API calls report
// it, and settings must not be saved over the broken file.
func (s *Service) ConfigErr() error { return s.cfgErr }

// apply makes cfg current: channels, Kuma and reminders. A changed Kuma
// target gets a push on the next tick.
func (s *Service) apply(cfg Config) {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	s.applyLocked(cfg)
}

// applyLocked is apply for a caller that holds ctl (NotifySet).
func (s *Service) applyLocked(cfg Config) {
	routes, kuma, problems := Build(cfg, s.d.ReadSecret, s.d.HTTP, s.d.MailTLS)
	for ch, p := range problems {
		s.d.Log.Error("notification channel cannot be used", "channel", ch, "problem", p)
	}
	s.out.SetRoutes(routes)
	s.center.SetRemind(time.Duration(cfg.RemindS) * time.Second)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg, s.problems = cfg, problems
	if (kuma == nil) != (s.kuma == nil) || (kuma != nil && kuma.PushURL != s.kuma.PushURL) {
		s.kumaLast, s.kumaUp = time.Time{}, nil
	}
	s.kuma = kuma
}

// Center is the alarm store; the backup manager reports into it.
func (s *Service) Center() *Center { return s.center }

// Problems lists the enabled channels that cannot be used (name -> reason).
func (s *Service) Problems() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.problems)
}

// AlarmAfter is how long a backup may fail before it is an alarm.
func (s *Service) AlarmAfter() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Duration(s.cfg.AlarmAfterS) * time.Second
}

// Notice sends a one-off hint (no alarm) through the channels that take
// hints, e.g. "a member changed the backup settings" (Phase-4 spec §4.3
// rule 4). It is not recorded like an alarm: a restart before the next
// Tick loses it; the backup log still has the change.
func (s *Service) Notice(title, text string) {
	s.out.Enqueue(Message{Kind: KindHint, Title: title, Text: text})
}

func (s *Service) snapshot() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Tick runs the checks, sends reminders, flushes the outbox and pushes Kuma
// when due.
func (s *Service) Tick(ctx context.Context) {
	cfg := s.snapshot()
	s.center.Sync("notify:", s.selfConds)
	// asked before ResumedAt below: a pause that ends in between is then
	// still seen as one or the other
	var pv model.PauseView
	if s.d.Pause != nil {
		pv = s.d.Pause()
	}
	s.syncPause(pv)
	if s.d.DiskPaths != nil {
		cctx, cancel := context.WithTimeout(ctx, checkTimeout)
		paths := s.d.DiskPaths(cctx)
		cancel()
		active := map[string]bool{}
		for _, a := range s.center.Active() {
			if strings.HasPrefix(a.Key, "disk:") {
				active[a.Key] = true
			}
		}
		s.forgetDisks(paths)
		unknown := false // some path did not answer and has no earlier answer
		answered := map[string]bool{}
		conds := DiskConditions(s.d.DeviceName, paths, cfg.DiskMinFreePct, active, func(p string) (Disk, error) {
			d, err := s.statDisk(p)
			if errors.Is(err, errNoAnswer) {
				unknown = true
			} else if err == nil {
				answered["disk:"+d.ID] = true
			}
			return d, err
		})
		if unknown {
			// unknown is not resolved: an alarm whose filesystem nobody
			// answered for may belong to the silent path
			for _, a := range s.center.Active() {
				if _, ok := conds[a.Key]; strings.HasPrefix(a.Key, "disk:") && !ok && !answered[a.Key] {
					c := a.Condition()
					c.Code, c.Args = model.AlarmDiskLow, deviceArgs(s.d.DeviceName) // one raised before v0.8.1 has none
					conds[a.Key] = c
				}
			}
		}
		s.center.Sync("disk:", conds)
	}
	s.syncIgnored(ctx)
	// While paused, until Syncthing is back and shortly after that, this device
	// has not heard the others: the hints stay as they are.
	if s.d.Devices != nil && !pv.Paused && pv.Change == "" && !s.justResumed() {
		cctx, cancel := context.WithTimeout(ctx, checkTimeout)
		devs, err := s.d.Devices.DevicesSeen(cctx)
		cancel()
		if err == nil {
			s.center.Sync("stale:", StaleConditions(devs, cfg.Stale, s.d.Now()))
		} else {
			// skipped, so the hints are not resolved by mistake
			s.d.Log.Debug("cannot list devices for the stale hint", "err", err)
		}
	}
	s.center.Tick()
	s.out.Flush(ctx)
	s.pushKuma(ctx, false)
}

// syncPause updates the alarms about the pause pv.
func (s *Service) syncPause(pv model.PauseView) {
	now := s.d.Now()
	if pv.Paused || pv.Change == "" {
		s.waiting = time.Time{}
	} else if s.waiting.IsZero() {
		s.waiting = now
	}
	resumed := s.waiting
	if s.d.ResumedAt != nil {
		// earlier than the first look, unless the clock was changed
		if at := s.d.ResumedAt(); !at.IsZero() && at.Before(resumed) {
			resumed = at
		}
	}
	active := map[string]model.AlarmCondition{}
	for _, a := range s.center.Active() {
		active[a.Key] = a.Condition()
	}
	s.center.Sync("pause:", PauseConditions(s.d.DeviceName, pv, resumed, active, now))
}

func (s *Service) justResumed() bool {
	if s.d.ResumedAt == nil {
		return false
	}
	at := s.d.ResumedAt()
	// in the future: the clock was set back, so it is not recent
	ago := s.d.Now().Sub(at)
	return !at.IsZero() && ago >= 0 && ago < staleGrace
}

type diskResult struct {
	d   Disk
	err error
}

// statDisk is d.StatDisk with a bounded wait. A path whose statfs does not
// answer in time is logged, and its last answer stands (none: the path is
// skipped), so a hung mount neither raises nor resolves an alarm. While it
// hangs it is not asked again, so at most one goroutine per path is stuck.
func (s *Service) statDisk(p string) (Disk, error) {
	s.diskMu.Lock()
	last, known := s.diskLast[p]
	if s.diskBusy[p] {
		s.diskMu.Unlock()
		s.d.Log.Debug("disk check still hangs", "path", p)
		return s.lastDisk(last, known, p)
	}
	s.diskBusy[p] = true
	s.diskMu.Unlock()
	ch := make(chan diskResult, 1)
	stat := s.d.StatDisk
	go func() {
		d, err := stat(p)
		s.diskMu.Lock()
		delete(s.diskBusy, p)
		if err == nil {
			s.diskLast[p] = d
		} else {
			delete(s.diskLast, p)
		}
		s.diskMu.Unlock()
		ch <- diskResult{d, err}
	}()
	t := time.NewTimer(s.statTimeout)
	defer t.Stop()
	select {
	case r := <-ch:
		return r.d, r.err
	case <-t.C:
		s.d.Log.Warn("disk check timed out; is the filesystem hanging?", "path", p, "timeout", s.statTimeout)
		return s.lastDisk(last, known, p)
	}
}

// errNoAnswer: a statfs did not answer in time and there is no earlier answer.
var errNoAnswer = errors.New("disk check did not answer")

func (s *Service) lastDisk(last Disk, known bool, p string) (Disk, error) {
	if known {
		return last, nil
	}
	return Disk{}, fmt.Errorf("%s: %w", p, errNoAnswer)
}

// forgetDisks drops the last answers of paths no longer checked.
func (s *Service) forgetDisks(paths []string) {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	for p := range s.diskLast {
		if !slices.Contains(paths, p) {
			delete(s.diskLast, p)
		}
	}
}

// kumaMessage is the state Kuma gets (spec §6.3): up "OK", or down with the
// title of the oldest unresolved alarm. Deliberately the title, not the text
// (orchestrator ruling): a backup alarm's text can carry borg error details,
// which do not belong on a status page. Hints and acknowledging change
// nothing.
func (s *Service) kumaMessage() (bool, string) {
	oldest, bad := s.center.Oldest()
	if !bad {
		return true, "OK"
	}
	n := 0
	for _, a := range s.center.Active() {
		if a.Severity == model.SeverityAlarm {
			n++
		}
	}
	msg := oldest.Title
	if n > 1 {
		msg += fmt.Sprintf(" (+%d more)", n-1)
	}
	return false, msg
}

// pushKuma pushes when forced, when the interval is over or when the state
// changed since the last successful push. A failed push leaves kumaLast as
// it is, so the next tick tries again.
func (s *Service) pushKuma(ctx context.Context, force bool) error {
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	up, msg := s.kumaMessage()
	s.mu.Lock()
	k := s.kuma
	interval := time.Duration(s.cfg.Kuma.IntervalS) * time.Second
	due := force || s.kumaUp == nil || *s.kumaUp != up || s.d.Now().Sub(s.kumaLast) >= interval
	s.mu.Unlock()
	if k == nil || !due {
		return nil
	}
	pctx, cancel := context.WithTimeout(ctx, sendTimeout)
	err := k.Push(pctx, up, msg)
	cancel()
	if err != nil && ctx.Err() != nil {
		return err // shutting down: not Kuma's fault
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kuma != k {
		return err // the target changed meanwhile: its first push is still due
	}
	now := s.d.Now().UTC()
	if err != nil {
		s.kumaState.LastErrorAt, s.kumaState.LastError = now, err.Error()
		s.d.Log.Warn("kuma push failed", "err", err)
		return err
	}
	s.kumaLast, s.kumaUp, s.kumaState.LastOK = now, &up, now
	return nil
}

// Loop checks at once and then every interval until ctx ends.
func (s *Service) Loop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	s.Tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Tick(ctx)
		}
	}
}
