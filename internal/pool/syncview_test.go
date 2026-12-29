package pool

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

func syncEnv(t *testing.T) (e *env, id, x, y string) {
	t.Helper()
	e = newEnv(t, testDevice(1))
	x, y = testDevice(2), testDevice(3)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	id = res.Pool.ID
	appendAs(t, e, id, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	appendAs(t, e, id, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: y, Name: "lap"})
	appendAs(t, e, id, x, ledger.TypeAddressesSet, ledger.AddressesData{Addresses: []string{"tcp://hub:1"}})
	return e, id, x, y
}

func countCalls(calls []string, name string) int {
	n := 0
	for _, c := range calls {
		if c == name {
			n++
		}
	}
	return n
}

func TestShowPoolMemberSync(t *testing.T) {
	e, id, x, y := syncEnv(t)
	seen := time.Date(2026, 9, 28, 14, 2, 0, 0, time.UTC)
	e.fake.Conns[y] = syncthing.Connection{Connected: true}
	e.fake.Stats[x] = syncthing.DeviceStat{LastSeen: seen}
	e.fake.Stats[y] = syncthing.DeviceStat{LastSeen: time.Unix(0, 0).UTC()} // Syncthing's "never"
	e.fake.CompletionM[DataFolderID(id)+"/"+x] = syncthing.Completion{Completion: 97.5, NeedItems: 3, NeedBytes: 12000}
	e.fake.CompletionM[DataFolderID(id)+"/"+y] = syncthing.Completion{Completion: 100}
	e.fake.Calls = nil
	d, err := e.m.ShowPool(context.Background(), "p")
	noErr(t, err)
	if n := countCalls(e.fake.Calls, "Completion"); n != 2 {
		t.Fatalf("Completion called %d times, want once per other member (2)", n)
	}
	byDev := map[string]int{}
	for i, mv := range d.MemberList {
		byDev[mv.Device] = i
	}
	hub, lap, me := d.MemberList[byDev[x]], d.MemberList[byDev[y]], d.MemberList[byDev[e.m.d.Self]]
	if hub.Online || hub.LastSeen == nil || !hub.LastSeen.Equal(seen) || hub.Completion == nil || *hub.Completion != 97.5 || hub.NeedFiles != 3 || hub.NeedBytes != 12000 {
		t.Fatalf("hub = %+v", hub)
	}
	if len(hub.Addresses) != 1 || hub.Addresses[0] != "tcp://hub:1" {
		t.Fatalf("hub addresses = %v", hub.Addresses)
	}
	if !lap.Online || lap.LastSeen != nil || lap.Completion == nil || *lap.Completion != 100 || lap.Addresses == nil || len(lap.Addresses) != 0 {
		t.Fatalf("lap = %+v", lap)
	}
	if !me.Self || me.Online || me.Completion != nil || me.LastSeen != nil || me.NeedFiles != 0 || me.Addresses == nil || len(me.Addresses) != 0 {
		t.Fatalf("self = %+v", me)
	}
	if d.OtherMembers != 2 || d.MembersSynced != 1 {
		t.Fatalf("summary synced %d/%d", d.MembersSynced, d.OtherMembers)
	}
}

// Spec §4.2: this device's own entry stays empty, even when it announced
// addresses in the ledger.
func TestShowPoolSelfAddressesEmpty(t *testing.T) {
	e, id, _, _ := syncEnv(t)
	appendAs(t, e, id, e.m.d.Self, ledger.TypeAddressesSet, ledger.AddressesData{Addresses: []string{"tcp://me:1"}})
	d, err := e.m.ShowPool(context.Background(), "p")
	noErr(t, err)
	for _, mv := range d.MemberList {
		if mv.Self && len(mv.Addresses) != 0 {
			t.Fatalf("self addresses = %v, want []", mv.Addresses)
		}
	}
}

func TestShowPoolMemberSyncCompletionError(t *testing.T) {
	e, id, x, y := syncEnv(t)
	e.fake.CompletionM[DataFolderID(id)+"/"+y] = syncthing.Completion{Completion: 100}
	e.fake.Fail["Completion"] = errors.New("boom") // fails the first call only (x sorts first)
	d, err := e.m.ShowPool(context.Background(), "p")
	noErr(t, err)
	for _, mv := range d.MemberList {
		if mv.Device == x && mv.Completion != nil {
			t.Fatalf("completion after API error = %v", *mv.Completion)
		}
		if mv.Device == y && (mv.Completion == nil || *mv.Completion != 100) {
			t.Fatalf("other member lost its completion: %+v", mv)
		}
	}
	if d.MembersSynced != 1 || d.OtherMembers != 2 {
		t.Fatalf("summary synced %d/%d", d.MembersSynced, d.OtherMembers)
	}
}

