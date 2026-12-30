//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// needBorg skips a test without borg 1.4, except in `make integration-prev`: that
// is to show something, so it fails.
func needBorg(t *testing.T) {
	t.Helper()
	skip := t.Skipf
	if os.Getenv("BLACKUP_PREV_BIN") != "" {
		skip = t.Fatalf
	}
	bin, err := exec.LookPath("borg")
	if err != nil {
		skip("borg not installed (see docs/backup.md)")
	}
	if v, _ := exec.Command(bin, "--version").Output(); !strings.HasPrefix(string(v), "borg 1.4.") {
		skip("needs borg 1.4.x, found %q", strings.TrimSpace(string(v)))
	}
}

func fastBackup(c *config.Config) { c.BackupTickS, c.NotifyTickS = 1, 1 }

// setupBackup makes n back pool up to a fresh local target, with quiet 0
// and the extra `backup set` flags.
func setupBackup(t *testing.T, n *Node, pool string, set ...string) string {
	t.Helper()
	target := filepath.Join(mkTemp(t, "bkd"), "target")
	n.MustCLI("backup", "init", "--target", target)
	n.MustCLI(append([]string{"backup", "set", "--quiet", "0"}, set...)...)
	n.MustCLI("backup", "enable", pool)
	return target
}

func backupStatus(t *testing.T, n *Node, pool string) model.BackupStatusView {
	t.Helper()
	var vs []model.BackupStatusView
	n.JSON(&vs, "backup", "status", pool)
	if len(vs) != 1 {
		t.Fatalf("backup status %s: %+v", pool, vs)
	}
	return vs[0]
}

func waitArchives(t *testing.T, n *Node, pool string, count int, timeout time.Duration) model.BackupStatusView {
	t.Helper()
	var v model.BackupStatusView
	Eventually(t, timeout, "archives of "+pool+" on "+n.Name, func() (bool, string) {
		v = backupStatus(t, n, pool)
		return v.Archives >= count && v.State != model.BackupRunning, v.State + " " + v.LastError
	})
	return v
}

type ntfyFake struct {
	srv *httptest.Server
	mu  sync.Mutex
	got []string
}

func newNtfy(t *testing.T) *ntfyFake {
	f := &ntfyFake{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v struct{ Title string }
		json.NewDecoder(r.Body).Decode(&v)
		f.mu.Lock()
		f.got = append(f.got, v.Title)
		f.mu.Unlock()
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *ntfyFake) attach(t *testing.T, n *Node) {
	t.Helper()
	topic := filepath.Join(n.Home, "ntfy-topic-test")
	if err := os.WriteFile(topic, []byte("blackup-test-topic"), 0o600); err != nil {
		t.Fatal(err)
	}
	n.MustCLI("notify", "set", "ntfy", "--url", f.srv.URL, "--topic-file", topic)
	n.MustCLI("notify", "enable", "ntfy")
	n.MustCLI("notify", "set", "--alarm-after", "2s")
}

func (f *ntfyFake) titles() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.got...)
}

// count is how many received titles contain substr.
func (f *ntfyFake) count(substr string) int {
	n := 0
	for _, s := range f.titles() {
		if strings.Contains(s, substr) {
			n++
		}
	}
	return n
}

func (f *ntfyFake) wait(t *testing.T, substr string, timeout time.Duration) {
	t.Helper()
	Eventually(t, timeout, "ntfy message "+substr, func() (bool, string) {
		ts := f.titles()
		for _, s := range ts {
			if strings.Contains(s, substr) {
				return true, ""
			}
		}
		return false, strings.Join(ts, " | ")
	})
}

// borgWrapper wraps the real borg. While a flag file exists, create
//   - failFlag: fails like an unreachable Storage Box;
//   - slowFlag: waits (60 s) first and ends at once on SIGINT/SIGTERM
//     without leaving a process behind;
//   - hangFlag: holds a real borg lock (borg with-lock) instead of creating
//     anything; the lock holder ignores SIGINT like a borg that a power
//     cut or kill -9 leaves behind: the wrapper goes away on SIGINT, the
//     lock holder stays until the test kills it (killLockHolder).
func borgWrapper(t *testing.T) (bin, failFlag, slowFlag, hangFlag string) {
	t.Helper()
	dir := mkTemp(t, "bkd")
	bin = filepath.Join(dir, "borg")
	failFlag, slowFlag, hangFlag = filepath.Join(dir, "fail"), filepath.Join(dir, "slow"), filepath.Join(dir, "hang")
	real, err := exec.LookPath("borg")
	if err != nil {
		t.Skip("borg not installed")
	}
	script := "#!/bin/bash\n" +
		"if [ \"$1\" = create ]; then\n" +
		"  if [ -e '" + failFlag + "' ]; then echo 'Remote: ssh: connect to host box port 23: Connection timed out' >&2; exit 2; fi\n" +
		"  if [ -e '" + slowFlag + "' ]; then sleep 60 & p=$!; trap 'kill $p; exit 2' INT TERM; wait $p; trap - INT TERM; fi\n" +
		"  if [ -e '" + hangFlag + "' ]; then\n" +
		"    for a in \"$@\"; do case $a in *::*) repo=${a%%::*};; esac; done\n" +
		"    '" + real + "' with-lock \"$repo\" sleep 598 >/dev/null 2>&1 & p=$!\n" +
		"    echo $p > '" + hangFlag + ".pid'\n" +
		"    trap 'exit 2' INT TERM; wait $p; exit 2\n" +
		"  fi\n" +
		"fi\n" +
		"exec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, failFlag, slowFlag, hangFlag
}

// killLockHolder kills the borg with-lock of the wrapper's hang flag, with
// all its descendants (borg re-executes itself; the sleep is a grandchild),
// by PID and all at once, so the lock stays behind like after a kill -9. It
// does nothing if no holder was started.
func killLockHolder(hangFlag string) {
	b, err := os.ReadFile(hangFlag + ".pid")
	if err != nil {
		return
	}
	pids := []string{strings.TrimSpace(string(b))}
	for i := 0; i < len(pids); i++ {
		out, _ := exec.Command("pgrep", "-P", pids[i]).Output()
		pids = append(pids, strings.Fields(string(out))...)
	}
	exec.Command("kill", append([]string{"-KILL"}, pids...)...).Run()
	// A second call must not kill a recycled PID.
	os.Remove(hangFlag + ".pid")
}

// borgProgram is the real borg, for scripts that stand in for it.
func borgProgram(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("borg")
	if err != nil {
		t.Skip("borg not installed")
	}
	return p
}
