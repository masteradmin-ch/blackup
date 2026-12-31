package syncthing

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// runSupervisor runs s until the test ends.
func runSupervisor(t *testing.T, s *Supervisor) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	stop = func() {
		cancel()
		select {
		case <-done:
		case <-time.After(StopGrace + 5*time.Second):
			t.Error("Run did not return")
		}
	}
	t.Cleanup(stop)
	return stop
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never came", what)
		}
	}
}

// startsBin counts its starts in the returned file and runs until SIGTERM.
func startsBin(t *testing.T) (bin string, starts func() int) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "starts")
	bin = fakeBin(t, `echo x >> `+f+`; trap 'exit 0' TERM; while true; do sleep 0.02; done`)
	return bin, func() int { b, _ := os.ReadFile(f); return strings.Count(string(b), "x") }
}

func TestSupervisorSuspendAndResume(t *testing.T) {
	bin, starts := startsBin(t)
	s := &Supervisor{Bin: bin, Home: t.TempDir(), Log: quietLog()}
	runSupervisor(t, s)
	eventually(t, "the start", func() bool { return s.State().Running && starts() == 1 })
	pid, key := s.State().PID, s.APIKey()
	for range 2 { // a second Suspend changes nothing
		if err := s.Suspend(context.Background()); err != nil {
			t.Fatal(err)
		}
		if st := s.State(); st.Running || st.PID != 0 || st.Restarts != 0 || st.LastError != "" {
			t.Fatalf("suspended: %+v", st)
		}
		if processAlive(pid) {
			t.Fatal("the process outlived Suspend")
		}
	}
	time.Sleep(100 * time.Millisecond)
	if starts() != 1 {
		t.Fatal("started while suspended")
	}
	s.Resume()
	s.Resume()
	eventually(t, "the second start", func() bool { return s.State().Running && starts() == 2 })
	if st := s.State(); st.Restarts != 0 || st.LastError != "" || st.APIKey == key {
		t.Fatalf("resumed: %+v", st)
	}
}

// A process waiting for its restart after a crash is not started either,
// and a resume does not wait for the rest of the back-off.
func TestSupervisorSuspendDuringBackoff(t *testing.T) {
	f := filepath.Join(t.TempDir(), "starts")
	bin := fakeBin(t, `echo x >> `+f+`; exit 3`)
	starts := func() int { b, _ := os.ReadFile(f); return strings.Count(string(b), "x") }
	s := &Supervisor{Bin: bin, Home: t.TempDir(), Log: quietLog(), MinBackoff: time.Hour, MaxBackoff: time.Hour}
	runSupervisor(t, s)
	eventually(t, "the crash", func() bool { return s.State().Restarts == 1 })
	if err := s.Suspend(context.Background()); err != nil {
		t.Fatal(err)
	}
	if starts() != 1 || s.State().Restarts != 1 {
		t.Fatalf("starts %d, %+v", starts(), s.State())
	}
	s.Resume()
	eventually(t, "the start after the resume", func() bool { return starts() == 2 && s.State().Restarts == 2 })
}

func TestSupervisorStartsSuspended(t *testing.T) {
	bin, starts := startsBin(t)
	s := &Supervisor{Bin: bin, Home: t.TempDir(), Log: quietLog()}
	if err := s.Suspend(context.Background()); err != nil { // before Run: nothing to wait for
		t.Fatal(err)
	}
	stop := runSupervisor(t, s)
	time.Sleep(100 * time.Millisecond)
	if starts() != 0 {
		t.Fatal("started while suspended")
	}
	stop() // Run ends while suspended
	if starts() != 0 {
		t.Fatal("started at the stop")
	}
}

