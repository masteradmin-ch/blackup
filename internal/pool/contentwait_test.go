package pool

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/syncthing/stfake"
)

// admittedJoiner returns a joiner B that was admitted to pool id by A in
// this daemon run: its data folder is idle with an empty global state (A's
// index has not arrived yet) and A is connected and shares the folder.
func admittedJoiner(t *testing.T) (e *env, id, a string) {
	t.Helper()
	e, id, a, secret := joinerEnv(t)
	tick(t, e)
	acceptedBy(t, e, id, a, secret)
	tick(t, e)
	e.fake.StatusM[DataFolderID(id)] = syncthing.FolderStatus{State: "idle"}
	connect(e, a)
	setRemoteState(e, id, a, syncthing.RemoteStateValid)
	return e, id, a
}

// connect makes dev connected over a new connection that started now.
func connect(e *env, dev string) {
	e.fake.Conns[dev] = syncthing.Connection{Connected: true, StartedAt: e.clock.Now()}
}

func setRemoteState(e *env, id, dev, state string) {
	e.fake.CompletionM[DataFolderID(id)+"/"+dev] = syncthing.Completion{Completion: 100, RemoteState: state}
}

// shownState returns pool id's state and completion as `pool show` and
// `status` report them, failing if the two disagree.
func shownState(t *testing.T, e *env, id string) (string, float64) {
	t.Helper()
	d, err := e.m.ShowPool(context.Background(), id)
	noErr(t, err)
	list, err := e.m.ListPools(context.Background())
	noErr(t, err)
	i := slices.IndexFunc(list, func(s model.PoolSummary) bool { return s.ID == id })
	if i < 0 || list[i].State != d.State || list[i].Completion != d.Completion {
		t.Fatalf("status %+v disagrees with show %s %.1f", list, d.State, d.Completion)
	}
	return d.State, d.Completion
}

func wantState(t *testing.T, e *env, id, state string, completion float64) {
	t.Helper()
	if s, c := shownState(t, e, id); s != state || c != completion {
		t.Fatalf("pool = %s %.1f%%, want %s %.1f%%", s, c, state, completion)
	}
}

func backupComplete(t *testing.T, e *env, id string) bool {
	t.Helper()
	ps, err := e.m.BackupPools(context.Background())
	noErr(t, err)
	i := slices.IndexFunc(ps, func(p model.BackupPool) bool { return p.ID == id })
	if i < 0 || !ps[i].Member {
		t.Fatalf("backup pools = %+v", ps)
	}
	return ps[i].Complete
}

func TestContentWaitUntilIndexArrives(t *testing.T) {
	e, id, _ := admittedJoiner(t)
	wantState(t, e, id, "sync-waiting", 0)
	if backupComplete(t, e, id) {
		t.Fatal("backup sees the empty pool complete before its content is known")
	}
	data := DataFolderID(id)
	e.fake.StatusM[data] = syncthing.FolderStatus{State: "syncing", GlobalFiles: 3, GlobalBytes: 30, InSyncBytes: 15, NeedTotalItems: 2}
	wantState(t, e, id, "syncing", 50)
	// Once the content was known, the wait is over for good, even if the
	// global state looks empty again (everything deleted).
	e.fake.StatusM[data] = syncthing.FolderStatus{State: "idle"}
	wantState(t, e, id, "idle", 100)
	if !backupComplete(t, e, id) {
		t.Fatal("backup: pool not complete after the wait ended")
	}
}

// Directories and symlinks alone are content too (they have no bytes).
func TestContentWaitEndsOnDirectoriesOrSymlinks(t *testing.T) {
	for _, fs := range []syncthing.FolderStatus{{State: "idle", GlobalDirectories: 1}, {State: "idle", GlobalSymlinks: 1}} {
		e, id, _ := admittedJoiner(t)
		e.fake.StatusM[DataFolderID(id)] = fs
		wantState(t, e, id, "idle", 100)
	}
}

