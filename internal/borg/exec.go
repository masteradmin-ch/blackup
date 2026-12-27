package borg

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

// Exec runs the borg binary. PassFile holds the passphrase (one line);
// SSHKey is the private key for ssh:// repositories; BaseDir is
// BORG_BASE_DIR, keeping blackup's borg cache apart from the user's;
// RemotePath is the borg program on the server (Storage Box: "borg-1.4",
// spike P17), empty for local repositories.
type Exec struct {
	Bin        string // "borg" if empty
	SSH        string // "ssh" if empty
	PassFile   string
	SSHKey     string
	BaseDir    string
	RemotePath string
	KillDelay  time.Duration // after SIGINT, before SIGKILL (default 30s)
	Log        *slog.Logger
}

var _ Borg = (*Exec)(nil)

const timeLayout = "2006-01-02T15:04:05.000000"

func (x *Exec) killDelay() time.Duration {
	if x.KillDelay == 0 {
		return 30 * time.Second
	}
	return x.KillDelay
}

func (x *Exec) bin() string { return orDefault(x.Bin, "borg") }
func (x *Exec) ssh() string { return orDefault(x.SSH, "ssh") }

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shellWord leaves harmless words (paths without spaces or quotes) as they
// are and quotes everything else, for strings that borg splits with shlex.
func shellWord(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return ShellQuote(s)
}

// RSH is BORG_RSH: ssh with the key (if any), never interactive, strict host
// keys.
func (x *Exec) RSH() string {
	rsh := shellWord(x.ssh())
	if x.SSHKey != "" {
		rsh += " -i " + ShellQuote(x.SSHKey)
	}
	return rsh + " -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o ServerAliveInterval=30 -o ServerAliveCountMax=4"
}

// Env is the environment of every borg run: the parent's without any
// BORG_*/TZ/LANG/LC_* variable, plus blackup's. forShell=true is the variant
// for `eval "$(blackup backup env <pool>)"`: only the variables a user needs
// for borg by hand (passphrase via BORG_PASSCOMMAND instead of fd 3), and
// nothing that would change the user's shell (TZ, LANG) or borg's exit
// codes.
func (x *Exec) Env(forShell bool) []string {
	var env []string
	if forShell {
		env = append(env, "BORG_BASE_DIR="+x.BaseDir, "BORG_PASSCOMMAND=cat "+ShellQuote(x.PassFile))
	} else {
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "BORG_") || strings.HasPrefix(kv, "TZ=") || strings.HasPrefix(kv, "LANG=") || strings.HasPrefix(kv, "LC_") {
				continue
			}
			env = append(env, kv)
		}
		env = append(env, "TZ=UTC", "LANG=C.UTF-8", "BORG_EXIT_CODES=legacy", "BORG_BASE_DIR="+x.BaseDir,
			"BORG_RELOCATED_REPO_ACCESS_IS_OK=no", "BORG_UNKNOWN_UNENCRYPTED_REPO_ACCESS_IS_OK=no",
			"BORG_HOSTNAME_IS_UNIQUE=yes", "BORG_DISPLAY_PASSPHRASE=no", "BORG_PASSPHRASE_FD=3")
	}
	if x.SSHKey != "" || x.SSH != "" {
		env = append(env, "BORG_RSH="+x.RSH())
	}
	if x.RemotePath != "" {
		env = append(env, "BORG_REMOTE_PATH="+x.RemotePath)
	}
	return env
}

type logLine struct {
	Level string `json:"levelname"`
	Msg   string `json:"message"`
	MsgID string `json:"msgid"`
}

// maxStderr bounds the stderr kept per run (a create with very many
// unreadable files logs one warning each); the tail is kept because the
// final ERROR line carries the msgid.
const maxStderr = 4 << 20

