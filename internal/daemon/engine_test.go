package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/notify"
	"github.com/masteradmin-ch/blackup/internal/pause"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// engineTimes shortens the engine's waits for one test.
func engineTimes(t *testing.T, check, settle time.Duration) {
	t.Helper()
	oldCheck, oldSettle := pauseCheckEvery, settleTimeout
	pauseCheckEvery, settleTimeout = check, settle
	t.Cleanup(func() { pauseCheckEvery, settleTimeout = oldCheck, oldSettle })
}

func writePause(t *testing.T, paths config.Paths, content string) {
	t.Helper()
	if err := os.MkdirAll(paths.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.PauseFile(), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// pausedSince is a pause without end that began ago. Relative to now: after
// 24 hours a pause raises an alarm.
func pausedSince(ago time.Duration) string {
	return `{"since":"` + time.Now().Add(-ago).UTC().Format(time.RFC3339) + `"}`
}

// runPaused runs a daemon that is paused from the start and returns once
// its API works; the test's cleanup stops it and expects a clean end.
func runPaused(t *testing.T, bin string) (*api.Client, config.Paths) {
	t.Helper()
	paths := runTestPaths(t, bin)
	writePause(t, paths, pausedSince(time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, paths, quiet()) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("the daemon did not stop")
		}
		if p := syncthingProcsFor(t, paths.SyncthingHome); len(p) != 0 {
			t.Errorf("left after the stop: %v", p)
		}
	})
	c := api.NewClient(paths.Socket)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		sv, err := c.Status(ctx)
		if err == nil {
			if !sv.Paused || sv.DeviceID == "" || sv.Syncthing.Running || sv.Syncthing.LastError != "" || sv.Syncthing.Version == "" {
				t.Fatalf("%+v", sv)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("no API while paused: %v", err)
		}
	}
	if p := syncthingProcsFor(t, paths.SyncthingHome); len(p) != 0 {
		t.Fatalf("started although paused: %v", p)
	}
	return c, paths
}

func mustStatus(t *testing.T, c *api.Client) model.StatusView {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second) // never waits for Syncthing here
	defer cancel()
	sv, err := c.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return sv
}

// A pause ran out while the daemon was off, and the daemon dies before it has
// written the exclusions: the next start must still find the pause, or
// Syncthing's first scan goes by the old list.
func TestRunEndedPauseIsKeptUntilSyncthingStarts(t *testing.T) {
	bin := buildFakeSyncthingServer(t)
	t.Setenv("FAKE_DEVICE_ID", "SAME-ID")
	paths := runTestPaths(t, bin)
	const ended = `{"since":"2026-12-28T12:00:00Z","until":"2026-12-28T13:00:00Z"}`
	writePause(t, paths, ended)
	if err := os.WriteFile(paths.StateFile, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), paths, quiet()); err == nil {
		t.Fatal("started with a broken state file")
	}
	if b, err := os.ReadFile(paths.PauseFile()); err != nil || string(b) != ended {
		t.Fatalf("%q %v", b, err)
	}
}

func TestRunStartsPausedAndResumes(t *testing.T) {
	bin := buildFakeSyncthingServer(t)
	t.Setenv("FAKE_DEVICE_ID", "SAME-ID")
	t.Setenv("FAKE_SERVE_ID", "SAME-ID")
	c, paths := runPaused(t, bin)
	bg := context.Background()
	for range 3 {
		if v, err := c.Resume(bg); err != nil || v.Paused {
			t.Fatalf("%+v %v", v, err)
		}
		// answered when it is ready, so no waiting here
		if sv := mustStatus(t, c); !sv.Syncthing.Running || sv.Syncthing.Restarts != 0 || sv.Syncthing.LastError != "" || sv.DeviceID != "SAME-ID" {
			t.Fatalf("%+v", sv)
		}
		if p := syncthingProcsFor(t, paths.SyncthingHome); len(p) != 1 {
			t.Fatalf("%v", p)
		}
		if v, err := c.Pause(bg, nil); err != nil || !v.Paused {
			t.Fatalf("%+v %v", v, err)
		}
		if p := syncthingProcsFor(t, paths.SyncthingHome); len(p) != 0 {
			t.Fatalf("answered before it was stopped: %v", p)
		}
		if sv := mustStatus(t, c); sv.Syncthing.Running || sv.Syncthing.PID != 0 || sv.Syncthing.Restarts != 0 {
			t.Fatalf("%+v", sv)
		}
	}
}

