//go:build integration

package integration

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/model"
)

func inode(t *testing.T, p string) uint64 {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Ino
}

// cliFail runs a CLI command that must fail and returns its exit code and
// error text (which includes stderr).
func cliFail(t *testing.T, n *Node, args ...string) (int, string) {
	t.Helper()
	_, err := n.CLI(args...)
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("blackup %s on %s: want a failing exit, got err=%v", strings.Join(args, " "), n.Name, err)
	}
	return ee.ExitCode(), err.Error()
}

// poolNames lists the local pool names of n.
func poolNames(t *testing.T, n *Node) []string {
	t.Helper()
	var pools []model.PoolSummary
	n.JSON(&pools, "pool", "list")
	var names []string
	for _, p := range pools {
		names = append(names, p.Name)
	}
	slices.Sort(names)
	return names
}

// logHasLine reports whether n's daemon log has a line containing all parts.
func logHasLine(t *testing.T, n *Node, parts ...string) bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(n.Home, daemonLogName))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(line, p) }) {
			return true
		}
	}
	return false
}

func sortedIDs(ids ...string) []string {
	s := slices.Clone(ids)
	slices.Sort(s)
	return s
}

// Scenario 2: joining into a folder that already has files loses nothing.
func TestJoinNonEmptyFolder(t *testing.T) {
	c := NewCluster(t, 2)
	c.StartAll()
	A, B := c.Node(0), c.Node(1)
	now := time.Now()
	dirA, code := c.CreatePool(A, "proj")
	WriteFile(t, filepath.Join(dirA, "same.txt"), "same")
	WriteFileAt(t, filepath.Join(dirA, "a_newer.txt"), "A-version", now)
	WriteFileAt(t, filepath.Join(dirA, "b_newer.txt"), "A-version", now.Add(-time.Hour))
	WriteFile(t, filepath.Join(dirA, "only_a.txt"), "a")

	dirB := B.Dir("proj")
	WriteFile(t, filepath.Join(dirB, "same.txt"), "same")
	WriteFileAt(t, filepath.Join(dirB, "a_newer.txt"), "B-version", now.Add(-time.Hour))
	WriteFileAt(t, filepath.Join(dirB, "b_newer.txt"), "B-version", now)
	WriteFile(t, filepath.Join(dirB, "only_b.txt"), "b")
	sameInode := inode(t, filepath.Join(dirB, "same.txt"))

	c.Join(B, code, "proj")
	WaitMembers(t, c.Nodes, "proj", 2, 90*time.Second)
	WaitConverged(t, 90*time.Second, nil, dirA, dirB)

	if inode(t, filepath.Join(dirB, "same.txt")) != sameInode {
		t.Error("identical file was replaced instead of kept")
	}
	for _, dir := range []string{dirA, dirB} {
		if ReadFile(t, filepath.Join(dir, "a_newer.txt")) != "A-version" || ReadFile(t, filepath.Join(dir, "b_newer.txt")) != "B-version" {
			t.Errorf("%s: newer version did not win", dir)
		}
		if ReadFile(t, filepath.Join(dir, "same.txt")) != "same" {
			t.Errorf("%s: same.txt changed", dir)
		}
	}
	tree := Tree(t, dirB)
	var conflicts []string
	for p := range tree {
		if strings.Contains(p, ".sync-conflict-") {
			conflicts = append(conflicts, p)
		}
	}
	slices.Sort(conflicts)
	if len(conflicts) != 2 || !strings.HasPrefix(conflicts[0], "a_newer.sync-conflict-") || !strings.HasPrefix(conflicts[1], "b_newer.sync-conflict-") {
		t.Fatalf("want one conflict copy each of a_newer.txt and b_newer.txt (older versions kept), got %v", conflicts)
	}
	if ReadFile(t, filepath.Join(dirB, conflicts[0])) != "B-version" || ReadFile(t, filepath.Join(dirB, conflicts[1])) != "A-version" {
		t.Error("conflict copies do not hold the older versions")
	}
	for want, content := range map[string]string{"only_a.txt": "a", "only_b.txt": "b"} {
		for _, dir := range []string{dirA, dirB} {
			if _, ok := Tree(t, dir)[want]; !ok {
				t.Errorf("%s missing in %s", want, dir)
			} else if got := ReadFile(t, filepath.Join(dir, want)); got != content {
				t.Errorf("%s in %s = %q, want %q", want, dir, got, content)
			}
		}
	}
	// every version ever written still exists somewhere
	var all []string
	for p := range tree {
		all = append(all, ReadFile(t, filepath.Join(dirB, p)))
	}
	joined := strings.Join(all, "|")
	for _, v := range []string{"A-version", "B-version"} {
		if strings.Count(joined, v) != 2 {
			t.Errorf("version %q count = %d, want 2 (original + conflict)", v, strings.Count(joined, v))
		}
	}
}