type tailBuffer struct{ b []byte }

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2*maxStderr {
		t.b = append([]byte(nil), t.b[len(t.b)-maxStderr:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) bytes() []byte {
	if len(t.b) > maxStderr {
		return t.b[len(t.b)-maxStderr:]
	}
	return t.b
}

// idleReader tracks whether its reader is blocked in Read and since when, so
// waitCopy can tell a slow consumer (blocked in Write) from a pipe that a
// leftover grandchild keeps open (blocked in Read, nothing arriving).
type idleReader struct {
	r       io.Reader
	reading atomic.Bool
	since   atomic.Int64 // unix nanos of the last Read start or end
}

func (i *idleReader) Read(p []byte) (int, error) {
	i.since.Store(time.Now().UnixNano())
	i.reading.Store(true)
	n, err := i.r.Read(p)
	i.reading.Store(false)
	i.since.Store(time.Now().UnixNano())
	return n, err
}

func (i *idleReader) idleFor() time.Duration {
	if !i.reading.Load() {
		return 0
	}
	return time.Since(time.Unix(0, i.since.Load()))
}

// waitCopy waits for the stdout copier after borg has exited. A slow consumer
// may take as long as it needs; the wait ends early when ctx is done, or when
// the copier has had nothing to read for idleLimit (a grandchild of borg still
// holds the pipe's write end). Closing outR unblocks a pending Read only.
func waitCopy(ctx context.Context, copied <-chan error, idle *idleReader, outR *os.File, idleLimit time.Duration) error {
	tick := time.NewTicker(max(idleLimit/10, time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case err := <-copied:
			return err
		case <-ctx.Done():
			outR.Close()
			return <-copied
		case <-tick.C:
			if idle.idleFor() >= idleLimit {
				outR.Close()
				<-copied
				return nil
			}
		}
	}
}

// run executes borg with args (args[0] is the subcommand; "--log-json" is
// expected among them). stdout goes to out (nil: discarded). It returns the
// warnings of an rc-1 run; rc >= 2 is an *Error, a cancelled ctx
// ErrInterrupted.
func (x *Exec) run(ctx context.Context, dir string, out io.Writer, args ...string) ([]string, error) {
	return x.runWith(ctx, dir, out, nil, args...)
}

// runWith is run that also hands every parsed log line of a successful run
// to *lines (prune --list reports its result only in the log, spike P12).
func (x *Exec) runWith(ctx context.Context, dir string, out io.Writer, lines *[]logLine, args ...string) ([]string, error) {
	pass, err := os.ReadFile(x.PassFile)
	if err != nil && x.PassFile != "" {
		return nil, &Error{Op: args[0], RC: 2, MsgID: "PasscommandFailure", Msg: "cannot read the passphrase file: " + err.Error()}
	}
	// borg accepts an empty passphrase from fd 3 without asking and would
	// create an unprotected repository, so this is a configuration error.
	if strings.TrimSpace(string(pass)) == "" {
		return nil, &Error{Op: args[0], RC: 2, MsgID: "PasscommandFailure", Msg: "the passphrase file is not set or empty"}
	}
	secret := strings.TrimRight(string(pass), "\r\n")
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer pr.Close()
	go func() { pw.WriteString(secret); pw.Close() }()

	// stdout goes through our own pipe, not exec's copy goroutine: WaitDelay
	// also bounds that copy, which would abort a slow consumer (a restore
	// streamed to a client) once borg has exited.
	var copied chan error
	var outR, outW *os.File
	idle := &idleReader{}
	switch f, ok := out.(*os.File); {
	case out == nil:
	case ok:
		outW = f
	default:
		if outR, outW, err = os.Pipe(); err != nil {
			return nil, err
		}
		defer outR.Close()
		copied = make(chan error, 1)
		idle.r = outR
		go func() {
			_, err := io.Copy(out, idle)
			copied <- err
		}()
	}

	cmd := exec.CommandContext(ctx, x.bin(), args...)
	cmd.Dir = dir
	cmd.Env = x.Env(false)
	cmd.ExtraFiles = []*os.File{pr}
	cmd.SysProcAttr = sysProcAttr()
	if outW != nil {
		cmd.Stdout = outW
	}
	var stderr tailBuffer
	cmd.Stderr = &stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = x.killDelay()
	// Pdeathsig (exec_linux.go) refers to the thread that forks borg; keep
	// this goroutine on one thread from Start to Wait so that thread cannot
	// exit under a running borg.
	runErr := func() error {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		return cmd.Run()
	}()
	var copyErr error
	if copied != nil {
		outW.Close() // our copy of the write end; gives the copier its EOF
		copyErr = waitCopy(ctx, copied, idle, outR, x.killDelay())
	}
	parsed := parseLog(stderr.bytes())
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%w (%s)", ErrInterrupted, args[0])
	}
	rc := 0
	var ee *exec.ExitError
	switch {
	case runErr == nil:
	case errors.As(runErr, &ee) && ee.ExitCode() < 0:
		// Killed by a signal (OOM killer, SIGKILL): its output may be partial.
		return nil, x.failed(&Error{Op: args[0], RC: 2, Msg: Clean("borg ended abnormally: "+ee.ProcessState.String(), secret),
			Output: output(parsed, secret)})
	case errors.As(runErr, &ee):
		rc = ee.ExitCode()
	default:
		return nil, x.failed(&Error{Op: args[0], RC: 2, Msg: Clean(runErr.Error(), secret), Output: output(parsed, secret)})
	}
	if copyErr != nil {
		return nil, fmt.Errorf("borg %s: writing its output: %w", args[0], copyErr)
	}
	var warnings []string
	for _, l := range parsed {
		if l.Level == "WARNING" {
			warnings = append(warnings, Clean(l.Msg, secret))
		}
	}
	if rc <= 1 {
		if lines != nil {
			*lines = parsed
		}
		return warnings, nil
	}
	e := &Error{Op: args[0], RC: rc, Output: output(parsed, secret)}
	e.MsgID, e.Msg = pickError(parsed)
	// A refused ssh key or a changed host key is not retryable (spec §5). ssh
	// reports it as a plain stderr line, borg only as a connection error.
	if !e.ConfigProblem() {
		for _, l := range parsed {
			if l.Level == "" && (strings.Contains(l.Msg, "Permission denied (publickey") || strings.Contains(l.Msg, "Host key verification failed")) {
				e.MsgID, e.Msg = "SSHAuth", l.Msg
				break
			}
		}
	}
	e.Msg = Summary(redact(e.Msg, secret))
	return nil, x.failed(e)
}

// failed logs a failed borg run once, with borg's whole output: the error
// itself carries only the one-line summary (G11), for every operation.
func (x *Exec) failed(e *Error) *Error {
	if x.Log != nil {
		x.Log.Error("borg failed", "op", e.Op, "rc", e.RC, "msgid", e.MsgID, "err", e.Msg, "borg_output", e.Output)
	}
	return e
}

func isError(l logLine) bool { return l.Level == "ERROR" || l.Level == "CRITICAL" }

// pickError finds borg's error in the log of a failed run. borg logs it with
// a msgid; after it may come a traceback without msgid (with borg's system
// info), which names the cause only when the message is just "Local
// Exception" or "Remote Exception …". Without any msgid the last error line
// counts, then the last line of any kind.
func pickError(parsed []logLine) (msgID, msg string) {
	last := -1
	for i := len(parsed) - 1; i >= 0; i-- {
		l := parsed[i]
		if !isError(l) {
			continue
		}
		if last < 0 {
			last = i
		}
		if l.MsgID == "" {
			continue
		}
		msg = l.Msg
		if msg == "Local Exception" || strings.HasPrefix(msg, "Remote Exception") {
			for _, t := range parsed[i+1:] {
				if isError(t) && strings.Contains(t.Msg, tracebackHead) {
					msg = t.Msg
				}
			}
		}
		return l.MsgID, msg
	}
	switch {
	case last >= 0:
		return "", parsed[last].Msg
	case len(parsed) > 0:
		return "", parsed[len(parsed)-1].Msg
	}
	return "", ""
}

// maxOutput caps Error.Output; the tail is kept, as it holds the error.
const maxOutput = 64 << 10

// output is borg's log of a run as text, one entry per line with its level.
func output(parsed []logLine, secret string) string {
	var b strings.Builder
	for _, l := range parsed {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		if l.Level != "" {
			b.WriteString(l.Level + ": ")
		}
		b.WriteString(strings.TrimRight(l.Msg, "\n"))
	}
	s := redact(b.String(), secret)
	if len(s) > maxOutput {
		s = s[len(s)-maxOutput:]
		// start at a whole rune (and line, if there is one)
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		} else {
			s = strings.ToValidUTF8(s, "")
		}
	}
	return s
}

