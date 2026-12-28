package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

// Step is a sign of progress: check, download, verify, install, restart,
// wait, then done; or rollback and failed.
type Step struct {
	Step string `json:"step"`
	Text string `json:"text"`
	// Code of a failure the GUI tells apart: CodeRunning.
	Code string `json:"code,omitempty"`
	*Result
}

// CodeRunning: failed because another update runs.
const CodeRunning = "running"

// Result is what an update did.
type Result struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Daemon string `json:"daemon,omitempty"` // see DaemonRestarted
}

// Options are what Run works with.
type Options struct {
	Current    string // version of the installed program
	Target     Target
	Source     Source
	ConfigFile string
	Getenv     func(string) string
	// Socket is where a daemon answers now, "" if none does. Status is the
	// version of the daemon that answers.
	Socket func() string
	Status func(context.Context) (string, error)
	// Systemd: the daemon may run as the user unit (not for a test instance).
	Systemd bool
	// Confirm is asked once the new version is known; nil is yes.
	Confirm func(from, to string) bool

	// Starting: this error of Status comes from a daemon that is coming up.
	Starting func(error) bool

	stopTimeout, startTimeout, exitGrace, poll time.Duration
	inUnit                                     func(pid int) bool // test hook
	env                                        []string           // for a daemon nobody can be asked about; test hook
	systemctlBin                               string             // test hook
}

type sayFunc func(step, format string, args ...any)

var (
	// ErrUpToDate: there is no newer release.
	ErrUpToDate = errors.New("already the latest version")
	// ErrDeclined: Confirm said no.
	ErrDeclined = errors.New("not updated")

	errNoAnswer = errors.New("cannot check for a new version")
)

// Run updates the installation to the latest release and restarts its daemon.
// If the new version does not answer, everything is put back and the old one
// runs again. Cancelling ctx stops it only as long as nothing has changed.
func Run(ctx context.Context, o Options, progress func(Step)) (res Result, err error) {
	o.defaults()
	say := func(step, format string, args ...any) {
		progress(Step{Step: step, Text: fmt.Sprintf(format, args...)})
	}
	release, err := Lock(o.Target.StateDir)
	if err != nil {
		return res, err
	}
	defer release()

	finished, err := o.finish(ctx, say)
	if err != nil {
		if finished != nil {
			res = *finished
		}
		return res, err
	}
	notStarted := o.payOwed(ctx, say)
	defer func() {
		if err == nil || res.Daemon != "" {
			return // this update has its own result
		}
		nothing := errors.Is(err, ErrUpToDate) || errors.Is(err, ErrDeclined)
		switch {
		case notStarted != nil && nothing:
			err = notStarted
		case notStarted != nil:
			err = fmt.Errorf("%w; %w", err, notStarted)
		case finished != nil && (nothing || errors.Is(err, errNoAnswer) || errors.Is(err, errOlder) || errors.Is(err, context.Canceled)):
			res, err = *finished, nil // finishing was an update too
		}
	}()
	if err := ctx.Err(); err != nil {
		return res, err
	}
	say("check", "Looking for the latest version")
	tag, err := o.Source.Latest(ctx)
	if err != nil {
		return res, fmt.Errorf("%w: %w", errNoAnswer, err)
	}
	res = Result{From: o.Current, To: tag}
	if o.Current == tag {
		return res, ErrUpToDate
	}
	if err := allowed(o.Current, tag); err != nil {
		return res, err
	}
	if _, err := o.findDaemon(ctx); err != nil {
		return res, err
	}
	if o.Confirm != nil && !o.Confirm(o.Current, tag) {
		return res, ErrDeclined
	}

	dir := filepath.Join(o.Target.updateDir(), "download")
	if err := os.RemoveAll(dir); err != nil {
		return res, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return res, err
	}
	defer os.RemoveAll(dir)
	say("download", "Downloading %s", tag)
	if err := Download(ctx, o.Source, tag, dir, o.Target.Files()); err != nil {
		return res, err
	}
	say("verify", "Checking the files")
	if _, err := os.Lstat(filepath.Join(o.Target.UnitDir, unitName)); err == nil {
		o.Target.Unit = true
	}
	swap, err := Prepare(o.Target, dir, o.Getenv)
	if err != nil {
		return res, err
	}
	if err := tryRun(ctx, o.Target.Bin()+".new", tag); err != nil {
		swap.Close()
		return res, err
	}
	os.RemoveAll(dir) // its space may be needed
	config, err := remember(o.ConfigFile)
	if err != nil {
		swap.Close()
		return res, err
	}
	// The question and the download took their time: look again.
	run := false
	old, err := o.findDaemon(ctx)
	if err == nil {
		err = ctx.Err() // the last moment to stop
	}
	if owed := o.owed(); err == nil && owed != nil && !old.running() {
		old, run = *owed, true
	}
	if err == nil {
		if run = run || old.running(); run {
			err = o.owe(old)
		}
	}
	if err == nil {
		err = swap.writeMark(mark{From: o.Current, To: tag, Config: config})
	}
	if err != nil {
		swap.Close()
		return res, err
	}
	ctx = context.WithoutCancel(ctx)

	say("install", "Installing %s", tag)
	if err := swap.Commit(); err != nil {
		return res, o.undoFiles(swap, err)
	}
	return o.switchDaemon(ctx, swap, old, res, run, say)
}

