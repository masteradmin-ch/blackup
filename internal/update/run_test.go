package update

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// fake is a version of the program in testdata/fake.
type fake struct {
	Version string
	Mode    string // "", exit, silent (never answers), stubborn (answers, ignores SIGTERM), hanging (never answers, ignores SIGTERM), slow (starting for 1.5 s), lying (another version), badconfig (writes a config and exits)
}

var fakeProgram = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "bkf")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "fake")
	if msg, err := exec.Command("go", "build", "-ldflags=-s -w", "-o", out, "./testdata/fake").CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, msg)
	}
	return os.ReadFile(out)
})

func (f fake) bytes(t *testing.T) []byte {
	t.Helper()
	b, err := fakeProgram()
	if err != nil {
		t.Fatal(err)
	}
	j, _ := json.Marshal(f)
	return slices.Concat(b, []byte("\nblackup-fake:"), j)
}

// bed is an installation with a daemon that may run, and a release server.
type bed struct {
	t     *testing.T
	home  string
	o     Options
	steps []string
	texts []string
}

func newBed(t *testing.T, old, next fake) *bed {
	t.Helper()
	home, err := os.MkdirTemp("", "bku") // short: it has a socket
	if err != nil {
		t.Fatal(err)
	}
	b := &bed{t: t, home: home}
	t.Cleanup(func() {
		for _, pid := range b.pids() {
			syscall.Kill(pid, syscall.SIGKILL)
		}
		os.RemoveAll(home)
	})
	put(t, filepath.Join(home, "bin/blackup"), string(old.bytes(t)), 0o755)
	put(t, filepath.Join(home, "config.json"), "old format", 0o640)

	rel := map[string][]byte{fileBin: next.bytes(t), fileUnit: []byte("ExecStart=@BINDIR@/blackup daemon\n")}
	sums := ""
	for n, c := range rel {
		sums += fmt.Sprintf("%x  %s\n", sha256.Sum256(c), n)
	}
	rel[fileSums] = []byte(sums)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			fmt.Fprintf(w, `{"tag_name":%q}`, next.Version)
			return
		}
		c, ok := rel[strings.TrimPrefix(r.URL.Path, "/"+next.Version+"/")]
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Write(c)
	}))
	t.Cleanup(srv.Close)

	b.o = bedOptions(home, srv.URL)
	b.o.Current = old.Version
	return b
}

func bedOptions(home, url string) Options {
	sock := filepath.Join(home, "s")
	ask := func() (string, error) {
		c, err := net.Dial("unix", sock)
		if err != nil {
			return "", err
		}
		defer c.Close()
		out, err := io.ReadAll(c)
		return strings.TrimSpace(string(out)), err
	}
	return Options{
		Getenv: fuse, ConfigFile: filepath.Join(home, "config.json"),
		Source: Source{APIURL: url + "/latest", BaseURL: url, HTTP: http.DefaultClient},
		Target: Target{BinDir: filepath.Join(home, "bin"), DataDir: filepath.Join(home, "share"), UnitDir: filepath.Join(home, "units"), StateDir: filepath.Join(home, "state")},
		Socket: func() string {
			if _, err := ask(); err != nil {
				return ""
			}
			return sock
		},
		Status: func(context.Context) (string, error) {
			s, err := ask()
			if s == "starting" {
				return "", errStarting
			}
			return s, err
		},
		Starting:    func(err error) bool { return err == errStarting },
		stopTimeout: 5 * time.Second, startTimeout: 5 * time.Second, exitGrace: 200 * time.Millisecond, poll: 20 * time.Millisecond,
	}
}

var errStarting = errors.New("starting")

// pids are the processes started below home.
func (b *bed) pids() (out []int) {
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || gone(pid, born(pid)) {
			continue
		}
		if exe, err := os.Readlink(procPath(pid, "exe")); err == nil && strings.HasPrefix(exe, b.home+"/") {
			out = append(out, pid)
		}
	}
	return out
}