// The check of the device ID is the same when Syncthing first starts at the
// resume; the daemon goes on, says why, and tries again.
func TestRunResumeRefusesWrongDevice(t *testing.T) {
	engineTimes(t, 200*time.Millisecond, time.Second)
	bin := buildFakeSyncthingServer(t)
	t.Setenv("FAKE_DEVICE_ID", "REAL-ID")
	t.Setenv("FAKE_SERVE_ID", "OTHER-ID")
	c, paths := runPaused(t, bin)
	if v, err := c.Resume(context.Background()); err != nil || v.Paused {
		t.Fatalf("%+v %v", v, err)
	}
	waitFor(t, "the reason", func() bool {
		s := mustStatus(t, c).Syncthing
		return !s.Running && strings.Contains(s.LastError, "REAL-ID") && strings.Contains(s.LastError, "OTHER-ID")
	})
	// paused again: no error is shown, nothing is tried
	if _, err := c.Pause(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if s := mustStatus(t, c).Syncthing; s.Running || s.LastError != "" {
		t.Fatalf("%+v", s)
	}
	if p := syncthingProcsFor(t, paths.SyncthingHome); len(p) != 0 {
		t.Fatalf("%v", p)
	}
	t.Setenv("FAKE_SERVE_ID", "REAL-ID")
	if _, err := c.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the retry", func() bool { s := mustStatus(t, c).Syncthing; return s.Running && s.LastError == "" })
}

// A Syncthing that starts but never answers holds up neither the status nor
// the next pause nor the daemon's stop.
func TestRunResumeWithHungSyncthing(t *testing.T) {
	engineTimes(t, 200*time.Millisecond, 500*time.Millisecond)
	old := syncthingReadyTimeout
	syncthingReadyTimeout = time.Second
	t.Cleanup(func() { syncthingReadyTimeout = old })
	bin := fakeSyncthing(t, `trap 'exit 0' TERM; while true; do sleep 0.05; done`)
	c, paths := runPaused(t, bin)
	bg := context.Background()
	for range 3 {
		if _, err := c.Resume(bg); err != nil { // gives up waiting, not trying
			t.Fatal(err)
		}
		if p := syncthingProcsFor(t, paths.SyncthingHome); len(p) != 1 {
			t.Fatalf("%v", p)
		}
		mustStatus(t, c)
		if _, err := c.Pause(bg, nil); err != nil { // in the middle of the start
			t.Fatal(err)
		}
		if p := syncthingProcsFor(t, paths.SyncthingHome); len(p) != 0 {
			t.Fatalf("still there while paused: %v", p)
		}
	}
	if _, err := c.Resume(bg); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the error", func() bool { return strings.Contains(mustStatus(t, c).Syncthing.LastError, "not ready") })
}

// A Syncthing that exits at once is not slow: the reason shows within
// seconds, not after the time a start may take.
func TestRunResumeWithCrashingSyncthing(t *testing.T) {
	bin := fakeSyncthing(t, `exit 3`)
	c, _ := runPaused(t, bin)
	start := time.Now()
	v, err := c.Resume(context.Background())
	if err != nil || v.Change != model.PauseFailed || !strings.Contains(v.Error, "keeps exiting") || !strings.Contains(v.Error, "exit status 3") {
		t.Fatalf("after %v: %+v %v", time.Since(start), v, err)
	}
}

// The waiting times of the notifications count from the start after a pause,
// not from the start of the daemon.
func TestEngineSyncingSince(t *testing.T) {
	e := newEngine(&engine{client: syncthing.NewClient("http://localhost", "")})
	e.open()
	if at := e.syncingSince(); !at.IsZero() {
		t.Fatalf("%v", at)
	}
	resumed := time.Now()
	if at := e.later(resumed); !at.Equal(resumed) {
		t.Fatalf("%v", at)
	}
	e.back()
	if at := e.later(resumed); !at.After(resumed) || !at.Equal(e.syncingSince()) {
		t.Fatalf("%v", at)
	}
	if at := e.later(time.Time{}); !at.Equal(e.syncingSince()) {
		t.Fatalf("%v", at)
	}
}

// Several pauses and resumes at once end as the last one says.
func TestRunPauseResumeAtOnce(t *testing.T) {
	bin := buildFakeSyncthingServer(t)
	t.Setenv("FAKE_DEVICE_ID", "SAME-ID")
	t.Setenv("FAKE_SERVE_ID", "SAME-ID")
	c, paths := runPaused(t, bin)
	bg := context.Background()
	start := time.Now()
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			var err error
			if i%2 == 0 {
				_, err = c.Resume(bg)
			} else {
				_, err = c.Pause(bg, nil)
			}
			if err != nil {
				t.Error(err)
			}
			if p := syncthingProcsFor(t, paths.SyncthingHome); len(p) > 1 {
				t.Errorf("%v", p)
			}
		})
	}
	wg.Wait()
	if d := time.Since(start); d > settleTimeout/2 {
		t.Errorf("a request waited %v although all was settled", d)
	}
	if _, err := c.Resume(bg); err != nil {
		t.Fatal(err)
	}
	if s := mustStatus(t, c).Syncthing; !s.Running || s.Restarts != 0 {
		t.Fatalf("%+v", s)
	}
	if _, err := c.Pause(bg, nil); err != nil {
		t.Fatal(err)
	}
	if p := syncthingProcsFor(t, paths.SyncthingHome); len(p) != 0 {
		t.Fatalf("%v", p)
	}
}

