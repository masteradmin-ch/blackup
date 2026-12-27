//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/pool"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/testnet"
)

// twoMemberPool starts two nodes, creates pool "proj" on node 0, joins
// node 1 and waits until both see two members. It returns the cluster and
// the pool folders of node 0 and node 1.
func twoMemberPool(t *testing.T) (*Cluster, string, string) {
	t.Helper()
	c := NewCluster(t, 2)
	c.StartAll()
	dirA, code := c.CreatePool(c.Node(0), "proj")
	dirB := c.Join(c.Node(1), code, "proj")
	WaitMembers(t, c.Nodes, "proj", 2, 90*time.Second)
	return c, dirA, dirB
}

// randomFile writes size random bytes to path, creating parent dirs.
func randomFile(t *testing.T, path string, size int) {
	t.Helper()
	b := make([]byte, size)
	rand.Read(b)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// syncthingAPI returns a REST client for n's Syncthing. The daemon passes
// the GUI unix socket on the command line and the API key via the
// environment (see internal/syncthing.Supervisor.runOnce); both are readable
// in /proc because the test runs as the same user.
func syncthingAPI(t *testing.T, n *Node) *syncthing.Client {
	t.Helper()
	pid := n.SyncthingPID()
	read := func(file string) []string {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/%s", pid, file))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(string(b), "\x00")
	}
	find := func(list []string, prefix string) string {
		for _, s := range list {
			if v, ok := strings.CutPrefix(s, prefix); ok {
				return v
			}
		}
		t.Fatalf("syncthing %d of node %s: no %s", pid, n.Name, prefix)
		return ""
	}
	sock, ok := strings.CutPrefix(find(read("cmdline"), "--gui-address="), "unix://")
	if !ok {
		t.Fatalf("syncthing %d of node %s: GUI address is not a unix socket", pid, n.Name)
	}
	key := find(read("environ"), "STGUIAPIKEY=")
	return syncthing.NewUnixClient(sock, func() string { return key })
}

// scanNow makes n's Syncthing rescan the data folder of poolName and
// returns once the scan is done, so local changes are in its index.
func scanNow(t *testing.T, n *Node, poolName string) {
	t.Helper()
	folder := pool.DataFolderID(n.Pool(poolName).ID)
	if err := syncthingAPI(t, n).Scan(context.Background(), folder); err != nil {
		t.Fatalf("scan %s on %s: %v", folder, n.Name, err)
	}
}

// waitOnline waits until every node sees want other members of poolName
// online. After a Cut the partition itself is already guaranteed by the
// proxies; waiting for online=0 only confirms that Syncthing noticed. A
// poll only counts while the daemon could reach its Syncthing (state is not
// "unknown"), since a failed connection query would also read as 0 online.
func waitOnline(t *testing.T, nodes []*Node, poolName string, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for _, n := range nodes {
		Eventually(t, time.Until(deadline), fmt.Sprintf("%s sees %d online in %s", n.Name, want, poolName), func() (bool, string) {
			d, err := n.TryPool(poolName)
			if err != nil {
				return false, err.Error()
			}
			return d.Online == want && d.State != "unknown", fmt.Sprintf("online=%d state=%s", d.Online, d.State)
		})
	}
}

// assertConflicts checks the conflict count every node reports for poolName.
func assertConflicts(t *testing.T, nodes []*Node, poolName string, want int) {
	t.Helper()
	for _, n := range nodes {
		if d := n.Pool(poolName); d.Conflicts != want || d.ConflictsError != "" {
			t.Errorf("%s: conflicts=%d (err %q), want %d", n.Name, d.Conflicts, d.ConflictsError, want)
		}
	}
}

// Scenario 6: both sides change things while disconnected.
func TestOfflineDrift(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A, B := c.Node(0), c.Node(1)
	for _, f := range []string{"same.txt", "del.txt", "ren.txt"} {
		WriteFile(t, filepath.Join(dirA, f), "base-"+f)
	}
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
	if ReadFile(t, filepath.Join(dirB, "ren.txt")) != "base-ren.txt" {
		t.Fatal("base files did not reach B")
	}

	c.Link(0, 1).Cut()
	waitOnline(t, c.Nodes, "proj", 0, 60*time.Second)
	now := time.Now()
	WriteFile(t, filepath.Join(dirA, "only-a.txt"), "a")
	WriteFile(t, filepath.Join(dirB, "only-b.txt"), "b")
	WriteFileAt(t, filepath.Join(dirA, "same.txt"), "A-edit", now.Add(-time.Minute))
	WriteFileAt(t, filepath.Join(dirB, "same.txt"), "B-edit", now)
	if err := os.Remove(filepath.Join(dirA, "del.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dirB, "ren.txt"), filepath.Join(dirB, "ren2.txt")); err != nil {
		t.Fatal(err)
	}
	// Both sides index their changes while still offline.
	scanNow(t, A, "proj")
	scanNow(t, B, "proj")
	c.Link(0, 1).Restore()
	waitOnline(t, c.Nodes, "proj", 1, 90*time.Second)

	WaitConverged(t, 120*time.Second, nil, dirA, dirB)
	tree := Tree(t, dirA)
	var conflicts []string
	for p := range tree {
		if strings.HasPrefix(p, "same.sync-conflict-") {
			conflicts = append(conflicts, p)
		}
	}
	if len(conflicts) != 1 || ReadFile(t, filepath.Join(dirA, conflicts[0])) != "A-edit" {
		t.Fatalf("want exactly one conflict copy of same.txt holding A-edit, tree: %v", tree)
	}
	want := map[string]string{
		"same.txt":   "B-edit", // newer edit wins
		conflicts[0]: "A-edit", // older edit kept
		"only-a.txt": "a",
		"only-b.txt": "b",
		"ren2.txt":   "base-ren.txt",
	}
	if len(tree) != len(want) {
		t.Errorf("tree %v, want exactly %v", tree, want)
	}
	for _, dir := range []string{dirA, dirB} {
		for f, content := range want {
			if _, ok := tree[f]; !ok {
				t.Errorf("%s missing", f)
			} else if got := ReadFile(t, filepath.Join(dir, f)); got != content {
				t.Errorf("%s: %s = %q, want %q", dir, f, got, content)
			}
		}
	}
	for _, gone := range []string{"del.txt", "ren.txt"} {
		if _, ok := tree[gone]; ok {
			t.Errorf("%s should be gone", gone)
		}
	}
	assertConflicts(t, c.Nodes, "proj", 1)
}

// Scenario 7: connection drops in the middle of a large file.
func TestInterruptedLargeTransfer(t *testing.T) {
	const size = 64 << 20
	c, dirA, dirB := twoMemberPool(t)
	link := c.Link(0, 1)
	traffic := func() int64 { return link.AB.Bytes() + link.BA.Bytes() }
	link.SetRate(4 << 20) // 4 MiB/s -> 64 MiB take ~16 s
	src := filepath.Join(dirA, "big.bin")
	base := traffic()
	randomFile(t, src, size)
	wantHash, err := hashFile(src)
	if err != nil {
		t.Fatal(err)
	}

	final := filepath.Join(dirB, "big.bin")
	temp := filepath.Join(dirB, ".syncthing.big.bin.tmp")
	for i, cutAfter := range []int64{10 << 20, 25 << 20, 40 << 20} {
		Eventually(t, 120*time.Second, fmt.Sprintf("transfer passes %d MiB before cut %d", cutAfter>>20, i+1), func() (bool, string) {
			sent := traffic() - base
			return sent >= cutAfter, fmt.Sprintf("%d MiB through the link", sent>>20)
		})
		link.Cut()
		waitOnline(t, c.Nodes, "proj", 0, 60*time.Second)
		if _, err := os.Stat(final); !os.IsNotExist(err) {
			t.Fatalf("cut %d: big.bin visible on B mid-transfer (stat err: %v)", i+1, err)
		}
		if _, err := os.Stat(temp); err != nil {
			t.Fatalf("cut %d: no partial temp file on B: %v", i+1, err)
		}
		link.Restore()
	}
	link.SetRate(0)

	WaitConverged(t, 180*time.Second, nil, dirA, dirB)
	if got, err := hashFile(final); err != nil || got != wantHash {
		t.Fatalf("big.bin on B: hash %s (err %v), want %s", got, err, wantHash)
	}
	// Resuming reuses the blocks already in the temp file; restarting from
	// scratch after each cut would send about 10+25+40+64 = 139 MiB.
	sent := traffic() - base
	t.Logf("%d MiB through the link for a %d MiB file with 3 cuts", sent>>20, size>>20)
	if sent > size*3/2 {
		t.Errorf("%d MiB went through the link for a %d MiB file: transfer did not resume", sent>>20, size>>20)
	}
	assertConflicts(t, c.Nodes, "proj", 0)
}

// arrivals is what watchArrivals saw: the final number of files and how many
// polls found more files than the poll before.
type arrivals struct{ files, bursts int }

// watchArrivals polls the glob pattern until ctx ends.
func watchArrivals(ctx context.Context, pattern string) arrivals {
	var a arrivals
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	for {
		m, _ := filepath.Glob(pattern) // only fails on a malformed pattern
		if len(m) > a.files {
			a.files = len(m)
			a.bursts++
		}
		select {
		case <-ctx.Done():
			return a
		case <-tick.C:
		}
	}
}

// Scenario 8: flapping network while many files change.
func TestFlappingNetwork(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	// Window sizes follow Syncthing 2.1.3's dialer (lib/connections):
	// after a drop it force-redials at once (at most 3 times per 2 min),
	// otherwise its connection loop dials at most every 5 s
	// (minConnectionLoopSleep), whatever reconnectionIntervalS says. A
	// redial that lands in a down window therefore delays the next attempt
	// by about 5 s. Measured: with 2 s up windows the nodes never reconnected
	// in 30 s; with 6 s up windows connections lasted only 1-2 s and in one
	// of three runs no file got through in 45 s. With 1 s down / 10 s up the
	// nodes reconnect in the up windows with several seconds left for index
	// and file exchange (5 runs: files arrived in 7-10 separate bursts), and
	// each cut still drops a live connection while files keep changing.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	flapped := make(chan struct{})
	go func() {
		defer close(flapped)
		testnet.Flap(ctx, c.Link(0, 1), time.Second, 10*time.Second)
	}()
	// Prove that syncing happens while the link flaps (not only after it
	// settles): count A's files that reach B before the flapping ends.
	midFlap := make(chan arrivals, 1)
	go func() { midFlap <- watchArrivals(ctx, filepath.Join(dirB, "d*", "f*.txt")) }()

	want := map[string]string{}
	write := func(dir, rel, content string) {
		WriteFile(t, filepath.Join(dir, rel), content)
		want[rel] = content
	}
	for i := range 200 {
		write(dirA, filepath.Join(fmt.Sprintf("d%02d", i%20), fmt.Sprintf("f%03d.txt", i)), fmt.Sprint(i))
		if i%10 == 0 {
			write(dirB, fmt.Sprintf("b%03d.txt", i), fmt.Sprint(i))
			// Deliberate pacing, not a sync wait: spreads the changes
			// across several down and up windows of the flapping link
			// (20 pauses of 2.5 s cover most of the 60 s of flapping).
			time.Sleep(2500 * time.Millisecond)
		}
	}
	// Change and delete files that may already have been synced while the
	// link keeps flapping: B edits its own files, A deletes some of its own.
	for i := 0; i < 200; i += 20 {
		write(dirB, fmt.Sprintf("b%03d.txt", i), fmt.Sprintf("v2-%d", i))
		rel := filepath.Join(fmt.Sprintf("d%02d", (i+5)%20), fmt.Sprintf("f%03d.txt", i+5))
		if err := os.Remove(filepath.Join(dirA, rel)); err != nil {
			t.Fatal(err)
		}
		delete(want, rel)
	}
	<-flapped
	got := <-midFlap
	t.Logf("during flapping %d of A's files reached B, in %d separate bursts", got.files, got.bursts)
	if got.files == 0 {
		t.Fatal("no file reached B while the link was flapping: sync only happened after it settled")
	}
	if got.bursts < 2 {
		t.Fatal("files reached B in a single burst only: sync did not resume across link drops")
	}

	WaitConverged(t, 180*time.Second, nil, dirA, dirB)
	for _, dir := range []string{dirA, dirB} {
		tree := Tree(t, dir)
		if len(tree) != len(want) {
			t.Errorf("%s: %d files, want %d", dir, len(tree), len(want))
		}
		for rel, content := range want {
			b, err := os.ReadFile(filepath.Join(dir, rel))
			if err != nil || !bytes.Equal(b, []byte(content)) {
				t.Errorf("%s: %s = %q (err %v), want %q", dir, rel, b, err, content)
			}
		}
	}
	assertConflicts(t, c.Nodes, "proj", 0)
}
