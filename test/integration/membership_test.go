//go:build integration

package integration

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/pool"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// cutOffWindow is how long negative assertions ("nothing arrives") watch:
// several reconcile intervals (2 s) and watcher delays (1 s) of the cluster.
const cutOffWindow = 10 * time.Second

// reconcileEvery mirrors ReconcileIntervalS: 2 in the config.Config that
// NewCluster (harness_test.go) writes for every node.
const reconcileEvery = 2 * time.Second

// memberPool starts n nodes and returns them as members of pool "proj",
// with the creator's invite code and the pool folders (index = node index).
func memberPool(t *testing.T, n int) (c *Cluster, code string, dirs []string) {
	t.Helper()
	c = NewCluster(t, n)
	c.StartAll()
	dir, code := c.CreatePool(c.Node(0), "proj")
	dirs = []string{dir}
	for _, node := range c.Nodes[1:] {
		dirs = append(dirs, c.Join(node, code, "proj"))
	}
	WaitMembers(t, c.Nodes, "proj", n, 120*time.Second)
	return c, code, dirs
}

// consistently fails the test as soon as cond is false while polling it for d.
func consistently(t *testing.T, d time.Duration, what string, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if ok, detail := cond(); !ok {
			t.Fatalf("%s no longer holds: %s", what, detail)
		}
		time.Sleep(pollInterval)
	}
}

// wantMembers fails unless every node lists exactly members in pool.
func wantMembers(t *testing.T, pool string, nodes []*Node, members ...*Node) {
	t.Helper()
	var ids []string
	for _, m := range members {
		ids = append(ids, m.ID)
	}
	want := sortedIDs(ids...)
	for _, n := range nodes {
		if got := n.MemberIDs(pool); !slices.Equal(got, want) {
			t.Fatalf("%s: members of %s %v, want %v", n.Name, pool, got, want)
		}
	}
}

// wantFile fails unless the file at path exists with content want.
func wantFile(t *testing.T, path, want string) {
	t.Helper()
	if got := ReadFile(t, path); got != want {
		t.Fatalf("%s: content %q, want %q", path, got, want)
	}
}

// absent reports whether none of the dirs holds the file rel.
func absent(t *testing.T, rel string, dirs ...string) (bool, string) {
	t.Helper()
	for _, d := range dirs {
		if _, ok := Tree(t, d)[rel]; ok {
			return false, rel + " arrived in " + d
		}
	}
	return true, ""
}

func inviteCode(t *testing.T, n *Node, pool string) string {
	t.Helper()
	var res struct{ Code string }
	n.JSON(&res, "pool", "invite", pool)
	if res.Code == "" {
		t.Fatalf("%s: pool invite %s returned no code", n.Name, pool)
	}
	return res.Code
}

// Scenario 4: removal disconnects the device, invalidates old codes, new codes work.
func TestRemoveMember(t *testing.T) {
	c, oldCode, dirs := memberPool(t, 3)
	A, B, C := c.Node(0), c.Node(1), c.Node(2)
	WriteFile(t, filepath.Join(dirs[0], "shared.txt"), "shared")
	WriteFile(t, filepath.Join(dirs[2], "from-c.txt"), "c")
	WaitConverged(t, 90*time.Second, nil, dirs...)
	wantFile(t, filepath.Join(dirs[1], "from-c.txt"), "c")

	A.MustCLI("pool", "remove", "proj", "node-C")
	WaitMembers(t, []*Node{A, B}, "proj", 2, 90*time.Second)
	wantMembers(t, "proj", []*Node{A, B}, A, B)
	Eventually(t, 90*time.Second, "C learns it was removed", func() (bool, string) {
		d := C.Pool("proj")
		return d.Status == "removed", "status=" + d.Status
	})
	// C learns this from the removal notice (bk-<id>-removed). That the
	// notice is an empty folder of its own (not the control folder, so no
	// secret) and carries the removal lamport is covered by unit tests:
	// pool.TestDesireOffersRemovalNotice, pool.TestTickRemoverOffersNotice,
	// pool.TestTickRemovalNoticeMarksRemoved and invite.TestRemovedLabel.
	wantFile(t, filepath.Join(dirs[2], "shared.txt"), "shared")
	wantFile(t, filepath.Join(dirs[2], "from-c.txt"), "c")

	// No data flows in either direction any more.
	WriteFile(t, filepath.Join(dirs[0], "after-removal.txt"), "secret")
	WriteFile(t, filepath.Join(dirs[2], "c-after-removal.txt"), "c2")
	WaitConverged(t, 60*time.Second, nil, dirs[0], dirs[1])
	wantFile(t, filepath.Join(dirs[1], "after-removal.txt"), "secret")
	consistently(t, cutOffWindow, "C is cut off", func() (bool, string) {
		if ok, why := absent(t, "after-removal.txt", dirs[2]); !ok {
			return false, why
		}
		return absent(t, "c-after-removal.txt", dirs[0], dirs[1])
	})

	// A removed pool stays visible until leave; leave then forgets it at once.
	C.MustCLI("pool", "leave", "proj")
	if names := poolNames(t, C); slices.Contains(names, "proj") {
		t.Fatalf("C still lists the pool after leave: %v", names)
	}
	wantFile(t, filepath.Join(dirs[2], "c-after-removal.txt"), "c2")

	// The removal rotated the secret: the old code no longer gets C in.
	c.Join(C, oldCode, "proj")
	Eventually(t, 90*time.Second, "old code rejected", func() (bool, string) {
		d := C.Pool("proj")
		return d.Status == "rejected", "status=" + d.Status
	})
	wantMembers(t, "proj", []*Node{A, B}, A, B)
	C.MustCLI("pool", "leave", "proj")

	c.Join(C, inviteCode(t, A, "proj"), "proj")
	WaitMembers(t, c.Nodes, "proj", 3, 120*time.Second)
	wantMembers(t, "proj", c.Nodes, A, B, C)
	WaitConverged(t, 90*time.Second, nil, dirs...)
	wantFile(t, filepath.Join(dirs[2], "after-removal.txt"), "secret")
	wantFile(t, filepath.Join(dirs[0], "c-after-removal.txt"), "c2")
}

