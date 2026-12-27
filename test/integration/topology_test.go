//go:build integration

package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// assertFiles checks that every dir holds each rel path with the given content.
func assertFiles(t *testing.T, want map[string]string, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		for rel, content := range want {
			b, err := os.ReadFile(filepath.Join(dir, rel))
			if err != nil || string(b) != content {
				t.Errorf("%s: %s = %q (err %v), want %q", dir, rel, b, err, content)
			}
		}
	}
}

// assertAbsent checks that none of the rel paths exists in dir.
func assertAbsent(t *testing.T, dir string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		if _, err := os.Lstat(filepath.Join(dir, rel)); !os.IsNotExist(err) {
			t.Errorf("%s: %s must not exist (stat err: %v)", dir, rel, err)
		}
	}
}

// Scenario 11: A and C never talk directly; B relays.
func TestChainTopology(t *testing.T) {
	c := NewCluster(t, 3)
	ac := c.Link(0, 2)
	ac.Cut()
	c.StartAll()
	A, B, C := c.Node(0), c.Node(1), c.Node(2)
	dirA, code := c.CreatePool(A, "proj")
	dirB := c.Join(B, code, "proj")
	WaitMembers(t, []*Node{A, B}, "proj", 2, 90*time.Second)
	dirC := c.Join(C, B.MustCLIRetry(60*time.Second, "pool", "invite", "proj"), "proj")
	WaitMembers(t, c.Nodes, "proj", 3, 120*time.Second)
	want := sortedIDs(A.ID, B.ID, C.ID)
	for _, n := range c.Nodes {
		if got := n.MemberIDs("proj"); !slices.Equal(got, want) {
			t.Errorf("%s: members %v, want %v", n.Name, got, want)
		}
	}

	WriteFile(t, filepath.Join(dirA, "from-a.txt"), "a")
	WriteFile(t, filepath.Join(dirC, "from-c.txt"), "c")
	WaitConverged(t, 120*time.Second, nil, dirA, dirB, dirC)
	assertFiles(t, map[string]string{"from-a.txt": "a", "from-c.txt": "c"}, dirA, dirB, dirC)
	if n := len(Tree(t, dirA)); n != 2 {
		t.Errorf("%d files in the pool, want 2", n)
	}
	// The A-C proxies refuse connections while cut, so any byte through
	// them would mean A and C talked directly.
	if sent := ac.AB.Bytes() + ac.BA.Bytes(); sent != 0 {
		t.Errorf("%d bytes went directly between A and C", sent)
	}
	assertConflicts(t, c.Nodes, "proj", 0)
}

// Scenario 12: several independent pools on one device.
func TestMultiplePools(t *testing.T) {
	c := NewCluster(t, 2)
	c.StartAll()
	A, B := c.Node(0), c.Node(1)
	a1, code1 := c.CreatePool(A, "one")
	a2, code2 := c.CreatePool(A, "two")
	b1 := c.Join(B, code1, "one")
	// B joins "two" while already connected to A through "one": A has B
	// configured, so B is not a pending device there (finding G6).
	WaitMembers(t, c.Nodes, "one", 2, 90*time.Second)
	b2 := c.Join(B, code2, "two")
	WaitMembers(t, c.Nodes, "two", 2, 90*time.Second)
	assertJoinedNamed(t, A, "two", B)
	if id1, id2 := A.Pool("one").ID, A.Pool("two").ID; id1 == id2 {
		t.Fatalf("both pools have ID %s", id1)
	}

	WriteFile(t, filepath.Join(a1, "in-one.txt"), "1")
	WriteFile(t, filepath.Join(b2, "in-two.txt"), "2")
	WaitConverged(t, 60*time.Second, nil, a1, b1)
	WaitConverged(t, 60*time.Second, nil, a2, b2)
	assertFiles(t, map[string]string{"in-one.txt": "1"}, a1, b1)
	assertFiles(t, map[string]string{"in-two.txt": "2"}, a2, b2)
	for _, d := range []string{a1, b1} {
		assertAbsent(t, d, "in-two.txt")
	}
	for _, d := range []string{a2, b2} {
		assertAbsent(t, d, "in-one.txt")
	}

	// Spec scenario 12: "kein Übersprechen" also covers ignore lists — a
	// pattern added to one pool must never show up on another pool, even
	// though both are on the same device and (for A) even in the same
	// process. Wait for each pattern to fully propagate to the *other*
	// member of its own pool first, so the isolation check below is not
	// vacuously true just because the change has not synced anywhere yet.
	A.MustCLI("pool", "ignores", "one", "add", "only-in-one")
	Eventually(t, 30*time.Second, "B: pattern one propagated to pool one", func() (bool, string) {
		shown := B.Pool("one").Ignores
		return slices.Contains(shown, "(?d)only-in-one"), fmt.Sprintf("ignores=%v", shown)
	})
	B.MustCLI("pool", "ignores", "two", "add", "only-in-two")
	Eventually(t, 30*time.Second, "A: pattern two propagated to pool two", func() (bool, string) {
		shown := A.Pool("two").Ignores
		return slices.Contains(shown, "(?d)only-in-two"), fmt.Sprintf("ignores=%v", shown)
	})
	for _, n := range []*Node{A, B} {
		if shown := n.Pool("two").Ignores; slices.Contains(shown, "(?d)only-in-one") {
			t.Errorf("%s: pool two's ignores leaked pool one's pattern: %v", n.Name, shown)
		}
		if shown := n.Pool("one").Ignores; slices.Contains(shown, "(?d)only-in-two") {
			t.Errorf("%s: pool one's ignores leaked pool two's pattern: %v", n.Name, shown)
		}
	}

	// Leaving one pool leaves the other untouched.
	B.MustCLI("pool", "leave", "one")
	WaitMembers(t, []*Node{A}, "one", 1, 90*time.Second)
	WriteFile(t, filepath.Join(a1, "after-leave.txt"), "x")
	WriteFile(t, filepath.Join(a2, "still.txt"), "s")
	WaitConverged(t, 60*time.Second, nil, a2, b2)
	assertFiles(t, map[string]string{"in-two.txt": "2", "still.txt": "s"}, a2, b2)
	assertFiles(t, map[string]string{"in-one.txt": "1"}, b1) // local files stay
	assertAbsent(t, b1, "after-leave.txt")
	if d := B.Pool("two"); d.Status != "member" || d.Members != 2 {
		t.Errorf("B's pool two: status=%s members=%d, want member with 2", d.Status, d.Members)
	}
	assertConflicts(t, []*Node{A}, "one", 0)
	assertConflicts(t, c.Nodes, "two", 0)
}

