package pool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/syncthing/stfake"
)

func files(prefix string, n int) []syncthing.NeedFile {
	out := make([]syncthing.NeedFile, n)
	for i := range out {
		out[i] = syncthing.NeedFile{Name: fmt.Sprintf("%s%04d", prefix, i), Size: 10}
	}
	return out
}

func TestPendingPagesThroughAllFiles(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	tick(t, e) // creates the data folder in Syncthing
	folder := DataFolderID(res.Pool.ID)
	e.fake.StatusM[folder] = syncthing.FolderStatus{State: "syncing", NeedTotalItems: 1203, NeedBytes: 12030}
	e.fake.NeedM[folder] = syncthing.NeedPage{Progress: files("p", 3), Queued: files("q", 200), Rest: files("r", 1000)}
	ctx := context.Background()
	all, err := e.m.Pending(ctx, "p", "", 0)
	noErr(t, err)
	if len(all.Files) != 1203 || all.Truncated || all.TotalItems != 1203 || all.TotalBytes != 12030 {
		t.Fatalf("all: %d files truncated=%v totals %d/%d", len(all.Files), all.Truncated, all.TotalItems, all.TotalBytes)
	}
	seen := map[string]bool{}
	for _, f := range all.Files {
		if seen[f.Path] {
			t.Fatalf("duplicate %s", f.Path)
		}
		seen[f.Path] = true
	}
	if all.Files[0].Group != "in progress" || all.Files[3].Group != "queued" || all.Files[1202].Group != "rest" {
		t.Fatalf("groups: %+v %+v %+v", all.Files[0], all.Files[3], all.Files[1202])
	}
	if all.Files[0].Path != "p0000" || all.Files[3].Path != "q0000" || all.Files[1202].Path != "r0999" {
		t.Fatalf("order: %s %s %s", all.Files[0].Path, all.Files[3].Path, all.Files[1202].Path)
	}
	first, err := e.m.Pending(ctx, "p", "", 100)
	noErr(t, err)
	if len(first.Files) != 100 || !first.Truncated || first.TotalItems != 1203 {
		t.Fatalf("limit 100: %d truncated=%v", len(first.Files), first.Truncated)
	}
	for i, f := range first.Files {
		if f.Path != all.Files[i].Path {
			t.Fatalf("limit 100: file %d is %s, want %s", i, f.Path, all.Files[i].Path)
		}
	}
	exact, err := e.m.Pending(ctx, "p", "", 1203)
	noErr(t, err)
	if exact.Truncated || len(exact.Files) != 1203 {
		t.Fatal("limit == total must not be truncated")
	}
	// A limit on a page boundary (pendingPageSize) cuts cleanly too.
	edge, err := e.m.Pending(ctx, "p", "", pendingPageSize)
	noErr(t, err)
	if len(edge.Files) != pendingPageSize || !edge.Truncated || edge.Files[pendingPageSize-1].Path != all.Files[pendingPageSize-1].Path {
		t.Fatalf("limit %d: %d truncated=%v", pendingPageSize, len(edge.Files), edge.Truncated)
	}
}

func TestPendingEmptyListIsNotNil(t *testing.T) {
	e := newEnv(t, testDevice(1))
	mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	tick(t, e)
	v, err := e.m.Pending(context.Background(), "p", "", 0)
	noErr(t, err)
	if v.Files == nil || len(v.Files) != 0 || v.Truncated || v.Pool != "p" {
		t.Fatalf("%+v", v)
	}
}

