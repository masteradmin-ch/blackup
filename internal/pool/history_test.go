package pool

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/history"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

func change(typ, folder, path, action, by string, at time.Time) syncthing.Event {
	d, _ := json.Marshal(map[string]string{"folder": folder, "path": path, "type": "file", "action": action, "modifiedBy": by})
	return syncthing.Event{Type: typ, Time: at, Data: d}
}

func TestRecordChangesAndHistory(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	now := e.clock.Now()
	folder := DataFolderID(res.Pool.ID)
	e.m.RecordChanges([]syncthing.Event{
		change("LocalChangeDetected", folder, "a.txt", "added", "", now),
		change("RemoteChangeDetected", folder, "b.txt", "modified", x[:7], now.Add(time.Second)),
		change("LocalChangeDetected", CtlFolderID(res.Pool.ID), "log/x.jsonl", "modified", "", now),
		change("LocalChangeDetected", "bk-qqqqqqqqqqqqqqqq", "c", "added", "", now), // unknown pool
	})
	got, err := e.m.History(context.Background(), "p", model.HistoryQuery{})
	noErr(t, err)
	if len(got) != 2 || got[0].Path != "b.txt" || got[0].Device != x || got[0].DeviceName != "hub" || got[0].Origin != "remote" {
		t.Fatalf("%+v", got)
	}
	if got[1].Device != e.m.d.Self || got[1].Origin != "local" || got[1].Action != history.ActionModified {
		t.Fatalf("%+v", got[1])
	}
	byHub, err := e.m.History(context.Background(), "p", model.HistoryQuery{Device: "hub"})
	noErr(t, err)
	if len(byHub) != 1 || byHub[0].Path != "b.txt" {
		t.Fatalf("device filter: %+v", byHub)
	}
	if _, err := e.m.History(context.Background(), "p", model.HistoryQuery{Device: "nobody"}); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("unknown member: %v", err)
	}
	if _, err := e.m.History(context.Background(), "nope", model.HistoryQuery{}); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("unknown pool: %v", err)
	}
}

// A remote change by a device that is no longer a member keeps its full ID
// (from the ledger), and one by an unknown device its short ID.
func TestRecordChangesExpandsFormerMembers(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	appendAs(t, e, res.Pool.ID, x, ledger.TypeLeft, nil)
	folder := DataFolderID(res.Pool.ID)
	e.m.RecordChanges([]syncthing.Event{
		change("RemoteChangeDetected", folder, "old", "deleted", x[:7], e.clock.Now()),
		change("RemoteChangeDetected", folder, "odd", "modified", "ZZZZZZZ", e.clock.Now()),
	})
	got, err := e.m.History(context.Background(), "p", model.HistoryQuery{})
	noErr(t, err)
	if len(got) != 2 || got[0].Device != "ZZZZZZZ" || got[1].Device != x || got[1].DeviceName != "" {
		t.Fatalf("%+v", got)
	}
}

func TestRecordGapGoesToEveryMemberPool(t *testing.T) {
	e := newEnv(t, testDevice(1))
	mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	mustCreate(t, e, "q", filepath.Join(e.home, "q"))
	e.m.RecordGap("Syncthing restarted")
	for _, ref := range []string{"p", "q"} {
		got, err := e.m.History(context.Background(), ref, model.HistoryQuery{})
		noErr(t, err)
		if len(got) != 1 || got[0].Action != history.ActionGap || got[0].Note != "Syncthing restarted" {
			t.Fatalf("%s: %+v", ref, got)
		}
	}
}

func TestHistoryRemovedWithPool(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	e.m.RecordChanges([]syncthing.Event{change("LocalChangeDetected", DataFolderID(res.Pool.ID), "a", "added", "", e.clock.Now())})
	if _, err := os.Stat(filepath.Join(e.paths.HistoryDir(), res.Pool.ID+".jsonl")); err != nil {
		t.Fatalf("no history file: %v", err)
	}
	_, err := e.m.LeavePool(context.Background(), "p")
	noErr(t, err)
	tick(t, e) // leave only marks the pool; the next Tick forgets it
	if _, err := os.Stat(filepath.Join(e.paths.HistoryDir(), res.Pool.ID+".jsonl")); !os.IsNotExist(err) {
		t.Fatalf("history file kept after leave: %v", err)
	}
	got, err := e.m.d.History.Query(res.Pool.ID, history.Query{})
	noErr(t, err)
	if len(got) != 0 {
		t.Fatalf("history kept after leave: %+v", got)
	}
}

func TestHistoryWriteFailureRecordsGapLater(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	dir := e.paths.HistoryDir()
	noErr(t, os.WriteFile(dir, []byte("x"), 0o600)) // a file where the dir should be
	folder := DataFolderID(res.Pool.ID)
	e.m.RecordChanges([]syncthing.Event{change("LocalChangeDetected", folder, "lost", "added", "", e.clock.Now())})
	noErr(t, os.Remove(dir))
	e.m.RecordChanges([]syncthing.Event{change("LocalChangeDetected", folder, "kept", "added", "", e.clock.Now())})
	got, err := e.m.History(context.Background(), "p", model.HistoryQuery{})
	noErr(t, err)
	if len(got) != 2 || got[0].Path != "kept" || got[1].Action != history.ActionGap {
		t.Fatalf("%+v", got)
	}
	// the gap is written once, not before every later write
	e.m.RecordChanges([]syncthing.Event{change("LocalChangeDetected", folder, "more", "added", "", e.clock.Now())})
	got, err = e.m.History(context.Background(), "p", model.HistoryQuery{})
	noErr(t, err)
	if len(got) != 3 || got[0].Path != "more" {
		t.Fatalf("%+v", got)
	}
}

// P2-40c: a 7-character prefix shared by several devices always resolves to
// the same one (members first, each group in sorted order).
func TestExpandShortIDDeterministicOnCollision(t *testing.T) {
	st := ledger.PoolState{
		Members: map[string]ledger.Member{},
		Removed: map[string]time.Time{"ABCDEFG-9": {}, "ABCDEFG-3": {}},
		Left:    map[string]time.Time{"ABCDEFG-1": {}},
	}
	for _, d := range []string{"ABCDEFG-7", "ABCDEFG-5", "ABCDEFG-8", "ABCDEFG-6", "ABCDEFG-4"} {
		st.Members[d] = ledger.Member{}
	}
	for i := 0; i < 50; i++ {
		if got := expandShortID(st, "ABCDEFG"); got != "ABCDEFG-4" {
			t.Fatalf("run %d: got %q, want ABCDEFG-4", i, got)
		}
	}
	st.Members = map[string]ledger.Member{}
	for i := 0; i < 50; i++ {
		if got := expandShortID(st, "ABCDEFG"); got != "ABCDEFG-3" {
			t.Fatalf("run %d: got %q, want ABCDEFG-3 (removed before left)", i, got)
		}
	}
}

// P2-40a: with --device an unreadable ledger is reported as such, not as an
// unknown member.
func TestHistoryDeviceFilterSurfacesLedgerError(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	breakLedger(t, e, res.Pool.ID)
	_, err := e.m.History(context.Background(), "p", model.HistoryQuery{Device: "hub"})
	if err == nil || model.KindOf(err) == model.KindNotFound {
		t.Fatalf("err = %v, want the ledger error", err)
	}
	if _, err := e.m.History(context.Background(), "p", model.HistoryQuery{}); err != nil {
		t.Fatalf("without --device the names stay optional: %v", err)
	}
}
