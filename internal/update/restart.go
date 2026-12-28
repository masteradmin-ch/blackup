package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Daemon in a Result: what the daemon did.
const (
	DaemonRestarted  = "restarted"
	DaemonNotRunning = "not_running"
	DaemonRolledBack = "rolled_back"
)

const systemdBooted = "/run/systemd/system"

// runner is the daemon as it was found before the update.
type runner struct {
	unit bool // runs as the systemd user unit
	pid  int  // 0: does not run (or, with unit, does not answer yet)
	born string
	// of a daemon without the unit:
	env []string
	cwd string
}

func (r runner) running() bool { return r.unit || r.pid != 0 }

// findDaemon looks who serves this installation. It refuses a daemon that is
// not the installed program: that one must not be stopped or replaced.
func (o *Options) findDaemon(ctx context.Context) (runner, error) {
	pid := 0
	if s := o.Socket(); s != "" {
		var err error
		if pid, err = peerPID(s); err != nil {
			return runner{}, err
		}
	}
	mainPID, active := 0, false
	var noSystemd error
	if o.Systemd {
		mainPID, active, noSystemd = o.unitState(ctx)
	}
	switch {
	case pid == 0 && active:
		pid = mainPID                    // starting, or it fails again and again: an update may repair it
		if pid == 0 || born(pid) == "" { // or it ended just now
			return runner{unit: true}, nil
		}
	case pid == 0:
		if locked(filepath.Join(o.Target.StateDir, "daemon.lock")) {
			return runner{}, errors.New("the daemon runs but does not answer; try again in a moment, or end it first")
		}
		return runner{}, nil
	}
	if err := o.isOurs(pid); err != nil {
		return runner{}, err
	}
	if active && pid == mainPID {
		if masked(filepath.Join(o.Target.UnitDir, unitName)) {
			return runner{}, errors.New("blackup.service is masked but still runs, so it could not be started again: stop or unmask it first")
		}
		return runner{unit: true, pid: pid, born: born(pid)}, nil
	}
	// Restarted by hand it would no longer be looked after by systemd.
	if noSystemd != nil && o.inUnit(pid) {
		return runner{}, fmt.Errorf("the daemon runs as a systemd service, but systemd cannot be asked from here; run this in a normal login session: %w", noSystemd)
	}
	env, err := os.ReadFile(procPath(pid, "environ"))
	if err != nil {
		return runner{}, fmt.Errorf("cannot look at the running daemon: %w", err)
	}
	r := runner{pid: pid, born: born(pid), cwd: "/"}
	for v := range bytes.SplitSeq(bytes.TrimRight(env, "\x00"), []byte{0}) {
		r.env = append(r.env, string(v))
	}
	if d, err := os.Readlink(procPath(pid, "cwd")); err == nil {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			r.cwd = d
		}
	}
	return r, nil
}

// inBlackupUnit: the kernel says that pid belongs to blackup.service.
func inBlackupUnit(pid int) bool {
	b, _ := os.ReadFile(procPath(pid, "cgroup"))
	return cgroupOfUnit(string(b))
}

func cgroupOfUnit(cgroup string) bool {
	for l := range strings.Lines(cgroup) {
		if slices.Contains(strings.Split(strings.TrimSpace(l), "/"), unitName) {
			return true
		}
	}
	return false
}

func procPath(pid int, name string) string {
	return filepath.Join("/proc", strconv.Itoa(pid), name)
}

// peerPID asks the kernel who listens on the socket.
func peerPID(socket string) (int, error) {
	c, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return 0, nil // it ended just now
	}
	defer c.Close()
	raw, err := c.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if cerr != nil {
		return 0, cerr
	}
	if cred.Pid <= 0 {
		return 0, errors.New("the running daemon belongs to another container, update it there")
	}
	return int(cred.Pid), nil
}

// isOurs: pid runs the installed program (also one that was replaced on disk
// since it started).
func (o *Options) isOurs(pid int) error {
	exe, err := os.Readlink(procPath(pid, "exe"))
	if err != nil {
		return fmt.Errorf("cannot look at the running daemon: %w", err)
	}
	bin := o.Target.Bin()
	if a, err := os.Stat(procPath(pid, "exe")); err == nil {
		if b, err := os.Stat(bin); err == nil && os.SameFile(a, b) {
			return nil
		}
	}
	if real, err := filepath.EvalSymlinks(o.Target.BinDir); err == nil {
		bin = filepath.Join(real, binName)
	}
	if path := strings.TrimSuffix(exe, " (deleted)"); path != bin {
		return fmt.Errorf("the running daemon is %s, not %s: update it the way it was installed", path, o.Target.Bin())
	}
	return nil
}

