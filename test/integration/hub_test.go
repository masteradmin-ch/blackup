//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
)

// H1: A changes and goes offline; B, never online together with A, gets
// everything from the hub - and back.
func TestHubStoreAndForward(t *testing.T) {
	c, dirA, dirB, dirH := hubPool(t, cutAB)
	A, B := c.Node(0), c.Node(1)
	WriteFile(t, filepath.Join(dirA, "keep.txt"), "v1")
	WriteFile(t, filepath.Join(dirA, "old-name.txt"), "r")
	WriteFile(t, filepath.Join(dirA, "gone.txt"), "g")
	WaitConverged(t, 120*time.Second, nil, dirA, dirB, dirH)

	c.Link(1, 2).Cut() // B offline
	WriteFile(t, filepath.Join(dirA, "keep.txt"), "v2")
	WriteFile(t, filepath.Join(dirA, "new", "deep.txt"), "n")
	if err := os.Remove(filepath.Join(dirA, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dirA, "old-name.txt"), filepath.Join(dirA, "renamed.txt")); err != nil {
		t.Fatal(err)
	}
	WaitConverged(t, 120*time.Second, nil, dirA, dirH)
	c.Link(0, 2).Cut()     // A offline
	c.Link(1, 2).Restore() // B back, can only reach H
	WaitConverged(t, 180*time.Second, nil, dirB, dirH)
	assertFiles(t, map[string]string{"keep.txt": "v2", "new/deep.txt": "n", "renamed.txt": "r"}, dirB)
	assertAbsent(t, dirB, "gone.txt", "old-name.txt")
	assertNeverConnected(t, A, B)

	WriteFile(t, filepath.Join(dirB, "from-b.txt"), "b")
	WaitConverged(t, 120*time.Second, nil, dirB, dirH)
	c.Link(1, 2).Cut()
	c.Link(0, 2).Restore()
	WaitConverged(t, 180*time.Second, nil, dirA, dirH)
	assertFiles(t, map[string]string{"from-b.txt": "b", "keep.txt": "v2", "renamed.txt": "r"}, dirA)
	assertNeverConnected(t, A, B)
	assertConflicts(t, c.Nodes, "proj", 0)
}

// H2: both clients change things offline, also the same file; the hub
// carries it all, the newer version wins and the older one survives as a
// conflict copy everywhere.
func TestHubOfflineDriftBothSides(t *testing.T) {
	c, dirA, dirB, dirH := hubPool(t, cutAB)
	A, B := c.Node(0), c.Node(1)
	WriteFile(t, filepath.Join(dirA, "same.txt"), "base")
	WaitConverged(t, 120*time.Second, nil, dirA, dirB, dirH)
	c.Link(0, 2).Cut()
	c.Link(1, 2).Cut()
	t0 := time.Now().Add(-time.Minute)
	WriteFileAt(t, filepath.Join(dirA, "a-only.txt"), "a", t0)
	WriteFileAt(t, filepath.Join(dirA, "same.txt"), "from-a", t0.Add(-time.Hour))
	WriteFileAt(t, filepath.Join(dirB, "b-only.txt"), "b", t0)
	WriteFileAt(t, filepath.Join(dirB, "same.txt"), "from-b", t0)
	scanNow(t, A, "proj")
	scanNow(t, B, "proj")
	c.Link(0, 2).Restore() // A's changes reach H first ...
	WaitConverged(t, 120*time.Second, nil, dirA, dirH)
	c.Link(0, 2).Cut()
	c.Link(1, 2).Restore() // ... then B's, while A is offline again
	WaitConverged(t, 120*time.Second, nil, dirB, dirH)
	c.Link(0, 2).Restore()
	WaitConverged(t, 180*time.Second, nil, dirA, dirB, dirH)
	// Syncthing keeps the version with the newer mtime under the original
	// name. The losing version "from-a" existed on two devices (A and H) and
	// each of them files it away on its own when the winner arrives, so there
	// are one or two conflict copies (named after the local time, identical
	// only if both happen within the same second). Required: at least one,
	// all holding the losing version, the same everywhere (converged), and
	// every node reports exactly that many. Up to two copies of the same
	// losing version are an accepted residual risk (spec phase 2 §10).
	assertFiles(t, map[string]string{"same.txt": "from-b", "a-only.txt": "a", "b-only.txt": "b"}, dirA, dirB, dirH)
	copies := conflictCopies(t, dirH, "same.sync-conflict-")
	if len(copies) == 0 || len(copies) > 2 {
		t.Fatalf("want one or two conflict copies of same.txt, got %v", copies)
	}
	for rel, content := range copies {
		if content != "from-a" {
			t.Errorf("%s = %q, want the losing version %q", rel, content, "from-a")
		}
	}
	assertConflicts(t, c.Nodes, "proj", len(copies))
	assertNeverConnected(t, A, B)
}

// conflictCopies maps the files in dir whose relative path starts with
// prefix to their content.
func conflictCopies(t *testing.T, dir, prefix string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for rel := range Tree(t, dir) {
		if strings.HasPrefix(rel, prefix) {
			out[rel] = ReadFile(t, filepath.Join(dir, rel))
		}
	}
	return out
}