// parseLog reads --log-json lines; anything else (ssh's "Remote: …") becomes
// a message without level. Lines have no length limit.
func parseLog(b []byte) []logLine {
	var out []logLine
	for _, raw := range bytes.Split(b, []byte("\n")) {
		s := strings.TrimSpace(string(raw))
		if s == "" {
			continue
		}
		var l logLine
		if strings.HasPrefix(s, "{") && json.Unmarshal([]byte(s), &l) == nil && l.Msg != "" {
			out = append(out, l)
			continue
		}
		out = append(out, logLine{Msg: s})
	}
	return out
}

func parseTime(s string) time.Time {
	t, err := time.ParseInLocation(timeLayout, s, time.UTC)
	if err != nil {
		t, _ = time.ParseInLocation("2006-01-02T15:04:05", s, time.UTC)
	}
	return t
}

func (x *Exec) Init(ctx context.Context, repo string) error {
	_, err := x.run(ctx, "", nil, "init", "--log-json", "--encryption=repokey-blake2", "--make-parent-dirs", repo)
	return err
}

func (x *Exec) Create(ctx context.Context, repo, archive, dir string) (CreateResult, error) {
	args := []string{"create", "--json", "--log-json"}
	for _, e := range Excludes {
		args = append(args, "--exclude", e)
	}
	args = append(args, repo+"::"+archive, ".")
	var out bytes.Buffer
	warnings, err := x.run(ctx, dir, &out, args...)
	if err != nil {
		return CreateResult{}, err
	}
	var v struct {
		Archive struct {
			Stats struct {
				NFiles       int   `json:"nfiles"`
				OriginalSize int64 `json:"original_size"`
				DedupSize    int64 `json:"deduplicated_size"`
			} `json:"stats"`
		} `json:"archive"`
	}
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		return CreateResult{}, &Error{Op: "create", RC: 2, Msg: "unexpected output: " + err.Error()}
	}
	s := v.Archive.Stats
	return CreateResult{Files: s.NFiles, OriginalBytes: s.OriginalSize, DedupBytes: s.DedupSize, Warnings: warnings}, nil
}