// locked: someone holds the flock on path.
func locked(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return errors.Is(syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

// systemctl runs `systemctl --user args…`.
func (o *Options) systemctl(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, o.systemctlBin, append([]string{"--user"}, args...)...)
	// a session of its own: Ctrl-C or a closed terminal must not end it
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("systemctl --user %s: %w %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// unitState is the main process of blackup.service and whether the unit runs
// or is being started.
func (o *Options) unitState(ctx context.Context) (mainPID int, active bool, err error) {
	out, err := o.systemctl(ctx, 10*time.Second, "show", unitName, "-p", "MainPID", "-p", "ActiveState")
	if err != nil {
		return 0, false, err
	}
	for l := range strings.Lines(out) {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		switch k {
		case "MainPID":
			mainPID, _ = strconv.Atoi(v)
		case "ActiveState":
			active = v == "active" || v == "activating" || v == "reloading"
		}
	}
	return mainPID, active, nil
}

// reload tells systemd about a rewritten unit file. Without systemd there is
// nobody to tell.
func (o *Options) reload(ctx context.Context) {
	if o.Systemd {
		o.systemctl(ctx, 30*time.Second, "daemon-reload")
	}
}

// stop ends the daemon and waits until it is gone.
func (o *Options) stop(ctx context.Context, r runner) error {
	if r.unit {
		_, err := o.systemctl(ctx, o.stopTimeout+30*time.Second, "stop", unitName)
		return err
	}
	return o.stopPID(r.pid, r.born, false)
}

// stopPID ends the process pid that was started at the time born: the kernel
// may have given its number to another one since. With force it is killed if
// it does not end by itself.
func (o *Options) stopPID(pid int, born string, force bool) error {
	if pid == 0 {
		return nil
	}
	p, err := os.FindProcess(pid) // holds on to this process, whatever happens to the number
	if err != nil {
		return err
	}
	defer p.Release()
	if gone(pid, born) {
		return nil
	}
	if err := p.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	for end := time.Now().Add(o.stopTimeout); !gone(pid, born); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			if force {
				force, end = false, time.Now().Add(10*time.Second)
				p.Kill()
				continue
			}
			return fmt.Errorf("the daemon (process %d) did not end within %s", pid, o.stopTimeout)
		}
	}
	return nil
}

// stat is the state of a process and when it started ("" if there is none).
func stat(pid int) (state, born string) {
	b, err := os.ReadFile(procPath(pid, "stat"))
	if err != nil {
		return "", ""
	}
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:])) // from field 3 on
	if len(f) < 20 {
		return "", ""
	}
	return f[0], f[19]
}

func born(pid int) string { _, b := stat(pid); return b }

// gone: ended, or a zombie nobody has collected (usual in containers), or
// the number belongs to another process now.
func gone(pid int, born string) bool {
	state, b := stat(pid)
	return state == "" || state == "Z" || b != born
}

// child is a daemon started by the update itself.
type child struct {
	pid  int
	done chan struct{} // closed when it has ended
	kill func() error
}

// end stops a child that is not wanted any more, by force if it has to be:
// it holds the lock that the old version needs. Its Syncthing ends with it.
func (c *child) end(timeout time.Duration) error {
	select {
	case <-c.done:
		return nil
	default:
	}
	syscall.Kill(c.pid, syscall.SIGTERM) // not collected yet, so the number is still its own
	select {
	case <-c.done:
		return nil
	case <-time.After(timeout):
	}
	c.kill()
	select {
	case <-c.done:
		return nil
	case <-time.After(10 * time.Second):
		return fmt.Errorf("the new daemon (process %d) cannot be ended", c.pid)
	}
}

// start runs the installed program the way the old daemon ran.
func (o *Options) start(ctx context.Context, r runner) (*child, error) {
	if r.unit {
		o.systemctl(ctx, 30*time.Second, "reset-failed", unitName) // fails if there is nothing to reset
		_, err := o.systemctl(ctx, 30*time.Second, "start", "--no-block", unitName)
		return nil, err
	}
	log, err := os.OpenFile(o.logFile(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	args := append(o.scope(ctx, r.env), o.Target.Bin(), "daemon")
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env, cmd.Dir, cmd.Stdout, cmd.Stderr = r.env, r.cwd, log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &child{pid: cmd.Process.Pid, done: make(chan struct{}), kill: cmd.Process.Kill}
	go func() { cmd.Wait(); close(c.done) }()
	return c, nil
}

func (o *Options) logFile() string { return filepath.Join(o.Target.StateDir, "daemon.log") }

// scope puts the daemon into a systemd scope of its own where that works, so
// that it does not end with the terminal or window the update was started
// from. systemd-run execs the daemon, which keeps its process ID.
func (o *Options) scope(ctx context.Context, env []string) []string {
	if fi, err := os.Stat(systemdBooted); err != nil || !fi.IsDir() {
		return nil
	}
	run, err := exec.LookPath("systemd-run")
	if err != nil {
		return nil
	}
	args := []string{run, "--user", "--scope", "--collect", "--quiet", "--"}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	probe := exec.CommandContext(ctx, args[0], append(args[1:], "true")...)
	probe.Env = env
	probe.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if probe.Run() != nil {
		return nil
	}
	return args
}

// waitVersion waits until the daemon answers with version want. A child that
// ended gets a moment: another one may have been started in its place.
func (o *Options) waitVersion(ctx context.Context, want string, c *child) error {
	end := time.Now().Add(o.startTimeout)
	var ended <-chan struct{}
	if c != nil {
		ended = c.done
	}
	exited, starting := false, false
	var last error
	for {
		sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		got, err := o.Status(sctx)
		cancel()
		switch {
		case err != nil:
			last = err
			// It answers and waits for its Syncthing (up to 90 s).
			if !starting && !exited && o.Starting != nil && o.Starting(err) {
				starting, end = true, end.Add(o.startTimeout)
			}
		case got == want:
			return nil
		default:
			last = fmt.Errorf("version %s answers instead", got)
		}
		if time.Now().After(end) {
			if exited {
				return errors.New("it ended right after the start")
			}
			return fmt.Errorf("no answer from %s within %s: %w", want, o.startTimeout, last)
		}
		select {
		case <-ended:
			ended, exited = nil, true
			if soon := time.Now().Add(o.exitGrace); soon.Before(end) {
				end = soon
			}
		case <-time.After(o.poll):
		}
	}
}