// Quick changes from several sides never run two processes at once, and the
// last word counts.
func TestSupervisorSuspendResumeInQuickSuccession(t *testing.T) {
	dir := t.TempDir()
	lock, clash := filepath.Join(dir, "lock"), filepath.Join(dir, "clash")
	bin := fakeBin(t, `trap 'rmdir `+lock+`; exit 0' TERM; mkdir `+lock+` || touch `+clash+`; while true; do sleep 0.01; done`)
	s := &Supervisor{Bin: bin, Home: t.TempDir(), Log: quietLog()}
	runSupervisor(t, s)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 5 {
				if err := s.Suspend(context.Background()); err != nil {
					t.Error(err)
				}
				s.Resume()
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
	wg.Wait()
	eventually(t, "the start", func() bool { return s.State().Running })
	if err := s.Suspend(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.State().Running || s.State().Restarts != 0 {
		t.Fatalf("%+v", s.State())
	}
	if _, err := os.Stat(clash); err == nil {
		t.Fatal("two processes at once")
	}
}

// A process that ignores SIGTERM: Suspend gives up with its context, the
// stop goes on.
func TestSupervisorSuspendHungProcess(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	bin := fakeBin(t, `trap '' TERM; touch `+ready+`; while true; do sleep 0.05; done`)
	s := &Supervisor{Bin: bin, Home: t.TempDir(), Log: quietLog()}
	runSupervisor(t, s)
	eventually(t, "the start", func() bool { _, err := os.Stat(ready); return err == nil })
	pid := s.State().PID
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := s.Suspend(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if err := s.Suspend(context.Background()); err != nil {
		t.Fatal(err)
	}
	if processAlive(pid) || s.State().Restarts != 0 || s.State().Kills != 1 {
		t.Fatalf("still alive or counted: %+v", s.State())
	}
}

func TestSupervisorRealSyncthingSuspend(t *testing.T) {
	if _, err := exec.LookPath("syncthing"); err != nil || testing.Short() {
		t.Skip("syncthing not installed")
	}
	home, err := os.MkdirTemp("", "bks")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := EnsureHome(context.Background(), "syncthing", home); err != nil {
		t.Fatal(err)
	}
	s := &Supervisor{Bin: "syncthing", Home: home, Log: quietLog()}
	c := NewUnixClient(s.GUISocket(), s.APIKey)
	runSupervisor(t, s)
	for range 2 {
		if err := WaitReady(context.Background(), c, 60*time.Second); err != nil {
			t.Fatal(err)
		}
		if err := s.Suspend(context.Background()); err != nil {
			t.Fatal(err)
		}
		if pids := syncthingPIDsForHome(home); len(pids) != 0 {
			t.Fatalf("left after Suspend: %v", pids)
		}
		s.Resume()
	}
}

// slowServer answers /rest/system/ping at once and everything else never.
func slowServer(t *testing.T) (sock string, waiting chan struct{}) {
	t.Helper()
	dir, err := os.MkdirTemp("", "bkc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock = filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	waiting = make(chan struct{}, 8)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/system/ping" {
			return
		}
		waiting <- struct{}{}
		<-r.Context().Done()
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return sock, waiting
}

func TestClientBlock(t *testing.T) {
	sock, waiting := slowServer(t)
	c := NewUnixClient(sock, func() string { return "k" })
	bg := context.Background()
	if err := c.Ping(bg); err != nil {
		t.Fatal(err)
	}
	session, end, err := c.Session(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	got := make(chan error, 1)
	go func() { _, err := c.Events(bg, 0, nil, time.Minute); got <- err }()
	<-waiting
	c.Block(ErrSuspended) // also ends what is under way
	select {
	case err := <-got:
		if !errors.Is(err, ErrSuspended) {
			t.Fatalf("under way: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the request under way goes on")
	}
	<-session.Done()
	if err := c.Ping(bg); !errors.Is(err, ErrSuspended) {
		t.Fatalf("blocked: %v", err)
	}
	other := errors.New("not ready")
	c.Block(other)
	if err := c.Ping(bg); !errors.Is(err, other) || errors.Is(err, ErrSuspended) {
		t.Fatalf("blocked with another reason: %v", err)
	}
	// the daemon's own reason reaches the user as it is, without the request
	why := model.ErrorWithCode(model.KindConflict, model.CodeSyncthingNotReady, "Syncthing does not start: exit status 1")
	c.Block(why)
	if err := c.Ping(bg); err != why {
		t.Fatalf("blocked, not ready: %v", err)
	}
	c.Block(other)
	// a session waits for the end of the block, or for its context
	ctx, cancel := context.WithTimeout(bg, 50*time.Millisecond)
	defer cancel()
	if _, _, err := c.Session(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("session while blocked: %v", err)
	}
	next := make(chan context.Context, 1)
	go func() {
		s, _, err := c.Session(bg)
		if err != nil {
			t.Error(err)
		}
		next <- s
	}()
	c.Unblock()
	c.Unblock()
	s := <-next
	if s.Err() != nil || session.Err() == nil {
		t.Fatal("the old session came back or the new one is over")
	}
	if err := c.Ping(bg); err != nil {
		t.Fatal(err)
	}
	// the caller's own context keeps its error
	ctx, cancel = context.WithCancel(bg)
	cancel()
	if err := c.Ping(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if _, _, err := c.Session(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("session after the cancel: %v", err)
	}
}

// Before runs ahead of every start: the first, after a crash and after Suspend.
func TestSupervisorBeforeEveryStart(t *testing.T) {
	dir := t.TempDir()
	ready, seen := filepath.Join(dir, "ready"), filepath.Join(dir, "seen")
	// says whether Before has run since the last start, and crashes once
	bin := fakeBin(t, `[ -e `+ready+` ] && echo yes >> `+seen+` || echo no >> `+seen+`; rm -f `+ready+`
[ "$(wc -l < `+seen+`)" = 1 ] && exit 3
trap 'exit 0' TERM; while true; do sleep 0.02; done`)
	starts := func() string { b, _ := os.ReadFile(seen); return string(b) }
	s := &Supervisor{Bin: bin, Home: t.TempDir(), Log: quietLog(), MinBackoff: 10 * time.Millisecond,
		Before: func() { os.WriteFile(ready, nil, 0o600) }}
	runSupervisor(t, s)
	eventually(t, "the start after the crash", func() bool { return starts() == "yes\nyes\n" })
	if err := s.Suspend(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ready); err == nil {
		t.Fatal("ran without a start")
	}
	s.Resume()
	eventually(t, "the start after the resume", func() bool { return starts() == "yes\nyes\nyes\n" })
}

// A pause that comes while Before is still at work starts nothing.
func TestSupervisorSuspendDuringBefore(t *testing.T) {
	bin, starts := startsBin(t)
	entered, release := make(chan struct{}, 2), make(chan struct{})
	s := &Supervisor{Bin: bin, Home: t.TempDir(), Log: quietLog(), Before: func() { entered <- struct{}{}; <-release }}
	runSupervisor(t, s)
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.Suspend(ctx) // wanted from here on; it cannot be done yet
	close(release)
	if err := s.Suspend(context.Background()); err != nil {
		t.Fatal(err)
	}
	if key := s.APIKey(); key != "" || starts() != 0 {
		t.Fatalf("started %d times, key made: %v", starts(), key != "")
	}
	s.Resume()
	eventually(t, "the start after the resume", func() bool { return starts() == 1 })
}
