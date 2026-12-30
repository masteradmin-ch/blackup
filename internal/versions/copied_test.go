package versions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	ct "github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// copyMade puts items into the pool as a copy at rel that was made just now.
func (e *exEnv) copyMade(t testing.TB, rel string, items ...borg.Item) {
	t.Helper()
	e.put(t, items...)
	e.s.copied.add(pid, rel, e.now)
}

// waits are the copies that are still remembered.
func (e *exEnv) waits() []string {
	e.s.copied.mu.Lock()
	defer e.s.copied.mu.Unlock()
	out := []string{}
	for rel := range e.s.copied.pools[pid] {
		out = append(out, rel)
	}
	slices.Sort(out)
	return out
}

func (e *exEnv) wantWaits(t *testing.T, want ...string) {
	t.Helper()
	if got := e.waits(); !slices.Equal(got, want) {
		t.Fatalf("remembered %q, want %q", got, want)
	}
}

func (e *exEnv) remove(t *testing.T, rel string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(e.dir, rel)); err != nil {
		t.Fatal(err)
	}
}

func wantSums(t *testing.T, v model.BrowseView, files int, bytes int64) {
	t.Helper()
	if v.Files != files || v.Bytes != bytes {
		t.Fatalf("%d files, %d bytes, want %d and %d", v.Files, v.Bytes, files, bytes)
	}
}

// Syncthing puts a big folder into its tree in parts. Until it is through, what
// the tree lacks of a copy comes from the disk, also in the sums above it.
func TestBrowseCopyHalfScanned(t *testing.T) {
	e := newExEnv(t)
	e.synced(t, ct.Folder("docs", 0), ct.File("docs/a", 1, 0))
	top, x, sub, y, z, deep, w := ct.Folder("docs/d_1", 0), ct.File("docs/d_1/x", 2, 0), ct.Folder("docs/d_1/sub", 0), ct.File("docs/d_1/sub/y", 4, 0),
		ct.File("docs/d_1/sub/z", 8, 0), ct.Folder("docs/d_1/deep", 0), ct.File("docs/d_1/deep/w", 16, 0)
	e.copyMade(t, "docs/d_1", top, x, sub, y, z, deep, w)
	check := func(when string) {
		t.Helper()
		t.Log(when)
		for _, deleted := range []bool{false, true} {
			v := e.browse(t, model.BrowseRequest{Deleted: deleted})
			wantRows(t, v, "dir docs here 5")
			wantSums(t, v, 5, 31)
			v = e.browse(t, model.BrowseRequest{Dir: "docs", Deleted: deleted})
			wantRows(t, v, "dir docs/d_1 here 4", "file docs/a here 1")
			wantSums(t, v, 5, 31)
			v = e.browse(t, model.BrowseRequest{Dir: "docs/d_1", Deleted: deleted})
			wantRows(t, v, "dir docs/d_1/deep here 1", "dir docs/d_1/sub here 2", "file docs/d_1/x here 2")
			wantSums(t, v, 4, 30)
			v = e.browse(t, model.BrowseRequest{Dir: "docs/d_1/sub", Deleted: deleted})
			wantRows(t, v, "file docs/d_1/sub/y here 4", "file docs/d_1/sub/z here 8")
			wantSums(t, v, 2, 12)
			v = e.browse(t, model.BrowseRequest{Dir: "docs/d_1/deep", Deleted: deleted})
			wantRows(t, v, "file docs/d_1/deep/w here 16")
			wantSums(t, v, 1, 16)
			v = e.browse(t, model.BrowseRequest{Search: "d_1/", Deleted: deleted})
			wantRows(t, v, "dir docs/d_1/deep here 1", "dir docs/d_1/sub here 2", "file docs/d_1/deep/w here 16", "file docs/d_1/x here 2", "file docs/d_1/sub/y here 4", "file docs/d_1/sub/z here 8")
			wantSums(t, v, 5, 31)
		}
	}
	check("not scanned")
	e.wantWaits(t, "docs/d_1")
	e.scanning = true
	e.treeOf = append(e.treeOf, top, x, sub, y)
	e.later()
	check("half")
	e.wantWaits(t, "docs/d_1")
	e.treeOf = append(e.treeOf, z, deep, w)
	e.later()
	check("complete, still busy")
	e.wantWaits(t)

	// Once it is idle, what it did not take is what the pool ignores.
	e.copyMade(t, "docs/e_1", ct.Folder("docs/e_1", 0), ct.File("docs/e_1/no", 1, 0), ct.File("docs/e_1/yes", 2, 0))
	e.treeOf = append(e.treeOf, ct.Folder("docs/e_1", 0), ct.File("docs/e_1/yes", 2, 0))
	e.later()
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "docs/e_1"}), "file docs/e_1/no here 1", "file docs/e_1/yes here 2")
	e.wantWaits(t, "docs/e_1")
	e.scanning = false
	e.later()
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "docs/e_1"}), "file docs/e_1/yes here 2")
	e.wantWaits(t)
}

