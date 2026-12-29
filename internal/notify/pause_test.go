package notify

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/pause"
)

const pausedTitle = "Syncing on hub has been paused for over 24 hours"

type pauseEnv struct {
	dir, url string
	free     uint64
	devs     *devs
	c        *clock
	pz       *pause.Store
	s        *Service
}

func newPauseEnv(t *testing.T, url string) *pauseEnv {
	t.Helper()
	e := &pauseEnv{dir: t.TempDir(), url: url, free: 50, devs: &devs{}, c: newClock()}
	e.restart(t)
	return e
}

// restart opens the pause and the service again on the same files.
func (e *pauseEnv) restart(t *testing.T) {
	t.Helper()
	e.pz = pause.Open(filepath.Join(e.dir, "pause.json"), e.c.Now, slog.New(slog.DiscardHandler))
	e.s = serviceAt(t, e.dir, e.url, &e.free, e.devs, e.c)
	e.s.d.Pause, e.s.d.ResumedAt = e.pz.View, e.pz.ResumedAt
}

func (e *pauseEnv) tick(after time.Duration) {
	e.c.Advance(after)
	e.s.Tick(context.Background())
}

func (e *pauseEnv) alarms(prefix string) []model.AlarmView {
	var out []model.AlarmView
	for _, a := range e.s.LocalAlarms() {
		if strings.HasPrefix(a.Key, prefix) {
			out = append(out, a)
		}
	}
	return out
}

func TestPauseAlarm(t *testing.T) {
	srv, rec := testServer(t)
	for name, end := range map[string]func(t *testing.T, e *pauseEnv){
		"resume": func(t *testing.T, e *pauseEnv) {
			if err := e.pz.Resume(); err != nil {
				t.Fatal(err)
			}
			e.tick(time.Minute)
		},
		"the end passes": func(t *testing.T, e *pauseEnv) { e.tick(2 * time.Hour) },
	} {
		t.Run(name, func(t *testing.T) {
			before := len(rec.prefixed("ntfy:"))
			e := newPauseEnv(t, srv.URL)
			since := e.c.Now()
			until := since.Add(25 * time.Hour)
			if err := e.pz.Pause(&until); err != nil {
				t.Fatal(err)
			}
			e.tick(24*time.Hour - time.Minute)
			if a := e.alarms("pause:"); len(a) != 0 {
				t.Fatalf("too early: %+v", a)
			}
			e.tick(time.Minute)
			a := e.alarms("pause:")
			if len(a) != 1 || a[0].Key != "pause:device" || a[0].Severity != model.SeverityAlarm || a[0].Title != pausedTitle ||
				a[0].Text != "Resume it in blackup or with 'blackup resume'." || a[0].Since == nil || !a[0].Since.Equal(since) {
				t.Fatalf("%+v", a)
			}
			if got := rec.prefixed("kuma:"); got[len(got)-1] != "kuma:down:"+pausedTitle {
				t.Fatalf("%q", got)
			}
			e.restart(t)
			e.tick(time.Minute)
			if b := e.alarms("pause:"); len(b) != 1 || b[0].ID != a[0].ID {
				t.Fatalf("after a restart: %+v", b)
			}
			end(t, e)
			if b := e.alarms("pause:"); len(b) != 0 {
				t.Fatalf("not resolved: %+v", b)
			}
			want := []string{"ntfy:" + pausedTitle, "ntfy:Resolved: " + pausedTitle}
			if got := rec.prefixed("ntfy:")[before:]; strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("%q", got)
			}
		})
	}
}

func TestStaleDuringPause(t *testing.T) {
	srv, _ := testServer(t)
	e := newPauseEnv(t, srv.URL)
	seen := e.c.Now().Add(-20 * 24 * time.Hour)
	lap := model.SeenDevice{Device: "LAP", Name: "lap", LastSeen: &seen}
	e.devs.list = []model.SeenDevice{lap}
	e.tick(0)
	first := e.alarms("stale:")
	if len(first) != 1 {
		t.Fatalf("%+v", first)
	}
	until := e.c.Now().Add(3 * 24 * time.Hour)
	if err := e.pz.Pause(&until); err != nil {
		t.Fatal(err)
	}
	same := func(when string) {
		t.Helper()
		if a := e.alarms("stale:"); len(a) != 1 || a[0].ID != first[0].ID || a[0].Text != first[0].Text {
			t.Fatalf("%s: %+v", when, a)
		}
	}
	e.tick(48 * time.Hour) // the age in the text would be renewed
	same("paused")
	lap.Online = true // it would be resolved
	e.devs.list = []model.SeenDevice{lap}
	e.tick(time.Minute)
	same("paused, device back")
	e.tick(until.Sub(e.c.Now())) // the end passes, nobody called Expire
	same("just resumed")
	e.tick(10*time.Minute - time.Second)
	same("almost 10 minutes")
	e.tick(time.Second)
	if a := e.alarms("stale:"); len(a) != 0 {
		t.Fatalf("normal rule again: %+v", a)
	}
	// none is raised while paused
	lap.Online = false
	e.devs.list = []model.SeenDevice{lap}
	if err := e.pz.Pause(nil); err != nil {
		t.Fatal(err)
	}
	e.tick(time.Hour)
	if err := e.pz.Resume(); err != nil {
		t.Fatal(err)
	}
	e.tick(time.Minute)
	if a := e.alarms("stale:"); len(a) != 0 {
		t.Fatalf("raised: %+v", a)
	}
	e.tick(9 * time.Minute)
	if a := e.alarms("stale:"); len(a) != 1 {
		t.Fatalf("after 10 minutes: %+v", a)
	}
}

