package syncthing

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// StopGrace is how long Syncthing gets after SIGTERM before it is killed
// (the systemd unit's TimeoutStopSec must cover it, see the daemon tests).
const StopGrace = 10 * time.Second

// MinMajorVersion is the oldest Syncthing major version blackup supports.
const MinMajorVersion = 2

const pidFileName = "blackup-syncthing.pid"

// guiSocketName is the unix socket, inside the 0700 home, on which Syncthing
// serves its GUI/REST API. There is deliberately no TCP GUI listener: with an
// empty GUI user/password, Syncthing accepts REST calls authenticated only by
// the CSRF token its start page hands out, so a loopback TCP port would give
// every local user full control (security finding C1).
const guiSocketName = "gui.sock"

// maxSocketPath is the longest unix socket path Linux accepts (sun_path is
// 108 bytes including the terminating NUL).
const maxSocketPath = 107

// guiSocketMode is the mode restrictSocket gives the GUI socket; the 0700
// home is the primary barrier, this is defense in depth.
const guiSocketMode = 0o600

// GUISocketPath returns the GUI socket path for a Syncthing home.
func GUISocketPath(home string) string { return filepath.Join(home, guiSocketName) }

var versionRE = regexp.MustCompile(`\bv(\d+)\.(\d+)\.(\d+)\b`)

// stderrTail returns ": <stderr>" when err is an *exec.ExitError carrying
// captured stderr output, so callers see why the child actually failed
// instead of just its exit status.
func stderrTail(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		return ": " + strings.TrimSpace(string(ee.Stderr))
	}
	return ""
}

// CheckVersion runs "bin --version" and verifies the major version.
func CheckVersion(ctx context.Context, bin string) (string, error) {
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("cannot run %s: %w%s (install Syncthing, e.g. 'sudo dnf install syncthing')", bin, err, stderrTail(err))
	}
	m := versionRE.FindStringSubmatch(string(out))
	if m == nil {
		return "", fmt.Errorf("cannot parse syncthing version from %q", strings.TrimSpace(string(out)))
	}
	major, _ := strconv.Atoi(m[1])
	if major < MinMajorVersion {
		return "", fmt.Errorf("syncthing %s is too old, need v%d.x or newer", m[0], MinMajorVersion)
	}
	return m[0], nil
}