func TestPendingForMember(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	tick(t, e)
	folder := DataFolderID(res.Pool.ID)
	e.fake.CompletionM[folder+"/"+x] = syncthing.Completion{Completion: 50, NeedItems: 2, NeedBytes: 20}
	e.fake.RemoteNeedM[folder+"/"+x] = []syncthing.NeedFile{{Name: "a", Size: 10}, {Name: "b", Deleted: true}}
	v, err := e.m.Pending(context.Background(), "p", "hub", 0)
	noErr(t, err)
	if v.Device != x || v.DeviceName != "hub" || len(v.Files) != 2 || v.Files[1].Action != "delete" || v.Files[0].Action != "change" || v.TotalItems != 2 || v.TotalBytes != 20 {
		t.Fatalf("%+v", v)
	}
	if v.Files[0].Group != "" {
		t.Fatalf("remote need has no groups: %+v", v.Files[0])
	}
	if _, err := e.m.Pending(context.Background(), "p", "nobody", 0); model.KindOf(err) != model.KindUsage {
		t.Fatalf("unknown member: %v (%s)", err, model.KindOf(err))
	}
	// This device's own name or ID lists its own need, not remoteneed.
	self, err := e.m.Pending(context.Background(), "p", e.m.d.Self[:7], 0)
	noErr(t, err)
	if self.Device != "" {
		t.Fatalf("self: %+v", self)
	}
}

func TestPendingNotMember(t *testing.T) {
	e := newEnv(t, testDevice(1))
	_, code := newCode(t, testDevice(2))
	_, err := e.m.JoinPool(context.Background(), code, filepath.Join(e.home, "j"), "")
	noErr(t, err)
	if _, err := e.m.Pending(context.Background(), "projects", "", 0); model.KindOf(err) != model.KindConflict {
		t.Fatalf("err = %v", err)
	}
}

// TestPendingRefusesPausedOrHeld: a data folder Syncthing cannot report on
// or has paused, one blackup holds (no pool log) or pauses (overlapping
// pool folder), and a failing list request are refused with an explanation
// (exit 2), for this device and for a member alike. A pool whose own log is
// behind keeps syncing and is still listed.
func TestPendingRefusesPausedOrHeld(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	tick(t, e)
	folder := DataFolderID(res.Pool.ID)
	ctx := context.Background()
	refused := func(dev, what, wantText string) {
		t.Helper()
		e.fake.Calls = nil
		_, err := e.m.Pending(ctx, "p", dev, 0)
		if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), wantText) {
			t.Errorf("device %q, %s: %v (%s)", dev, what, err, model.KindOf(err))
		}
	}
	noListing := func(dev, what string) {
		t.Helper()
		if slices.Contains(e.fake.Calls, "Need") || slices.Contains(e.fake.Calls, "RemoteNeed") {
			t.Errorf("device %q, %s: refused request listed files: %v", dev, what, e.fake.Calls)
		}
	}
	logDir := filepath.Join(CtlDir(e.paths.PoolsDir, res.Pool.ID), ledger.LogDirName)
	for _, dev := range []string{"", "hub"} {
		e.fake.Fail["FolderStatus"] = errors.New("no such folder")
		refused(dev, "status error", "no such folder")
		noListing(dev, "status error")

		e.fake.StatusM[folder] = syncthing.FolderStatus{State: "paused"}
		refused(dev, "paused by Syncthing", "is paused")
		noListing(dev, "paused by Syncthing")
		e.fake.StatusM[folder] = syncthing.FolderStatus{State: "idle"}

		noErr(t, os.Rename(logDir, logDir+".bak")) // held: no pool log
		refused(dev, "held", "no pool log")
		noListing(dev, "held")
		noErr(t, os.Rename(logDir+".bak", logDir))

		inner := store.Pool{ID: "ffffffffffffffff", Name: "inner", Path: filepath.Join(e.home, "p", "sub"), Status: store.StatusMember}
		putPool(t, e, inner) // paused: folder overlaps another pool
		refused(dev, "overlap", "overlaps another pool")
		noListing(dev, "overlap")
		noErr(t, e.store.Delete(inner.ID))

		failing := "Need"
		if dev != "" {
			failing = "Completion"
			e.fake.Fail["Completion"] = errors.New("boom completion")
			refused(dev, "completion error", "boom completion")
			failing = "RemoteNeed"
		}
		e.fake.Fail[failing] = errors.New("boom list")
		refused(dev, "list error", "boom list")

		if _, err := e.m.Pending(ctx, "p", dev, 0); err != nil {
			t.Errorf("device %q, healthy: %v", dev, err)
		}
	}

	// Own log behind the mark: a pool problem, but syncing goes on.
	p, _ := e.store.Get(res.Pool.ID)
	p.OwnSeq += 100
	putPool(t, e, p)
	tick(t, e)
	e.m.mu.Lock()
	issues := slices.Clone(e.m.issues[res.Pool.ID])
	e.m.mu.Unlock()
	if len(issues) == 0 {
		t.Fatal("setup: own log behind reported no issue")
	}
	e.fake.NeedM[folder] = syncthing.NeedPage{Rest: files("r", 2)}
	for _, dev := range []string{"", "hub"} {
		if _, err := e.m.Pending(ctx, "p", dev, 0); err != nil {
			t.Errorf("device %q, own log behind: %v (issues %v)", dev, err, issues)
		}
	}
	if v, _ := e.m.Pending(ctx, "p", "", 0); len(v.Files) != 2 {
		t.Errorf("own log behind: %+v", v)
	}
}