func (b *bed) startOld(path string) {
	b.t.Helper()
	cmd := exec.Command(path, "daemon")
	cmd.Env = []string{"FAKE_HOME=" + b.home, "FAKE_EXTRA=kept"}
	cmd.Dir = b.home
	if err := cmd.Start(); err != nil {
		b.t.Fatal(err)
	}
	go cmd.Wait()
	for range 200 {
		if b.o.Socket() != "" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	b.t.Fatal("the old daemon did not start")
}

func (b *bed) run(ctx context.Context) (Result, error) {
	return Run(ctx, b.o, func(s Step) { b.steps = append(b.steps, s.Step); b.texts = append(b.texts, s.Text) })
}

func (b *bed) files() map[string]string {
	out := tree(b.t, b.home)
	for k, v := range out {
		if k == "state/update.lock" || k == "state/daemon.log" || k == "state/daemon.lock" || strings.HasPrefix(k, "state/update/config-replaced-") {
			delete(out, k)
		} else if len(v) > 1000 {
			out[k] = v[:11] + v[len(v)-60:]
		}
	}
	return out
}

func (b *bed) answers(want string) {
	b.t.Helper()
	if v, err := b.o.Status(context.Background()); err != nil || v != want {
		b.t.Fatalf("daemon says %q %v, want %s", v, err, want)
	}
	if n := len(b.pids()); n != 1 {
		b.t.Fatalf("%d daemons run", n)
	}
}

var (
	v1 = fake{Version: "v1.0.0"}
	v2 = fake{Version: "v2.0.0"}
)

func TestRunUpdatesAndRestarts(t *testing.T) {
	b := newBed(t, v1, v2)
	b.startOld(b.o.Target.Bin())
	res, err := b.run(context.Background())
	if err != nil || res != (Result{From: "v1.0.0", To: "v2.0.0", Daemon: DaemonRestarted}) {
		t.Fatalf("%+v %v", res, err)
	}
	b.answers("v2.0.0")
	if want := []string{"check", "download", "verify", "install", "restart", "wait"}; !slices.Equal(b.steps, want) {
		t.Errorf("steps %v", b.steps)
	}
	pid := b.pids()[0]
	env, _ := os.ReadFile(procPath(pid, "environ"))
	cwd, _ := os.Readlink(procPath(pid, "cwd"))
	if sid := field(pid, 6); sid != strconv.Itoa(pid) {
		t.Errorf("the daemon is in session %s", sid)
	}
	if string(env) != "FAKE_HOME="+b.home+"\x00FAKE_EXTRA=kept\x00" || cwd != b.home {
		t.Errorf("env %q cwd %s", env, cwd)
	}
	if log, _ := os.ReadFile(b.o.logFile()); string(log) != "starting v2.0.0\n" {
		t.Errorf("log %q", log)
	}
	if got := b.files(); len(got) != 2 || got["config.json"] != "-rw-r----- old format" {
		t.Errorf("%v", got)
	}
}

func TestRunRollsBack(t *testing.T) {
	for mode, why := range map[string]string{"exit": "ended right after the start", "silent": "no answer from v2.0.0", "badconfig": "ended right after the start", "hanging": "no answer from v2.0.0"} {
		t.Run(mode, func(t *testing.T) {
			b := newBed(t, v1, fake{Version: "v2.0.0", Mode: mode})
			if mode == "silent" || mode == "hanging" {
				b.o.startTimeout, b.o.stopTimeout = time.Second, time.Second
			}
			before := b.files()
			b.startOld(b.o.Target.Bin())
			res, err := b.run(context.Background())
			if err == nil || !strings.Contains(err.Error(), why) || !strings.Contains(err.Error(), "v1.0.0 is back and running. Log: "+b.o.logFile()) || res.Daemon != DaemonRolledBack {
				t.Fatalf("%+v %v", res, err)
			}
			sameTree(t, b.files(), before)
			b.answers("v1.0.0")
			if b.steps[len(b.steps)-1] != "rollback" {
				t.Errorf("steps %v", b.steps)
			}
		})
	}
}

func TestRunRollbackRemovesNewConfig(t *testing.T) {
	b := newBed(t, v1, fake{Version: "v2.0.0", Mode: "badconfig"})
	os.Remove(b.o.ConfigFile)
	b.startOld(b.o.Target.Bin())
	if _, err := b.run(context.Background()); err == nil {
		t.Fatal("no error")
	}
	b.answers("v1.0.0")
	if _, err := os.Stat(b.o.ConfigFile); err == nil {
		t.Fatal("the new version's config is still there")
	}
}

func TestRunOldDaemonDoesNotEnd(t *testing.T) {
	b := newBed(t, fake{Version: "v1.0.0", Mode: "stubborn"}, v2)
	b.o.stopTimeout = 300 * time.Millisecond
	before := b.files()
	b.startOld(b.o.Target.Bin())
	res, err := b.run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "did not end") || !strings.Contains(err.Error(), "still ending. Start the daemon with") || res.Daemon != DaemonNotRunning {
		t.Fatalf("%+v %v", res, err)
	}
	after := b.files()
	if _, ok := after["state/update/start-daemon"]; !ok {
		t.Error("the next update does not know that a daemon must run")
	}
	delete(after, "state/update/start-daemon")
	sameTree(t, after, before)
	b.answers("v1.0.0")
}