// EnsureHome creates the Syncthing home and its identity on first use.
func EnsureHome(ctx context.Context, bin, home string) error {
	if !filepath.IsAbs(home) {
		return fmt.Errorf("syncthing home %q must be an absolute path", home)
	}
	if sock := GUISocketPath(home); len(sock) > maxSocketPath {
		return fmt.Errorf("syncthing GUI socket path %s is too long (%d > %d bytes); use a shorter state directory", sock, len(sock), maxSocketPath)
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(home, 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(home, "cert.pem")); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	out, err := exec.CommandContext(ctx, bin, "generate", "--home="+home).CombinedOutput()
	if err != nil {
		return fmt.Errorf("syncthing generate: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// DeviceIDOf returns the device ID stored in a Syncthing home, read directly
// from the home's own certificate rather than asked of the (possibly not yet
// trustworthy) HTTP API. daemon.Run uses it to verify the API's MyID answer
// independently before pinning Client.ExpectDeviceID to it.
func DeviceIDOf(ctx context.Context, bin, home string) (string, error) {
	out, err := exec.CommandContext(ctx, bin, "device-id", "--home="+home).Output()
	if err != nil {
		return "", fmt.Errorf("syncthing device-id: %w%s", err, stderrTail(err))
	}
	return strings.TrimSpace(string(out)), nil
}

// RandomAPIKey returns 32 random hex characters.
func RandomAPIKey() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// WaitReady polls Ping until it succeeds or timeout passes.
func WaitReady(ctx context.Context, api API, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		if err := api.Ping(ctx); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("syncthing API not ready: %w", ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// State describes a Supervisor's current view of its Syncthing child.
type State struct {
	Running   bool
	PID       int
	Restarts  int
	Kills     int // how often Suspend had to kill it because it did not stop
	LastError string
	// APIKey is the current child's API key: freshly generated on every
	// (re)start (see runOnce), never reused across restarts.
	APIKey string
}

// Supervisor keeps one Syncthing process running and restarts it with
// backoff, serving the GUI/REST API only on the home's unix socket and
// generating a fresh random API key on every (re)start.
type Supervisor struct {
	Bin        string
	Home       string
	Log        *slog.Logger
	MinBackoff time.Duration // default 1s
	MaxBackoff time.Duration // default 60s
	Before     func()        // called before every start, also after a crash; optional

	mu        sync.Mutex
	state     State
	suspended bool               // wanted by Suspend
	active    bool               // Run may have a child or is about to start one
	stopChild context.CancelFunc // ends the current child or the wait before a restart
	change    chan struct{}      // closed at the next change of suspended or active
}

// changedLocked wakes those who wait for a change. The caller holds mu.
func (s *Supervisor) changedLocked() {
	if s.change != nil {
		close(s.change)
		s.change = nil
	}
}

// changeLocked is closed at the next change. The caller holds mu.
func (s *Supervisor) changeLocked() <-chan struct{} {
	if s.change == nil {
		s.change = make(chan struct{})
	}
	return s.change
}

// Suspend stops the child on purpose, which is no restart, and keeps it
// stopped until Resume. It returns once no child is left; if ctx ends first
// the stop goes on without it, and a Resume meanwhile overrules it. Before
// Run it makes Run start without a child.
func (s *Supervisor) Suspend(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.suspended {
		s.suspended = true
		s.changedLocked()
		if s.stopChild != nil {
			s.stopChild()
		}
	}
	for s.active && s.suspended {
		ch := s.changeLocked()
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		}
		s.mu.Lock()
		if err := ctx.Err(); err != nil && s.active && s.suspended {
			return err
		}
	}
	return nil
}

// Resume starts the child again after Suspend, at once, without waiting for it.
func (s *Supervisor) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.suspended {
		s.suspended = false
		s.changedLocked()
	}
}

// next waits while suspended and returns the context of the next child,
// which Suspend ends; ok is false once ctx has ended.
func (s *Supervisor) next(ctx context.Context) (child context.Context, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.suspended && ctx.Err() == nil {
		s.active = false
		s.changedLocked()
		ch := s.changeLocked()
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		}
		s.mu.Lock()
	}
	if ctx.Err() != nil {
		return nil, false
	}
	s.active = true
	if s.stopChild != nil { // the previous child is gone
		s.stopChild()
	}
	child, s.stopChild = context.WithCancel(ctx)
	return child, true
}

// State returns a snapshot of the supervisor's current status.
func (s *Supervisor) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Supervisor) update(f func(*State)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.state)
}

// GUISocket returns the unix socket the child serves its GUI/REST API on;
// use it with NewUnixClient.
func (s *Supervisor) GUISocket() string { return GUISocketPath(s.Home) }

// APIKey returns the API key of the currently (or most recently) running
// child. Wiring NewUnixClient(sup.GUISocket(), sup.APIKey) means every
// request looks it up fresh, so a request made right after a crash-restart
// already uses the new key.
func (s *Supervisor) APIKey() string { return s.State().APIKey }

// Run blocks until ctx is cancelled, also while suspended. It never returns an error for a crashing
// child; crashes are recorded in State and retried.
func (s *Supervisor) Run(ctx context.Context) error {
	if s.Log == nil {
		s.Log = slog.Default()
	}
	minB, maxB := s.MinBackoff, s.MaxBackoff
	if minB <= 0 {
		minB = time.Second
	}
	if maxB <= 0 {
		maxB = time.Minute
	}
	s.setActive(true) // a stale process counts as ours
	defer s.setActive(false)
	killStale(s.Home, s.Log, func(pid int) bool { return isOurProcess(pid, s.Home) })
	backoff := minB
	for {
		child, ok := s.next(ctx)
		if !ok {
			return nil
		}
		if s.Before != nil {
			s.Before()
			if child.Err() != nil { // suspended or stopped meanwhile
				backoff = minB
				continue
			}
		}
		started := time.Now()
		err := s.runOnce(child)
		if ctx.Err() != nil {
			return nil
		}
		if child.Err() != nil { // suspended
			backoff = minB
			continue
		}
		var restarts int
		s.update(func(st *State) {
			st.Restarts++
			if err != nil {
				st.LastError = err.Error()
			}
			restarts = st.Restarts
		})
		if time.Since(started) > maxB {
			backoff = minB
		}
		s.Log.Warn("syncthing exited, restarting", "err", err, "restarts", restarts, "backoff", backoff)
		select {
		case <-child.Done():
			backoff = minB
			continue
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxB)
	}
}

func (s *Supervisor) setActive(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = on
	if !on && s.stopChild != nil {
		s.stopChild()
	}
	s.changedLocked()
}

func (s *Supervisor) runOnce(ctx context.Context) error {
	// The GUI URL must be unix:///abs/path; a relative home would turn its
	// first element into the URL's host.
	if !filepath.IsAbs(s.Home) {
		return fmt.Errorf("syncthing home %q must be an absolute path", s.Home)
	}
	// The 0700 home is what keeps other users away from the GUI socket;
	// re-assert it on every start rather than trusting it stayed that way.
	if err := os.Chmod(s.Home, 0o700); err != nil {
		return fmt.Errorf("restrict syncthing home: %w", err)
	}
	sock := s.GUISocket()
	if err := removeStaleSocket(sock); err != nil {
		return err
	}
	// A fresh key on every single (re)start, never reused, so a key that
	// leaked from an earlier instance is worthless.
	key, err := RandomAPIKey()
	if err != nil {
		return fmt.Errorf("generate api key: %w", err)
	}
	s.update(func(st *State) { st.APIKey = key })

	cmd := exec.Command(s.Bin, "serve",
		"--home="+s.Home,
		"--gui-address=unix://"+sock,
		"--no-browser", "--no-restart", "--no-upgrade",
		"--log-level=WARN",
	)
	// STMONITORED=yes tells Syncthing 2.1.3 to run as a single process
	// instead of spawning an internal monitor process around the real
	// instance. Without it, PID, Pdeathsig and the PID file below would
	// only ever reach the monitor: if the blackup daemon itself crashes,
	// the monitor's real Syncthing child is orphaned and survives holding
	// the home directory's lock.
	//
	// The API key travels via STGUIAPIKEY rather than --gui-apikey: argv is
	// world-readable via /proc/<pid>/cmdline, while /proc/<pid>/environ is
	// owner-only.
	cmd.Env = append(os.Environ(), "STNOUPGRADE=1", "STMONITORED=yes", "STGUIAPIKEY="+key)
	cmd.SysProcAttr = sysProcAttr()
	cmd.WaitDelay = 2 * time.Second // don't hang on grandchildren holding the output pipe
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	logDone := make(chan struct{})
	go func() { s.pipeLog(pr); close(logDone) }()
	if err := cmd.Start(); err != nil {
		pw.Close()
		<-logDone
		return err
	}
	pid := cmd.Process.Pid
	if err := os.WriteFile(filepath.Join(s.Home, pidFileName), []byte(strconv.Itoa(pid)), 0o600); err != nil {
		s.Log.Warn("write syncthing pid file", "err", err)
	}
	s.update(func(st *State) { st.Running, st.PID = true, pid })
	s.Log.Info("syncthing started", "pid", pid, "restarts", s.State().Restarts)
	done := make(chan error, 1)
	exited := make(chan struct{})
	go func() { done <- cmd.Wait(); close(exited); pw.Close() }()
	go restrictSocket(sock, exited, s.Log)

	var exitErr error
	select {
	case exitErr = <-done:
		if exitErr == nil {
			exitErr = errors.New("syncthing exited unexpectedly")
		}
	case <-ctx.Done():
		cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(StopGrace):
			cmd.Process.Kill()
			<-done
			s.update(func(st *State) { st.Kills++ })
			s.Log.Warn("syncthing did not stop in time and was killed", "pid", pid)
		}
		exitErr = nil
	}
	os.Remove(filepath.Join(s.Home, pidFileName))
	s.update(func(st *State) { st.Running, st.PID = false, 0 })
	// Wait for pipeLog to drain and log every remaining line before
	// returning: without this, a caller that inspects the log right after
	// Run()/runOnce() returns can race with (or simply miss) the tail of the
	// child's output, since pw is only closed a statement after the done
	// channel above is sent to.
	<-logDone
	return exitErr
}

