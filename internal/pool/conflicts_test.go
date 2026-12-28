package pool

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestConflictCountsCountsMemberPools(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, "")
	dir := filepath.Join(e.home, "p")
	for _, d := range []string{"sub", ".stversions"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"a.sync-conflict-20261010-120000-ABCDEFG.txt", "a.sync-conflict-20261010-130000-ABCDEFG.txt", filepath.Join("sub", "Ü.sync-conflict-20261010-120000-ABCDEFG.md"),
		filepath.Join(".stversions", "b.sync-conflict-20261010-120000-ABCDEFG.txt")} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.m.ConflictCounts(context.Background())
	if err != nil || len(got) != 1 || got[id] != (model.ConflictCount{Copies: 3, Files: 2}) {
		t.Fatalf("counts = %v %v, want {%s: 3 copies of 2 files}", got, err, id)
	}
	d, err := e.m.ShowPool(context.Background(), "p")
	if err != nil || d.Conflicts != 3 || d.ConflictFiles != 2 {
		t.Fatalf("pool: %d copies of %d files, %v", d.Conflicts, d.ConflictFiles, err)
	}
	v, err := e.m.Conflicts(context.Background(), "p")
	if err != nil || v.FileCount != 2 || v.KeepVersionsS != DefaultKeepVersionsS {
		t.Fatalf("view: %+v %v", v, err)
	}
}

func TestConflictCountsSkipsUnreadableFolderAndStopsOnCancel(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	createWithPeer(t, e, self, "")
	got, err := e.m.ConflictCounts(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("no conflict copies: %v %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.m.ConflictCounts(ctx); err == nil {
		t.Fatal("cancelled context must stop the walk")
	}
	if err := os.RemoveAll(filepath.Join(e.home, "p")); err != nil {
		t.Fatal(err)
	}
	got, err = e.m.ConflictCounts(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("missing folder: %v %v", got, err)
	}
}

// The walk itself honours ctx (P-I8): a shutdown must not wait for a whole
// walk of a big pool.
func TestConflictFilesStopsWhenCancelled(t *testing.T) {
	root := t.TempDir()
	for i := range 3 {
		if err := os.MkdirAll(filepath.Join(root, string(rune('a'+i))), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := conflictFiles(ctx, root); err != context.Canceled {
		t.Fatalf("walk with a cancelled context: %v", err)
	}
}

// A conflict copy Syncthing is still downloading sits in a hidden temp file
// (".syncthing.<name>.tmp", "~syncthing~<name>.tmp" on some systems); it is
// not a conflict copy yet and must not be listed or counted.
func TestConflictFilesSkipsSyncthingTempFiles(t *testing.T) {
	root := t.TempDir()
	copyName := "a.sync-conflict-20261104-142004-TENUFD2.txt"
	for _, f := range []string{copyName, ".syncthing." + copyName + ".tmp", "~syncthing~" + copyName + ".tmp"} {
		if err := os.WriteFile(filepath.Join(root, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := conflictFiles(context.Background(), root)
	if err != nil || len(got) != 1 || got[0] != copyName {
		t.Fatalf("conflictFiles = %v %v, want [%s]", got, err, copyName)
	}
}

// Security I1/M1: a conflict copy of one of Syncthing's own files (a peer's
// ".stignore.sync-conflict-…", or a temp name as current) is never listed or
// counted, so the GUI never offers to take it.
func TestConflictFilesSkipsCopiesOfInternalFiles(t *testing.T) {
	root := t.TempDir()
	keep := "a.sync-conflict-20261104-142004-TENUFD2.txt"
	sub := "sub/.stignore.sync-conflict-20261104-142004-TENUFD2" // only the root .stignore is Syncthing's
	for _, f := range []string{keep, sub, ".stignore.sync-conflict-20261104-142004-TENUFD2",
		".syncthing.a.tmp.sync-conflict-20261104-142004-TENUFD2", "~syncthing~a.tmp.sync-conflict-20261104-142004-TENUFD2"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := conflictFiles(context.Background(), root)
	if err != nil || len(got) != 2 || got[0] != keep || got[1] != sub {
		t.Fatalf("conflictFiles = %v %v, want [%s %s]", got, err, keep, sub)
	}
}
