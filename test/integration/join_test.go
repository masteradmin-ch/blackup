//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/pool"
)

// Scenario 1: B joins a pool into a folder that does not exist yet.
func TestJoinEmptyFolder(t *testing.T) {
	c := NewCluster(t, 2)
	c.StartAll()
	A, B := c.Node(0), c.Node(1)
	dirA, code := c.CreatePool(A, "proj")
	WriteFile(t, filepath.Join(dirA, "a.txt"), "hallo")
	WriteFile(t, filepath.Join(dirA, "sub", "Übersicht ä.txt"), "umlaut")
	WriteFile(t, filepath.Join(dirA, "node_modules", "x.js"), "ignored")
	WriteFile(t, filepath.Join(dirA, ".git", "HEAD"), "ref: refs/heads/main\n")

	dirB := c.Join(B, code, "proj")
	WaitMembers(t, c.Nodes, "proj", 2, 90*time.Second)
	want := []string{A.ID, B.ID}
	slices.Sort(want)
	for _, n := range c.Nodes {
		if got := n.MemberIDs("proj"); !slices.Equal(got, want) {
			t.Fatalf("%s: members %v, want %v", n.Name, got, want)
		}
		var shown []string // without the flag they are stored with
		for _, l := range pool.DefaultIgnores {
			shown = append(shown, strings.TrimPrefix(l, "(?d)"))
		}
		if got := n.Pool("proj").Ignores; !slices.Equal(got, shown) {
			t.Fatalf("%s: ignores %v, want defaults %v", n.Name, got, shown)
		}
	}

	WaitConverged(t, 90*time.Second, []string{"node_modules"}, dirA, dirB)
	if ReadFile(t, filepath.Join(dirB, "sub", "Übersicht ä.txt")) != "umlaut" {
		t.Fatal("umlaut file content differs")
	}
	if _, err := os.Stat(filepath.Join(dirB, "node_modules")); !os.IsNotExist(err) {
		t.Fatalf("ignored folder was synced (stat err: %v)", err)
	}
	if ReadFile(t, filepath.Join(dirB, ".git", "HEAD")) == "" {
		t.Fatal(".git must be synced")
	}

	// Other direction, and B's own Syncthing must apply the ignores too:
	// node_modules/y.js is written before from-b.txt, so once from-b.txt
	// arrived at A, y.js was scanned (and must have been ignored).
	WriteFile(t, filepath.Join(dirB, "node_modules", "y.js"), "ignored on B")
	WriteFile(t, filepath.Join(dirB, "from-b.txt"), "b")
	WaitConverged(t, 60*time.Second, []string{"node_modules"}, dirA, dirB)
	if ReadFile(t, filepath.Join(dirA, "from-b.txt")) != "b" {
		t.Fatal("file from B did not reach A")
	}
	if _, err := os.Stat(filepath.Join(dirA, "node_modules", "y.js")); !os.IsNotExist(err) {
		t.Fatalf("B's ignored file reached A (stat err: %v)", err)
	}

	if l := c.Link(0, 1); l.AB.Bytes()+l.BA.Bytes() == 0 {
		t.Fatal("no traffic went through the test proxies")
	}
}