func TestRunNothingAnswersAfterRollback(t *testing.T) {
	b := newBed(t, v1, fake{Version: "v2.0.0", Mode: "exit"})
	b.o.startTimeout = 500 * time.Millisecond
	b.startOld(b.o.Target.Bin())
	ask := b.o.Status
	b.o.Status = func(ctx context.Context) (string, error) {
		if slices.Contains(b.steps, "rollback") {
			return "", errors.New("silence")
		}
		return ask(ctx)
	}
	res, err := b.run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Start the daemon with: "+b.o.Target.Bin()+" daemon") || res.Daemon != DaemonNotRunning {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestRunWithoutDaemon(t *testing.T) {
	b := newBed(t, v1, v2)
	res, err := b.run(context.Background())
	if err != nil || res.Daemon != DaemonNotRunning || len(b.pids()) != 0 || slices.Contains(b.steps, "restart") {
		t.Fatalf("%+v %v %v", res, err, b.steps)
	}
	if !strings.Contains(b.files()["bin/blackup"], "v2.0.0") {
		t.Error("not installed")
	}
}

func TestRunRefusesBeforeAnyChange(t *testing.T) {
	for name, tc := range map[string]struct {
		next  fake
		setup func(b *bed)
		want  string
	}{
		"same version": {v1, func(*bed) {}, ErrUpToDate.Error()},
		"older":        {fake{Version: "v0.9.0"}, func(*bed) {}, "older"},
		"daemon from another path": {v2, func(b *bed) {
			other := filepath.Join(b.home, "src/blackup")
			put(b.t, other, string(v1.bytes(b.t)), 0o755)
			b.startOld(other)
		}, "the running daemon is"},
		"hanging daemon": {v2, func(b *bed) {
			f, err := os.OpenFile(filepath.Join(b.home, "state/daemon.lock"), os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				b.t.Fatal(err)
			}
			b.t.Cleanup(func() { f.Close() })
			if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
				b.t.Fatal(err)
			}
		}, "does not answer"},
		"declined":        {v2, func(b *bed) { b.o.Confirm = func(from, to string) bool { return false } }, ErrDeclined.Error()},
		"already running": {v2, func(b *bed) { r, _ := Lock(b.o.Target.StateDir); b.t.Cleanup(r) }, ErrRunning.Error()},
		"wrong program":   {fake{Version: "v2.0.0", Mode: "lying"}, func(*bed) {}, `says it is "v9.9.9"`},
		"no release":      {v2, func(b *bed) { b.o.Source.APIURL += "/x" }, "404"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBed(t, v1, tc.next)
			if err := os.MkdirAll(b.o.Target.StateDir, 0o700); err != nil {
				t.Fatal(err)
			}
			tc.setup(b)
			before := b.files()
			running := b.pids()
			if _, err := b.run(context.Background()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v", err)
			}
			sameTree(t, b.files(), before)
			if !slices.Equal(b.pids(), running) {
				t.Error("the daemon was touched")
			}
		})
	}
}

func TestTryRun(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "blackup")
	put(t, bin, string(v1.bytes(t)), 0o755)
	if err := tryRun(context.Background(), bin, "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := tryRun(context.Background(), bin, "v2.0.0"); err == nil || !strings.Contains(err.Error(), "not v2.0.0") {
		t.Fatal(err)
	}
	bin = filepath.Join(t.TempDir(), "blackup") // a program that just ran may still be busy
	put(t, bin, "\x7fELF not for this machine", 0o755)
	if err := tryRun(context.Background(), bin, "v1.0.0"); err == nil || !strings.Contains(err.Error(), "does not run here") {
		t.Fatal(err)
	}
}