// A tree from before a copy was made says nothing about it, though it can have
// its name: an earlier copy of the same version that was deleted.
func TestBrowseCopyOlderTree(t *testing.T) {
	e := newExEnv(t)
	top, x := ct.Folder("d_1", 0), ct.File("d_1/x", 1, 0)
	e.treeOf = []borg.Item{top, x}
	e.browse(t, model.BrowseRequest{})
	e.now = e.now.Add(time.Second)
	e.copyMade(t, "d_1", top, x)
	wantRows(t, e.browse(t, model.BrowseRequest{}), "dir d_1 here 1")
	e.wantWaits(t, "d_1")
}

// The window finds rows by their path: none may come twice, whatever is copied
// into what.
func TestBrowseCopyInCopy(t *testing.T) {
	for _, half := range []bool{false, true} {
		t.Run(fmt.Sprintf("half %v", half), func(t *testing.T) {
			e := newExEnv(t)
			top, x, sub, y := ct.Folder("d_1", 0), ct.File("d_1/x", 1, 0), ct.Folder("d_1/sub", 0), ct.File("d_1/sub/y", 2, 0)
			e.scanning = half
			if half {
				e.treeOf = []borg.Item{top, x}
			}
			e.copyMade(t, "d_1", top, x, sub, y)
			wantRows(t, e.browse(t, model.BrowseRequest{}), "dir d_1 here 2") // the copy was read from the disk now
			e.copyMade(t, "d_1/x_1", ct.File("d_1/x_1", 4, 0))
			e.copyMade(t, "d_1/sub_1", ct.Folder("d_1/sub_1", 0), ct.File("d_1/sub_1/y", 8, 0))
			e.copyMade(t, "d_1/sub/y_1", ct.File("d_1/sub/y_1", 16, 0))
			for range 2 {
				for _, deleted := range []bool{false, true} {
					v := e.browse(t, model.BrowseRequest{Deleted: deleted})
					wantRows(t, v, "dir d_1 here 5")
					wantSums(t, v, 5, 31)
					v = e.browse(t, model.BrowseRequest{Dir: "d_1", Deleted: deleted})
					wantRows(t, v, "dir d_1/sub here 2", "dir d_1/sub_1 here 1", "file d_1/x here 1", "file d_1/x_1 here 4")
					wantSums(t, v, 5, 31)
					wantRows(t, e.browse(t, model.BrowseRequest{Dir: "d_1/sub", Deleted: deleted}), "file d_1/sub/y here 2", "file d_1/sub/y_1 here 16")
					wantRows(t, e.browse(t, model.BrowseRequest{Dir: "d_1/sub_1", Deleted: deleted}), "file d_1/sub_1/y here 8")
					wantRows(t, e.browse(t, model.BrowseRequest{Search: "1", Deleted: deleted}), "dir d_1 here 5", "dir d_1/sub here 2", "dir d_1/sub_1 here 1",
						"file d_1/x here 1", "file d_1/x_1 here 4", "file d_1/sub/y here 2", "file d_1/sub_1/y here 8", "file d_1/sub/y_1 here 16")
				}
				e.later()
			}
		})
	}
}

// While the pool is paused its contents come from the disk, which says nothing
// about what Syncthing will know after resuming.
func TestBrowseCopyWhilePaused(t *testing.T) {
	e := newExEnv(t)
	e.synced(t, ct.File("a", 1, 0))
	e.treeErr = errors.New("paused")
	e.browse(t, model.BrowseRequest{})
	e.copyMade(t, "d_1", ct.Folder("d_1", 0), ct.File("d_1/x", 2, 0))
	for range 2 {
		v := e.browse(t, model.BrowseRequest{})
		wantRows(t, v, "dir d_1 here 1", "file a here 1")
		wantSums(t, v, 2, 3)
		e.later()
	}
	e.treeErr = nil // resumed, not scanned yet
	v := e.browse(t, model.BrowseRequest{})
	wantRows(t, v, "dir d_1 here 1", "file a here 1")
	wantSums(t, v, 2, 3)
	e.wantWaits(t, "d_1")
}

