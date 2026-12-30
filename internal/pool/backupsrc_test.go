package pool

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

func TestBackupPoolsLastChangeAndComplete(t *testing.T) {
	e := newEnv(t, testDevice(1))
	started := e.clock.Now()
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	tick(t, e)
	folder := DataFolderID(res.Pool.ID)
	e.fake.StatusM[folder] = syncthing.FolderStatus{State: "idle"}
	ps, err := e.m.BackupPools(context.Background())
	if err != nil || len(ps) != 1 {
		t.Fatalf("%+v %v", ps, err)
	}
	p := ps[0]
	if p.ID != res.Pool.ID || p.Name != "p" || !p.Member || !p.Complete || !p.LastChange.Equal(started) {
		t.Fatalf("%+v", p)
	}
	e.clock.Advance(time.Hour)
	e.m.RecordChanges([]syncthing.Event{change("LocalChangeDetected", folder, "a", "added", "", e.clock.Now())})
	e.fake.StatusM[folder] = syncthing.FolderStatus{State: "syncing", NeedTotalItems: 3}
	ps, _ = e.m.BackupPools(context.Background())
	if !ps[0].LastChange.Equal(e.clock.Now()) || ps[0].Complete {
		t.Fatalf("%+v", ps[0])
	}
	e.clock.Advance(time.Hour)
	e.m.RecordGap("restart")
	ps, _ = e.m.BackupPools(context.Background())
	if !ps[0].LastChange.Equal(e.clock.Now()) {
		t.Fatalf("gap must count as change: %+v", ps[0])
	}
	e.fake.StatusM[folder] = syncthing.FolderStatus{State: "idle", NeedTotalItems: 1}
	if ps, _ := e.m.BackupPools(context.Background()); ps[0].Complete {
		t.Fatal("needed items left: not complete")
	}
}

func TestIsMemberAndPoolsOf(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x, y := testDevice(2), testDevice(3)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "lap"})
	if !e.m.IsMember(res.Pool.ID, x) || e.m.IsMember(res.Pool.ID, y) || e.m.IsMember("zzzzzzzz", x) {
		t.Fatal("IsMember")
	}
	if got := e.m.PoolsOf(x); len(got) != 1 || got[0] != res.Pool.ID {
		t.Fatalf("%v", got)
	}
	if got := e.m.PoolsOf(y); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestDevicesSeen(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "lap"})
	seen := time.Date(2026, 9, 20, 8, 0, 0, 0, time.UTC)
	e.fake.Stats[x] = syncthing.DeviceStat{LastSeen: seen}
	devs, err := e.m.DevicesSeen(context.Background())
	if err != nil || len(devs) != 1 || devs[0].Device != x || devs[0].Name != "lap" || devs[0].LastSeen == nil ||
		!devs[0].LastSeen.Equal(seen) || devs[0].Online || len(devs[0].Pools) != 1 {
		t.Fatalf("%+v %v", devs, err)
	}
	e.fake.Conns[x] = syncthing.Connection{Connected: true}
	devs, _ = e.m.DevicesSeen(context.Background())
	if !devs[0].Online {
		t.Fatal("online")
	}
}

// A device that left or was removed is no member any more: it must not pass
// the hub's restore check (spec §7a.6).
func TestIsMemberAndPoolsOfExcludeLeftAndRemoved(t *testing.T) {
	e := newEnv(t, testDevice(1))
	left, removed, stays := testDevice(2), testDevice(3), testDevice(4)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	id := res.Pool.ID
	for _, d := range []string{left, removed, stays} {
		appendAs(t, e, id, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: d, Name: "n" + d[:1]})
	}
	appendAs(t, e, id, left, ledger.TypeLeft, nil)
	appendAs(t, e, id, e.m.d.Self, ledger.TypeRemoved, ledger.RemovedData{Device: removed})
	for _, d := range []string{left, removed} {
		if e.m.IsMember(id, d) {
			t.Fatalf("%s must not be a member", d)
		}
		if got := e.m.PoolsOf(d); len(got) != 0 {
			t.Fatalf("PoolsOf(%s) = %v", d, got)
		}
	}
	if !e.m.IsMember(id, stays) || !slices.Equal(e.m.PoolsOf(stays), []string{id}) {
		t.Fatal("the remaining member must still count")
	}
}

