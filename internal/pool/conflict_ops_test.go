package pool

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/history"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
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
				h.Device != testDevice(1) || h.Note != tc.note+"; copy from peer" {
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