// switchDaemon lets the daemon run the new files and accepts them, or brings
// the old ones back.
func (o *Options) switchDaemon(ctx context.Context, swap *Swap, old runner, res Result, run bool, say sayFunc) (Result, error) {
	tag := res.To
	o.reload(ctx)
	if !run {
		swap.Close()
		res.Daemon = DaemonNotRunning
		return res, nil
	}
	say("restart", "Restarting the daemon")
	m := swap.mark
	m.Started = true
	var c *child
	err := swap.writeMark(m)
	if err == nil {
		c, err = o.restart(ctx, old)
	}
	if c != nil {
		m.Pid, m.Born = c.pid, born(c.pid)
		swap.writeMark(m) // only helps if this process is killed
	}
	if err == nil {
		say("wait", "Waiting for %s to answer", tag)
		err = o.waitVersion(ctx, tag, c)
	}
	if err == nil {
		o.settled()
		swap.Close()
		res.Daemon = DaemonRestarted
		return res, nil
	}

	why := fmt.Errorf("%s does not run: %w", tag, err)
	say("rollback", "%v. Going back to %s", why, o.Current)
	if err := o.rollback(ctx, swap, old, c); err != nil {
		res.Daemon = DaemonNotRunning
		return res, fmt.Errorf("%w; going back to %s failed as well: %w. Start the daemon with: %s", why, o.Current, err, o.startHint(old))
	}
	res.Daemon = DaemonRolledBack
	return res, fmt.Errorf("%w. %s is back and running. Log: %s", why, o.Current, o.logHint(old))
}

func (o *Options) defaults() {
	set := func(d *time.Duration, v time.Duration) {
		if *d == 0 {
			*d = v
		}
	}
	set(&o.stopTimeout, 120*time.Second) // TimeoutStopSec of the unit
	set(&o.startTimeout, 60*time.Second)
	set(&o.exitGrace, 5*time.Second)
	set(&o.poll, 250*time.Millisecond)
	if o.env == nil {
		o.env = os.Environ()
	}
	if o.systemctlBin == "" {
		o.systemctlBin = "systemctl"
	}
	if o.inUnit == nil {
		o.inUnit = inBlackupUnit
	}
}

func (o *Options) restart(ctx context.Context, old runner) (*child, error) {
	if old.unit {
		// one job: systemd carries it out even if this process ends
		o.systemctl(ctx, 30*time.Second, "reset-failed", unitName) // fails if there is nothing to reset
		_, err := o.systemctl(ctx, o.stopTimeout+30*time.Second, "restart", unitName)
		return nil, err
	}
	if err := o.stop(ctx, old); err != nil {
		return nil, err
	}
	return o.start(ctx, old)
}

// undoFiles puts the old files back after a failed Commit; the daemon still
// runs undisturbed.
func (o *Options) undoFiles(swap *Swap, why error) error {
	if err := swap.Rollback(); err != nil {
		return fmt.Errorf("%w; putting the old files back failed: %w (copies are in %s)", why, err, swap.previousDir())
	}
	swap.Close()
	return why
}

// rollback stops whatever runs now, brings files and config back and starts
// the old version again.
func (o *Options) rollback(ctx context.Context, swap *Swap, old runner, c *child) error {
	var errs []error
	if old.unit {
		errs = append(errs, o.stop(ctx, old))
	} else {
		if c != nil {
			errs = append(errs, c.end(o.stopTimeout))
		}
		// the old one, or one that something else has started in between
		if s := o.Socket(); s != "" {
			if pid, err := peerPID(s); err == nil && pid != 0 && o.isOurs(pid) == nil {
				errs = append(errs, o.stopPID(pid, born(pid), false))
			}
		}
	}
	if err := swap.Rollback(); err != nil {
		errs = append(errs, fmt.Errorf("%w (copies are in %s)", err, swap.previousDir()))
	} else if err := o.restoreConfig(swap.mark.Config); err != nil {
		errs = append(errs, err)
	} else {
		swap.Close()
	}
	o.reload(ctx)
	if !old.unit && !gone(old.pid, old.born) { // it was told to stop and will some day
		return errors.Join(append(errs, errors.New("the old daemon is still ending"))...)
	}
	c, err := o.start(ctx, old)
	if err == nil {
		err = o.waitVersion(ctx, o.Current, c)
	}
	if err == nil {
		o.settled() // else the next update starts it
		return nil  // it runs, and that is what counts
	}
	return errors.Join(append(errs, err)...)
}

func (o *Options) startHint(r runner) string {
	if r.unit {
		return "systemctl --user restart blackup"
	}
	return o.Target.Bin() + " daemon"
}

func (o *Options) logHint(r runner) string {
	if r.unit {
		return "journalctl --user -u blackup"
	}
	return o.logFile()
}

// tryRun: the new program starts on this machine and is the wanted version.
func tryRun(ctx context.Context, bin, tag string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "version", "--json")
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("the downloaded program does not run here: %w %s", err, strings.TrimSpace(stderr.String()))
	}
	var v struct{ Version string }
	if err := json.Unmarshal(out, &v); err != nil || v.Version != tag {
		return fmt.Errorf("the downloaded program says it is %q, not %s", v.Version, tag)
	}
	return nil
}

// file is a small file as it was before the update.
type file struct {
	Path string
	Data []byte
	Mode fs.FileMode
	Was  bool
}

func remember(path string) (*file, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &file{Path: path}, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	return &file{Path: path, Data: b, Mode: fi.Mode().Perm(), Was: true}, err
}

func (f *file) restore() error {
	if !f.Was {
		if err := os.Remove(f.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if b, err := os.ReadFile(f.Path); err == nil && bytes.Equal(b, f.Data) {
		return nil
	}
	path := f.Path
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // keep a config that is a link
	}
	return fsutil.WriteFileAtomic(path, f.Data, f.Mode)
}