var pruneLine = regexp.MustCompile(`^Pruning archive(?: \(\d+/\d+\))?:\s+(\S+)`)

func (x *Exec) Prune(ctx context.Context, repo string, r Retention) (PruneResult, error) {
	var lines []logLine
	args := append([]string{"prune", "--list", "--log-json"}, r.args()...)
	if _, err := x.runWith(ctx, "", nil, &lines, append(args, repo)...); err != nil {
		return PruneResult{}, err
	}
	var res PruneResult
	for _, l := range lines {
		if m := pruneLine.FindStringSubmatch(l.Msg); m != nil {
			res.Pruned = append(res.Pruned, m[1])
		}
	}
	return res, nil
}

func (x *Exec) Compact(ctx context.Context, repo string) error {
	_, err := x.run(ctx, "", nil, "compact", "--log-json", repo)
	return err
}

func (x *Exec) Archives(ctx context.Context, repo string) ([]Archive, error) {
	var out bytes.Buffer
	if _, err := x.run(ctx, "", &out, "list", "--json", "--log-json", repo); err != nil {
		return nil, err
	}
	var v struct {
		Archives []struct {
			Name string `json:"name"`
			Time string `json:"time"`
		} `json:"archives"`
	}
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		return nil, &Error{Op: "list", RC: 2, Msg: "unexpected output: " + err.Error()}
	}
	as := make([]Archive, 0, len(v.Archives))
	for _, a := range v.Archives {
		if !IsCheckpoint(a.Name) {
			as = append(as, Archive{Name: a.Name, Time: parseTime(a.Time)})
		}
	}
	return as, nil
}

