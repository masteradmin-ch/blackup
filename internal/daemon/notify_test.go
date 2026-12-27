package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
)

type pools struct {
	list []model.BackupPool
	err  error
}

func (p pools) BackupPools(context.Context) ([]model.BackupPool, error) { return p.list, p.err }

func TestDiskPathsWatchesStateAndMemberPools(t *testing.T) {
	t.Setenv("BLACKUP_HOME", t.TempDir())
	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	f := diskPaths(paths, pools{list: []model.BackupPool{
		{ID: "a", Path: "/data/a", Member: true},
		{ID: "b", Path: "/data/b"}, // joining or left: no folder of ours yet
		{ID: "c", Path: "/mnt/c", Member: true},
	}})
	if got := f(context.Background()); !slices.Equal(got, []string{paths.StateDir(), "/data/a", "/mnt/c"}) {
		t.Fatalf("%q", got)
	}
	// BackupPools does not fail today; should it ever, the state folder is
	// still checked.
	f = diskPaths(paths, pools{err: errors.New("cannot list pools")})
	if got := f(context.Background()); !slices.Equal(got, []string{paths.StateDir()}) {
		t.Fatalf("the state folder is always checked: %q", got)
	}
}

// Broken notification files must not stop the daemon (orchestrator ruling
// on Task 63): it starts, notifications run degraded, and the alarms of the
// degraded backup and notify parts reach the alarm log of the notify Center.
func TestRunStartsWithBrokenNotifyFiles(t *testing.T) {
	d := startDaemon(t, func(paths config.Paths) {
		for _, dir := range []string{paths.NotifyDir(), paths.BackupDir()} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		write := func(p, s string) {
			if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		write(filepath.Join(paths.NotifyDir(), "notify.json"), "{broken")
		write(filepath.Join(paths.BackupDir(), "backup.json"), "{broken")
		// a directory where the alarm log belongs cannot be read
		if err := os.MkdirAll(filepath.Join(paths.NotifyDir(), "alarms.jsonl"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := d.c.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(d.paths.NotifyDir(), "alarms.jsonl")
	want := []string{`"key":"backup:config-file"`, `"key":"notify:config-file"`, `"key":"notify:alarm-log"`}
	deadline := time.Now().Add(30 * time.Second)
	for {
		b, _ := os.ReadFile(log)
		missing := slices.DeleteFunc(slices.Clone(want), func(w string) bool { return strings.Contains(string(b), w) })
		if len(missing) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("alarm log lacks %v:\n%s", missing, b)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if fi, err := os.Stat(d.paths.NotifyDir()); err != nil || fi.Mode() != os.ModeDir|0o700 {
		t.Fatalf("notify dir: %v %v", fi, err)
	}
	// the notify API is served, reports the broken file and refuses changes
	ctx := context.Background()
	if v, err := d.c.NotifyStatus(ctx); err != nil || !strings.Contains(v.ConfigError, "notify.json is invalid") {
		t.Fatalf("%+v %v", v, err)
	}
	on := true
	if _, err := d.c.NotifySet(ctx, model.NotifySetRequest{Channel: "ntfy", Enabled: &on}); model.KindOf(err) != model.KindConflict {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(d.paths.NotifyDir(), "notify.json")); string(b) != "{broken" {
		t.Fatal("the broken notify.json must stay as it is")
	}
}