// ignoresPaging answers every Need request with the same full first page,
// like a Syncthing that ignores the page parameter; with fresh set, every
// page holds new paths instead.
type ignoresPaging struct {
	*stfake.Fake
	fresh bool
	calls int
}

func (a *ignoresPaging) Need(_ context.Context, _ string, _, perPage int) (syncthing.NeedPage, error) {
	a.calls++
	prefix := "x"
	if a.fresh {
		prefix = fmt.Sprintf("page%d-", a.calls)
	}
	return syncthing.NeedPage{Rest: files(prefix, perPage)}, nil
}

func TestPendingStopsWhenPagingIsIgnored(t *testing.T) {
	e := newEnv(t, testDevice(1))
	mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	tick(t, e)
	api := &ignoresPaging{Fake: e.fake}
	e.m.d.API = api
	v, err := e.m.Pending(context.Background(), "p", "", 0)
	noErr(t, err)
	if len(v.Files) != pendingPageSize || v.Truncated || api.calls != 2 {
		t.Fatalf("%d files truncated=%v after %d requests", len(v.Files), v.Truncated, api.calls)
	}
}

func TestPendingMaxPagesIsTruncated(t *testing.T) {
	e := newEnv(t, testDevice(1))
	mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	tick(t, e)
	old := maxPendingPages
	maxPendingPages = 3
	t.Cleanup(func() { maxPendingPages = old })
	api := &ignoresPaging{Fake: e.fake, fresh: true}
	e.m.d.API = api
	v, err := e.m.Pending(context.Background(), "p", "", 0)
	noErr(t, err)
	if len(v.Files) != 3*pendingPageSize || !v.Truncated || api.calls != 3 {
		t.Fatalf("%d files truncated=%v after %d requests", len(v.Files), v.Truncated, api.calls)
	}
}

// P2-38b: a member's list is paged through RemoteNeed like this device's.
func TestPendingForMemberPagesThroughRemoteNeed(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	tick(t, e)
	folder := DataFolderID(res.Pool.ID)
	n := 2*pendingPageSize + 7
	e.fake.CompletionM[folder+"/"+x] = syncthing.Completion{Completion: 10, NeedItems: n, NeedBytes: int64(10 * n)}
	e.fake.RemoteNeedM[folder+"/"+x] = files("r", n)
	all, err := e.m.Pending(context.Background(), "p", "hub", 0)
	noErr(t, err)
	if len(all.Files) != n || all.Truncated || all.Files[n-1].Path != fmt.Sprintf("r%04d", n-1) {
		t.Fatalf("%d files, truncated=%v", len(all.Files), all.Truncated)
	}
	lim, err := e.m.Pending(context.Background(), "p", "hub", pendingPageSize+3)
	noErr(t, err)
	if len(lim.Files) != pendingPageSize+3 || !lim.Truncated {
		t.Fatalf("limit: %d files, truncated=%v", len(lim.Files), lim.Truncated)
	}
}