// Cancelled during the download nothing has changed; after the first rename
// the update goes on to its end.
func TestRunCancelled(t *testing.T) {
	for _, tc := range []struct{ at, version string }{{"download", "v1.0.0"}, {"verify", "v1.0.0"}, {"install", "v2.0.0"}, {"restart", "v2.0.0"}, {"wait", "v2.0.0"}} {
		t.Run(tc.at, func(t *testing.T) {
			b := newBed(t, v1, v2)
			before := b.files()
			b.startOld(b.o.Target.Bin())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			_, err := Run(ctx, b.o, func(s Step) {
				if s.Step == tc.at {
					cancel()
				}
			})
			b.answers(tc.version)
			if tc.version == "v1.0.0" {
				if err == nil {
					t.Error("no error")
				}
				sameTree(t, b.files(), before)
			} else if err != nil {
				t.Error(err)
			}
		})
	}
}

// fakeUnit puts a systemctl into PATH that runs the daemon as "the unit".
func (b *bed) fakeUnit() (log string) {
	b.t.Helper()
	log = b.fakeUnitIn()
	b.t.Setenv("PATH", filepath.Dir(b.o.systemctlBin)+":"+os.Getenv("PATH"))
	return log
}

// fakeUnitIn does without a changed PATH, for parallel tests.
func (b *bed) fakeUnitIn() (log string) {
	b.t.Helper()
	dir, log := filepath.Join(b.home, "tools"), filepath.Join(b.home, "state/ctl.log")
	put(b.t, filepath.Join(dir, "systemctl"), `#!/bin/sh
cd "$(dirname "$0")/.." || exit 1
shift
echo "$*" >>state/ctl.log
cut -d" " -f6 /proc/$$/stat >state/sid
pid=$(cat state/pid 2>/dev/null)
case $1 in
show) if [ -n "$pid" ]; then echo "MainPID=$pid"; echo "ActiveState=active"; else echo "MainPID=0"; echo "ActiveState=${FAKE_STATE:-inactive}"; fi ;;
stop | restart) if [ -n "$pid" ]; then kill "$pid"; while readlink "/proc/$pid/exe" >/dev/null; do sleep 0.02; done; fi; rm -f state/pid ;;
esac
case $1 in
start | restart) FAKE_HOME=$PWD FAKE_EXTRA=unit setsid bin/blackup daemon >/dev/null 2>&1 & echo $! >state/pid ;;
esac
exit 0
`, 0o755)
	put(b.t, filepath.Join(b.o.Target.UnitDir, unitName), "old unit", 0o644)
	put(b.t, log, "", 0o600)
	b.o.systemctlBin = filepath.Join(dir, "systemctl")
	b.o.Systemd = true
	return log
}

func (b *bed) ctl(args ...string) {
	b.t.Helper()
	if out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput(); err != nil {
		b.t.Fatalf("%v %s", err, out)
	}
}