// Scenario 5: leaving keeps local files; the others continue and learn about it.
func TestLeave(t *testing.T) {
	c, code, dirs := memberPool(t, 3)
	A, B, C := c.Node(0), c.Node(1), c.Node(2)
	WriteFile(t, filepath.Join(dirs[0], "keep.txt"), "k")
	WaitConverged(t, 90*time.Second, nil, dirs...)
	wantFile(t, filepath.Join(dirs[2], "keep.txt"), "k")

	C.MustCLIRetry(60*time.Second, "pool", "leave", "proj")
	// C stays "leaving" for at least pool.leaveSettle (5 s) before a peer's
	// acknowledgement can end it, so polling normally sees that phase; a
	// slow poll may only see the pool already forgotten, which is fine too.
	seenLeaving := false
	Eventually(t, 30*time.Second, "C leaving or forgotten", func() (bool, string) {
		d, err := C.TryPool("proj")
		if err != nil {
			return !slices.Contains(poolNames(t, C), "proj"), err.Error()
		}
		seenLeaving = seenLeaving || d.Status == "leaving"
		return d.Status == "leaving", "status=" + d.Status
	})
	t.Logf("leaving phase observed: %v", seenLeaving)
	WaitMembers(t, []*Node{A, B}, "proj", 2, 90*time.Second)
	wantMembers(t, "proj", []*Node{A, B}, A, B)
	Eventually(t, 60*time.Second, "C forgets the pool", func() (bool, string) {
		names := poolNames(t, C)
		return !slices.Contains(names, "proj"), fmt.Sprint(names)
	})
	wantFile(t, filepath.Join(dirs[2], "keep.txt"), "k")

	WriteFile(t, filepath.Join(dirs[0], "later.txt"), "l")
	WriteFile(t, filepath.Join(dirs[2], "c-local.txt"), "c")
	WaitConverged(t, 60*time.Second, nil, dirs[0], dirs[1])
	wantFile(t, filepath.Join(dirs[1], "later.txt"), "l")
	consistently(t, cutOffWindow, "C no longer syncs", func() (bool, string) {
		if ok, why := absent(t, "later.txt", dirs[2]); !ok {
			return false, why
		}
		return absent(t, "c-local.txt", dirs[0], dirs[1])
	})

	// Leaving does not rotate the secret: the same code lets C back in,
	// into the folder that still holds its files.
	c.Join(C, code, "proj")
	WaitMembers(t, c.Nodes, "proj", 3, 120*time.Second)
	wantMembers(t, "proj", c.Nodes, A, B, C)
	WaitConverged(t, 90*time.Second, nil, dirs...)
	wantFile(t, filepath.Join(dirs[2], "later.txt"), "l")
	wantFile(t, filepath.Join(dirs[0], "c-local.txt"), "c")
}

