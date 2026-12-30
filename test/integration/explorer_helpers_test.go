//go:build integration

package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// Helpers for the explorer: a hub whose backups run only when a test asks for
// one, so that a test knows its states, and the daemon's API as the window uses it.

func apiOf(n *Node) *api.Client { return api.NewClient(filepath.Join(n.Home, "blackup.sock")) }

// apiCtx bounds one request to a daemon.
func apiCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	t.Cleanup(cancel)
	return ctx
}

func states(t *testing.T, n *Node, pool string, refresh bool) model.StatesView {
	t.Helper()
	v, err := apiOf(n).States(apiCtx(t), model.StatesRequest{Pool: pool, Refresh: refresh})
	if err != nil {
		t.Fatalf("%s: states of %s: %v", n.Name, pool, err)
	}
	return v
}

func browse(t *testing.T, n *Node, req model.BrowseRequest) model.BrowseView {
	t.Helper()
	v, err := apiOf(n).Browse(apiCtx(t), req)
	if err != nil {
		t.Fatalf("%s: browse %+v: %v", n.Name, req, err)
	}
	return v
}

// rows are the entries of a view by path.
func rows(v model.BrowseView) map[string]model.BrowseEntry {
	out := map[string]model.BrowseEntry{}
	for _, e := range v.Entries {
		out[e.Path] = e
	}
	return out
}

func pathHistory(t *testing.T, n *Node, pool, path string) []model.PathHistoryEntry {
	t.Helper()
	v, err := apiOf(n).PathHistory(apiCtx(t), model.PathHistoryRequest{Pool: pool, Path: path})
	if err != nil {
		t.Fatalf("%s: history of %s: %v", n.Name, path, err)
	}
	return v.Entries
}

// historyFrom is the newest entry of a path's history from source.
func historyFrom(t *testing.T, n *Node, pool, path, source string) model.PathHistoryEntry {
	t.Helper()
	es := pathHistory(t, n, pool, path)
	for _, e := range es {
		if e.Source == source {
			return e
		}
	}
	t.Fatalf("%s: nothing of %s from %s: %+v", n.Name, path, source, es)
	return model.PathHistoryEntry{}
}

// waitJob waits until the pool's restore job has ended.
func waitJob(t *testing.T, n *Node, pool string) model.RestoreJob {
	t.Helper()
	var job model.RestoreJob
	Eventually(t, 90*time.Second, "the restore job on "+n.Name, func() (bool, string) {
		var err error
		if job, err = apiOf(n).RestoreJob(apiCtx(t), pool); err != nil {
			t.Fatal(err)
		}
		return job.State != model.RestoreRunning, job.State
	})
	return job
}

func startJob(t *testing.T, n *Node, req model.RestoreRequest) model.RestoreJob {
	t.Helper()
	job, err := apiOf(n).RestoreStart(apiCtx(t), req)
	if err != nil {
		t.Fatalf("%s: start %+v: %v", n.Name, req, err)
	}
	return job
}

// runJob restores in the background and expects success.
func runJob(t *testing.T, n *Node, req model.RestoreRequest) model.RestoreSummary {
	t.Helper()
	startJob(t, n, req)
	job := waitJob(t, n, req.Pool)
	if job.State != model.RestoreDone || job.Summary == nil {
		t.Fatalf("%s: %+v", n.Name, job)
	}
	return *job.Summary
}

// setupManualBackup makes n back pool up only when backupNow asks for it.
func setupManualBackup(t *testing.T, n *Node, pool string) {
	t.Helper()
	setupBackup(t, n, pool, "--quiet", "24h", "--max-interval", "48h", "--shrink-guard", "0")
}

// backupNow makes a backup and returns its state. Kept versions have their time
// in whole seconds, so it returns in a later second than that of the state: what
// is deleted from now on is known to have been deleted after it.
func backupNow(t *testing.T, n *Node, pool string) model.PoolState {
	t.Helper()
	old := map[string]bool{}
	for _, s := range states(t, n, pool, false).States {
		old[s.ID] = true
	}
	n.MustCLI("backup", "run", pool)
	ss := states(t, n, pool, false).States
	if len(ss) == 0 || old[ss[0].ID] {
		t.Fatalf("%s: no new state after a backup: %+v", n.Name, ss)
	}
	waitNextSecond()
	return ss[0]
}

func waitNextSecond() {
	now := time.Now()
	time.Sleep(time.Until(now.Truncate(time.Second).Add(time.Second)))
}

// attachHub makes hub the hub of n. While the file it returns exists, the hub
// cannot be reached. The daemon of n starts anew, so it has not asked yet.
func attachHub(t *testing.T, n, hub *Node) (down string) {
	t.Helper()
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not installed")
	}
	down = filepath.Join(mkTemp(t, "bkd"), "down")
	setSSH(n, writeScript(t, "if [ -e '"+down+"' ]; then echo 'ssh: connect to host hub port 22: Connection refused' >&2; exit 255; fi\nexec '"+fakeSSH(t, hub, n.ID)+"' \"$@\"\n"))
	n.MustCLI("backup", "remote", "set", "hub")
	return down
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}

// restart gives the daemon of n a new start: it may ask the hub at once again.
func restart(n *Node) {
	n.t.Helper()
	n.Stop()
	n.Start()
}

// clientAndHub are A and its hub H, both members of pool "p". No backup of it
// exists yet, and A does not know the hub.
func clientAndHub(t *testing.T, prepare ...func(A, H *Node)) (c *Cluster, A, H *Node, dirA, dirH string) {
	t.Helper()
	c = NewCluster(t, 2)
	A, H = c.Node(0), c.Node(1)
	H.EditConfig(fastBackup)
	for _, f := range prepare {
		f(A, H)
	}
	c.StartAll()
	dirA, code := c.CreatePool(A, "p")
	dirH = c.Join(H, code, "p")
	WaitMembers(t, c.Nodes, "p", 2, 90*time.Second)
	return c, A, H, dirA, dirH
}

// waitEntry waits until n lists a row for path in its folder that ok accepts.
func waitEntry(t *testing.T, n *Node, pool, path string, ok func(model.BrowseEntry) bool) model.BrowseEntry {
	t.Helper()
	dir := filepath.Dir(path)
	if dir == "." {
		dir = ""
	}
	var e model.BrowseEntry
	Eventually(t, time.Minute, path+" in the explorer of "+n.Name, func() (bool, string) {
		v := browse(t, n, model.BrowseRequest{Pool: pool, Dir: dir, Deleted: true})
		var is bool
		e, is = rows(v)[path]
		return is && ok(e), describeRows(v)
	})
	return e
}

func describeRows(v model.BrowseView) string {
	s := ""
	for _, e := range v.Entries {
		s += e.Path + " " + e.Kind + " " + e.Status + "; "
	}
	return s
}