func TestRunPauseRunsOut(t *testing.T) {
	engineTimes(t, 100*time.Millisecond, 10*time.Second)
	bin := buildFakeSyncthingServer(t)
	t.Setenv("FAKE_DEVICE_ID", "SAME-ID")
	t.Setenv("FAKE_SERVE_ID", "SAME-ID")
	c, _ := runPaused(t, bin)
	end := time.Now().Add(time.Second)
	if _, err := c.Pause(context.Background(), &end); err != nil {
		t.Fatal(err)
	}
	if mustStatus(t, c).Syncthing.Running {
		t.Fatal("running while paused")
	}
	waitFor(t, "the end", func() bool { sv := mustStatus(t, c); return !sv.Paused && sv.Syncthing.Running })
	if time.Now().Before(end) {
		t.Fatal("too early")
	}
}

// The end is kept to the second; the regular check is for a device that slept.
func TestRunPauseEndsOnTime(t *testing.T) {
	engineTimes(t, time.Hour, 10*time.Second)
	bin := buildFakeSyncthingServer(t)
	t.Setenv("FAKE_DEVICE_ID", "SAME-ID")
	t.Setenv("FAKE_SERVE_ID", "SAME-ID")
	c, _ := runPaused(t, bin)
	end := time.Now().Add(time.Second)
	if _, err := c.Pause(context.Background(), &end); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the end", func() bool { sv := mustStatus(t, c); return !sv.Paused && sv.Syncthing.Running })
}

// Syncthing may take longer to stop than the pause lasts.
func TestRunPauseEndsWhileStopping(t *testing.T) {
	engineTimes(t, time.Hour, 200*time.Millisecond)
	bin := fakeSyncthing(t, `trap 'sleep 1.5; exit 0' TERM; while true; do sleep 0.05; done`)
	c, paths := runPaused(t, bin)
	if _, err := c.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	old := syncthingProcsFor(t, paths.SyncthingHome)
	end := time.Now().Add(500 * time.Millisecond)
	if _, err := c.Pause(context.Background(), &end); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a new syncthing", func() bool {
		p := syncthingProcsFor(t, paths.SyncthingHome)
		return len(p) == 1 && !slices.Equal(p, old)
	})
}

// After the end of a pause Syncthing does not start: the summary says so
// until it does.
func TestRunFailedStartIsNotOK(t *testing.T) {
	engineTimes(t, 300*time.Millisecond, 10*time.Second)
	bin := buildFakeSyncthingServer(t)
	t.Setenv("FAKE_DEVICE_ID", "REAL-ID")
	t.Setenv("FAKE_SERVE_ID", "OTHER-ID")
	c, _ := runPaused(t, bin)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan model.WatchEvent, 1024)
	go c.Watch(ctx, func(ev model.WatchEvent) error { events <- ev; return nil })
	// next returns the first summary with the overall state want; "ok" may
	// come only at the end.
	next := func(want string) model.WatchSummary {
		t.Helper()
		for {
			select {
			case ev := <-events:
				if ev.Summary.Overall == want {
					return ev.Summary
				}
				if ev.Summary.Overall == model.OverallOK {
					t.Fatalf("ok before %s: %+v", want, ev.Summary)
				}
			case <-time.After(20 * time.Second):
				t.Fatalf("no summary with %s", want)
			}
		}
	}
	next(model.OverallPaused)
	end := time.Now().Add(500 * time.Millisecond)
	if _, err := c.Pause(ctx, &end); err != nil {
		t.Fatal(err)
	}
	s := next(model.OverallProblem)
	if s.Change != model.PauseFailed || !strings.Contains(s.Error, "OTHER-ID") || len(s.Problems) != 1 || s.Problems[0].Kind != model.ProblemSyncthing {
		t.Fatalf("%+v", s)
	}
	if v, err := c.Resume(ctx); err != nil || v.Change != model.PauseFailed || !strings.Contains(v.Error, "OTHER-ID") {
		t.Fatalf("resume: %+v %v", v, err)
	}
	if _, err := c.Invite(ctx, "docs"); model.CodeOf(err) != model.CodeSyncthingNotReady || !strings.Contains(err.Error(), "OTHER-ID") {
		t.Fatalf("invite: %v", err)
	}
	t.Setenv("FAKE_SERVE_ID", "REAL-ID")
	if s = next(model.OverallOK); s.Change != "" || s.Error != "" || len(s.Problems) != 0 {
		t.Fatalf("%+v", s)
	}
}