// A copy is read only for the folders whose rows it touches.
func TestBrowseCopyElsewhere(t *testing.T) {
	e := newExEnv(t)
	e.synced(t, ct.Folder("docs", 0), ct.Folder("pics", 0), ct.File("pics/p", 1, 0), ct.Folder("docs-old", 0))
	e.copyMade(t, "docs/d_1", ct.Folder("docs/d_1", 0), ct.Folder("docs/d_1/sub", 0), ct.File("docs/d_1/sub/x", 2, 0))
	read := func() int {
		c, err := e.s.content(context.Background(), model.BackupPool{ID: pid, Path: e.dir})
		if err != nil {
			t.Fatal(err)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.extra)
	}
	for _, x := range []struct {
		req  model.BrowseRequest
		want bool
	}{
		{model.BrowseRequest{Dir: "pics"}, false},
		{model.BrowseRequest{Dir: "docs-old"}, false},
		{model.BrowseRequest{Dir: "pics", Search: "x"}, false},
		{model.BrowseRequest{}, true},
		{model.BrowseRequest{Dir: "docs"}, true},
		{model.BrowseRequest{Dir: "docs/d_1/sub"}, true},
		{model.BrowseRequest{Search: "x"}, true},
	} {
		e.later()
		e.browse(t, x.req)
		if n := read(); n > 0 != x.want {
			t.Errorf("%+v: %d nodes read", x.req, n)
		}
	}
}

// What ends the memory of a copy that Syncthing does not take.
func TestBrowseCopyForgotten(t *testing.T) {
	file := func(e *exEnv, t *testing.T) { e.copyMade(t, "a_1", ct.File("a_1", 1, 0)) }
	for name, x := range map[string]struct {
		change func(t *testing.T, e *exEnv)
		want   []string
	}{
		"deleted": {func(t *testing.T, e *exEnv) { e.remove(t, "a_1") }, nil},
		"renamed": {func(t *testing.T, e *exEnv) {
			if err := os.Rename(filepath.Join(e.dir, "a_1"), filepath.Join(e.dir, "mine")); err != nil {
				t.Fatal(err)
			}
		}, nil},
		"ignored":            {func(_ *testing.T, e *exEnv) { e.files["a_1"] = syncthing.FileInfo{Ignored: true} }, nil},
		"still waiting":      {func(_ *testing.T, e *exEnv) { e.now = e.now.Add(waitAtMost) }, []string{"file a_1 here 1"}},
		"never taken":        {func(_ *testing.T, e *exEnv) { e.now = e.now.Add(waitAtMost + time.Second) }, nil},
		"never taken, busy":  {func(_ *testing.T, e *exEnv) { e.scanning, e.now = true, e.now.Add(2*waitAtMost) }, []string{"file a_1 here 1"}},
		"deleted, elsewhere": {func(t *testing.T, e *exEnv) { e.remove(t, "a_1"); e.synced(t, ct.Folder("z", 0)) }, []string{"dir z here 0"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newExEnv(t)
			file(e, t)
			wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), "file a_1 here 1")
			x.change(t, e)
			e.later()
			if strings.HasSuffix(name, "elsewhere") {
				e.browse(t, model.BrowseRequest{Dir: "z"})
				e.wantWaits(t)
			}
			if name == "still waiting" {
				e.now = e.now.Add(-time.Minute)
			}
			wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), x.want...)
			if (len(e.waits()) > 0) != slices.Contains(x.want, "file a_1 here 1") {
				t.Fatalf("remembered: %q", e.waits())
			}
		})
	}
}

// What the person deletes from a copy at once is no loss that a list tells of,
// and what they change shows as it is.
func TestBrowseCopyEdited(t *testing.T) {
	for _, half := range []bool{false, true} {
		e := newExEnv(t)
		top, x, y := ct.Folder("d_1", 0), ct.File("d_1/x", 1, 0), ct.File("d_1/y", 2, 0)
		e.scanning = half
		if half {
			e.treeOf = []borg.Item{top}
		}
		e.copyMade(t, "d_1", top, x, y)
		e.browse(t, model.BrowseRequest{Dir: "d_1"}) // read from the disk
		e.remove(t, "d_1/x")
		e.put(t, ct.File("d_1/y", 20, 5))
		for range 2 {
			wantRows(t, e.browse(t, model.BrowseRequest{Dir: "d_1", Deleted: true}), "file d_1/y here 20")
			wantRows(t, e.browse(t, model.BrowseRequest{Search: "d_1/", Deleted: true}), "file d_1/y here 20")
			e.later()
		}
	}
}