// Scenario 3: corrupt code, wrong (forged) code, closed pool are rejected;
// after `open` the join succeeds.
func TestJoinRejected(t *testing.T) {
	c := NewCluster(t, 3)
	c.StartAll()
	A, B, C := c.Node(0), c.Node(1), c.Node(2)
	_, code := c.CreatePool(A, "proj")

	corruptDir := B.Dir("x")
	if got, msg := cliFail(t, B, "pool", "join", code[:len(code)-6], "--path", corruptDir); got != 2 || !strings.Contains(msg, "invalid invite code") {
		t.Fatalf("corrupt code: exit %d (%s), want 2 with 'invalid invite code'", got, msg)
	}
	if _, err := os.Stat(corruptDir); !os.IsNotExist(err) {
		t.Errorf("corrupt code created %s (stat err: %v)", corruptDir, err)
	}
	if names := poolNames(t, B); len(names) != 0 {
		t.Fatalf("corrupt code left pools on B: %v", names)
	}

	// Same pool ID, different secret: the HMAC proof cannot verify.
	decoded, err := invite.Decode(code)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Secret, err = invite.NewSecret(); err != nil {
		t.Fatal(err)
	}
	forged, err := invite.Encode(decoded)
	if err != nil {
		t.Fatal(err)
	}
	c.Join(B, forged, "proj")
	onlyA := []string{A.ID}
	Eventually(t, 90*time.Second, "B rejected", func() (bool, string) {
		if got := A.MemberIDs("proj"); !slices.Equal(got, onlyA) {
			t.Fatalf("forged code got in: A lists members %v", got)
		}
		d := B.Pool("proj")
		return d.Status == "rejected", d.Status
	})
	if !logHasLine(t, A, "rejected device with invalid join proof", B.ID) {
		t.Error("A's join guard did not log rejecting B")
	}

	A.MustCLI("pool", "close", "proj")
	c.Join(C, code, "proj")
	Eventually(t, 90*time.Second, "C rejected while closed", func() (bool, string) {
		if got := A.MemberIDs("proj"); !slices.Equal(got, onlyA) {
			t.Fatalf("device got into closed pool: A lists members %v", got)
		}
		d := C.Pool("proj")
		return d.Status == "rejected", d.Status
	})
	if !logHasLine(t, A, "rejected device with invalid join proof", C.ID) {
		t.Error("A's join guard did not log rejecting C")
	}

	A.MustCLI("pool", "open", "proj")
	WaitMember(t, C, "proj", 90*time.Second)
	WaitMembers(t, []*Node{A, C}, "proj", 2, 60*time.Second)
	want := sortedIDs(A.ID, C.ID)
	for _, n := range []*Node{A, C} {
		if got := n.MemberIDs("proj"); !slices.Equal(got, want) {
			t.Errorf("%s: members %v, want %v (forged B must stay out)", n.Name, got, want)
		}
	}
	if d := B.Pool("proj"); d.Status != "rejected" {
		t.Errorf("B with forged code: status %q, want rejected", d.Status)
	}
}

// Scenario 16: nested, surrounding and duplicate pool paths are refused and
// existing pools keep working.
func TestPathProtection(t *testing.T) {
	c := NewCluster(t, 2)
	c.StartAll()
	A, B := c.Node(0), c.Node(1)
	dirA, code := c.CreatePool(A, "proj")
	link := filepath.Join(A.DataRoot, "alias")
	if err := os.Symlink(dirA, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, path, msg string }{
		{"same", dirA, "already used by pool"},
		{"inside", filepath.Join(dirA, "sub"), "is inside pool"},
		{"contains", A.DataRoot, "contains pool"},
		{"symlink", link, "already used by pool"},
	} {
		got, msg := cliFail(t, A, "pool", "create", "x-"+tc.name, "--path", tc.path)
		if got != 2 || !strings.Contains(msg, tc.msg) || !strings.Contains(msg, `"proj"`) {
			t.Errorf("%s: exit %d (%s), want 2 naming pool \"proj\" with %q", tc.name, got, msg, tc.msg)
		}
	}
	if _, err := os.Stat(filepath.Join(dirA, "sub")); !os.IsNotExist(err) {
		t.Errorf("refused create left %s behind (stat err: %v)", filepath.Join(dirA, "sub"), err)
	}
	if names := poolNames(t, A); !slices.Equal(names, []string{"proj"}) {
		t.Fatalf("A pools after refused creates: %v, want [proj]", names)
	}

	dirB := c.Join(B, code, "proj")
	WaitMember(t, B, "proj", 90*time.Second)

	// Joining a second, different pool into a folder nested inside proj
	// must hit the path rule (not the "already in pool" check).
	_, code2 := c.CreatePool(A, "other")
	nested := filepath.Join(dirB, "nested")
	got, msg := cliFail(t, B, "pool", "join", code2, "--path", nested, "--name", "p2")
	if got != 2 || !strings.Contains(msg, `is inside pool "proj"`) {
		t.Errorf("nested join: exit %d (%s), want 2 with 'is inside pool \"proj\"'", got, msg)
	}
	if _, err := os.Stat(nested); !os.IsNotExist(err) {
		t.Errorf("refused join created %s (stat err: %v)", nested, err)
	}
	if names := poolNames(t, B); !slices.Equal(names, []string{"proj"}) {
		t.Fatalf("B pools after refused join: %v, want [proj]", names)
	}
	if got := A.MemberIDs("other"); !slices.Equal(got, []string{A.ID}) {
		t.Errorf("pool other: members %v, want only A", got)
	}

	WriteFile(t, filepath.Join(dirA, "still-works.txt"), "ok")
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
	if ReadFile(t, filepath.Join(dirB, "still-works.txt")) != "ok" {
		t.Fatal("existing pool stopped syncing after refused paths")
	}
}