// Content already known at the first look: the pool never waits.
func TestContentWaitNotWhenContentKnown(t *testing.T) {
	e, id, _ := admittedJoiner(t)
	e.fake.StatusM[DataFolderID(id)] = syncthing.FolderStatus{State: "idle", GlobalFiles: 1, GlobalBytes: 10, InSyncBytes: 10}
	wantState(t, e, id, "idle", 100)
	if !backupComplete(t, e, id) {
		t.Fatal("backup: pool with known content not complete")
	}
}

// An empty pool stays empty: a member that is connected and shares the
// folder for emptyPoolAfter without any content arriving ends the wait.
func TestContentWaitEndsForEmptyPool(t *testing.T) {
	e, id, _ := admittedJoiner(t)
	wantState(t, e, id, "sync-waiting", 0) // first seen valid
	e.clock.Advance(10 * time.Second)
	wantState(t, e, id, "sync-waiting", 0)
	if backupComplete(t, e, id) {
		t.Fatal("backup: complete after 10 s")
	}
	e.clock.Advance(10 * time.Second)
	wantState(t, e, id, "idle", 100)
	if !backupComplete(t, e, id) {
		t.Fatal("backup: empty pool not complete after the wait ended")
	}
}

// The backup scheduler's look counts as seeing the member too: on a
// headless hub (backup tick every 60 s) an empty pool with a steady
// connection is complete at the second look.
func TestContentWaitBackupAdvancesEmptyPoolWait(t *testing.T) {
	e, id, _ := admittedJoiner(t)
	if backupComplete(t, e, id) {
		t.Fatal("backup: complete right after admission")
	}
	e.clock.Advance(time.Minute)
	if !backupComplete(t, e, id) {
		t.Fatal("backup: empty pool not complete after the member was valid long enough")
	}
	wantState(t, e, id, "idle", 100)
}

// A member that reconnected between two looks may not have sent its index
// over the new connection yet: the time starts over.
func TestContentWaitReconnectBetweenLooksStartsOver(t *testing.T) {
	e, id, a := admittedJoiner(t)
	if backupComplete(t, e, id) {
		t.Fatal("backup: complete right after admission")
	}
	e.clock.Advance(50 * time.Second)
	connect(e, a) // dropped and reconnected 10 s before the next look
	e.clock.Advance(10 * time.Second)
	if backupComplete(t, e, id) {
		t.Fatal("backup: complete although the member reconnected since the last look")
	}
	e.clock.Advance(time.Minute)
	if !backupComplete(t, e, id) {
		t.Fatal("backup: empty pool not complete after a steady connection")
	}
}

// A valid remote state counts only with a connection: not while Syncthing
// reports the member disconnected, nor while it does not report it.
func TestContentWaitNeedsConnection(t *testing.T) {
	e, id, a := admittedJoiner(t)
	e.fake.Conns[a] = syncthing.Connection{StartedAt: e.clock.Now()}
	wantState(t, e, id, "sync-waiting", 0)
	e.clock.Advance(time.Hour)
	wantState(t, e, id, "sync-waiting", 0)
	delete(e.fake.Conns, a)
	e.clock.Advance(time.Hour)
	wantState(t, e, id, "sync-waiting", 0)
}

// A first look long after an empty pool's admission, over a connection that
// has lasted since, ends the wait at once; a connection that just started
// does not count yet.
func TestContentWaitLateFirstLook(t *testing.T) {
	e, id, _ := admittedJoiner(t)
	e.clock.Advance(3 * time.Hour)
	wantState(t, e, id, "idle", 100)

	e, id, a := admittedJoiner(t)
	e.clock.Advance(3 * time.Hour)
	connect(e, a)
	wantState(t, e, id, "sync-waiting", 0)
	e.clock.Advance(emptyPoolAfter)
	wantState(t, e, id, "idle", 100)
}