// assertJoinedNamed checks on n that pool's `joined` event for newcomer
// carries newcomer's name, and that newcomer never had to record its name
// itself (a `renamed` event would make the event text name it anyway).
func assertJoinedNamed(t *testing.T, n *Node, pool string, newcomer *Node) {
	t.Helper()
	var evs []model.PoolEvent
	n.JSON(&evs, "pool", "events", pool, "--limit", "0")
	want := fmt.Sprintf("joined node-%s (%s)", newcomer.Name, newcomer.ID[:7])
	found := false
	for _, e := range evs {
		if e.Type == "renamed" && e.Device == newcomer.ID {
			t.Errorf("%s: %s recorded its own name in %s, the joined event had none: %+v", n.Name, newcomer.Name, pool, e)
		}
		found = found || (e.Type == "joined" && e.Applied && e.Text == want)
	}
	if !found {
		t.Errorf("%s: no applied event %q in %s: %+v", n.Name, want, pool, evs)
	}
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// Scenario 14: many small files and non-ASCII names.
func TestManyFilesAndUnicode(t *testing.T) {
	const count, perDir = 20000, 100
	c, dirA, dirB := twoMemberPool(t)
	want := map[string]string{} // rel path -> SHA-256 of content
	for i := range count {
		rel := filepath.Join(fmt.Sprintf("dir%03d", i/perDir), fmt.Sprintf("f%03d.txt", i%perDir))
		WriteFile(t, filepath.Join(dirA, rel), strconv.Itoa(i))
		want[rel] = sha256Hex(strconv.Itoa(i))
	}
	const (
		nfc     = "Übung ä ö ü ß.txt"
		nfdName = "Mo\u0308bel-nfd.txt" // decomposed umlaut (NFD)
		nfcName = "M\u00f6bel-nfd.txt"  // the same name composed (NFC)
	)
	WriteFile(t, filepath.Join(dirA, nfc), "nfc")
	WriteFile(t, filepath.Join(dirA, nfdName), "nfd")
	want[nfc] = sha256Hex("nfc")
	start := time.Now()

	WaitConverged(t, 15*time.Minute, nil, dirA, dirB)
	t.Logf("%d files converged in %v", count+2, time.Since(start).Round(time.Second))
	// Syncthing (autoNormalize) renames a non-NFC name to NFC on disk
	// before syncing it. Both sides must end up with exactly one Möbel
	// file, in the same form, holding "nfd".
	for _, dir := range []string{dirA, dirB} {
		tree := Tree(t, dir)
		var moebel []string
		for rel := range tree {
			if strings.HasSuffix(rel, "bel-nfd.txt") {
				moebel = append(moebel, rel)
			}
		}
		if len(moebel) != 1 || (moebel[0] != nfcName && moebel[0] != nfdName) {
			t.Errorf("%s: Möbel files %q, want exactly one", dir, moebel)
		} else {
			want[moebel[0]] = sha256Hex("nfd")
			t.Logf("%s: Möbel file is NFC: %v", dir, moebel[0] == nfcName)
		}
		if ok, why := equalTrees(want, tree); !ok {
			t.Errorf("%s: %s", dir, why)
		}
	}
	assertConflicts(t, c.Nodes, "proj", 0)
}

// waitIgnores waits until every node's pool folder has line in its
// .stignore and `pool show` lists it.
func waitIgnores(t *testing.T, c *Cluster, dirs []string, line string, present bool) {
	t.Helper()
	for i, n := range c.Nodes {
		Eventually(t, 60*time.Second, fmt.Sprintf("%s: %q in ignores = %v", n.Name, line, present), func() (bool, string) {
			b, _ := os.ReadFile(filepath.Join(dirs[i], ".stignore"))
			lines := strings.Split(string(b), "\n")
			shown := n.Pool("proj").Ignores
			ok := slices.Contains(lines, line) == present && slices.Contains(shown, line) == present
			return ok, fmt.Sprintf(".stignore=%q shown=%q", b, shown)
		})
	}
}

// Scenario 15: ignore list changes are distributed; ignored files stay local.
func TestIgnoresDistributed(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A, B := c.Node(0), c.Node(1)
	dirs := []string{dirA, dirB}

	// #include could pull any local file into the shared list: refused.
	if code, msg := cliFail(t, A, "pool", "ignores", "proj", "add", "#include /etc/passwd"); code != 2 || !strings.Contains(msg, "#include") {
		t.Errorf("#include pattern: exit %d (%s), want 2", code, msg)
	}

	// A change by A applies on B, one by B applies on A. The ledger keeps
	// the whole list per change (last writer wins), so each edit waits for
	// the previous one to arrive; concurrent edits would drop one of them.
	A.MustCLI("pool", "ignores", "proj", "add", "private")
	waitIgnores(t, c, dirs, "(?d)private", true)
	B.MustCLIRetry(60*time.Second, "pool", "ignores", "proj", "add", "*.log")
	waitIgnores(t, c, dirs, "(?d)*.log", true)

	// Excluded paths (at the root and nested, since the pattern has no
	// leading slash) stay local in both directions.
	aOnly := map[string]string{"private/a-diary.txt": "secret-a", "sub/private/a-nested.txt": "nested-a", "a.log": "log-a"}
	bOnly := map[string]string{"private/b-diary.txt": "secret-b", "sub/private/b-nested.txt": "nested-b", "b.log": "log-b"}
	for rel, s := range aOnly {
		WriteFile(t, filepath.Join(dirA, rel), s)
	}
	for rel, s := range bOnly {
		WriteFile(t, filepath.Join(dirB, rel), s)
	}
	// Written after the excluded files: once these arrived, the excluded
	// ones would have been scanned and sent too.
	WriteFile(t, filepath.Join(dirA, "sub", "public-a.txt"), "hello-a")
	WriteFile(t, filepath.Join(dirB, "public-b.txt"), "hello-b")
	shared := map[string]string{"sub/public-a.txt": "hello-a", "public-b.txt": "hello-b"}
	WaitConverged(t, 60*time.Second, []string{"private", "sub/private", "a.log", "b.log"}, dirA, dirB)
	assertFiles(t, shared, dirA, dirB)
	assertFiles(t, aOnly, dirA)
	assertFiles(t, bOnly, dirB)
	assertAbsent(t, dirB, slices.Collect(maps.Keys(aOnly))...)
	assertAbsent(t, dirA, slices.Collect(maps.Keys(bOnly))...)

	// Removing the patterns makes the files sync again, in both directions.
	A.MustCLI("pool", "ignores", "proj", "remove", "private")
	waitIgnores(t, c, dirs, "(?d)private", false)
	B.MustCLI("pool", "ignores", "proj", "remove", "*.log")
	waitIgnores(t, c, dirs, "(?d)*.log", false)
	WaitConverged(t, 90*time.Second, nil, dirA, dirB)
	all := map[string]string{}
	for _, m := range []map[string]string{shared, aOnly, bOnly} {
		for k, v := range m {
			all[k] = v
		}
	}
	assertFiles(t, all, dirA, dirB)
	if n := len(Tree(t, dirA)); n != len(all) {
		t.Errorf("%d files in the pool, want %d", n, len(all))
	}
	assertConflicts(t, c.Nodes, "proj", 0)
}
