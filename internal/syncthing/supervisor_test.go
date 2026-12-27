package syncthing

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func fakeBin(t *testing.T, script string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "syncthing")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckVersion(t *testing.T) {
	ctx := context.Background()
	ok := fakeBin(t, `echo 'syncthing v2.1.3 "Hafnium Hornet" (go1.26.7 linux-amd64) mockbuild'`)
	if v, err := CheckVersion(ctx, ok); err != nil || v != "v2.1.3" {
		t.Fatalf("v=%q err=%v", v, err)
	}
	old := fakeBin(t, `echo 'syncthing v1.27.0 "Gold Grasshopper"'`)
	if _, err := CheckVersion(ctx, old); err == nil || !strings.Contains(err.Error(), "v1.27.0") {
		t.Fatalf("old version accepted: %v", err)
	}
	if _, err := CheckVersion(ctx, filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing binary accepted")
	}
	garbage := fakeBin(t, `echo hello`)
	if _, err := CheckVersion(ctx, garbage); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestEnsureHomeGeneratesOnce(t *testing.T) {
	home := filepath.Join(t.TempDir(), "st")
	marker := filepath.Join(t.TempDir(), "count")
	bin := fakeBin(t, `echo x >> `+marker+`; for a in "$@"; do case $a in --home=*) h=${a#--home=};; esac; done; touch "$h/cert.pem"`)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := EnsureHome(ctx, bin, home); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(marker)
	if strings.Count(string(b), "x") != 1 {
		t.Fatalf("generate ran %d times", strings.Count(string(b), "x"))
	}
	fi, _ := os.Stat(home)
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("home perm %v", fi.Mode().Perm())
	}
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestSupervisorRestartsCrashingProcess(t *testing.T) {
	bin := fakeBin(t, `exit 3`)
	s := &Supervisor{Bin: bin, Home: t.TempDir(), Log: quietLog(), MinBackoff: 10 * time.Millisecond, MaxBackoff: 20 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	s.Run(ctx)
	st := s.State()
	if st.Restarts < 3 || st.Running || st.LastError == "" {
		t.Fatalf("state = %+v", st)
	}
}

func TestSupervisorStopsProcessOnCancel(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	bin := fakeBin(t, `echo $$ > `+pidFile+`; trap 'exit 0' TERM; while true; do sleep 0.05; done`)
	s := &Supervisor{Bin: bin, Home: t.TempDir(), Log: quietLog()}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for !s.State().Running && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if s.State().Running {
		t.Fatal("still marked running")
	}
}

func TestSupervisorPassesFlags(t *testing.T) {
	args := filepath.Join(t.TempDir(), "args")
	env := filepath.Join(t.TempDir(), "env")
	bin := fakeBin(t, `echo "$@" > `+args+`; env > `+env+`; exec sleep 5`)
	home := t.TempDir()
	s := &Supervisor{Bin: bin, Home: home, Log: quietLog()}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	s.Run(ctx)
	key := s.State().APIKey
	if key == "" {
		t.Fatal("supervisor did not record a generated key")
	}
	b, _ := os.ReadFile(args)
	for _, want := range []string{"serve", "--home=" + home, "--gui-address=unix://" + filepath.Join(home, "gui.sock"), "--no-browser", "--no-restart", "--no-upgrade"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %q in %q", want, b)
		}
	}
	// The API key must never appear on the command line: /proc/<pid>/cmdline
	// is world-readable, so any local user could otherwise read it.
	if strings.Contains(string(b), key) || strings.Contains(string(b), "--gui-apikey") {
		t.Errorf("API key or --gui-apikey leaked into args: %q", b)
	}
	envB, _ := os.ReadFile(env)
	if !strings.Contains(string(envB), "STGUIAPIKEY="+key) {
		t.Errorf("STGUIAPIKEY=<generated key> missing from child env: %q", envB)
	}
}

func TestSupervisorSetsSTMONITORED(t *testing.T) {
	// Syncthing 2.1.3 still starts an internal monitor process even with
	// --no-restart; STMONITORED=yes tells it to skip that and run as a
	// single process, so PID/Pdeathsig/pidfile reach the real instance.
	env := filepath.Join(t.TempDir(), "env")
	bin := fakeBin(t, `env > `+env+`; exec sleep 5`)
	home := t.TempDir()
	s := &Supervisor{Bin: bin, Home: home, Log: quietLog()}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	s.Run(ctx)
	b, _ := os.ReadFile(env)
	if !strings.Contains(string(b), "STMONITORED=yes") {
		t.Fatalf("STMONITORED=yes missing from child env: %q", b)
	}
}

func TestMatchesServeHomeExactMatch(t *testing.T) {
	homeA, homeB := "/home/a", "/home/b"
	cmdline := []byte("/usr/bin/syncthing\x00serve\x00--home=" + homeA + "\x00--gui-address=127.0.0.1:1\x00")
	if !matchesServeHome(cmdline, homeA) {
		t.Fatal("want match for its own home")
	}
	if matchesServeHome(cmdline, homeB) {
		t.Fatal("must not match a different home")
	}
	// Substring safety: an unrelated process whose args merely contain
	// "serve" and the home path as substrings (not as exact arguments)
	// must not match — this is the PID-reuse / other-instance case.
	other := []byte("/usr/bin/some-other-tool\x00serve-config\x00--home=" + homeA + "-extra\x00")
	if matchesServeHome(other, homeA) {
		t.Fatal("must not match on substrings")
	}
}

func TestIsOurProcessRecognizesExactHomeOnly(t *testing.T) {
	homeA := filepath.Join(t.TempDir(), "a")
	homeB := filepath.Join(t.TempDir(), "b")
	// A pure-builtin busy loop (no external command, so no fork, no exec)
	// keeps the shell itself resident with its original argv untouched, so
	// /proc/<pid>/cmdline reliably reports the "serve"/"--home=..."
	// arguments this process was started with, regardless of which shell
	// (bash, dash, ...) is /bin/sh — a trailing "sleep" risks the shell
	// tail-call-replacing itself with sleep on some shells, losing argv.
	bin := fakeBin(t, "while :; do :; done")
	cmd := exec.Command(bin, "serve", "--home="+homeA)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()
	// /proc/<pid>/cmdline can briefly read as empty right after a shell
	// starts (it adjusts its own visible argv boundary for "ps" early in
	// startup); harmless in production, where killStale only ever looks at
	// processes that have been running since a previous, long-past
	// invocation, but this fresh process needs a short grace period here.
	deadline := time.Now().Add(2 * time.Second)
	for !isOurProcess(pid, homeA) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !isOurProcess(pid, homeA) {
		t.Fatalf("pid %d for home %q not recognized", pid, homeA)
	}
	if isOurProcess(pid, homeB) {
		t.Fatalf("pid %d incorrectly recognized for unrelated home %q", pid, homeB)
	}
}

func TestSupervisorKillsStaleProcessFromPIDFile(t *testing.T) {
	home := t.TempDir()
	stale := exec.Command("sleep", "30")
	if err := stale.Start(); err != nil {
		t.Fatal(err)
	}
	defer stale.Process.Kill()
	if err := os.WriteFile(filepath.Join(home, pidFileName), []byte(strconv.Itoa(stale.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	// Reap concurrently: killStale's own kill(pid, 0) poll would otherwise
	// see a zombie (still "existing") for up to its full 2s budget, since
	// nothing reaps the child until Wait() is called.
	done := make(chan error, 1)
	go func() { done <- stale.Wait() }()
	killStale(home, quietLog(), func(pid int) bool { return pid == stale.Process.Pid })
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stale process not killed")
	}
}

// syncthingPIDsForHome scans /proc for processes whose command line is a
// "syncthing serve --home=<home>" invocation. Used by the real-Syncthing
// tests to check for the process blackup started, and for anything left
// behind (e.g. an orphaned grandchild of a two-process monitor setup).
func syncthingPIDsForHome(home string) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		if err != nil {
			continue
		}
		cmd := strings.ReplaceAll(string(b), "\x00", " ")
		if strings.Contains(cmd, "serve") && strings.Contains(cmd, "--home="+home) {
			pids = append(pids, pid)
		}
	}
	return pids
}

func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

// Real Syncthing, skipped when not installed. WaitReady + MyID succeeding
// below also proves the API key delivered via STGUIAPIKEY (env, not argv)
// is actually accepted by Syncthing.
func TestSupervisorRealSyncthing(t *testing.T) {
	bin, err := exec.LookPath("syncthing")
	if err != nil || testing.Short() {
		t.Skip("syncthing not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	home := filepath.Join(t.TempDir(), "st")
	if err := EnsureHome(ctx, bin, home); err != nil {
		t.Fatal(err)
	}
	s := &Supervisor{Bin: bin, Home: home, Log: quietLog()}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { s.Run(runCtx); close(done) }()
	c := NewUnixClient(s.GUISocket(), s.APIKey)
	if err := WaitReady(ctx, c, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	id, err := c.MyID(ctx)
	want, werr := DeviceIDOf(ctx, bin, home)
	if werr != nil {
		t.Fatalf("DeviceIDOf: %v", werr)
	}
	if err != nil || id != want {
		t.Fatalf("MyID = %q (%v), want %q", id, err, want)
	}

	// Controller ruling: with STMONITORED=yes, Syncthing must run as a
	// single process, so the PID blackup recorded in State is the exact
	// process serving the API — not a monitor sitting in front of it.
	pid := s.State().PID
	if pid == 0 {
		t.Fatal("State().PID is 0 while running")
	}
	pids := syncthingPIDsForHome(home)
	if len(pids) != 1 || pids[0] != pid {
		t.Fatalf("syncthing processes for home = %v, want exactly [%d]", pids, pid)
	}

	stop()
	<-done
	if s.State().Running {
		t.Fatal("still marked running after stop")
	}

	// Nothing left behind: no orphaned grandchild still holding the home
	// directory / listening on the GUI port.
	deadline := time.Now().Add(5 * time.Second)
	for processAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if processAlive(pid) {
		t.Fatalf("syncthing process %d still alive after stop", pid)
	}
	if remaining := syncthingPIDsForHome(home); len(remaining) != 0 {
		t.Fatalf("orphaned syncthing processes for home after stop: %v", remaining)
	}
}

// TestSupervisorRealSyncthingCrashLeavesNoOrphan proves the controller
// ruling's core claim: because STMONITORED=yes makes Syncthing run as a
// single process rather than a monitor with a real-instance grandchild, the
// PID blackup tracks IS the real Syncthing — so even killing it abruptly
// (simulating the blackup daemon itself crashing, with no chance to forward
// SIGTERM) leaves no orphaned Syncthing process behind holding the home
// directory's lock.
func TestSupervisorRealSyncthingCrashLeavesNoOrphan(t *testing.T) {
	bin, err := exec.LookPath("syncthing")
	if err != nil || testing.Short() {
		t.Skip("syncthing not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	home := filepath.Join(t.TempDir(), "st")
	if err := EnsureHome(ctx, bin, home); err != nil {
		t.Fatal(err)
	}
	// Backoff large enough that the supervisor's restart loop does not
	// race the orphan check below.
	s := &Supervisor{Bin: bin, Home: home, Log: quietLog(), MinBackoff: time.Minute, MaxBackoff: time.Minute}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { s.Run(runCtx); close(done) }()
	c := NewUnixClient(s.GUISocket(), s.APIKey)
	if err := WaitReady(ctx, c, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	pid := s.State().PID

	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for processAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if processAlive(pid) {
		t.Fatalf("process %d survived SIGKILL", pid)
	}
	if remaining := syncthingPIDsForHome(home); len(remaining) != 0 {
		t.Fatalf("orphaned syncthing processes for home after kill -9: %v", remaining)
	}

	stop()
	<-done
}

// captureLog returns a logger that writes to buf at Debug level and below
// (so tests can inspect exactly what got logged).
func captureLog(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// TestSupervisorLogsLifecycleAtInfo checks that a started child is logged at
// Info with its PID, and that a crash-restart is logged at Warn with the
// restart count and the error, per finding 4 of the final review (daemon
// must clearly log Syncthing (re)starts).
func TestSupervisorLogsLifecycleAtInfo(t *testing.T) {
	bin := fakeBin(t, `exit 7`)
	var buf bytes.Buffer
	s := &Supervisor{Bin: bin, Home: t.TempDir(), Log: captureLog(&buf), MinBackoff: 10 * time.Millisecond, MaxBackoff: 20 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	s.Run(ctx)
	out := buf.String()
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if strings.Contains(line, "msg=\"syncthing started\"") && !strings.Contains(line, "level=INFO") {
			t.Errorf("\"syncthing started\" not logged at Info: %s", line)
		}
	}
	if !strings.Contains(out, "msg=\"syncthing started\"") || !strings.Contains(out, "pid=") {
		t.Errorf("missing Info log with pid for started child: %s", out)
	}
	if !strings.Contains(out, "msg=\"syncthing exited, restarting\"") || !strings.Contains(out, "restarts=") {
		t.Errorf("missing restart log with restart count: %s", out)
	}
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if strings.Contains(line, "syncthing exited, restarting") && !strings.Contains(line, "level=WARN") {
			t.Errorf("restart not logged at Warn: %s", line)
		}
	}
}

// TestSupervisorNeverLogsAPIKey guards against the API key leaking into logs
// via any path (started/exited messages, or the piped child stdout/stderr).
func TestSupervisorNeverLogsAPIKey(t *testing.T) {
	bin := fakeBin(t, `echo "some syncthing output line"; exit 0`)
	var buf bytes.Buffer
	s := &Supervisor{Bin: bin, Home: t.TempDir(), Log: captureLog(&buf), MinBackoff: 10 * time.Millisecond, MaxBackoff: 20 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	s.Run(ctx)
	key := s.State().APIKey
	if key == "" {
		t.Fatal("supervisor never recorded a generated API key")
	}
	if strings.Contains(buf.String(), key) {
		t.Fatalf("API key leaked into logs: %s", buf.String())
	}
}

// TestSupervisorGeneratesFreshKeyPerRestart covers review follow-up item 1
// (Minor 11 made real): every single (re)start must expose its own API key
// via State/APIKey — the actual value handed to Syncthing — and never reuse
// one, while the GUI address is always the home's own unix socket.
func TestSupervisorGeneratesFreshKeyPerRestart(t *testing.T) {
	invocations := filepath.Join(t.TempDir(), "invocations")
	bin := fakeBin(t, `
for a in "$@"; do case "$a" in --gui-address=*) addr="${a#--gui-address=}";; esac; done
echo "$addr $STGUIAPIKEY" >> `+invocations+`
sleep 0.05
exit 1
`)
	// The child stays up 50ms so the 1ms sampling below cannot miss its
	// Running phase even on a slow, -race-instrumented CI runner (an
	// immediately exiting child made that phase shorter than one sample).
	// A backoff much larger than the microseconds the check below takes
	// keeps it from racing the *next* restart, which only overwrites
	// State after this sleep.
	home := t.TempDir()
	s := &Supervisor{Bin: bin, Home: home, Log: quietLog(), MinBackoff: 20 * time.Millisecond, MaxBackoff: 30 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()

	// Sample right when a restart has just finished (Running flips back to
	// false): the exited child already wrote its own invocation line before
	// exiting, so this cannot race that write. Verifying State matches the
	// child that *just* exited (rather than some earlier or later one)
	// proves State always reflects the actually-running instance.
	var checks int
	seenKeys := map[string]bool{}
	wasRunning := false
	deadline := time.Now().Add(1450 * time.Millisecond)
	for time.Now().Before(deadline) {
		st := s.State()
		if wasRunning && !st.Running {
			b, err := os.ReadFile(invocations)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			last := strings.Fields(lines[len(lines)-1])
			if len(last) != 2 || last[0] == "" || last[1] == "" {
				t.Fatalf("malformed invocation line %q in %q", lines[len(lines)-1], b)
			}
			if last[0] != "unix://"+filepath.Join(home, "gui.sock") || last[1] != st.APIKey {
				t.Errorf("State key %s / home %s does not match the child that just exited %v", st.APIKey, home, last)
			}
			if seenKeys[st.APIKey] {
				t.Errorf("key %q reused across restarts", st.APIKey)
			}
			seenKeys[st.APIKey] = true
			checks++
		}
		wasRunning = st.Running
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if checks < 3 {
		t.Fatalf("only observed %d completed restart(s) with a running child, want >= 3", checks)
	}
}

// TestEnsureHomeRejectsTooLongGUISocketPath: the GUI socket lives in the
// home, and a unix socket path cannot exceed the kernel's sun_path limit.
// Better a clear startup error than a Syncthing that silently never listens.
func TestEnsureHomeRejectsTooLongGUISocketPath(t *testing.T) {
	bin := fakeBin(t, `exit 0`)
	home := filepath.Join(t.TempDir(), strings.Repeat("h", maxSocketPath))
	err := EnsureHome(context.Background(), bin, home)
	if err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("EnsureHome with an overlong socket path = %v, want a 'too long' error", err)
	}
}

// TestEnsureHomeRejectsRelativeHome: the GUI URL is unix:///abs/path; a
// relative home must fail at startup, not in the supervisor's restart loop.
func TestEnsureHomeRejectsRelativeHome(t *testing.T) {
	err := EnsureHome(context.Background(), fakeBin(t, `exit 0`), "relative/home")
	if err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("EnsureHome with a relative home = %v, want an 'absolute' error", err)
	}
}

// TestSupervisorRemovesStaleGUISocketOnly: a socket left behind by a killed
// child is removed before the next start — exactly that path, nothing else
// in the home.
func TestSupervisorRemovesStaleGUISocketOnly(t *testing.T) {
	home := t.TempDir()
	sock := filepath.Join(home, "gui.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	other := filepath.Join(home, "other.sock")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	seen := filepath.Join(t.TempDir(), "seen")
	bin := fakeBin(t, `if [ -e `+sock+` ]; then echo present > `+seen+`; else echo absent > `+seen+`; fi; exit 0`)
	s := &Supervisor{Bin: bin, Home: home, Log: quietLog(), MinBackoff: time.Minute, MaxBackoff: time.Minute}
	if err := s.runOnce(context.Background()); err == nil {
		t.Fatal("want the 'exited unexpectedly' error from the fake child")
	}
	if b, _ := os.ReadFile(seen); strings.TrimSpace(string(b)) != "absent" {
		t.Fatalf("child saw stale socket: %q", b)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("unrelated file in home removed: %v", err)
	}
}

func TestSupervisorRejectsRelativeHome(t *testing.T) {
	s := &Supervisor{Bin: fakeBin(t, `exit 0`), Home: "relative/home", Log: quietLog()}
	if err := s.runOnce(context.Background()); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("runOnce with a relative home = %v, want an 'absolute' error", err)
	}
}

// TestRestrictSocketTightensModeOnceSocketAppears: Syncthing creates its GUI
// socket with the ambient umask (typically 0755); restrictSocket waits for
// it and narrows it to 0600.
func TestRestrictSocketTightensModeOnceSocketAppears(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "gui.sock")
	done := make(chan struct{})
	restricted := make(chan struct{})
	go func() { restrictSocket(sock, done, quietLog()); close(restricted) }()
	time.Sleep(50 * time.Millisecond) // socket appears only after the child started
	// Create it under a temp name with the umask-like 0755 already set, then
	// rename it into place, so restrictSocket can never see it before the
	// 0755 is in place (it would otherwise race the test's own chmod).
	tmp := filepath.Join(dir, "tmp.sock")
	ln, err := net.Listen("unix", tmp)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	defer ln.Close()
	if err := os.Chmod(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, sock); err != nil {
		t.Fatal(err)
	}
	select {
	case <-restricted:
	case <-time.After(5 * time.Second):
		t.Fatal("restrictSocket did not return after the socket appeared")
	}
	close(done)
	fi, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v, want 0600", fi.Mode().Perm())
	}
}

func TestRestrictSocketStopsWhenChildExits(t *testing.T) {
	done := make(chan struct{})
	close(done)
	finished := make(chan struct{})
	go func() { restrictSocket(filepath.Join(t.TempDir(), "never.sock"), done, quietLog()); close(finished) }()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("restrictSocket kept waiting after the child exited")
	}
}

// TestSupervisorRealSyncthingGUIOnlyOnUnixSocket proves security finding C1
// is closed. With an empty GUI user/password, Syncthing accepts REST calls
// authenticated by nothing but the CSRF token its start page hands out, so
// a GUI on loopback TCP was usable by every local user. Now the GUI must
// (a) not answer HTTP on any TCP port of the child and (b) listen only on a
// 0600 socket inside the 0700 home, which other users cannot reach.
func TestSupervisorRealSyncthingGUIOnlyOnUnixSocket(t *testing.T) {
	bin, err := exec.LookPath("syncthing")
	if err != nil || testing.Short() {
		t.Skip("syncthing not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	home, err := os.MkdirTemp("", "bkst") // short: sun_path limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := EnsureHome(ctx, bin, home); err != nil {
		t.Fatal(err)
	}
	s := &Supervisor{Bin: bin, Home: home, Log: quietLog()}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { s.Run(runCtx); close(done) }()
	defer func() { stop(); <-done }()
	c := NewUnixClient(s.GUISocket(), s.APIKey)
	if err := WaitReady(ctx, c, 30*time.Second); err != nil {
		t.Fatal(err)
	}

	// (b) Socket 0600 in a 0700 home.
	deadline := time.Now().Add(5 * time.Second)
	for {
		fi, err := os.Lstat(s.GUISocket())
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode()&os.ModeSocket == 0 {
			t.Fatalf("%s is not a socket: %v", s.GUISocket(), fi.Mode())
		}
		if fi.Mode().Perm() == 0o600 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("GUI socket mode %v, want 0600", fi.Mode().Perm())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if fi, err := os.Stat(home); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("home mode = %v (%v), want 0700", fi.Mode().Perm(), err)
	}

	// Sanity: over the socket the key is still required.
	resp, err := unixGet(s.GUISocket(), "/rest/system/ping")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("keyless ping over socket = %d, want 401/403", resp.StatusCode)
	}

	// (a) No GUI on TCP: none of the child's own listening TCP sockets
	// (found via its fds, not a guessed port) answers the GUI's health
	// endpoint or hands out a CSRF cookie. The sync protocol listener
	// (TLS) stays and must not speak plain HTTP.
	// The default sync listener (port 22000) may be taken on this machine,
	// so move it to a random loopback port and wait for it to appear.
	if err := c.SetOptions(ctx, map[string]any{"listenAddresses": []string{"tcp://127.0.0.1:0"}}); err != nil {
		t.Fatal(err)
	}
	var ports []int
	deadline = time.Now().Add(15 * time.Second)
	for {
		ports = tcpListenPorts(t, s.State().PID)
		if len(ports) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("found no TCP listener at all; the check below would prove nothing")
		}
		time.Sleep(100 * time.Millisecond)
	}
	hc := &http.Client{Timeout: 2 * time.Second}
	for _, p := range ports {
		for _, path := range []string{"/rest/noauth/health", "/"} {
			resp, err := hc.Get(fmt.Sprintf("http://127.0.0.1:%d%s", p, path))
			if err != nil {
				continue
			}
			resp.Body.Close()
			for _, ck := range resp.Cookies() {
				if strings.HasPrefix(ck.Name, "CSRF-Token") {
					t.Errorf("TCP port %d hands out a CSRF token", p)
				}
			}
			if resp.StatusCode == http.StatusOK {
				t.Errorf("TCP port %d answers %s with 200: GUI reachable over TCP", p, path)
			}
		}
	}
}

// unixGet sends a keyless GET over the unix socket.
func unixGet(sock, path string) (*http.Response, error) {
	hc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}
	return hc.Get("http://localhost" + path)
}

// tcpListenPorts returns the ports of all TCP sockets in LISTEN state that
// process pid holds open, by matching the socket inodes of /proc/<pid>/fd
// against /proc/<pid>/net/tcp{,6}.
func tcpListenPorts(t *testing.T, pid int) []int {
	t.Helper()
	fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		t.Fatal(err)
	}
	inodes := map[string]bool{}
	for _, fd := range fds {
		l, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, fd.Name()))
		if err == nil && strings.HasPrefix(l, "socket:[") {
			inodes[strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]")] = true
		}
	}
	var ports []int
	for _, table := range []string{"tcp", "tcp6"} {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/net/%s", pid, table))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n")[1:] {
			f := strings.Fields(line)
			if len(f) < 10 || f[3] != "0A" || !inodes[f[9]] {
				continue
			}
			_, portHex, _ := strings.Cut(f[1], ":")
			port, err := strconv.ParseInt(portHex, 16, 32)
			if err != nil {
				t.Fatal(err)
			}
			ports = append(ports, int(port))
		}
	}
	return ports
}
