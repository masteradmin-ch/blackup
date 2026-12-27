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