// A pool that is not locally `member` (joining, leaving, removed, ...) never
// vouches for anyone, even if its ledger lists the device.
func TestIsMemberAndPoolsOfIgnoreNonMemberPools(t *testing.T) {
	for _, status := range []store.Status{store.StatusJoining, store.StatusLeaving, store.StatusRemoved, store.StatusRejected} {
		t.Run(string(status), func(t *testing.T) {
			e := newEnv(t, testDevice(1))
			x := testDevice(2)
			res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
			id := res.Pool.ID
			appendAs(t, e, id, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "lap"})
			if !e.m.IsMember(id, x) {
				t.Fatal("precondition: member pool")
			}
			p, ok := e.store.Get(id)
			if !ok {
				t.Fatal("pool missing")
			}
			p.Status = status
			noErr(t, e.store.Put(p))
			if e.m.IsMember(id, x) {
				t.Fatal("IsMember must be false for a non-member pool")
			}
			if got := e.m.PoolsOf(x); len(got) != 0 {
				t.Fatalf("PoolsOf = %v", got)
			}
		})
	}
}

func TestMemberPoolsAsksNoSyncthing(t *testing.T) {
	e := newEnv(t, testDevice(1))
	in := mustCreate(t, e, "p", filepath.Join(e.home, "p")).Pool.ID
	p, _ := e.store.Get(mustCreate(t, e, "q", filepath.Join(e.home, "q")).Pool.ID)
	p.Status = store.StatusLeaving
	noErr(t, e.store.Put(p))
	e.fake.Calls = nil
	if got := e.m.MemberPools(); !slices.Equal(got, []string{in}) {
		t.Fatalf("%v, want %v", got, in)
	}
	if len(e.fake.Calls) != 0 {
		t.Fatalf("asked Syncthing: %v", e.fake.Calls)
	}
}

func TestBackupPoolsNonMemberPoolAsksNoSyncthing(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	p, _ := e.store.Get(res.Pool.ID)
	p.Status = store.StatusLeaving
	noErr(t, e.store.Put(p))
	e.fake.StatusM[DataFolderID(p.ID)] = syncthing.FolderStatus{State: "idle"}
	e.fake.Calls = nil
	ps, err := e.m.BackupPools(context.Background())
	if err != nil || len(ps) != 1 {
		t.Fatalf("%+v %v", ps, err)
	}
	if ps[0].Member || ps[0].Complete {
		t.Fatalf("%+v", ps[0])
	}
	if slices.Contains(e.fake.Calls, "FolderStatus") {
		t.Fatalf("FolderStatus must not be called: %v", e.fake.Calls)
	}
}

func TestBackupPoolsFolderStatusErrorIsNotComplete(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	e.fake.StatusM[DataFolderID(res.Pool.ID)] = syncthing.FolderStatus{State: "idle"}
	e.fake.Fail["FolderStatus"] = errors.New("boom")
	ps, err := e.m.BackupPools(context.Background())
	if err != nil || len(ps) != 1 {
		t.Fatalf("%+v %v", ps, err)
	}
	if !ps[0].Member || ps[0].Complete {
		t.Fatalf("a status error means not complete: %+v", ps[0])
	}
}

func TestDeviceName(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "lap"})
	if got := e.m.DeviceName(x); got != "lap" {
		t.Fatalf("%q", got)
	}
	if got := e.m.DeviceName(testDevice(3)); got != "" {
		t.Fatalf("%q", got)
	}
}

// A name the device set itself wins over one another member recorded when
// admitting it, whatever the pool order (G6 review M2).
func TestDeviceNamePrefersSelfSetName(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	first := mustCreate(t, e, "a", filepath.Join(e.home, "a")).Pool.ID
	second := mustCreate(t, e, "b", filepath.Join(e.home, "b")).Pool.ID
	appendAs(t, e, first, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "told-by-other"})
	appendAs(t, e, second, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "told-by-other"})
	appendAs(t, e, second, x, ledger.TypeRenamed, ledger.RenamedData{Name: "mine"})
	if got := e.m.DeviceName(x); got != "mine" {
		t.Fatalf("%q, want the self-set name", got)
	}
}

// P3-56c: a pool whose ledger cannot be read is skipped with a warning.
func TestDevicesSeenLogsUnreadableLedger(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	breakLedger(t, e, res.Pool.ID)
	buf := captureLog(e)
	devs, err := e.m.DevicesSeen(context.Background())
	if err != nil || len(devs) != 0 {
		t.Fatalf("%+v %v", devs, err)
	}
	if !strings.Contains(buf.String(), "cannot read the pool ledger to list devices seen") {
		t.Fatalf("no warning:\n%s", buf)
	}
}