// Scenario 10: conflicting pool actions during a partition converge to one
// state. First close vs. open, then A and B removing each other while A is
// cut off: B's removal reaches C first and wins (controller ruling P10), A
// learns about its removal from the notice C offers it after the partition.
func TestConcurrentPoolActions(t *testing.T) {
	c, _, dirs := memberPool(t, 3)
	A, B, C := c.Node(0), c.Node(1), c.Node(2)
	for i, d := range dirs {
		WriteFile(t, filepath.Join(d, fmt.Sprintf("base-%d.txt", i)), fmt.Sprint("base ", i))
	}
	WaitConverged(t, 90*time.Second, nil, dirs...)

	// close vs. open. A's first close reaches everybody, then A (cut off)
	// opens and closes again while B opens: A's last "closed" has the
	// highest lamport, so after healing all nodes must be closed. B and C
	// only get there by merging A's log.
	openState := func() (a, b, cc bool, detail string) {
		a, b, cc = A.Pool("proj").Open, B.Pool("proj").Open, C.Pool("proj").Open
		return a, b, cc, fmt.Sprintf("open A=%v B=%v C=%v", a, b, cc)
	}
	allClosed := func() (bool, string) {
		a, b, cc, detail := openState()
		return !a && !b && !cc, detail
	}
	A.MustCLI("pool", "close", "proj")
	Eventually(t, 60*time.Second, "A's close reaches everybody", allClosed)
	c.Isolate(0)
	A.MustCLI("pool", "open", "proj")
	A.MustCLI("pool", "close", "proj")
	B.MustCLI("pool", "close", "proj") // no-op: already closed
	B.MustCLIRetry(60*time.Second, "pool", "open", "proj")
	Eventually(t, 60*time.Second, "B's open reaches C, not A", func() (bool, string) {
		a, b, cc, detail := openState()
		return !a && b && cc, detail
	})
	c.Heal(0)
	Eventually(t, 90*time.Second, "all nodes closed", allClosed)
	consistently(t, cutOffWindow, "all nodes closed", allClosed)
	wantMembers(t, "proj", c.Nodes, A, B, C)

	// Mutual removal while A is cut off; each side also writes a file.
	offline := map[*Node]string{A: "a-offline.txt", B: "b-offline.txt"}
	c.Isolate(0)
	WriteFile(t, filepath.Join(dirs[0], offline[A]), offline[A])
	WriteFile(t, filepath.Join(dirs[1], offline[B]), offline[B])
	A.MustCLI("pool", "remove", "proj", "node-B")
	B.MustCLI("pool", "remove", "proj", "node-A")
	WaitMembers(t, []*Node{B, C}, "proj", 2, 90*time.Second)
	c.Heal(0)

	Eventually(t, 120*time.Second, "exactly one of A/B removed", func() (bool, string) {
		a, b := A.Pool("proj"), B.Pool("proj")
		return (a.Status == "removed") != (b.Status == "removed"), "A=" + a.Status + " B=" + b.Status
	})
	survivor, loser, sDir, lDir := B, A, dirs[1], dirs[0]
	if B.Pool("proj").Status == "removed" {
		survivor, loser, sDir, lDir = A, B, dirs[0], dirs[1]
	}
	Eventually(t, 90*time.Second, "survivor and C agree", func() (bool, string) {
		s, cc := survivor.Pool("proj"), C.Pool("proj")
		ok := s.Status == "member" && cc.Status == "member" && s.Open == cc.Open &&
			slices.Equal(survivor.MemberIDs("proj"), C.MemberIDs("proj"))
		return ok, fmt.Sprintf("%s: %s members=%d open=%v; C: %s members=%d open=%v",
			survivor.Name, s.Status, s.Members, s.Open, cc.Status, cc.Members, cc.Open)
	})
	wantMembers(t, "proj", []*Node{survivor, C}, survivor, C)
	consistently(t, cutOffWindow, "outcome is stable", func() (bool, string) {
		l, s := loser.Pool("proj"), survivor.Pool("proj")
		if l.Status != "removed" || s.Status != "member" || s.Members != 2 {
			return false, "loser=" + l.Status + " survivor=" + s.Status
		}
		return absent(t, offline[loser], sDir, dirs[2])
	})

	// Nothing was deleted anywhere; the survivor's offline file reached C.
	WaitConverged(t, 90*time.Second, nil, sDir, dirs[2])
	for _, d := range dirs {
		for i := range dirs {
			wantFile(t, filepath.Join(d, fmt.Sprintf("base-%d.txt", i)), fmt.Sprint("base ", i))
		}
	}
	wantFile(t, filepath.Join(lDir, offline[loser]), offline[loser])
	wantFile(t, filepath.Join(dirs[2], offline[survivor]), offline[survivor])
}