func TestRunWithTheUnit(t *testing.T) {
	for _, tc := range []struct {
		next    fake
		version string
		unit    string
	}{{v2, "v2.0.0", "ExecStart=$HOME/bin/blackup daemon\n"}, {fake{Version: "v2.0.0", Mode: "badconfig"}, "v1.0.0", "old unit"}} {
		t.Run(tc.next.Mode, func(t *testing.T) {
			b := newBed(t, v1, tc.next)
			b.o.startTimeout = 2 * time.Second
			log := b.fakeUnit()
			b.ctl("start", unitName)
			for range 200 {
				if b.o.Socket() != "" {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			put(t, log, "", 0o600)
			_, err := b.run(context.Background())
			if (err == nil) != (tc.version == "v2.0.0") {
				t.Fatal(err)
			}
			if err != nil && !strings.Contains(err.Error(), "journalctl --user -u blackup") {
				t.Error(err)
			}
			b.answers(tc.version)
			if got := b.files(); got["units/"+unitName] != "-rw-r--r-- "+tc.unit || got["config.json"] != "-rw-r----- old format" {
				t.Errorf("%v", got)
			}
			calls, _ := os.ReadFile(log)
			show := "show blackup.service -p MainPID -p ActiveState\n"
			want := show + show + "daemon-reload\nreset-failed blackup.service\nrestart blackup.service\n"
			if tc.version == "v1.0.0" {
				want += "stop blackup.service\ndaemon-reload\nreset-failed blackup.service\nstart --no-block blackup.service\n"
			}
			if sid, _ := os.ReadFile(filepath.Join(b.home, "state/sid")); strings.TrimSpace(string(sid)) == field(os.Getpid(), 6) {
				t.Error("Ctrl-C would end systemctl")
			}
			if string(calls) != want {
				t.Errorf("systemctl calls:\n%s", calls)
			}
		})
	}
}

func TestFindDaemonUnitStates(t *testing.T) {
	b := newBed(t, v1, v2)
	b.fakeUnit()
	find := func() (runner, error) { b.t.Helper(); b.o.defaults(); return b.o.findDaemon(context.Background()) }
	if r, err := find(); err != nil || r.running() {
		t.Fatalf("stopped unit: %+v %v", r, err)
	}
	t.Setenv("FAKE_STATE", "activating") // it fails again and again
	if r, err := find(); err != nil || !r.unit {
		t.Fatalf("failing unit: %+v %v", r, err)
	}
	t.Setenv("FAKE_STATE", "")
	t.Setenv("FAKE_STATE", "")
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(b.home, "state/pid"), strconv.Itoa(ended.Process.Pid), 0o600)
	if r, err := find(); err != nil || !r.unit {
		t.Fatalf("a daemon that has just ended: %+v %v", r, err)
	}
	os.Remove(filepath.Join(b.home, "state/pid"))
	// started by hand although there is a unit: the unit stays out of it
	b.startOld(b.o.Target.Bin())
	if r, err := find(); err != nil || r.unit || r.pid == 0 {
		t.Fatalf("by hand: %+v %v", r, err)
	}
	put(t, filepath.Join(b.home, "state/pid"), strconv.Itoa(b.pids()[0]), 0o600)
	unit := filepath.Join(b.o.Target.UnitDir, unitName)
	os.Remove(unit)
	if err := os.Symlink("/dev/null", unit); err != nil {
		t.Fatal(err)
	}
	if _, err := find(); err == nil || !strings.Contains(err.Error(), "masked") {
		t.Fatalf("masked but running: %v", err)
	}
	b.o.Systemd = false // a test instance never looks at the unit
	if r, err := find(); err != nil || r.unit {
		t.Fatalf("%+v %v", r, err)
	}
}

// field is a field of /proc/<pid>/stat, numbered as in proc(5).
func field(pid, n int) string {
	b, _ := os.ReadFile(procPath(pid, "stat"))
	f := strings.Fields(string(b[strings.LastIndex(string(b), ")")+1:]))
	return f[n-3]
}

// It answers that it is waiting for its Syncthing: that takes up to 90 s.
func TestRunSlowStart(t *testing.T) {
	b := newBed(t, v1, fake{Version: "v2.0.0", Mode: "slow"})
	b.o.startTimeout = time.Second
	b.startOld(b.o.Target.Bin())
	if res, err := b.run(context.Background()); err != nil || res.Daemon != DaemonRestarted {
		t.Fatalf("%+v %v", res, err)
	}
	b.answers("v2.0.0")
}

func TestRunDaemonStartedMeanwhile(t *testing.T) {
	b := newBed(t, v1, v2)
	b.o.Confirm = func(string, string) bool { b.startOld(b.o.Target.Bin()); return true }
	if res, err := b.run(context.Background()); err != nil || res.Daemon != DaemonRestarted {
		t.Fatalf("%+v %v", res, err)
	}
	b.answers("v2.0.0")
}

func TestStopPIDOnlyEndsTheProcessItMeans(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	o := Options{stopTimeout: 5 * time.Second}
	pid := cmd.Process.Pid
	if err := o.stopPID(pid, "1", true); err != nil || gone(pid, born(pid)) {
		t.Fatalf("another process was ended: %v", err)
	}
	if err := o.stopPID(pid, born(pid), false); err != nil {
		t.Fatal(err)
	}
}

func TestServiceWithoutReachableSystemd(t *testing.T) {
	if !cgroupOfUnit("0::/user.slice/user-1000.slice/user@1000.service/app.slice/blackup.service\n") ||
		cgroupOfUnit("0::/user.slice/blackup.service.d/x\n") || cgroupOfUnit("") {
		t.Error("cgroupOfUnit")
	}
	b := newBed(t, v1, v2)
	b.fakeUnit()
	put(t, filepath.Join(b.home, "tools/systemctl"), "#!/bin/sh\necho no bus >&2\nexit 1\n", 0o755)
	b.startOld(b.o.Target.Bin())
	b.o.inUnit = func(int) bool { return true }
	before := b.files()
	if _, err := b.run(context.Background()); err == nil || !strings.Contains(err.Error(), "normal login session") || !strings.Contains(err.Error(), "no bus") {
		t.Fatal(err)
	}
	sameTree(t, b.files(), before)
	b.answers("v1.0.0")
	b.o.inUnit = nil // no systemd here at all: a daemon started by hand
	if res, err := b.run(context.Background()); err != nil || res.Daemon != DaemonRestarted {
		t.Fatalf("%+v %v", res, err)
	}
}

// cutOff leaves what an update killed before the rename number at leaves.
func (b *bed) cutOff(next fake, at int, running bool, m mark) {
	b.t.Helper()
	if running {
		if err := b.o.owe(runner{unit: b.o.Systemd}); err != nil {
			b.t.Fatal(err)
		}
	}
	dir := b.t.TempDir()
	put(b.t, filepath.Join(dir, fileBin), string(next.bytes(b.t)), 0o600)
	put(b.t, filepath.Join(dir, fileUnit), "ExecStart=@BINDIR@/blackup daemon\n", 0o600)
	b.o.Target.Unit = true
	put(b.t, filepath.Join(b.o.Target.UnitDir, unitName), "old unit", 0o644)
	s, err := Prepare(b.o.Target, dir, fuse)
	if err != nil {
		b.t.Fatal(err)
	}
	config, err := remember(b.o.ConfigFile)
	if err != nil {
		b.t.Fatal(err)
	}
	if err := s.writeMark(mark{From: b.o.Current, To: next.Version, Started: m.Started, Pid: m.Pid, Born: m.Born, Config: config}); err != nil {
		b.t.Fatal(err)
	}
	s.beforeRename = func(i int) error {
		if i == at {
			return errors.New("killed")
		}
		return nil
	}
	s.Commit()
}

func TestRunFinishesAnUpdateThatWasCutOff(t *testing.T) {
	t.Setenv("FAKE_EXTRA", "mine")
	for name, tc := range map[string]struct {
		next         fake
		at           int
		running, old bool   // a daemon was running; it still does
		answers      string // "": nothing runs afterwards
	}{
		"before the restart":       {v2, 2, true, true, "v2.0.0"},
		"while nothing ran":        {v2, 2, true, false, "v2.0.0"},
		"daemon was stopped":       {v2, 2, false, false, ""},
		"new version does not run": {fake{Version: "v2.0.0", Mode: "badconfig"}, 2, true, false, "v1.0.0"},
		"between two files":        {v2, 1, true, false, "v2.0.0"},
		"two files, daemon runs":   {v2, 1, true, true, "v2.0.0"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBed(t, v1, tc.next)
			t.Setenv("FAKE_HOME", b.home)
			if tc.old {
				b.startOld(b.o.Target.Bin())
			}
			b.cutOff(tc.next, tc.at, tc.running, mark{})
			if tc.at == 2 { // the program is already the new one
				b.o.Current = "v2.0.0"
			}
			_, err := b.run(context.Background())
			if (err != nil) != (tc.answers == "v1.0.0") {
				t.Fatal(err)
			}
			if tc.answers == "" {
				if n := b.pids(); len(n) != 0 {
					t.Error("a stopped daemon was started")
				}
			} else {
				b.answers(tc.answers)
			}
			got := b.files()
			if unit := got["units/"+unitName]; len(got) != 3 || (unit == "-rw-r--r-- old unit") != (tc.answers == "v1.0.0") || got["config.json"] != "-rw-r----- old format" {
				t.Errorf("%v", got)
			}
		})
	}
}