// The answer comes after settleTimeout and says what is still going on.
func TestRunPauseAnswersWhatIsLeft(t *testing.T) {
	engineTimes(t, time.Hour, 200*time.Millisecond)
	bin := fakeSyncthing(t, `trap 'sleep 1.5; exit 0' TERM; while true; do sleep 0.05; done`)
	c, _ := runPaused(t, bin)
	if v, err := c.Resume(context.Background()); err != nil || v.Change != model.PauseStarting {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := c.Pause(context.Background(), nil); err != nil || !v.Paused || v.Change != model.PauseStopping {
		t.Fatalf("%+v %v", v, err)
	}
	waitFor(t, "the stop", func() bool { sv := mustStatus(t, c); return sv.Paused && sv.Change == "" })
}

// What Syncthing had not told before it crashed or was killed is a gap,
// also when a pause ended the watcher before it could notice.
func TestHistoryGapAcrossAPause(t *testing.T) {
	s, rec := newEventServer(t), &recorder{}
	var losses atomic.Int32
	losses.Store(2) // before the watcher: no gap
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go watchHistory(ctx, s.client, rec, func() int { return int(losses.Load()) }, quiet())
	s.next(t)
	for i, lost := range []int32{0, 1, 0} {
		s.client.Block(syncthing.ErrSuspended)
		time.Sleep(50 * time.Millisecond) // the watcher waits now
		losses.Add(lost)
		s.client.Unblock()
		if n := s.next(t); n != 0 {
			t.Fatalf("since %d", n)
		}
		if _, gaps := rec.snapshot(); len(gaps) != min(i, 1) {
			t.Fatalf("round %d: gaps %v", i, gaps)
		}
	}
}

// eventServer is a Syncthing API that only knows events: it answers each
// request with what the test sends and reports the asked cursor.
type eventServer struct {
	client  *syncthing.Client
	since   chan int
	replies chan []syncthing.Event
}

func newEventServer(t *testing.T) *eventServer {
	t.Helper()
	dir, err := os.MkdirTemp("", "bke")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	s := &eventServer{client: syncthing.NewUnixClient(sock, func() string { return "" }),
		since: make(chan int, 16), replies: make(chan []syncthing.Event)}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("since"))
		s.since <- n
		select {
		case evs := <-s.replies:
			json.NewEncoder(w).Encode(evs)
		case <-r.Context().Done():
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return s
}

func (s *eventServer) next(t *testing.T) int {
	t.Helper()
	select {
	case n := <-s.since:
		return n
	case <-time.After(3 * time.Second):
		t.Fatal("no request")
		return 0
	}
}

// The history watcher waits while Syncthing is stopped on purpose and then
// reads the new process from its first event: no gap, nothing twice.
func TestWatchersAcrossAPause(t *testing.T) {
	s, rec := newEventServer(t), &recorder{}
	log, buf := captureLog()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		perRun(ctx, s.client, func(ctx context.Context) { WatchChanges(ctx, s.client, rec, func() int { return 3 }, log) })
		close(done)
	}()
	if n := s.next(t); n != 0 {
		t.Fatalf("since %d", n)
	}
	s.replies <- []syncthing.Event{{ID: 40}, {ID: 41}}
	if n := s.next(t); n != 41 {
		t.Fatalf("since %d", n)
	}
	s.client.Block(syncthing.ErrSuspended)
	select {
	case n := <-s.since:
		t.Fatalf("asked for %d while suspended", n)
	case <-time.After(1200 * time.Millisecond): // longer than the wait after an error
	}
	s.client.Unblock()
	if n := s.next(t); n != 0 {
		t.Fatalf("since %d after the pause, want 0: the new process counts from 1", n)
	}
	s.replies <- []syncthing.Event{{ID: 1}, {ID: 2}}
	if n := s.next(t); n != 2 {
		t.Fatalf("since %d", n)
	}
	if ids, gaps := rec.snapshot(); !slices.Equal(ids, []int{40, 41, 1, 2}) || len(gaps) != 0 {
		t.Fatalf("ids %v gaps %v", ids, gaps)
	}
	s.client.Block(syncthing.ErrSuspended)
	cancel() // also while suspended
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("did not stop")
	}
	if buf.Len() != 0 {
		t.Fatalf("logged: %s", buf)
	}
}