// Syncthing is asked about a copy, not about each file in it.
func TestBrowseCopyQuestions(t *testing.T) {
	e := newExEnv(t)
	items := []borg.Item{ct.Folder("d_1", 0)}
	for i := range 300 {
		items = append(items, ct.File(fmt.Sprintf("d_1/f%03d", i), 1, 0))
	}
	e.copyMade(t, "d_1", items...)
	if v := e.browse(t, model.BrowseRequest{Dir: "d_1"}); v.Total != 300 {
		t.Fatal(v.Total)
	}
	if len(e.asked) > 2 {
		t.Fatalf("%d questions", len(e.asked))
	}
}

func TestCopiedBounded(t *testing.T) {
	var c copied
	for i := range maxCopied + 10 {
		c.add(pid, fmt.Sprintf("f%05d", i), ct.T0.Add(time.Duration(i)*time.Second))
	}
	n := nowView{copied: c.waiting(pid, &content{fromDisk: true}, 0)}
	if len(n.copied) > maxCopied || !n.isCopied("f00000") || !n.isCopied("f01009") {
		t.Fatalf("%d: %v", len(n.copied), n.copied)
	}
}

// Folders take the place of what is in them, where that saves most.
func TestCopiedShorten(t *testing.T) {
	of := map[string]newcomer{"x/y": {number: 100}, "z": {number: 101, running: true}}
	for i := range 40 {
		of[fmt.Sprintf("a/b/%d", i)] = newcomer{number: i, last: fmt.Sprint(i), at: ct.T0.Add(time.Duration(i))}
	}
	shorten(of, 10)
	if len(of) != 3 || of["a/b"] != (newcomer{inPlace: true, number: 39, last: "39", at: ct.T0.Add(39)}) || of["x/y"].number != 100 || !of["z"].running {
		t.Fatalf("%v", of)
	}
	shorten(of, 2) // each alone in its folder
	if len(of) != 1 && len(of) != 2 {
		t.Fatalf("%v", of)
	}
	shorten(of, 1)
	if a := of[""]; len(of) != 1 || a.number != 101 || !a.running {
		t.Fatalf("%v", of)
	}
}

func TestBrowseCopiesAtOnce(t *testing.T) {
	e := newExEnv(t)
	e.scanning = true
	e.treeOf = []borg.Item{ct.Folder("d_1", 0)}
	e.copyMade(t, "d_1", ct.Folder("d_1", 0), ct.Folder("d_1/sub", 0), ct.File("d_1/sub/x", 1, 0))
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 10 {
				rel := fmt.Sprintf("d_1/sub/c%d-%d", i, j)
				if err := os.WriteFile(filepath.Join(e.dir, rel), []byte("x"), 0o644); err != nil {
					t.Error(err)
				}
				e.s.copied.add(pid, rel, e.now)
				for _, req := range []model.BrowseRequest{{}, {Dir: "d_1"}, {Dir: "d_1/sub"}, {Search: "c"}} {
					req.Pool = "projects"
					v, err := e.s.Browse(context.Background(), req)
					if err != nil {
						t.Error(err)
						return
					}
					seen := map[string]bool{}
					for _, r := range v.Entries {
						if seen[r.Path] {
							t.Errorf("%s twice", r.Path)
						}
						seen[r.Path] = true
					}
					if (req.Dir == "d_1/sub" || req.Search != "") && !seen[rel] {
						t.Errorf("%+v without %s", req, rel)
					}
				}
			}
		})
	}
	wg.Wait()
	wantRows(t, e.browse(t, model.BrowseRequest{}), "dir d_1 here 81")
}