func TestPoolTreeAndFile(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	tick(t, e)
	id, folder, ctx := res.Pool.ID, DataFolderID(res.Pool.ID), context.Background()
	e.fake.TreeM[folder] = []syncthing.TreeEntry{{Name: "a", Type: "file"}}
	for _, x := range []struct {
		fs   syncthing.FolderStatus
		want bool
	}{
		{syncthing.FolderStatus{GlobalFiles: 2, GlobalDirectories: 1, GlobalSymlinks: 1, LocalFiles: 2, LocalDirectories: 1, LocalSymlinks: 1}, false},
		{syncthing.FolderStatus{GlobalFiles: 2, LocalFiles: 1}, true},
		{syncthing.FolderStatus{GlobalDirectories: 2, LocalDirectories: 1}, true},
		{syncthing.FolderStatus{GlobalSymlinks: 2, LocalSymlinks: 1}, true},
		{syncthing.FolderStatus{GlobalFiles: 2, LocalFiles: 2, NeedTotalItems: 1}, true},
	} {
		e.fake.StatusM[folder] = x.fs
		tr, err := e.m.PoolTree(ctx, id)
		if err != nil || len(tr.Entries) != 1 || tr.MayHaveIgnored != x.want {
			t.Fatalf("%+v: %+v %v", x.fs, tr, err)
		}
	}
	// The times are cut to the second: only a second that is over says that
	// nothing went on while the tree was read.
	now := time.Now()
	for _, x := range []struct {
		state   string
		changed time.Time
		want    bool
	}{
		{"idle", now.Add(-time.Minute), true},
		{"scanning", now.Add(-time.Minute), false},
		{"error", now.Add(-time.Minute), false},
		{"idle", now.Truncate(time.Second), false},
		{"idle", now.Add(time.Minute), false},
		{"idle", time.Time{}, false}, // it has not begun
	} {
		e.fake.StatusM[folder] = syncthing.FolderStatus{State: x.state, StateChanged: x.changed}
		if tr, err := e.m.PoolTree(ctx, id); err != nil || tr.Idle != x.want {
			t.Fatalf("%+v: %+v %v", x, tr, err)
		}
	}
	e.fake.StatusM[folder] = syncthing.FolderStatus{}
	e.fake.Fail["FolderStatus"] = errors.New("x")
	if tr, err := e.m.PoolTree(ctx, id); err != nil || !tr.MayHaveIgnored {
		t.Fatalf("%+v %v", tr, err)
	}
	e.fake.LocalFileM[folder+"/a"] = syncthing.FileInfo{Size: 3}
	if fi, ok, err := e.m.PoolFile(ctx, id, "a"); err != nil || !ok || fi.Size != 3 {
		t.Fatalf("%+v %v %v", fi, ok, err)
	}
	if _, ok, err := e.m.PoolFile(ctx, id, "b"); err != nil || ok {
		t.Fatalf("%v %v", ok, err)
	}
	if _, err := e.m.SetIgnores(ctx, "p", []string{"!/a/b", "/a"}); err != nil {
		t.Fatal(err)
	}
	if tr, err := e.m.PoolTree(ctx, id); err != nil || !slices.Equal(tr.Ignores, []string{"!/a/b", "/a"}) {
		t.Fatalf("%+v %v", tr, err)
	}
	e.fake.Fail["Browse"] = errors.New("x")
	if tr, err := e.m.PoolTree(ctx, id); err == nil || len(tr.Ignores) != 2 {
		t.Fatalf("%+v %v", tr, err)
	}
	delete(e.fake.Fail, "Browse")
	if _, err := e.m.PoolTree(ctx, "nope"); err == nil {
		t.Fatal("a tree of no pool")
	}
	e.m.d.Paused = func() bool { return true }
	n := len(e.fake.Calls)
	_, err := e.m.PoolTree(ctx, id)
	_, _, ferr := e.m.PoolFile(ctx, id, "a")
	if !errors.Is(err, model.ErrPaused) || !errors.Is(ferr, model.ErrPaused) || len(e.fake.Calls) != n {
		t.Fatal(err, ferr)
	}
}

func TestBackupPoolsKeepVersions(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	keep := func() int {
		t.Helper()
		ps, err := e.m.BackupPools(context.Background())
		if err != nil || len(ps) != 1 {
			t.Fatalf("%+v %v", ps, err)
		}
		return ps[0].KeepVersionsS
	}
	if got := keep(); got != DefaultKeepVersionsS {
		t.Errorf("not set: %d", got)
	}
	p, _ := e.m.d.Store.Get(res.Pool.ID)
	off := 0
	p.KeepVersionsS = &off
	if err := e.m.d.Store.Put(p); err != nil {
		t.Fatal(err)
	}
	if got := keep(); got != 0 {
		t.Errorf("off: %d", got)
	}
}