// Mutual removal with only two members: neither removal can reach another
// member, so each side keeps a single-member pool of its own (controller
// ruling P10). Nothing is deleted and no data flows between them any more.
func TestMutualRemovalTwoMembers(t *testing.T) {
	c, _, dirs := memberPool(t, 2)
	A, B := c.Node(0), c.Node(1)
	WriteFile(t, filepath.Join(dirs[0], "a.txt"), "a")
	WriteFile(t, filepath.Join(dirs[1], "b.txt"), "b")
	WaitConverged(t, 90*time.Second, nil, dirs...)
	// B writes its first own ledger event while connected: a device without
	// an own log may only append once in sync with a connected member.
	B.MustCLIRetry(60*time.Second, "device", "name", "laptop-B")
	Eventually(t, 60*time.Second, "A sees B's new name", func() (bool, string) {
		for _, m := range A.Pool("proj").MemberList {
			if m.Device == B.ID {
				return m.Name == "laptop-B", "name=" + m.Name
			}
		}
		return false, "B not a member"
	})

	c.Isolate(0)
	A.MustCLI("pool", "remove", "proj", B.ID[:8])
	B.MustCLI("pool", "remove", "proj", A.ID[:8])
	link := c.Link(0, 1)
	before := link.AB.Bytes() + link.BA.Bytes()
	c.Heal(0)
	// The removal notices are exchanged once the peers are connected again.
	Eventually(t, 60*time.Second, "A and B reconnect", func() (bool, string) {
		n := link.AB.Bytes() + link.BA.Bytes()
		return n > before, fmt.Sprintf("bytes %d -> %d", before, n)
	})
	// Each side offers the other the removal notice. Both use the same
	// folder ID (bk-<id>-removed), so Syncthing treats it as one folder
	// shared both ways rather than as a pending offer: neither side ever
	// sees an offer it could take as its own removal.
	id := A.Pool("proj").ID
	for _, pair := range [][2]*Node{{A, B}, {B, A}} {
		from, to := pair[0], pair[1]
		api := syncthingAPI(t, from)
		Eventually(t, 60*time.Second, from.Name+" offers "+to.Name+" the removal notice while connected", func() (bool, string) {
			ctx := context.Background()
			folders, err := api.Folders(ctx)
			if err != nil {
				return false, err.Error()
			}
			i := slices.IndexFunc(folders, func(f syncthing.Folder) bool { return f.ID == pool.RemovedFolderID(id) })
			if i < 0 {
				return false, "no notice folder"
			}
			f := folders[i]
			shared := slices.ContainsFunc(f.Devices, func(d syncthing.FolderDevice) bool { return d.DeviceID == to.ID })
			_, labelled := invite.RemovalLamport(f.Label, to.ID)
			conns, err := api.Connections(ctx)
			if err != nil {
				return false, err.Error()
			}
			return shared && labelled && conns[to.ID].Connected,
				fmt.Sprintf("shared=%v label=%q connected=%v", shared, f.Label, conns[to.ID].Connected)
		})
	}
	WriteFile(t, filepath.Join(dirs[0], "a-after.txt"), "a2")
	// The window starts at reconnection and covers a few reconcile
	// intervals (notices offered and judged) plus the usual cut-off window.
	consistently(t, 3*reconcileEvery+2*cutOffWindow, "separate single-member pools", func() (bool, string) {
		for _, n := range c.Nodes {
			d := n.Pool("proj")
			if d.Status != "member" || d.Members != 1 || !slices.Equal(n.MemberIDs("proj"), []string{n.ID}) {
				return false, fmt.Sprintf("%s: status=%s members=%d", n.Name, d.Status, d.Members)
			}
		}
		return absent(t, "a-after.txt", dirs[1])
	})
	t.Logf("proxy bytes A<->B: %d before heal, %d at the end", before, link.AB.Bytes()+link.BA.Bytes())
	for _, d := range dirs {
		wantFile(t, filepath.Join(d, "a.txt"), "a")
		wantFile(t, filepath.Join(d, "b.txt"), "b")
	}
}

// ownRemoval returns the last `removed` event n wrote to its own log of the
// pool id.
func ownRemoval(t *testing.T, n *Node, id string) ledger.Event {
	t.Helper()
	logs, err := ledger.LoadDir(pool.CtlDir(filepath.Join(n.Home, "pools"), id))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range slices.Backward(logs[n.ID]) {
		if e.Type == ledger.TypeRemoved {
			return e
		}
	}
	t.Fatalf("%s: no removal in its own log of pool %s", n.Name, id)
	return ledger.Event{}
}

// ledgerOrder is the total order of ledger events: (lamport, device, seq).
func ledgerOrder(a, b ledger.Event) int {
	return cmp.Or(cmp.Compare(a.Lamport, b.Lamport), cmp.Compare(a.Device, b.Device), cmp.Compare(a.Seq, b.Seq))
}

