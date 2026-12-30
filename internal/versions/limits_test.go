package versions

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	ct "github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// What a hub lists of its kept versions is what a device accepts, also at the
// limits; what is over them makes the list incomplete.
func TestKeptAtTheLimits(t *testing.T) {
	dir := newPool(t)
	deepest := strings.Repeat("d/", syncname.MaxLevels-1)
	write(t, dir, ".stversions/"+deepest+"f~20261009-100000.txt", "x", ct.T0)
	kept, incomplete, err := Kept(context.Background(), dir, model.SourceHub)
	if err != nil || incomplete || len(kept) != 1 || checkHubKept(kept[0]) != nil {
		t.Fatalf("%d %v %v", len(kept), incomplete, err)
	}
	write(t, dir, ".stversions/"+deepest+"d/f~20261009-100000.txt", "x", ct.T0)
	kept, incomplete, err = Kept(context.Background(), dir, model.SourceHub)
	if err != nil || !incomplete || len(kept) != 1 {
		t.Fatalf("%d %v %v", len(kept), incomplete, err)
	}
	for _, p := range []string{deepest + "d/f", strings.Repeat("n", syncname.MaxPath+1), "a\x00b"} {
		if checkHubKept(keptOn(p, 1, 0, 1, true)) == nil {
			t.Errorf("%.30q accepted", p)
		}
	}
	// the path fits, that of the version does not
	if v := keptOn(strings.Repeat("n", syncname.MaxPath), 1, 0, 1, true); checkHubKept(v) == nil {
		t.Error("long ID accepted")
	}
}

func TestRequestTooDeep(t *testing.T) {
	e := newExEnv(t)
	deep := strings.Repeat("d/", syncname.MaxLevels) + "d"
	_, err := e.s.Browse(context.Background(), model.BrowseRequest{Pool: "projects", Dir: deep})
	if model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
}

// same is what distinct has to find out, one by one.
func same(e, o fileEntry) bool {
	if e.Kind != o.Kind || e.Name != o.Name {
		return false
	}
	if e.Kind == model.KindLink {
		return e.target == o.target
	}
	return e.Size == o.Size && SameTime(e.Time, o.Time)
}

func TestDistinct(t *testing.T) {
	nanos := []int{0, 1, 999, 1000, 1001, 1999, 2000, 2500, 3001, 500_000_000, 999_999_000, 999_999_500, 999_999_999}
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 1))
		d, slow := newDistinct(), []fileEntry{}
		for range 60 {
			e := fileEntry{PathHistoryEntry: model.PathHistoryEntry{Kind: model.KindFile}}
			base := []int64{1_790_000_000, -5, -62167219200}[r.IntN(3)] // now, before 1970, the year 0
			e.Time = time.Unix(base+int64(r.IntN(3)), int64(nanos[r.IntN(len(nanos))])).UTC()
			e.Size, e.Name = int64(r.IntN(2)), []string{"", "copy"}[r.IntN(2)]
			if r.IntN(5) == 0 {
				e.Kind, e.target = model.KindLink, []string{"a", "b"}[r.IntN(2)]
			}
			isNew := !slices.ContainsFunc(slow, func(o fileEntry) bool { return same(e, o) })
			if got := d.add(e); got != isNew {
				t.Fatalf("seed %d: %v at %v, want %v", seed, got, e.Time, isNew)
			}
			if isNew {
				slow = append(slow, e)
			}
		}
	}
}

// A hub can name any number of versions of one file.
func TestHistoryOfManyVersions(t *testing.T) {
	e := newExEnv(t)
	kept := make([]model.KeptVersion, 150_000)
	for i := range kept {
		kept[i] = keptOn("a", 1, 0, 1, false)
		kept[i].Mtime = ct.T0.Add(time.Duration(i)*10*time.Microsecond + time.Microsecond)
	}
	e.hubSays(nil, kept...)
	start := time.Now()
	if v := e.history(t, "a", 0); len(v.Entries) != historyPage || !v.More {
		t.Fatal(len(v.Entries))
	}
	if v := e.history(t, "a", len(kept)-2); len(v.Entries) != 2 || v.More {
		t.Fatal(len(v.Entries))
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
}

// The loops over a list end with the request.
func TestExplorerEndsWithContext(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	var kept []model.KeptVersion
	for i := range 50 {
		l.Items = nil
		kept = append(kept, keptOn(fmt.Sprintf("k%d", i), 1, 0, 1, false))
	}
	items := ct.Reference().Items
	for _, its := range items {
		l.Add(its...)
		break
	}
	e.hubSays(l, kept...)
	p := model.BackupPool{ID: pid, Name: "projects", Path: e.dir, Member: true}
	c, err := e.s.content(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	li, err := e.s.lists(context.Background(), p, false)
	if err != nil {
		t.Fatal(err)
	}
	n := e.s.newNow(p, c, li)
	at := "backup:" + l.Archives[0].Name
	for name, f := range map[string]func(ctx context.Context) error{
		"candidates": func(ctx context.Context) error { _, err := n.candidates(ctx, matching("", "x")); return err },
		"state": func(ctx context.Context) error {
			_, err := e.s.browseState(ctx, p, li, "", inFolder(""), model.BrowseRequest{At: at, Deleted: true})
			return err
		},
		"folder": func(ctx context.Context) error {
			_, err := folderHistory(ctx, li.cat, "", nil, true)
			return err
		},
		"file": func(ctx context.Context) error {
			_, err := fileHistory(ctx, e.dir, "k1", nil, nil, li, newPast(li), nil)
			return err
		},
	} {
		ctx := &calls{context.Background(), 10}
		if err := f(ctx); !errors.Is(err, context.Canceled) || ctx.left < -3 {
			t.Errorf("%s: %v, looked %d times more", name, err, -ctx.left)
		}
	}
}

// The tar of a folder has a "/" more than its path in the list: the restore must
// take what the list may name.
func TestRestoreAtTheLimits(t *testing.T) {
	r := newRules(ExtractOptions{}, nil, nil)
	longest := strings.Repeat("n", syncname.MaxPath)
	for name, ok := range map[string]bool{"./" + longest + "/": true, longest: true, longest + "n": false} {
		if rel, why := r.admit(name, model.KindDir); (why == fine) != ok || ok && rel != longest {
			t.Errorf("%d bytes: %q", len(name), why)
		}
	}
}

// A time that cannot be sent is left empty; that says nothing about two entries
// being the same version.
func TestDistinctWithoutTime(t *testing.T) {
	d := newDistinct()
	e := fileEntry{PathHistoryEntry: model.PathHistoryEntry{Kind: model.KindFile, Size: 3}}
	for range 3 {
		if !d.add(e) {
			t.Fatal("an entry without a time was taken for a duplicate")
		}
	}
	dated := e
	dated.Time = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	if !d.add(dated) || d.add(dated) {
		t.Fatal("entries with a time")
	}
}
