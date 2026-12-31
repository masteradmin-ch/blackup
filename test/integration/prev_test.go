//go:build integration

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// This version together with the release before it, v0.8.0: as its hub, as its
// client, and on the same data; for ignored files see ignored_test.go. They run
// with `make integration-prev`.

func prevProgram(t *testing.T) string {
	t.Helper()
	prev := os.Getenv("BLACKUP_PREV_BIN")
	if prev == "" {
		t.Skip("BLACKUP_PREV_BIN names no program of the previous release (make integration-prev)")
	}
	return prev
}

// oneFileTwice: a.txt of A goes through two backups of H with other contents, so
// that H also keeps the first one. A changed a.txt itself and keeps b.txt, which
// H changed.
func oneFileTwice(t *testing.T, H *Node, dirA, dirH string) {
	t.Helper()
	WriteFile(t, filepath.Join(dirA, "a.txt"), "v1")
	WriteFile(t, filepath.Join(dirA, "b.txt"), "b1")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	setupManualBackup(t, H, "p")
	H.MustCLI("backup", "run", "p")
	waitNextSecond()
	WriteFile(t, filepath.Join(dirA, "a.txt"), "v2 longer")
	WriteFile(t, filepath.Join(dirH, "b.txt"), "b2 longer")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	H.MustCLI("backup", "run", "p")
	waitNextSecond()
}

// assertHubVersions checks that n lists and restores a file from the backup of
// the hub and from what the hub kept, one path at a time.
func assertHubVersions(t *testing.T, n *Node) {
	t.Helper()
	v := versionsOf(t, n, "p", "a.txt")
	found := map[string]bool{}
	for _, f := range v.Files {
		if f.Size != 2 {
			continue
		}
		found[f.Source] = true
		to := filepath.Join(mkTemp(t, "bkd"), "r")
		n.MustCLI("pool", "restore", "p", "a.txt", "--version", f.ID, "--to", to)
		if got := readStr(filepath.Join(to, "a.txt")); got != "v1" {
			t.Errorf("%s restored from %s: %q", n.Name, f.ID, got)
		}
	}
	if !found[model.SourceBackup] || !found[model.SourceHub] {
		t.Errorf("%s: v1 only from %v; %+v, notes %v", n.Name, found, v.Files, v.Notes)
	}
}

func TestNewClientOldHub(t *testing.T) {
	needBorg(t)
	prev := prevProgram(t)
	_, A, H, dirA, dirH := clientAndHub(t, func(_, H *Node) { H.bin = prev })
	oneFileTwice(t, H, dirA, dirH)
	attachHub(t, A, H)

	v := states(t, A, "p", true)
	if v.List.Problem != "" || v.List.Origin != model.OriginHub || v.List.Incomplete || !v.List.Reachable || len(v.States) != 2 {
		t.Fatalf("%+v", v)
	}
	if e := rows(browse(t, A, model.BrowseRequest{Pool: "p", At: v.States[1].ID}))["a.txt"]; e.Size != 2 {
		t.Errorf("a.txt at the first backup: %+v", e)
	}
	out, err := A.CLI("pool", "browse", "p")
	if err != nil || !strings.Contains(out, "a.txt") {
		t.Errorf("command line: %s %v", out, err)
	}
	// what is kept here works
	kept := historyFrom(t, A, "p", "b.txt", model.SourceLocal)
	sum := runJob(t, A, model.RestoreRequest{Pool: "p", Paths: []string{"b.txt"}, Version: kept.ID, Beside: true})
	if got := readStr(sum.Target); got != "b1" {
		t.Errorf("%+v holds %q", sum, got)
	}
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	// and so does asking for a single path
	assertHubVersions(t, A)
	bk, ok := backupVersion(versionsOf(t, A, "p", "a.txt"), 2)
	if !ok {
		t.Fatal("no backup version")
	}
	req := model.RestoreRequest{Pool: "p", Paths: []string{"a.txt"}, Version: bk.ID, InPlace: true}
	if pre, err := apiOf(A).RestorePreview(apiCtx(t), req); err != nil || pre.Changed != 1 || !pre.Reachable {
		t.Errorf("preview: %+v %v", pre, err)
	}
	runJob(t, A, req)
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	assertFiles(t, map[string]string{"a.txt": "v1"}, dirA, dirH)

	// The hub is updated: the next question gets its list. The daemon has compared
	// it with the repository soon after its start, without a new backup.
	H.Stop()
	H.bin = ""
	H.Start()
	Eventually(t, time.Minute, "the hub's list to be complete", func() (bool, string) {
		v := states(t, H, "p", false)
		return !v.List.Incomplete, fmt.Sprintf("%+v", v)
	})
	attachHub(t, A, H)
	if v := states(t, A, "p", true); v.List.Problem != "" || v.List.Origin != model.OriginHub || v.List.Incomplete || len(v.States) != 2 {
		t.Errorf("after the update of the hub: %+v", v)
	}
	backupNow(t, H, "p")
	restart(A)
	if v := states(t, A, "p", true); v.List.Problem != "" || v.List.Incomplete || len(v.States) != 3 {
		t.Errorf("after the next backup: %+v", v)
	}
}