// H3: a new device joins while the pool's creator is offline; the hub
// admits it, and the creator learns about it later through the ledger.
func TestHubAdmitsJoinWhileCreatorOffline(t *testing.T) {
	c := NewCluster(t, 3) // A = 0, H = 1, C = 2
	c.Link(0, 2).Cut()    // A and C never meet
	c.StartAll()
	A, H, C := c.Node(0), c.Node(1), c.Node(2)
	dirA, code := c.CreatePool(A, "proj")
	WriteFile(t, filepath.Join(dirA, "data.txt"), "d")
	dirH := c.Join(H, code, "proj")
	WaitMembers(t, []*Node{A, H}, "proj", 2, 90*time.Second)
	WaitConverged(t, 120*time.Second, nil, dirA, dirH)
	code2 := inviteCode(t, A, "proj") // lists A and H
	c.Link(0, 1).Cut()                // A offline
	dirC := c.Join(C, code2, "proj")
	WaitMember(t, C, "proj", 120*time.Second)
	WaitMembers(t, []*Node{H, C}, "proj", 3, 120*time.Second)
	WaitConverged(t, 120*time.Second, nil, dirC, dirH)
	assertFiles(t, map[string]string{"data.txt": "d"}, dirC)
	if d := A.Pool("proj"); d.Members != 2 {
		t.Fatalf("A learned about C while offline: %d members", d.Members)
	}
	c.Link(0, 1).Restore()
	WaitMembers(t, []*Node{A}, "proj", 3, 120*time.Second)
	wantMembers(t, "proj", c.Nodes, A, H, C)
	assertNeverConnected(t, A, C)
}

// H4: clients without any static address for the hub and without discovery
// or relays find it through the address it announced in the pool ledger;
// changing and clearing that address takes effect on the clients.
func TestHubFoundViaLedgerAddress(t *testing.T) {
	c, dirA, dirB, dirH := hubPool(t, cutAB)
	A, B, H := c.Node(0), c.Node(1), c.Node(hubIndex)
	// The announced addresses are extra proxies to H, used by nothing but
	// the announcement, so their byte counters prove which one carried the
	// traffic.
	first, second := extraProxy(t, H), extraProxy(t, H)
	firstAddr, secondAddr := "tcp://"+first.Addr(), "tcp://"+second.Addr()

	H.MustCLIRetry(60*time.Second, "device", "addresses", "set", firstAddr)
	for _, n := range []*Node{A, B} {
		waitLedgerAddr(t, n, H.ID, []string{firstAddr})
	}
	for _, n := range []*Node{A, B} {
		n.Stop()
		n.EditConfig(func(cfg *config.Config) { delete(cfg.PeerAddresses, H.ID) })
	}
	c.Link(0, 2).Cut() // the harness proxies to H are gone for good
	c.Link(1, 2).Cut()
	A.Start()
	B.Start()
	for _, n := range []*Node{A, B} {
		waitHubAddrs(t, n, H.ID, []string{firstAddr, "dynamic"})
	}
	WriteFile(t, filepath.Join(dirA, "via-first.txt"), "1")
	WaitConverged(t, 180*time.Second, nil, dirA, dirH, dirB)
	if first.Bytes() == 0 {
		t.Fatal("no traffic through the announced address")
	}

	// Change: the clients switch to the new address; the old one goes dead.
	H.MustCLI("device", "addresses", "set", secondAddr)
	for _, n := range []*Node{A, B} {
		waitHubAddrs(t, n, H.ID, []string{secondAddr, "dynamic"})
	}
	first.Cut()
	WriteFile(t, filepath.Join(dirB, "via-second.txt"), "2")
	WaitConverged(t, 180*time.Second, nil, dirA, dirH, dirB)
	assertFiles(t, map[string]string{"via-first.txt": "1", "via-second.txt": "2"}, dirA, dirB, dirH)
	if second.Bytes() == 0 {
		t.Fatal("no traffic through the changed address")
	}

	// Clear: only discovery is left, which is off here.
	H.MustCLI("device", "addresses", "clear")
	for _, n := range []*Node{A, B} {
		waitLedgerAddr(t, n, H.ID, nil)
		waitHubAddrs(t, n, H.ID, []string{"dynamic"})
	}
	assertNeverConnected(t, A, B)
}

// H5: without the hub, the clients sync directly; a hub daemon killed in the
// middle of a large transfer catches up after its restart.
func TestHubDownAndCrash(t *testing.T) {
	const size = 48 << 20
	c, dirA, dirB, dirH := hubPool(t, keepAB)
	H := c.Node(hubIndex)

	H.Stop()
	WriteFile(t, filepath.Join(dirA, "direct.txt"), "d")
	WaitConverged(t, 120*time.Second, nil, dirA, dirB)

	H.Start()
	WaitConverged(t, 120*time.Second, nil, dirA, dirH)
	assertFiles(t, map[string]string{"direct.txt": "d"}, dirH)
	c.Link(1, 2).Cut() // the big file reaches H only from A, through a throttled link
	wantHash, sent := bigTransfer(t, c.Link(0, 2), dirA, size)
	waitTraffic(t, sent, 16<<20)
	H.Kill()
	assertPartial(t, dirH, "after the hub crash")
	c.Link(0, 2).SetRate(0)
	H.Start()
	WaitConverged(t, 180*time.Second, nil, dirA, dirH)
	if got, err := hashFile(filepath.Join(dirH, "big.bin")); err != nil || got != wantHash {
		t.Fatalf("big.bin on hub: %s %v", got, err)
	}
	c.Link(1, 2).Restore()
	WaitConverged(t, 180*time.Second, nil, dirA, dirB, dirH)
}