func TestRunLeavesALaterInstallationAlone(t *testing.T) {
	v3 := fake{Version: "v3.0.0"}
	b := newBed(t, v1, v3)
	b.o.env = []string{"FAKE_HOME=" + b.home}
	b.cutOff(v2, 2, true, mark{})
	b.o.Current = "v3.0.0" // installed by hand since
	put(t, b.o.Target.Bin(), string(v3.bytes(t)), 0o755)
	if _, err := b.run(context.Background()); !errors.Is(err, ErrUpToDate) {
		t.Fatal(err)
	}
	b.answers("v3.0.0") // only the daemon was still missing
}

// Files have been replaced already, so Ctrl-C must not stop the rest.
func TestRunCancelledWhileFinishing(t *testing.T) {
	for _, unit := range []bool{false, true} {
		for _, tc := range []struct {
			at   int
			step string
			want string
		}{{2, "install", "v2.0.0"}, {2, "restart", "v2.0.0"}, {2, "wait", "v2.0.0"}, {1, "rollback", "v1.0.0"}} {
			t.Run(fmt.Sprint(unit, tc.step), func(t *testing.T) {
				t.Parallel()
				b := newBed(t, v1, v2)
				if unit {
					b.fakeUnitIn()
				}
				b.o.env = []string{"FAKE_HOME=" + b.home}
				b.cutOff(v2, tc.at, true, mark{})
				if tc.at == 2 {
					b.o.Current = "v2.0.0"
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				Run(ctx, b.o, func(s Step) {
					if s.Step == tc.step {
						cancel()
					}
				})
				b.answers(tc.want)
				if got := b.files()["bin/blackup"]; !strings.Contains(got, tc.want) {
					t.Errorf("installed: %s", got)
				}
			})
		}
	}
}

func TestRunEndsAHungNewVersionOfACutOffUpdate(t *testing.T) {
	b := newBed(t, v1, fake{Version: "v2.0.0", Mode: "hanging"})
	b.o.startTimeout, b.o.stopTimeout = time.Second, 300*time.Millisecond
	b.o.env = []string{"FAKE_HOME=" + b.home}
	b.cutOff(fake{Version: "v2.0.0", Mode: "hanging"}, 2, true, mark{})
	cmd := exec.Command(b.o.Target.Bin(), "daemon")
	cmd.Env = b.o.env
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go cmd.Wait()
	time.Sleep(200 * time.Millisecond) // it has the lock
	s, err := readMark(b.o.Target)
	if err != nil {
		t.Fatal(err)
	}
	m := s.mark
	m.Started, m.Pid, m.Born = true, cmd.Process.Pid, born(cmd.Process.Pid)
	if err := s.writeMark(m); err != nil {
		t.Fatal(err)
	}
	b.o.Current = "v2.0.0"
	if res, err := b.run(context.Background()); err == nil || res.Daemon != DaemonRolledBack {
		t.Fatalf("%+v %v", res, err)
	}
	b.answers("v1.0.0")
}

// The new version never ran, so the config is the user's own.
func TestRunKeepsSettingsMadeAfterACutOffUpdate(t *testing.T) {
	for _, tc := range []struct {
		at   int
		next fake
		want string
	}{{1, v2, "v2.0.0"}, {2, v2, "v2.0.0"}, {2, fake{Version: "v2.0.0", Mode: "badconfig"}, "v1.0.0"}} {
		at := tc.at
		b := newBed(t, v1, tc.next)
		b.startOld(b.o.Target.Bin())
		b.cutOff(tc.next, at, true, mark{})
		if at == 2 {
			b.o.Current = "v2.0.0"
		}
		put(t, b.o.ConfigFile, "changed since", 0o640)
		if _, err := b.run(context.Background()); (err == nil) != (tc.want == "v2.0.0") {
			t.Fatal(err)
		}
		b.answers(tc.want)
		if got := b.files()["config.json"]; got != "-rw-r----- changed since" {
			t.Error(got)
		}
	}
}

func TestRunGoesOnToANewerReleaseAfterFinishing(t *testing.T) {
	b := newBed(t, v1, fake{Version: "v3.0.0"})
	b.o.env = []string{"FAKE_HOME=" + b.home}
	b.cutOff(v2, 2, true, mark{})
	b.o.Current = "v2.0.0"
	if res, err := b.run(context.Background()); err != nil || res != (Result{From: "v2.0.0", To: "v3.0.0", Daemon: DaemonRestarted}) {
		t.Fatalf("%+v %v", res, err)
	}
	b.answers("v3.0.0")
}

// Only the very end was missing: nothing is restarted again.
func TestRunAcceptsAnUpdateThatWorks(t *testing.T) {
	b := newBed(t, v1, v2)
	b.cutOff(v2, 2, true, mark{Started: true})
	b.startOld(b.o.Target.Bin())
	pid := b.pids()[0]
	b.o.Current = "v2.0.0"
	if _, err := b.run(context.Background()); !errors.Is(err, ErrUpToDate) || !slices.Equal(b.pids(), []int{pid}) {
		t.Fatal(err)
	}
	if got := b.files(); len(got) != 3 {
		t.Errorf("%v", got)
	}
}

// The old version cannot be started, but the new one can.
func TestRunRepairsADaemonThatDoesNotStart(t *testing.T) {
	b := newBed(t, fake{Version: "v1.0.0", Mode: "exit"}, v2)
	b.o.env = []string{"FAKE_HOME=" + b.home}
	b.cutOff(v2, 1, true, mark{})
	if res, err := b.run(context.Background()); err != nil || res.Daemon != DaemonRestarted {
		t.Fatalf("%+v %v", res, err)
	}
	b.answers("v2.0.0")
}

// lateBack is an installation whose update was rolled back, but v1 did not
// answer in time.
func lateBack(t *testing.T) *bed {
	t.Helper()
	b := newBed(t, v1, fake{Version: "v2.0.0", Mode: "badconfig"})
	b.o.env = []string{"FAKE_HOME=" + b.home}
	b.o.startTimeout = 500 * time.Millisecond
	put(t, filepath.Join(b.o.Target.UnitDir, unitName), "old unit", 0o644)
	b.startOld(b.o.Target.Bin())
	ask := b.o.Status
	b.o.Status = func(ctx context.Context) (string, error) {
		if slices.Contains(b.steps, "rollback") {
			return "", errors.New("silence")
		}
		return ask(ctx)
	}
	if res, err := b.run(context.Background()); err == nil || res.Daemon != DaemonNotRunning {
		t.Fatalf("%+v %v", res, err)
	}
	b.steps, b.o.Status, b.o.startTimeout = nil, ask, 5*time.Second
	for range 200 {
		if b.o.Socket() != "" {
			return b
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("v1 did not come back")
	return nil
}

func TestRunAfterALateReturn(t *testing.T) {
	b := lateBack(t)
	put(t, b.o.ConfigFile, "changed since", 0o640)
	os.Remove(filepath.Join(b.o.Target.UnitDir, unitName))
	for range 2 { // v2 fails again and again
		if res, err := b.run(context.Background()); err == nil || res.Daemon != DaemonRolledBack {
			t.Fatalf("%+v %v", res, err)
		}
		b.answers("v1.0.0")
	}
	got := b.files()
	if got["config.json"] != "-rw-r----- changed since" || len(got) != 2 {
		t.Errorf("%v", got)
	}
}

func TestRunStartsTheDaemonALateReturnLeftStopped(t *testing.T) {
	b := lateBack(t)
	b.o.stopPID(b.pids()[0], born(b.pids()[0]), true)
	b.o.Confirm = func(string, string) bool { return false }
	if _, err := b.run(context.Background()); !errors.Is(err, ErrDeclined) {
		t.Fatal(err)
	}
	b.answers("v1.0.0")
	if _, err := os.Stat(b.o.owedPath()); err == nil {
		t.Error("it runs, so nothing is owed any more")
	}
}

// The old version hangs or ends: the update repairs it, and without one the
// result says that no daemon runs, and it is not forgotten.
func TestRunOwedDaemonDoesNotStart(t *testing.T) {
	for _, mode := range []string{"hanging", "exit"} {
		old := fake{Version: "v1.0.0", Mode: mode}
		bed := func(next fake) *bed {
			b := newBed(t, old, next)
			b.o.startTimeout, b.o.stopTimeout = 700*time.Millisecond, 300*time.Millisecond
			b.o.env = []string{"FAKE_HOME=" + b.home}
			b.cutOff(v2, 1, true, mark{})
			return b
		}
		b := bed(old) // v2 was withdrawn
		if _, err := b.run(context.Background()); err == nil || errors.Is(err, ErrUpToDate) || !strings.Contains(err.Error(), "Start it with") {
			t.Fatal(err)
		}
		b = bed(v2)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if _, err := Run(ctx, b.o, func(s Step) {
			if s.Step == "verify" {
				cancel()
			}
		}); !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "Start it with") {
			t.Fatal(err)
		}
		b.o.startTimeout = 3 * time.Second
		if res, err := b.run(context.Background()); err != nil || res.Daemon != DaemonRestarted {
			t.Fatalf("%+v %v", res, err)
		}
		b.answers("v2.0.0")
	}
}

func TestRunFinishedCountsWhateverComesNext(t *testing.T) {
	for name, next := range map[string]string{"declined": "v3.0.0", "older": "v1.5.0"} {
		b := newBed(t, v1, fake{Version: next})
		b.o.env = []string{"FAKE_HOME=" + b.home}
		b.cutOff(v2, 2, true, mark{})
		b.o.Current = "v2.0.0"
		b.o.Confirm = func(string, string) bool { return false }
		if res, err := b.run(context.Background()); err != nil || res != (Result{From: "v1.0.0", To: "v2.0.0", Daemon: DaemonRestarted}) {
			t.Fatalf("%s: %+v %v", name, res, err)
		}
	}
}
