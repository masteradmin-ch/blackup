package versions

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	ct "github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// Browse and history say the same of a path.
func TestHistoryAgreesWithBrowse(t *testing.T) {
	for seed := range uint64(40) {
		rng := rand.New(rand.NewPCG(seed, 180))
		e := newExEnv(t)
		l := ct.Random(seed, 12)
		last := l.Items[l.Archives[len(l.Archives)-1].Name]
		inState := map[string]bool{} // folders that a state has
		var paths []string
		for _, a := range l.Archives {
			for _, it := range l.Items[a.Name] {
				if it.Type == "d" {
					inState[it.Path] = true
				}
				if it.Type != "p" {
					paths = append(paths, it.Path)
				}
			}
		}
		slices.Sort(paths)
		// Of the last state most is still here, unless the folder is gone.
		gone := map[string]bool{}
		var here []borg.Item
		slices.SortFunc(last, func(a, b borg.Item) int { return strings.Compare(a.Path, b.Path) })
		for _, it := range last {
			if it.Type == "p" {
				continue
			}
			if gone[parentOf(it.Path)] || rng.IntN(4) == 0 {
				gone[it.Path] = true
				continue
			}
			here = append(here, it)
		}
		e.synced(t, here...)
		// Versions kept here and on the hub, also of what no state has.
		var kept []model.KeptVersion
		for i := range 12 {
			p := paths[rng.IntN(len(paths))]
			if rng.IntN(3) == 0 {
				p = fmt.Sprintf("only/kept%d/f", i)
			}
			minute := rng.IntN(20 * 60)
			if rng.IntN(2) == 0 {
				kept = append(kept, keptOn(p, 1, 0, minute, false))
			} else {
				write(t, e.dir, ".stversions/"+VersionName(p, ct.T0.Add(time.Duration(minute)*time.Minute)), "x", ct.T0)
			}
		}
		if seed%4 == 3 {
			l, inState = nil, nil // no backup
		}
		e.hubSays(l, kept...)
		var walk func(dir string)
		walk = func(dir string) {
			for _, x := range e.browse(t, model.BrowseRequest{Dir: dir, Deleted: true}).Entries {
				v := e.history(t, x.Path, 0)
				if v.Kind != x.Kind {
					t.Errorf("seed %d: %s %q (%s), in its history %s", seed, x.Kind, x.Path, x.Status, v.Kind)
				}
				if x.Status == model.StatusDeleted && len(v.Entries) == 0 && (x.Kind != model.KindDir || inState[x.Path]) {
					t.Errorf("seed %d: no history of the deleted %s %q", seed, x.Kind, x.Path)
				}
				if x.Kind == model.KindDir {
					walk(x.Path)
				}
			}
		}
		walk("")
	}
}

// A folder of the last backup became a file, which was deleted since.
func TestHistoryOfAFolderThatBecameAFile(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.Folder("p", 0), ct.File("p/x", 5, 0))
	e.hubSays(l)
	write(t, e.dir, ".stversions/p~20261230-100000", "x", ct.T0)
	wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), "file p deleted 1")
	if v := e.history(t, "p", 0); v.Kind != model.KindFile || len(v.Entries) != 1 || v.Entries[0].ID != "local:p~20261230-100000" {
		t.Fatalf("%q", lines(v))
	}
	e.hubSays(nil) // without a backup a folder is known from what was in it
	write(t, e.dir, ".stversions/d/f~20261230-100000", "x", ct.T0)
	e.later()
	wantLines(t, e.history(t, "d", 0), "dir")
	wantLines(t, e.history(t, "never", 0), "missing")
}

// A path is found in the other Unicode form, too; the exact one wins.
func TestExplorerOtherForm(t *testing.T) {
	nfd, nfc := "Mu\u0308ll", "M\u00fcll"
	ask := func(e *exEnv, at string) (string, []string, string) {
		v, err := e.s.Browse(context.Background(), model.BrowseRequest{Pool: "projects", Dir: nfc, At: at, Deleted: true})
		if err != nil {
			t.Fatal(err)
		}
		h, err := e.s.PathHistory(context.Background(), model.PathHistoryRequest{Pool: "projects", Path: nfc})
		if err != nil || h.Path != v.Dir {
			t.Fatalf("%q %q %v", h.Path, v.Dir, err)
		}
		return v.Dir, rows(v), h.Kind
	}
	for name, set := range map[string]func(e *exEnv){
		"here":            func(e *exEnv) { e.synced(t, ct.Folder(nfd, 0), ct.File(nfd+"/f", 1, 0)) },
		"in a state":      func(e *exEnv) { l := &ct.Lists{}; l.Add(ct.Folder(nfd, 0), ct.File(nfd+"/f", 1, 0)); e.hubSays(l) },
		"kept here":       func(e *exEnv) { write(t, e.dir, ".stversions/"+nfd+"/f~20261230-100000", "x", ct.T0) },
		"kept on the hub": func(e *exEnv) { e.hubSays(nil, keptOn(nfd+"/f", 1, 0, 1, false)) },
	} {
		e := newExEnv(t)
		set(e)
		if dir, got, kind := ask(e, ""); dir != nfd || len(got) != 1 || !strings.HasPrefix(got[0], "file "+nfd+"/f ") || kind != model.KindDir {
			t.Errorf("%s: %q %q %s", name, dir, got, kind)
		}
		if name == "in a state" {
			if dir, got, _ := ask(e, "backup:"+ct.Archive(1).Name); dir != nfd || len(got) != 1 {
				t.Errorf("%s, then: %q %q", name, dir, got)
			}
		}
	}
	e := newExEnv(t)
	e.synced(t, ct.Folder(nfd, 0), ct.File(nfd+"/f", 1, 0), ct.Folder(nfc, 0))
	if dir, got, _ := ask(e, ""); dir != nfc || len(got) != 0 {
		t.Errorf("both: %q %q", dir, got)
	}
	if dir, _, kind := ask(newExEnv(t), ""); dir != nfc || kind != model.KindMissing {
		t.Errorf("neither: %q %s", dir, kind)
	}
}

// What was read of a pool does not stay in memory when nobody asks any more.
func TestContentIsReleased(t *testing.T) {
	old := releaseAfter
	releaseAfter = 200 * time.Millisecond
	t.Cleanup(func() { releaseAfter = old })
	e := newExEnv(t)
	e.synced(t, ct.File("a", 1, 0))
	e.browse(t, model.BrowseRequest{})
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		e.s.contents.mu.Lock()
		n := len(e.s.contents.pools)
		e.s.contents.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still there")
		}
	}
	e.browse(t, model.BrowseRequest{})
	if e.loads != 2 {
		t.Fatal(e.loads)
	}
}
