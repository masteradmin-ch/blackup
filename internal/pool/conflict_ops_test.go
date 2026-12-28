package pool

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/history"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/syncthing/stfake"
)

// conflictEnv is a pool "p" with member "peer" and a conflicting file a.txt
// (copy from the peer), plus a counter for the OnConflictsChanged hook.
func conflictEnv(t *testing.T) (e *env, copy string, changed *atomic.Int32) {
	t.Helper()
	self, peer := testDevice(1), testDevice(2)
	e = newEnv(t, self)
	changed = &atomic.Int32{}
	e.m.d.OnConflictsChanged = func() { changed.Add(1) }
	createWithPeer(t, e, self, peer)
	dir := filepath.Join(e.home, "p")
	copy = "a.sync-conflict-20261010-120000-" + peer[:7] + ".txt"
	for name, body := range map[string]string{"a.txt": "current\n", copy: "copy\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return e, copy, changed
}

// counter is a version counter this many seconds after conflictEnv's copy was
// made (the time in its name).
func counter(after int64) string {
	return strconv.FormatInt(time.Date(2026, 10, 10, 12, 0, 0, 0, time.Local).Unix()+after, 10)
}

// setInUse lets Syncthing report a.txt as it is on disk, last modified by
// shortID; change (optional) then alters the record.
func setInUse(t *testing.T, e *env, shortID string, change func(*syncthing.FileInfo)) {
	t.Helper()
	info, err := os.Stat(filepath.Join(e.home, "p", "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	f := syncthing.FileInfo{ModifiedBy: shortID, Modified: info.ModTime(), Size: info.Size(),
		Version: []string{testDevice(1)[:7] + ":" + counter(5000), shortID + ":" + counter(-1)}}
	if change != nil {
		change(&f)
	}
	folder := DataFolderID(e.store.Pools()[0].ID) + "/"
	e.fake.LocalFileM[folder+"a.txt"] = f
	copies, err := filepath.Glob(filepath.Join(e.home, "p", "*.sync-conflict-*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range copies {
		e.fake.LocalFileM[folder+filepath.Base(c)] = syncthing.FileInfo{Version: []string{testDevice(1)[:7] + ":" + counter(0)}}
	}
}

func resolveReq(keep string, v model.ConflictsView) model.ResolveRequest {
	req := model.ResolveRequest{Keep: keep}
	for _, it := range v.Items {
		req.Items = append(req.Items, model.ResolveItem{Path: it.Path, Expect: model.ResolveExpect{Copy: it.Copy, Current: it.Current}})
	}
	return req
}

func TestManagerConflictsItems(t *testing.T) {
	e, copy, _ := conflictEnv(t)
	v, err := e.m.Conflicts(context.Background(), "p")
	if err != nil || len(v.Files) != 1 || len(v.Items) != 1 {
		t.Fatalf("view = %+v %v", v, err)
	}
	it := v.Items[0]
	if it.Path != copy || it.CurrentPath != "a.txt" || it.Origin != "peer" || !it.Regular || !it.Copy.Exists || !it.Current.Exists {
		t.Fatalf("item = %+v", it)
	}
}

// The device ID in a copy's name belongs to the version in use (Syncthing
// writes the winner's modifier there), so it names that one, and only while
// Syncthing's record still describes the file on disk.
func TestManagerConflictsInUseBy(t *testing.T) {
	peer, self := testDevice(2), testDevice(1)
	for name, tc := range map[string]struct {
		change func(*syncthing.FileInfo)
		fail   error
		want   string
	}{
		"unchanged":        {want: "peer"},
		"changed by other": {change: func(f *syncthing.FileInfo) { f.ModifiedBy = self[:7] }},
		"no modifier":      {change: func(f *syncthing.FileInfo) { f.ModifiedBy = "" }},
		"other size":       {change: func(f *syncthing.FileInfo) { f.Size++ }},
		"other mtime":      {change: func(f *syncthing.FileInfo) { f.Modified = f.Modified.Add(time.Second) }},
		"deleted":          {change: func(f *syncthing.FileInfo) { f.Deleted = true }},
		"invalid":          {change: func(f *syncthing.FileInfo) { f.Invalid = true }},
		// the winner itself put another version in place later
		"changed again by winner":    {change: func(f *syncthing.FileInfo) { f.Version = []string{peer[:7] + ":" + counter(1)} }},
		"changed when copy was made": {change: func(f *syncthing.FileInfo) { f.Version = []string{peer[:7] + ":" + counter(0)} }},
		"no version":                 {change: func(f *syncthing.FileInfo) { f.Version = nil }},
		"api error":                  {fail: errors.New("boom")},
	} {
		t.Run(name, func(t *testing.T) {
			e, copy, _ := conflictEnv(t)
			setInUse(t, e, peer[:7], tc.change)
			if tc.fail != nil {
				e.fake.Fail["LocalFile"] = tc.fail
			}
			v, err := e.m.Conflicts(context.Background(), "p")
			if err != nil || len(v.Items) != 1 || v.Items[0].InUseBy != tc.want {
				t.Fatalf("in use by %q, want %q (%+v %v)", v.Items[0].InUseBy, tc.want, v, err)
			}
			if tc.fail != nil {
				e.fake.Fail["LocalFile"] = tc.fail
			}
			d, err := e.m.ConflictDiff(context.Background(), "p", copy)
			if err != nil || d.Item.InUseBy != tc.want {
				t.Fatalf("diff: in use by %q, want %q (%v)", d.Item.InUseBy, tc.want, err)
			}
		})
	}
}

// Editing the copy later moves its record past any later change of the winner,
// which must not bring the name back (nor may a maker in another time zone).
func TestManagerConflictsInUseByEditedCopy(t *testing.T) {
	e, copy, _ := conflictEnv(t)
	peer := testDevice(2)[:7]
	setInUse(t, e, peer, func(f *syncthing.FileInfo) { f.Version = []string{peer + ":" + counter(1000)} })
	key := DataFolderID(e.store.Pools()[0].ID) + "/" + copy
	for _, at := range []int64{2000, 7200, -7200} {
		e.fake.LocalFileM[key] = syncthing.FileInfo{Version: []string{testDevice(1)[:7] + ":" + counter(at)}}
		v, err := e.m.Conflicts(context.Background(), "p")
		if err != nil || len(v.Items) != 1 || v.Items[0].InUseBy != "" {
			t.Fatalf("copy recorded %d s after: %+v %v", at, v, err)
		}
	}
}

// An ID that is no member, a file Syncthing does not know and a missing file
// in use have no name.
func TestManagerConflictsInUseByUnknown(t *testing.T) {
	e, copy, _ := conflictEnv(t)
	dir := filepath.Join(e.home, "p")
	noName := func(what string) {
		t.Helper()
		v, err := e.m.Conflicts(context.Background(), "p")
		if err != nil || len(v.Items) != 1 || v.Items[0].InUseBy != "" {
			t.Fatalf("%s: %+v %v", what, v, err)
		}
	}
	noName("unknown to Syncthing")
	setInUse(t, e, testDevice(2)[:7], nil)
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	noName("missing")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("current\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, copy), filepath.Join(dir, "a.sync-conflict-20261010-120000-ZZZZZZZ.txt")); err != nil {
		t.Fatal(err)
	}
	setInUse(t, e, "ZZZZZZZ", nil)
	noName("not a member")
}

func TestManagerConflictsLooksUpEachFileOnce(t *testing.T) {
	e, _, _ := conflictEnv(t)
	peer := testDevice(2)[:7]
	second := "a.sync-conflict-20261010-120005-" + peer + ".txt"
	if err := os.WriteFile(filepath.Join(e.home, "p", second), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	setInUse(t, e, peer, nil)
	before := len(e.fake.Calls)
	v, err := e.m.Conflicts(context.Background(), "p")
	if err != nil || len(v.Items) != 2 || v.Items[0].InUseBy != "peer" || v.Items[1].InUseBy != "peer" {
		t.Fatalf("view = %+v %v", v, err)
	}
	n := 0
	for _, c := range e.fake.Calls[before:] {
		if c == "LocalFile" {
			n++
		}
	}
	if n != 3 { // the file in use once, each copy once
		t.Fatalf("%d lookups, want 3", n)
	}
}

// failingLookups is a Syncthing whose file lookups fail (or hang until the
// caller's deadline).
type failingLookups struct {
	*stfake.Fake
	hang  bool
	calls int
}

func (f *failingLookups) LocalFile(ctx context.Context, _, _ string) (syncthing.FileInfo, bool, error) {
	f.calls++
	if f.hang {
		<-ctx.Done()
		return syncthing.FileInfo{}, false, ctx.Err()
	}
	return syncthing.FileInfo{}, false, errors.New("boom")
}

// A Syncthing that fails or hangs costs one lookup, never the listing.
func TestManagerConflictsSurviveSyncthing(t *testing.T) {
	old := inUseTimeout
	inUseTimeout = 50 * time.Millisecond
	t.Cleanup(func() { inUseTimeout = old })
	for _, hang := range []bool{false, true} {
		e, _, _ := conflictEnv(t)
		for name, body := range map[string]string{"b.txt": "b", "b.sync-conflict-20261010-120000-" + testDevice(2)[:7] + ".txt": "c"} {
			if err := os.WriteFile(filepath.Join(e.home, "p", name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		f := &failingLookups{Fake: e.fake, hang: hang}
		e.m.d.API = f
		v, err := e.m.Conflicts(context.Background(), "p")
		if err != nil || len(v.Items) != 2 || v.Items[0].InUseBy+v.Items[1].InUseBy != "" || f.calls != 1 {
			t.Fatalf("hang %v: %d lookups, %+v %v", hang, f.calls, v, err)
		}
	}
}

func TestManagerResolveWritesHistory(t *testing.T) {
	for _, tc := range []struct{ keep, note string }{{"current", "keep current"}, {"copy", "take copy"}} {
		t.Run(tc.keep, func(t *testing.T) {
			e, copy, _ := conflictEnv(t)
			ctx := context.Background()
			v, _ := e.m.Conflicts(ctx, "p")
			req := resolveReq(tc.keep, v)
			// a second item that is gone: skipped, no entry
			req.Items = append(req.Items, model.ResolveItem{Path: "gone.sync-conflict-20261010-120000-ABCDEFG.txt"})
			res, err := e.m.ResolveConflicts(ctx, "p", req)
			if err != nil || res.Resolved != 1 || res.Skipped != 1 || res.Items[0].Origin != "peer" {
				t.Fatalf("res = %+v %v", res, err)
			}
			hs, err := e.m.History(ctx, "p", model.HistoryQuery{})
			if err != nil || len(hs) != 1 {
				t.Fatalf("history = %+v %v", hs, err)
			}
			h := hs[0]
			if h.Action != history.ActionResolved || h.Path != "a.txt" || h.Origin != history.OriginLocal ||
				h.Device != testDevice(1) || h.Note != tc.note {
				t.Fatalf("entry = %+v (copy %s)", h, copy)
			}
		})
	}
}

func TestManagerResolveRefreshesWatch(t *testing.T) {
	e, _, changed := conflictEnv(t)
	ctx := context.Background()
	v, _ := e.m.Conflicts(ctx, "p")
	stale := resolveReq("current", v)
	stale.Items[0].Expect.Current.Size++
	if res, err := e.m.ResolveConflicts(ctx, "p", stale); err != nil || res.Resolved != 0 {
		t.Fatalf("stale: %+v %v", res, err)
	}
	if changed.Load() != 0 {
		t.Fatalf("hook called %d times for an all-skipped request", changed.Load())
	}
	if res, err := e.m.ResolveConflicts(ctx, "p", resolveReq("current", v)); err != nil || res.Resolved != 1 {
		t.Fatalf("resolve: %+v %v", res, err)
	}
	if changed.Load() != 1 {
		t.Fatalf("hook called %d times, want 1", changed.Load())
	}
}

func TestManagerConflictDiff(t *testing.T) {
	e, copy, _ := conflictEnv(t)
	d, err := e.m.ConflictDiff(context.Background(), "p", copy)
	if err != nil || !d.Text || len(d.Lines) == 0 || d.Item.Origin != "peer" {
		t.Fatalf("diff = %+v %v", d, err)
	}
}

func TestManagerConflictDiffUnknownPool(t *testing.T) {
	e, copy, _ := conflictEnv(t)
	ctx := context.Background()
	if _, err := e.m.ConflictDiff(ctx, "nope", copy); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("diff err = %v", err)
	}
	if _, err := e.m.ResolveConflicts(ctx, "nope", model.ResolveRequest{Keep: "current"}); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("resolve err = %v", err)
	}
}

func TestManagerResolveBadRequestIsUsage(t *testing.T) {
	e, _, changed := conflictEnv(t)
	if _, err := e.m.ResolveConflicts(context.Background(), "p", model.ResolveRequest{Keep: "both"}); model.KindOf(err) != model.KindUsage {
		t.Fatalf("err = %v", err)
	}
	if changed.Load() != 0 {
		t.Fatal("hook called for a bad request")
	}
}

func TestManagerConflictMethodsRefuseNonMemberPool(t *testing.T) {
	for _, status := range []store.Status{store.StatusJoining, store.StatusLeaving, store.StatusRemoved, store.StatusRejected} {
		t.Run(string(status), func(t *testing.T) {
			e, copy, _ := conflictEnv(t)
			p, err := e.store.Resolve("p")
			noErr(t, err)
			p.Status = status
			noErr(t, e.store.Put(p))
			ctx := context.Background()
			want := `not a member of pool "p"`
			_, err1 := e.m.Conflicts(ctx, "p")
			_, err2 := e.m.ConflictDiff(ctx, "p", copy)
			_, err3 := e.m.ResolveConflicts(ctx, "p", model.ResolveRequest{Keep: "current"})
			for _, err := range []error{err1, err2, err3} {
				if model.KindOf(err) != model.KindNotFound || err == nil || err.Error() != want {
					t.Fatalf("err = %v (%s), want not_found %q", err, model.KindOf(err), want)
				}
			}
		})
	}
}

// (n): resolves of one pool run one after the other, so a second request for
// the same copy sees the fresh state and reports not_found instead of an
// error from a half-done move.
func TestManagerResolveSerializedPerPool(t *testing.T) {
	for _, keep := range []string{"current", "copy"} {
		t.Run(keep, func(t *testing.T) {
			e, _, _ := conflictEnv(t)
			ctx := context.Background()
			v, _ := e.m.Conflicts(ctx, "p")
			req := resolveReq(keep, v)
			const n = 16
			results := make(chan model.ResolveItemResult, n)
			var wg sync.WaitGroup
			for range n {
				wg.Go(func() {
					res, err := e.m.ResolveConflicts(ctx, "p", req)
					if err != nil {
						t.Error(err)
						return
					}
					results <- res.Items[0]
				})
			}
			wg.Wait()
			close(results)
			resolved := 0
			for r := range results {
				switch {
				case r.Result == "resolved":
					resolved++
				case r.Reason != "not_found":
					t.Errorf("concurrent resolve: %+v", r)
				}
			}
			if resolved != 1 {
				t.Fatalf("resolved %d times", resolved)
			}
		})
	}
}