// Scenario 10, concurrent variant: only the A–B link is cut, so both
// removals reach C. Normally the removal that sorts first in the ledger order
// wins. If the later one reaches C first and C reconciles in the gap, C stops
// sharing the control folder with the order winner and the first-arriving
// removal wins instead (controller ruling). Either way exactly one side
// survives, together with C, and nothing is lost.
func TestConcurrentMutualRemovalSeenByAll(t *testing.T) {
	c, _, dirs := memberPool(t, 3)
	A, B, C := c.Node(0), c.Node(1), c.Node(2)
	for i, d := range dirs {
		WriteFile(t, filepath.Join(d, fmt.Sprintf("base-%d.txt", i)), fmt.Sprint("base ", i))
	}
	WaitConverged(t, 90*time.Second, nil, dirs...)
	// B needs an own log to append without waiting on the sync gate.
	B.MustCLIRetry(60*time.Second, "device", "name", "laptop-B")
	id := A.Pool("proj").ID

	c.Link(0, 1).Cut()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, pair := range [][2]*Node{{A, B}, {B, A}} {
		wg.Go(func() { _, errs[i] = pair[0].CLI("pool", "remove", "proj", pair[1].ID[:8]) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	evA := ownRemoval(t, A, id)
	evB := ownRemoval(t, B, id)
	orderWinner, orderEvent := A, evA
	if ledgerOrder(evB, evA) < 0 {
		orderWinner, orderEvent = B, evB
	}
	t.Logf("removals: A %s lamport=%d seq=%d, B %s lamport=%d seq=%d; ledger-order winner %s",
		A.ID[:7], evA.Lamport, evA.Seq, B.ID[:7], evB.Lamport, evB.Seq, orderWinner.Name)

	Eventually(t, 120*time.Second, "exactly one of A/B removed", func() (bool, string) {
		a, b := A.Pool("proj"), B.Pool("proj")
		return (a.Status == "removed") != (b.Status == "removed"), "A=" + a.Status + " B=" + b.Status
	})
	survivor, loser, sDir, lDir := A, B, dirs[0], dirs[1]
	if A.Pool("proj").Status == "removed" {
		survivor, loser, sDir, lDir = B, A, dirs[1], dirs[0]
	}
	WaitMembers(t, []*Node{survivor, C}, "proj", 2, 90*time.Second)
	wantMembers(t, "proj", []*Node{survivor, C}, survivor, C)
	t.Logf("survivor %s is the ledger-order winner: %v", survivor.Name, survivor == orderWinner)
	if survivor != orderWinner {
		// Allowed only if C decided before the order winner's removal reached
		// it (C then stops sharing the control folder with that device).
		logs, err := ledger.LoadDir(pool.CtlDir(filepath.Join(C.Home, "pools"), id))
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(logs[orderWinner.ID], func(e ledger.Event) bool { return e.Seq == orderEvent.Seq && e.Type == ledger.TypeRemoved }) {
			t.Fatalf("C holds %s's removal (lamport %d, sorts first) but %s survived", orderWinner.Name, orderEvent.Lamport, survivor.Name)
		}
	}

	WriteFile(t, filepath.Join(lDir, "loser-after.txt"), "l")
	WriteFile(t, filepath.Join(sDir, "survivor-after.txt"), "s")
	WaitConverged(t, 60*time.Second, nil, sDir, dirs[2])
	consistently(t, cutOffWindow, "outcome is stable", func() (bool, string) {
		l, s, cc := loser.Pool("proj"), survivor.Pool("proj"), C.Pool("proj")
		if l.Status != "removed" || s.Status != "member" || cc.Status != "member" ||
			!slices.Equal(survivor.MemberIDs("proj"), C.MemberIDs("proj")) || s.Members != 2 {
			return false, fmt.Sprintf("loser=%s survivor=%s/%d C=%s/%d", l.Status, s.Status, s.Members, cc.Status, cc.Members)
		}
		if ok, why := absent(t, "survivor-after.txt", lDir); !ok {
			return false, why
		}
		return absent(t, "loser-after.txt", sDir, dirs[2])
	})
	for _, d := range dirs {
		for i := range dirs {
			wantFile(t, filepath.Join(d, fmt.Sprintf("base-%d.txt", i)), fmt.Sprint("base ", i))
		}
	}
	wantFile(t, filepath.Join(lDir, "loser-after.txt"), "l")
	wantFile(t, filepath.Join(dirs[2], "survivor-after.txt"), "s")
}