// captureNotify hands the test what the daemon gives the notifications.
func captureNotify(t *testing.T) func() notify.Deps {
	t.Helper()
	old, got := newNotify, make(chan notify.Deps, 4)
	newNotify = func(d notify.Deps) (*notify.Service, error) { got <- d; return old(d) }
	t.Cleanup(func() { newNotify = old })
	return func() notify.Deps { return <-got }
}

// Syncthing may exit a few times before it stays: no failed start. The
// notifications count from when it was back, not from the resume.
func TestRunResumeAfterTwoExits(t *testing.T) {
	bin := buildFakeSyncthingServer(t)
	t.Setenv("FAKE_DEVICE_ID", "SAME-ID")
	t.Setenv("FAKE_SERVE_ID", "SAME-ID")
	exits := filepath.Join(t.TempDir(), "exits")
	if err := os.WriteFile(exits, []byte("xx"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_EXITS", exits)
	deps := captureNotify(t)
	c, paths := runPaused(t, bin)
	nt := deps()
	if !nt.Pause().Paused {
		t.Fatal("the notifications do not see the pause")
	}
	v, err := c.Resume(context.Background()) // answers at the first failure
	if err != nil || v.Paused || v.Change != "" || v.Error != "" {
		t.Fatalf("%+v %v", v, err)
	}
	if s := mustStatus(t, c).Syncthing; !s.Running || s.Restarts != 2 {
		t.Fatalf("%+v", s)
	}
	resumed := pause.Open(paths.PauseFile(), time.Now, quiet()).ResumedAt()
	if d := nt.ResumedAt().Sub(resumed); resumed.IsZero() || d < 500*time.Millisecond {
		t.Fatalf("back %v after the resume at %v", d, resumed)
	}
}

// After sleep the timer for the end is late and nobody pokes the engine: the
// regular look alone ends the pause.
func TestEngineChecksRegularly(t *testing.T) {
	engineTimes(t, 100*time.Millisecond, 10*time.Second)
	bin := buildFakeSyncthingServer(t)
	t.Setenv("FAKE_DEVICE_ID", "SAME-ID")
	t.Setenv("FAKE_SERVE_ID", "SAME-ID")
	home := filepath.Join(runTestPaths(t, bin).StateDir(), "st")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := syncthing.EnsureHome(ctx, bin, home); err != nil {
		t.Fatal(err)
	}
	var paused atomic.Bool
	paused.Store(true)
	sup := &syncthing.Supervisor{Bin: bin, Home: home, Log: quiet()}
	ignoresFirst := make(chan bool, 1)
	e := newEngine(&engine{bin: bin, home: home, sup: sup, client: syncthing.NewUnixClient(sup.GUISocket(), sup.APIKey),
		paused: paused.Load, expire: func() bool { return false },
		until:   func() *time.Time { far := time.Now().Add(time.Hour); return &far },
		before:  func() { ignoresFirst <- sup.State().PID == 0 },
		started: func() {}, changed: func() {}, log: quiet()})
	sup.Suspend(ctx)
	e.set(engineStopped, nil)
	supDone := make(chan struct{})
	go func() { sup.Run(ctx); close(supDone) }()
	go e.run(ctx)
	time.Sleep(300 * time.Millisecond)
	if s, _ := e.get(); s != engineStopped {
		t.Fatalf("state %v while paused", s)
	}
	paused.Store(false)
	waitFor(t, "the start", func() bool { s, _ := e.get(); return s == engineReady })
	if !<-ignoresFirst {
		t.Fatal("Syncthing ran before the ignores were written")
	}
	cancel()
	<-e.done
	<-supDone
}

// Watchers hear at once that a pause has run out, not when Syncthing is
// back or at the next regular tick.
func TestRunPauseEndIsTold(t *testing.T) {
	engineTimes(t, time.Hour, 100*time.Millisecond)
	bin := fakeSyncthing(t, `trap 'exit 0' TERM; while true; do sleep 0.05; done`) // never answers
	c, _ := runPaused(t, bin)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	end := time.Now().Add(time.Second)
	if _, err := c.Pause(ctx, &end); err != nil {
		t.Fatal(err)
	}
	done := errors.New("done")
	if err := c.Watch(ctx, func(ev model.WatchEvent) error {
		if !ev.Summary.Paused && ev.Summary.Change == model.PauseStarting {
			return done
		}
		return nil
	}); !errors.Is(err, done) {
		t.Fatal(err)
	}
}