func TestAlarmsAndKumaGoOnWhilePaused(t *testing.T) {
	srv, rec := testServer(t)
	e := newPauseEnv(t, srv.URL)
	if err := e.pz.Pause(nil); err != nil {
		t.Fatal(err)
	}
	e.tick(0)
	e.free = 5
	e.tick(time.Minute)
	if len(e.alarms("disk:")) != 1 {
		t.Fatalf("%+v", e.alarms(""))
	}
	got := rec.prefixed("kuma:")
	if len(got) != 2 || got[0] != "kuma:up:OK" || got[1] != "kuma:down:Low disk space on hub" {
		t.Fatalf("%q", got)
	}
}

// A clock set back after a resume leaves the end of the pause in the future;
// that is no recent resume.
func TestStaleResumedInTheFuture(t *testing.T) {
	srv, _ := testServer(t)
	e := newPauseEnv(t, srv.URL)
	e.s.d.ResumedAt = func() time.Time { return e.c.Now().Add(24 * time.Hour) }
	seen := e.c.Now().Add(-20 * 24 * time.Hour)
	e.devs.list = []model.SeenDevice{{Device: "LAP", Name: "lap", LastSeen: &seen}}
	e.tick(0)
	if a := e.alarms("stale:"); len(a) != 1 {
		t.Fatalf("%+v", a)
	}
}

// Resumed, but Syncthing is not back: still nobody is heard.
func TestStaleWaitsForSyncthing(t *testing.T) {
	srv, _ := testServer(t)
	e := newPauseEnv(t, srv.URL)
	change := model.PauseStarting
	e.s.d.Pause = func() model.PauseView { return model.PauseView{Change: change} }
	seen := e.c.Now().Add(-20 * 24 * time.Hour)
	e.devs.list = []model.SeenDevice{{Device: "LAP", Name: "lap", LastSeen: &seen}}
	for _, change = range []string{model.PauseStarting, model.PauseFailed} {
		e.tick(time.Hour)
		if a := e.alarms("stale:"); len(a) != 0 {
			t.Fatalf("%s: %+v", change, a)
		}
	}
	change = ""
	e.tick(time.Minute)
	if a := e.alarms("stale:"); len(a) != 1 {
		t.Fatalf("%+v", a)
	}
}

const stuckTitle = "Syncing on hub has not started again after a pause"