// A look that cannot tell (failed query) neither starts the time over nor
// ends the wait.
func TestContentWaitUnknownKeepsTime(t *testing.T) {
	e, id, _ := admittedJoiner(t)
	ctx := context.Background()
	show := func(fail string) string {
		t.Helper()
		e.fake.Fail[fail] = context.DeadlineExceeded
		d, err := e.m.ShowPool(ctx, id)
		noErr(t, err)
		return d.State
	}
	e.clock.Advance(15 * time.Second)
	if show("Completion") != "sync-waiting" || show("Connections") != "sync-waiting" {
		t.Fatal("wait ended by a look that could not tell")
	}
	e.clock.Advance(5 * time.Second)
	if show("Completion") != "sync-waiting" || show("Connections") != "sync-waiting" {
		t.Fatal("wait ended by a look that could not tell")
	}
	wantState(t, e, id, "idle", 100) // 20 s since the admission
}

// completionHook runs hook before every member completion query.
type completionHook struct {
	*stfake.Fake
	hook func()
}

func (c completionHook) Completion(ctx context.Context, folder, device string) (syncthing.Completion, error) {
	c.hook()
	return c.Fake.Completion(ctx, folder, device)
}

// BackupPools asks Syncthing without m.mu: a pool that stopped being a
// member meanwhile is not complete.
func TestContentWaitBackupRechecksMembership(t *testing.T) {
	e, id, _ := admittedJoiner(t)
	e.fake.StatusM[DataFolderID(id)] = syncthing.FolderStatus{State: "idle", GlobalFiles: 1, GlobalBytes: 1, InSyncBytes: 1}
	e.m.d.API = completionHook{e.fake, func() {
		p, _ := e.store.Get(id)
		p.Status = store.StatusRemoved
		noErr(t, e.store.Put(p))
	}}
	if backupComplete(t, e, id) {
		t.Fatal("backup: complete although the pool is no longer a member")
	}
}

// Only an idle folder becomes sync-waiting; other states (scanning, error,
// ...) stay visible, with completion 0.
func TestContentWaitKeepsNonIdleState(t *testing.T) {
	e, id, _ := admittedJoiner(t)
	data := DataFolderID(id)
	e.fake.StatusM[data] = syncthing.FolderStatus{State: "scanning"}
	wantState(t, e, id, "scanning", 0)
	e.fake.StatusM[data] = syncthing.FolderStatus{State: "error", Error: "folder path missing"}
	wantState(t, e, id, "error", 0)
	e.fake.StatusM[data] = syncthing.FolderStatus{State: "idle"}
	wantState(t, e, id, "sync-waiting", 0)
}

// Alone in the pool (the other members left or were removed), nobody can
// send an index: the pool is what this device has.
func TestContentWaitEndsWithoutOtherMembers(t *testing.T) {
	e, id, a := admittedJoiner(t)
	wantState(t, e, id, "sync-waiting", 0)
	appendAs(t, e, id, a, ledger.TypeLeft, nil)
	wantState(t, e, id, "idle", 100)
}