// The first list for each content while a big copy waits.
func BenchmarkCopied(b *testing.B) {
	for _, files := range []int{28_000, 200_000} {
		e := newExEnv(b)
		e.scanning = true
		e.synced(b, ct.Folder("docs", 0), ct.Folder("pics", 0))
		e.put(b, ct.Folder("docs/d_1", 0))
		e.treeOf = append(e.treeOf, ct.Folder("docs/d_1", 0))
		for i := range files {
			dir := fmt.Sprintf("docs/d_1/%03d", i/100)
			if i%100 == 0 {
				e.put(b, ct.Folder(dir, 0))
				if i < files/2 {
					e.treeOf = append(e.treeOf, ct.Folder(dir, 0))
				}
			}
			f := ct.File(fmt.Sprintf("%s/f%02d", dir, i%100), 0, 0)
			if err := os.WriteFile(filepath.Join(e.dir, f.Path), nil, 0o644); err != nil {
				b.Fatal(err)
			}
			if i < files/2 {
				e.treeOf = append(e.treeOf, f)
			}
		}
		e.s.copied.add(pid, "docs/d_1", e.now)
		for _, x := range []struct {
			name string
			req  model.BrowseRequest
		}{{"elsewhere", model.BrowseRequest{Dir: "pics"}}, {"pool", model.BrowseRequest{}}, {"copy", model.BrowseRequest{Dir: "docs/d_1"}},
			{"inside", model.BrowseRequest{Dir: "docs/d_1/000"}}, {"search", model.BrowseRequest{Search: "f07"}}} {
			b.Run(fmt.Sprintf("%d/%s", files, x.name), func(b *testing.B) {
				ctx, p := context.Background(), model.BackupPool{ID: pid, Name: "projects", Path: e.dir, Member: true}
				for b.Loop() {
					b.StopTimer()
					e.later()
					if _, err := e.s.content(ctx, p); err != nil { // the tree itself is not what is measured
						b.Fatal(err)
					}
					b.StartTimer()
					e.browse(b, x.req)
				}
			})
			b.Run(fmt.Sprintf("%d/%s again", files, x.name), func(b *testing.B) {
				e.browse(b, x.req)
				for b.Loop() {
					e.browse(b, x.req)
				}
			})
		}
	}
}

// The folder of the original can be made again only for the copy. This device
// may never have had it, so that Syncthing knows nothing of it.
func TestBrowseCopyInNewFolder(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.Folder("old", 0), ct.Folder("old/in", 0), ct.File("old/in/a", 1, 0))
	l.Add()
	e.hubSays(l)
	e.put(t, ct.File("old/other", 8, 0)) // could be ignored
	e.copyMade(t, "old/in/a_1", ct.File("old/in/a_1", 1, 0))
	if v := e.browse(t, model.BrowseRequest{}); len(v.Entries) != 1 || v.Entries[0].Path != "old" {
		t.Fatalf("%q", rows(v))
	}
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "old"}), "dir old/in here 1")
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "old/in"}), "file old/in/a_1 here 1")
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "a_1"}), "file old/in/a_1 here 1")
}

// Two lists can read a copy from the disk at the same time. The reading that
// began first may end last; it must not hide what the other one found.
func TestBrowseCopyReadingsOverlap(t *testing.T) {
	e := newExEnv(t)
	e.scanning = true
	e.copyMade(t, "d_1", ct.Folder("d_1", 0), ct.Folder("d_1/sub", 0), ct.File("d_1/sub/x", 1, 0))
	walked, goOn := make(chan struct{}), make(chan struct{})
	var begun atomic.Int32
	walkFolder = func(ctx context.Context, poolDir, dir string) ([]*node, error) {
		below, err := diskNodes(ctx, poolDir, dir)
		if begun.Add(1) == 1 {
			close(walked)
			<-goOn
		}
		return below, err
	}
	t.Cleanup(func() { walkFolder = diskNodes })
	older := make(chan error, 1)
	go func() {
		_, err := e.s.Browse(context.Background(), model.BrowseRequest{Pool: "projects"})
		older <- err
	}()
	<-walked
	e.copyMade(t, "d_1/sub/x_1", ct.File("d_1/sub/x_1", 2, 0))
	check := func(when string) {
		t.Helper()
		t.Log(when)
		v := e.browse(t, model.BrowseRequest{})
		wantRows(t, v, "dir d_1 here 2")
		wantSums(t, v, 2, 3)
		wantRows(t, e.browse(t, model.BrowseRequest{Dir: "d_1/sub"}), "file d_1/sub/x here 1", "file d_1/sub/x_1 here 2")
		wantRows(t, e.browse(t, model.BrowseRequest{Search: "x_1"}), "file d_1/sub/x_1 here 2")
	}
	check("the older reading still runs") // and holds nobody up
	close(goOn)
	if err := <-older; err != nil {
		t.Fatal(err)
	}
	check("the older reading has ended")
}