func (s *Supervisor) pipeLog(r io.Reader) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		s.Log.Info("syncthing", "line", sc.Text())
	}
	// bufio.Scanner gives up (without closing r) on a line longer than its
	// buffer; keep draining so Syncthing's stdout/stderr pipe never fills
	// up and blocks the child on a write.
	io.Copy(io.Discard, r)
}

// removeStaleSocket removes a GUI socket left behind by a killed child —
// exactly that path, and only if it is a socket.
func removeStaleSocket(sock string) error {
	fi, err := os.Lstat(sock)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%s exists and is not a socket; remove it by hand", sock)
	}
	if err := os.Remove(sock); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove stale gui socket: %w", err)
	}
	return nil
}

// restrictSocket waits until the child has created its GUI socket and
// narrows it to guiSocketMode: Syncthing creates it with the ambient umask
// (typically 0755). It gives up when exited is closed.
func restrictSocket(sock string, exited <-chan struct{}, log *slog.Logger) {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if fi, err := os.Lstat(sock); err == nil && fi.Mode()&os.ModeSocket != 0 {
			if err := os.Chmod(sock, guiSocketMode); err != nil {
				log.Warn("restrict syncthing gui socket", "err", err)
			}
			return
		}
		select {
		case <-exited:
			return
		case <-tick.C:
		}
	}
}

// killStale terminates a Syncthing left behind by a crashed daemon.
func killStale(home string, log *slog.Logger, isOurs func(pid int) bool) {
	b, err := os.ReadFile(filepath.Join(home, pidFileName))
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 || !isOurs(pid) {
		return
	}
	log.Warn("killing stale syncthing process", "pid", pid)
	syscall.Kill(pid, syscall.SIGKILL)
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	os.Remove(filepath.Join(home, pidFileName))
}

// matchesServeHome reports whether cmdline (as read from
// /proc/<pid>/cmdline, i.e. NUL-separated arguments) belongs to a
// "syncthing serve --home=<home>" invocation for exactly this home. It
// requires an argument that equals "serve" and one that equals
// "--home="+home — not a substring match — so that after PID reuse blackup
// can never mistake an unrelated process (the user's own Syncthing, or
// another blackup instance's) for its own stale child.
func matchesServeHome(cmdline []byte, home string) bool {
	args := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
	var hasServe, hasHome bool
	for _, a := range args {
		switch a {
		case "serve":
			hasServe = true
		case "--home=" + home:
			hasHome = true
		}
	}
	return hasServe && hasHome
}

// isOurProcess checks /proc/<pid>/cmdline for a "syncthing serve
// --home=<home>" process, i.e. the specific instance blackup itself starts
// for this home directory.
func isOurProcess(pid int, home string) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	return matchesServeHome(b, home)
}