// The wait is dropped when the pool stops being a member pool.
func TestContentWaitDroppedWhenNoLongerMember(t *testing.T) {
	e, id, a := admittedJoiner(t)
	appendAs(t, e, id, a, ledger.TypeRemoved, ledger.RemovedData{Device: e.m.d.Self})
	tick(t, e)
	if _, ok := e.m.contentWait[id]; ok {
		t.Fatal("wait kept for a removed pool")
	}
	e, id, _ = admittedJoiner(t)
	noErr(t, os.MkdirAll(filepath.Join(e.home, "j"), 0o755))
	if _, err := e.m.LeavePool(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	tick(t, e)
	if _, ok := e.m.contentWait[id]; ok {
		t.Fatal("wait kept for a pool being left")
	}
}

// Time without a member that shares the folder does not count: after a
// look that saw it not sharing, a member counts from the first look that
// sees it valid again, even on the same connection, so the gap between two
// sparse looks (60 s on a headless hub) never counts.
func TestContentWaitNeedsConnectedMember(t *testing.T) {
	e, id, a := admittedJoiner(t)
	for _, state := range []string{"unknown", "notSharing", "paused"} {
		setRemoteState(e, id, a, state)
		wantState(t, e, id, "sync-waiting", 0)
		e.clock.Advance(time.Hour)
		wantState(t, e, id, "sync-waiting", 0)
	}
	setRemoteState(e, id, a, syncthing.RemoteStateValid)
	e.clock.Advance(time.Minute)
	if backupComplete(t, e, id) {
		t.Fatal("backup: the gap since the not-sharing look counted")
	}
	e.clock.Advance(15 * time.Second)
	wantState(t, e, id, "sync-waiting", 0)
	e.clock.Advance(5 * time.Second)
	wantState(t, e, id, "idle", 100)
}

// A remote state Syncthing leaves empty tells nothing: it neither starts the
// count over nor ends the wait.
func TestContentWaitEmptyRemoteStateTellsNothing(t *testing.T) {
	e, id, a := admittedJoiner(t)
	e.clock.Advance(15 * time.Second)
	setRemoteState(e, id, a, "")
	wantState(t, e, id, "sync-waiting", 0)
	e.clock.Advance(time.Hour)
	wantState(t, e, id, "sync-waiting", 0)
	setRemoteState(e, id, a, syncthing.RemoteStateValid)
	wantState(t, e, id, "idle", 100) // counted from the admission, steady connection
}

// A connection without a start time cannot show a reconnect: it counts from
// the first look that sees the member valid, never from the admission.
func TestContentWaitUnknownConnectionStart(t *testing.T) {
	e, id, a := admittedJoiner(t)
	e.clock.Advance(time.Hour)
	e.fake.Conns[a] = syncthing.Connection{Connected: true}
	wantState(t, e, id, "sync-waiting", 0)
	e.clock.Advance(15 * time.Second)
	wantState(t, e, id, "sync-waiting", 0)
	e.clock.Advance(5 * time.Second)
	wantState(t, e, id, "idle", 100)
}

// Looks of the backup scheduler at a folder that is not idle record what
// they see too; pools not admitted in this run cost no member queries.
func TestContentWaitBackupLooksWhileNotIdle(t *testing.T) {
	e, id, a := admittedJoiner(t)
	data := DataFolderID(id)
	e.fake.StatusM[data] = syncthing.FolderStatus{State: "scanning"}
	setRemoteState(e, id, a, "notSharing")
	e.clock.Advance(time.Hour)
	e.fake.Calls = nil
	if backupComplete(t, e, id) {
		t.Fatal("backup: scanning pool complete")
	}
	if !slices.Contains(e.fake.Calls, "Completion") {
		t.Fatalf("backup did not look at the members of a scanning waiting pool: %v", e.fake.Calls)
	}
	e.fake.StatusM[data] = syncthing.FolderStatus{State: "idle"}
	setRemoteState(e, id, a, syncthing.RemoteStateValid)
	e.clock.Advance(time.Minute)
	if backupComplete(t, e, id) {
		t.Fatal("backup: counted from before the not-sharing look while scanning")
	}
	e.clock.Advance(time.Minute)
	if !backupComplete(t, e, id) {
		t.Fatal("backup: empty pool not complete after a steady valid minute")
	}
}

// A pool that was a member before the daemon started never waits, so a
// restart changes nothing for existing pools.
func TestContentWaitNotAfterRestart(t *testing.T) {
	e, id, _ := admittedJoiner(t)
	wantState(t, e, id, "sync-waiting", 0)
	e.reopen(t)
	tick(t, e)
	wantState(t, e, id, "idle", 100)
	if !backupComplete(t, e, id) {
		t.Fatal("backup: pool from before the restart not complete")
	}
}

// The creator of a pool never waits, and a pool that does not wait costs
// the backup scheduler no member queries.
func TestContentWaitNotForCreator(t *testing.T) {
	e := newEnv(t, testDevice(1))
	id := mustCreate(t, e, "p", filepath.Join(e.home, "p")).Pool.ID
	tick(t, e)
	e.fake.StatusM[DataFolderID(id)] = syncthing.FolderStatus{State: "idle"}
	wantState(t, e, id, "idle", 100)
	e.fake.Calls = nil
	if !backupComplete(t, e, id) {
		t.Fatal("backup: creator's empty pool not complete")
	}
	if slices.Contains(e.fake.Calls, "Completion") {
		t.Fatalf("backup queried member completion: %v", e.fake.Calls)
	}
}