func TestOldClientNewHub(t *testing.T) {
	needBorg(t)
	prev := prevProgram(t)
	_, A, H, dirA, dirH := clientAndHub(t, func(A, _ *Node) { A.bin = prev })
	oneFileTwice(t, H, dirA, dirH)
	attachHub(t, A, H)
	assertHubVersions(t, A)
	if ps := backupPoints(versionsOf(t, A, "p", ".")); len(ps) != 2 || ps[0].Files != 2 {
		t.Errorf("%+v", ps)
	}
	bk, _ := backupVersion(versionsOf(t, A, "p", "a.txt"), 2)
	A.MustCLI("pool", "restore", "p", "a.txt", "--version", bk.ID, "--in-place")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	assertFiles(t, map[string]string{"a.txt": "v1"}, dirA, dirH)
	// today's program does not ask the older daemon for what it does not know
	A.bin = ""
	if code, msg := cliCode(A, "pool", "create", "q", "--path", A.Dir("q"), "--software"); code == 0 || !strings.Contains(msg, "daemon is older") {
		t.Errorf("%d %s", code, msg)
	}
}

// v0.8.0 runs for a while on the data of this version, on the hub and on the
// client. It knows the catalogue and goes on with it, so nothing is left to catch
// up with afterwards; for that see TestGetCatchesUp in internal/backup.
func TestDowngradeAndReturn(t *testing.T) {
	needBorg(t)
	prev := prevProgram(t)
	c, A, H, dirA, dirH := clientAndHub(t)
	oneFileTwice(t, H, dirA, dirH)
	attachHub(t, A, H)
	first := states(t, A, "p", true).States
	if len(first) != 2 {
		t.Fatalf("%+v", first)
	}
	runJob(t, A, model.RestoreRequest{Pool: "p", Paths: []string{"a.txt"}, Version: first[1].ID, Beside: true})
	WaitConverged(t, time.Minute, nil, dirA, dirH)

	switchTo := func(bin string) {
		for _, n := range c.Nodes {
			n.Stop()
			n.bin = bin
			n.Start()
		}
		attachHub(t, A, H) // the hub's side of ssh runs the same program
		waitOnline(t, c.Nodes, "p", 1, time.Minute)
	}
	switchTo(prev)
	if st := backupStatus(t, H, "p"); st.Archives != 2 {
		t.Errorf("%+v", st)
	}
	assertHubVersions(t, A)
	WriteFile(t, filepath.Join(dirA, "a.txt"), "v3 with the older one")
	WriteFile(t, filepath.Join(dirA, "c.txt"), "c")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	H.MustCLI("backup", "run", "p")
	waitArchives(t, H, "p", 3, time.Minute)
	waitNextSecond()

	switchTo("")
	var now model.StatesView
	Eventually(t, time.Minute, "the catalogue has the archive of the older version", func() (bool, string) {
		now = states(t, H, "p", false)
		return len(now.States) == 3, ""
	})
	if !reflect.DeepEqual(now.States[1:], first) {
		t.Errorf("the older states changed: %+v, were %+v", now.States, first)
	}
	if e := rows(browse(t, H, model.BrowseRequest{Pool: "p", At: now.States[0].ID}))["a.txt"]; e.Size != 21 {
		t.Errorf("%+v", e)
	}
	backupNow(t, H, "p")
	if v := states(t, H, "p", false); v.List.Incomplete || len(v.States) != 4 {
		t.Errorf("after the next backup: %+v", v)
	}
	restart(A)
	if v := states(t, A, "p", true); v.List.Problem != "" || v.List.Incomplete || len(v.States) != 4 {
		t.Errorf("client: %+v", v)
	}
	sum := runJob(t, A, model.RestoreRequest{Pool: "p", Paths: []string{"a.txt"}, Version: now.States[0].ID, Beside: true})
	if got := readStr(sum.Target); got != "v3 with the older one" {
		t.Errorf("%+v holds %q", sum, got)
	}
}