func (x *Exec) Items(ctx context.Context, repo, archive string) ([]Item, error) {
	var out bytes.Buffer
	if _, err := x.run(ctx, "", &out, "list", "--json-lines", "--log-json", repo+"::"+archive); err != nil {
		return nil, err
	}
	var items []Item
	sc := bufio.NewScanner(&out)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		var v struct {
			Type, Path, Linktarget, Mtime string
			Size                          int64
		}
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			return nil, &Error{Op: "list", RC: 2, Msg: "unexpected output: " + err.Error()}
		}
		if v.Path == "." || v.Path == "" {
			continue
		}
		items = append(items, Item{Path: v.Path, Type: v.Type, Size: v.Size, Mtime: parseTime(v.Mtime), Target: v.Linktarget})
	}
	return items, sc.Err()
}

func (x *Exec) ExportTar(ctx context.Context, repo, archive string, paths []string, w io.Writer) error {
	// "--" ends borg's options: paths come from clients (remote-serve), and
	// one starting with "-" must stay a path. Each goes as a path prefix
	// (pp:), so a name like "sh:x" or "re:.*" is never taken for a pattern.
	args := []string{"export-tar", "--log-json", repo + "::" + archive, "-", "--"}
	for _, p := range paths {
		args = append(args, "pp:"+p)
	}
	_, err := x.run(ctx, "", w, args...)
	return err
}

func (x *Exec) RepoInfo(ctx context.Context, repo string) (RepoInfo, error) {
	var out bytes.Buffer
	if _, err := x.run(ctx, "", &out, "info", "--json", "--log-json", repo); err != nil {
		return RepoInfo{}, err
	}
	var v struct {
		Cache struct {
			Stats struct {
				UniqueCSize int64 `json:"unique_csize"`
			} `json:"stats"`
		} `json:"cache"`
	}
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		return RepoInfo{}, &Error{Op: "info", RC: 2, Msg: "unexpected output: " + err.Error()}
	}
	return RepoInfo{DedupBytes: v.Cache.Stats.UniqueCSize}, nil
}

func (x *Exec) BreakLock(ctx context.Context, repo string) error {
	_, err := x.run(ctx, "", nil, "break-lock", "--log-json", repo)
	return err
}

func (x *Exec) KeyExportPaper(ctx context.Context, repo string) (string, error) {
	var out bytes.Buffer
	if _, err := x.run(ctx, "", &out, "key", "export", "--paper", "--log-json", repo); err != nil {
		return "", err
	}
	return out.String(), nil
}

// Probe checks that the target is reachable: for ssh:// it runs `ls` on the
// Storage Box (its restricted shell supports it) with the backup key; for a
// local target it creates the directory and checks it is writable.
func (x *Exec) Probe(ctx context.Context, target string) error {
	t, err := ParseTarget(target)
	if err != nil {
		return err
	}
	if !t.SSH() {
		if err := os.MkdirAll(t.Local, 0o700); err != nil {
			return err
		}
		f, err := os.CreateTemp(t.Local, ".probe-*")
		if err != nil {
			return err
		}
		f.Close()
		return os.Remove(f.Name())
	}
	if x.SSHKey == "" {
		return errors.New("no ssh key configured for the ssh:// target")
	}
	args := []string{"-i", x.SSHKey, "-p", fmt.Sprint(t.Port), "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes",
		"-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=20", t.User + "@" + t.Host, "ls"}
	cmd := exec.CommandContext(ctx, x.ssh(), args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("cannot reach %s@%s:%d with %s: %s", t.User, t.Host, t.Port, x.SSHKey, Clean(stderr.String(), ""))
	}
	return nil
}