// follow makes the service see what Syncthing still has to do for the pause.
func (e *pauseEnv) follow(change *string) {
	e.s.d.Pause = func() model.PauseView {
		v := e.pz.View()
		if !v.Paused && *change != "" {
			v.Change, v.Error = *change, "secret reason"
		}
		return v
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *pauseEnv) keys() string {
	var out []string
	for _, a := range e.alarms("pause:") {
		out = append(out, a.Key)
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}

// Syncthing that does not come back after a pause is told like any alarm,
// also through Kuma: a hub has nobody who looks at its status.
func TestSyncthingNotBackAlarm(t *testing.T) {
	srv, rec := testServer(t)
	for _, change := range []string{model.PauseStarting, model.PauseFailed} {
		t.Run(change, func(t *testing.T) {
			before := len(rec.prefixed("ntfy:"))
			e, now := newPauseEnv(t, srv.URL), change
			e.follow(&now)
			must(t, e.pz.Pause(nil))
			e.tick(time.Hour)
			must(t, e.pz.Resume())
			resumed := e.c.Now()
			e.tick(time.Second)
			e.tick(10*time.Minute - 2*time.Second)
			if k := e.keys(); k != "" {
				t.Fatalf("too early: %s", k)
			}
			e.tick(time.Second)
			a := e.alarms("pause:")
			if len(a) != 1 || a[0].Key != "pause:syncthing" || a[0].Severity != model.SeverityAlarm || a[0].Title != stuckTitle ||
				a[0].Since == nil || !a[0].Since.Equal(resumed) || a[0].Text == "" || strings.Contains(a[0].Text, "secret") {
				t.Fatalf("%+v", a)
			}
			if got := rec.prefixed("kuma:"); got[len(got)-1] != "kuma:down:"+stuckTitle {
				t.Fatalf("%q", got)
			}
			// pausing again stops the attempts, it repairs nothing
			must(t, e.pz.Pause(nil))
			e.tick(time.Minute)
			must(t, e.pz.Resume())
			e.tick(time.Minute)
			if b := e.alarms("pause:"); len(b) != 1 || b[0].ID != a[0].ID || !b[0].Since.Equal(resumed) {
				t.Fatalf("%+v", b)
			}
			now = ""
			e.tick(time.Minute)
			if k := e.keys(); k != "" {
				t.Fatalf("not resolved: %s", k)
			}
			if got := rec.prefixed("kuma:"); got[len(got)-1] != "kuma:up:OK" {
				t.Fatalf("%q", got)
			}
			want := "ntfy:" + stuckTitle + "|ntfy:Resolved: " + stuckTitle
			if got := strings.Join(rec.prefixed("ntfy:")[before:], "|"); got != want {
				t.Fatalf("%q", got)
			}
		})
	}
}

// A start within the time is no news, and neither are several that are short
// each: the time counts from the last resume.
func TestShortSyncthingStartRaisesNothing(t *testing.T) {
	srv, _ := testServer(t)
	e, now := newPauseEnv(t, srv.URL), model.PauseStarting
	e.follow(&now)
	for range 3 {
		must(t, e.pz.Pause(nil))
		e.tick(time.Hour)
		must(t, e.pz.Resume())
		e.tick(time.Second)
		e.tick(9 * time.Minute)
		if k := e.keys(); k != "" {
			t.Fatalf("raised %s", k)
		}
	}
	now = ""
	e.tick(time.Minute)
	if h := e.s.center.History(time.Time{}); len(h) != 0 {
		t.Fatalf("%+v", h)
	}
}

// The alarm of a long pause ends when syncing goes on, not when somebody
// asked for that.
func TestPauseAlarmStaysUntilSyncthingRuns(t *testing.T) {
	srv, rec := testServer(t)
	e, now := newPauseEnv(t, srv.URL), model.PauseFailed
	e.follow(&now)
	must(t, e.pz.Pause(nil))
	e.tick(25 * time.Hour)
	must(t, e.pz.Resume())
	e.tick(time.Minute)
	if k := e.keys(); k != "pause:device" {
		t.Fatalf("resumed, not running: %q", k)
	}
	e.tick(10 * time.Minute)
	if k := e.keys(); k != "pause:device,pause:syncthing" {
		t.Fatalf("%q", k)
	}
	for _, m := range rec.prefixed("ntfy:") {
		if strings.Contains(m, "Resolved") {
			t.Fatalf("%q", m)
		}
	}
	must(t, e.pz.Pause(nil)) // still nothing was synced
	e.tick(time.Minute)
	if k := e.keys(); k != "pause:device,pause:syncthing" {
		t.Fatalf("paused again: %q", k)
	}
	must(t, e.pz.Resume())
	now = ""
	e.tick(time.Minute)
	if k := e.keys(); k != "" {
		t.Fatalf("%q", k)
	}
}

// A pause whose start was stored with a wrong clock must not hide anything
// for longer; without a time the wait counts from the first look.
func TestSyncthingNotBackWithoutATime(t *testing.T) {
	srv, _ := testServer(t)
	e, now := newPauseEnv(t, srv.URL), model.PauseFailed
	e.follow(&now)
	e.s.d.ResumedAt = func() time.Time { return e.c.Now().Add(24 * time.Hour) }
	e.tick(0)
	first := e.c.Now()
	e.tick(10 * time.Minute)
	if a := e.alarms("pause:"); len(a) != 1 || !a[0].Since.Equal(first) {
		t.Fatalf("%+v", a)
	}
}

// Pausing again soon after a start that failed does not end the alarm of the
// long pause: nothing was synced in between.
func TestPauseAlarmStaysWhenPausedAgainSoon(t *testing.T) {
	srv, rec := testServer(t)
	e, now := newPauseEnv(t, srv.URL), model.PauseFailed
	e.follow(&now)
	must(t, e.pz.Pause(nil))
	e.tick(25 * time.Hour)
	first := e.alarms("pause:")
	must(t, e.pz.Resume())
	e.tick(time.Minute)
	must(t, e.pz.Pause(nil))
	for range 3 {
		e.tick(time.Minute)
		if a := e.alarms("pause:"); len(first) != 1 || len(a) != 1 || a[0].Key != "pause:device" || a[0].ID != first[0].ID {
			t.Fatalf("%+v, first %+v", a, first)
		}
	}
	if got := rec.prefixed("kuma:"); got[len(got)-1] != "kuma:down:"+pausedTitle {
		t.Fatalf("%q", got)
	}
	if got := rec.prefixed("ntfy:"); len(got) != 1 {
		t.Fatalf("%q", got)
	}
	must(t, e.pz.Resume())
	now = ""
	e.tick(time.Minute)
	if k := e.keys(); k != "" {
		t.Fatalf("%q", k)
	}
}