func TestShowPoolMemberSyncStatsAndFolderErrors(t *testing.T) {
	e, id, x, _ := syncEnv(t)
	e.fake.Stats[x] = syncthing.DeviceStat{LastSeen: time.Date(2026, 9, 28, 14, 2, 0, 0, time.UTC)}
	e.fake.CompletionM[DataFolderID(id)+"/"+x] = syncthing.Completion{Completion: 100}
	e.fake.Fail["DeviceStats"] = errors.New("boom")
	e.fake.Fail["FolderStatus"] = errors.New("boom")
	d, err := e.m.ShowPool(context.Background(), "p")
	noErr(t, err)
	if d.State != "unknown" || d.MembersSynced != 1 || d.OtherMembers != 2 {
		t.Fatalf("summary = %+v", d.PoolSummary)
	}
	for _, mv := range d.MemberList {
		if mv.Device == x && (mv.LastSeen != nil || mv.Completion == nil) {
			t.Fatalf("hub = %+v", mv)
		}
	}
}

// A failed question must not turn "seen yesterday" or "not known" into
// "never seen": the last answer stays, and never_seen is only said when
// Syncthing said so.
func TestLastSeenSurvivesAFailedQuestion(t *testing.T) {
	e, _, x, y := syncEnv(t)
	member := func(dev string) model.MemberView {
		t.Helper()
		d, err := e.m.ShowPool(context.Background(), "p")
		noErr(t, err)
		for _, mv := range d.MemberList {
			if mv.Device == dev {
				return mv
			}
		}
		t.Fatalf("no member %s", dev)
		return model.MemberView{}
	}
	e.fake.Fail["DeviceStats"] = errors.New("boom")
	if mv := member(y); mv.LastSeen != nil || mv.NeverSeen {
		t.Fatalf("nothing known yet: %+v", mv)
	}
	delete(e.fake.Fail, "DeviceStats")
	seen := time.Date(2026, 9, 28, 14, 2, 0, 0, time.UTC)
	e.fake.Stats[x] = syncthing.DeviceStat{LastSeen: seen}
	e.fake.Stats[y] = syncthing.DeviceStat{LastSeen: time.Unix(0, 0).UTC()}
	if hub, lap := member(x), member(y); hub.NeverSeen || !lap.NeverSeen {
		t.Fatalf("hub = %+v, lap = %+v", hub, lap)
	}
	e.fake.Fail["DeviceStats"] = errors.New("boom")
	if mv := member(x); mv.LastSeen == nil || !mv.LastSeen.Equal(seen) || mv.NeverSeen {
		t.Fatalf("after a failure: %+v", mv)
	}
	if !member(y).NeverSeen {
		t.Fatal("the last answer said never")
	}
}

// Spec §4.2: without a data folder (pool not member) completion stays null.
func TestShowPoolNotMemberNoCompletion(t *testing.T) {
	e, id, x, y := syncEnv(t)
	e.fake.CompletionM[DataFolderID(id)+"/"+x] = syncthing.Completion{Completion: 100}
	e.fake.CompletionM[DataFolderID(id)+"/"+y] = syncthing.Completion{Completion: 100}
	p, _ := e.store.Get(id)
	p.Status = store.StatusRemoved
	putPool(t, e, p)
	e.fake.Calls = nil
	d, err := e.m.ShowPool(context.Background(), "p")
	noErr(t, err)
	for _, mv := range d.MemberList {
		if mv.Completion != nil {
			t.Fatalf("completion for %s = %v, want null", mv.Name, *mv.Completion)
		}
	}
	if d.MembersSynced != 0 || d.OtherMembers != 0 || countCalls(e.fake.Calls, "Completion") != 0 {
		t.Fatalf("summary synced %d/%d, calls %v", d.MembersSynced, d.OtherMembers, e.fake.Calls)
	}
}

func TestListPoolsMembersSynced(t *testing.T) {
	e, id, x, y := syncEnv(t)
	e.fake.CompletionM[DataFolderID(id)+"/"+x] = syncthing.Completion{Completion: 100}
	e.fake.CompletionM[DataFolderID(id)+"/"+y] = syncthing.Completion{Completion: 100}
	pools, err := e.m.ListPools(context.Background())
	noErr(t, err)
	if pools[0].MembersSynced != 2 || pools[0].OtherMembers != 2 {
		t.Fatalf("%+v", pools[0])
	}
}

func TestSeenAt(t *testing.T) {
	cet := time.FixedZone("CET", 3600)
	pst := time.FixedZone("PST", -8*3600)
	seen := time.Date(2026, 9, 28, 14, 2, 0, 0, cet)
	for _, tc := range []struct {
		name string
		in   time.Time
		want *time.Time
	}{
		{"zero", time.Time{}, nil},
		{"epoch utc", time.Unix(0, 0).UTC(), nil},
		{"epoch local east", time.Unix(0, 0).In(cet), nil}, // 1970-01-01T01:00:00+01:00
		{"epoch local west", time.Unix(0, 0).In(pst), nil}, // 1969-12-31T16:00:00-08:00
		{"1970", time.Date(1970, 6, 1, 0, 0, 0, 0, time.UTC), nil},
		{"seen", seen, &seen},
	} {
		got := seenAt(tc.in)
		if (got == nil) != (tc.want == nil) || (got != nil && !got.Equal(*tc.want)) {
			t.Errorf("%s: seenAt(%v) = %v, want %v", tc.name, tc.in, got, tc.want)
		}
	}
}
