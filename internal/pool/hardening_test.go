package pool

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

func ownSeqMark(t *testing.T, e *env, id string) uint64 {
	t.Helper()
	p, ok := e.store.Get(id)
	if !ok {
		t.Fatal("pool not in store")
	}
	return p.OwnSeq
}

func TestAppendOwnRecordsOwnSeqMark(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer) // created (1) via the use case, joined (2) directly
	if got := ownSeqMark(t, e, id); got != 1 {
		t.Fatalf("mark after create = %d, want 1", got)
	}
	noErr(t, e.m.ClosePool(context.Background(), "p"))
	if got := ownSeqMark(t, e, id); got != 3 {
		t.Fatalf("mark after close = %d, want 3", got)
	}
}

// The mark also follows the own log as read, e.g. when the old own log of an
// earlier membership arrives after a re-join.
func TestTickRaisesOwnSeqMarkFromOwnLog(t *testing.T) {
	a, self := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := "abcdabcdabcdabcd"
	memberOfForeignPool(t, e, id, a, []byte("s"))
	appendAs(t, e, id, self, ledger.TypeRenamed, ledger.RenamedData{Name: "b1"})
	appendAs(t, e, id, self, ledger.TypeRenamed, ledger.RenamedData{Name: "b2"})
	tick(t, e)
	if got := ownSeqMark(t, e, id); got != 2 {
		t.Fatalf("mark = %d, want 2", got)
	}
}

func TestStorePutsNeverLowerTheMark(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	stale, _ := e.store.Get(id)
	noErr(t, e.m.ClosePool(context.Background(), "p"))
	putPool(t, e, stale) // e.g. a status change based on an older copy
	if got := ownSeqMark(t, e, id); got != 3 {
		t.Fatalf("mark = %d, want 3", got)
	}
}

// Review 2, finding 1 (a): the log dir was deleted locally, so the pool is
// held; `leave` must not start a new own log at seq 1 (Syncthing would
// replace the full log on every member with it). It forgets the pool instead.
func TestLeaveWithDeletedLogDirWritesNothing(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	ctl := CtlDir(e.paths.PoolsDir, id)
	tick(t, e)
	noErr(t, os.RemoveAll(filepath.Join(ctl, ledger.LogDirName)))
	tick(t, e)
	log := captureLog(e)
	e.fake.Calls = nil
	if _, err := e.m.LeavePool(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.store.Get(id); ok {
		t.Fatal("pool not forgotten")
	}
	if _, err := os.Stat(filepath.Join(ctl, ledger.LogDirName)); !os.IsNotExist(err) {
		t.Fatalf("log dir re-created: %v", err)
	}
	if slices.Contains(e.fake.Calls, "Scan") {
		t.Fatalf("`left` published: calls %v", e.fake.Calls)
	}
	if !strings.Contains(log.String(), "own pool log is missing") {
		t.Fatalf("reason not logged: %s", log)
	}
}

// Review 2, finding 1 (b): only the own log file was deleted, the pool still
// exists through the admitter's log and the control folder looks in sync.
// Gated appends must be refused instead of restarting the own log.
func TestGatedAppendRefusedWhenOwnLogDeleted(t *testing.T) {
	e, id, ctl, _ := ownLogEnv(t)
	self := e.m.d.Self
	noErr(t, os.MkdirAll(filepath.Join(e.home, "p"), 0o755))
	putPool(t, e, store.Pool{ID: id, Name: "p", Path: filepath.Join(e.home, "p"), Status: store.StatusMember})
	ctx := context.Background()
	noErr(t, e.m.ClosePool(ctx, "p"))
	own := filepath.Join(ctl, ledger.LogDirName, self+".jsonl")
	noErr(t, os.Remove(own))

	err := e.m.ClosePool(ctx, "p") // the deleted log held the earlier close
	if !errors.Is(err, ledger.ErrOwnLogBehind) || !strings.Contains(err.Error(), "copy the file "+own+" from the member whose copy is the most complete") ||
		!strings.Contains(err.Error(), "nor an older backup") {
		t.Fatalf("err = %v, want ErrOwnLogBehind with a safe hint", err)
	}
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Fatal("own log re-created")
	}

	// the guard accepting a joiner is refused the same way, and says so once
	log := captureLog(e)
	joiner := testDevice(5)
	e.fake.PendingDev[joiner] = syncthing.PendingDevice{Name: "lap"}
	tick(t, e)
	e.fake.PendingFld[JoinFolderID(id)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{joiner: {Label: invite.JoinLabel(invite.Proof([]byte("s"), id, joiner))}}}
	tick(t, e)
	tick(t, e)
	if state(t, e, id).IsMember(joiner) {
		t.Fatal("joiner recorded")
	}
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Fatal("own log re-created by the guard")
	}
	if n := strings.Count(log.String(), "cannot record new member"); n != 1 {
		t.Fatalf("logged %d times, want once:\n%s", n, log)
	}
	list, _ := e.m.ListPools(ctx)
	if len(list) != 1 || !strings.Contains(list[0].Error, "own pool log is missing") {
		t.Fatalf("status does not show the problem: %+v", list)
	}
}

// Security review L1: a pattern with an embedded line break must not smuggle
// an #include line past the filter.
func TestTickDropsIncludeHiddenBehindLineBreak(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	tick(t, e)
	appendAs(t, e, id, peer, ledger.TypeIgnoresSet, ledger.IgnoresData{Patterns: []string{
		"(?d)a\n#include /etc/secret", "(?d)b\r\n  #include x", "#include y\n(?d)c", "(?d)d\r#include z",
	}})
	tick(t, e)
	want := []string{"(?d)a", "(?d)b", "(?d)c", "(?d)d"}
	if got := e.fake.IgnoresM[DataFolderID(id)]; !slices.Equal(got, want) {
		t.Fatalf("ignores = %q, want %q", got, want)
	}
}

// Review 2, finding 2: a re-admission by a member with a stale lamport clock
// that sorts below this device's old `left` is not an interrupted leave.
func TestTickStaleReadmissionBelowOldLeftIsRemoval(t *testing.T) {
	a, self := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := "abcdabcdabcdabcd"
	memberOfForeignPool(t, e, id, a, []byte("s"))
	appendAs(t, e, id, self, ledger.TypeLeft, nil) // from the earlier membership
	e.clock.Advance(time.Hour)
	// re-joined afterwards (JoinedAt now); the new `joined` sorts below the old `left`
	putPool(t, e, store.Pool{ID: id, Name: "p", Path: filepath.Join(e.home, "p"), Status: store.StatusMember, JoinedAt: e.clock.Now()})
	log := captureLog(e)
	tick(t, e)
	p, _ := e.store.Get(id)
	if p.Status != store.StatusRemoved {
		t.Fatalf("status = %s, want removed", p.Status)
	}
	if strings.Contains(log.String(), "resuming interrupted leave") {
		t.Fatalf("treated as an interrupted leave: %s", log)
	}
}

// Review 2, finding 3: status tells a provisional removal from a final one.
func TestSummaryShowsProvisionalRemoval(t *testing.T) {
	e := newEnv(t, testDevice(2))
	id := "abcdabcdabcdabcd"
	putPool(t, e, store.Pool{ID: id, Name: "p", Path: filepath.Join(e.home, "p"), Status: store.StatusRemoved, RemovedNotice: 7, RemovedNoticeAt: e.clock.Now()})
	putPool(t, e, store.Pool{ID: "bcdebcdebcdebcde", Name: "q", Path: filepath.Join(e.home, "q"), Status: store.StatusRemoved})
	list, err := e.m.ListPools(context.Background())
	noErr(t, err)
	if list[0].State != "removed (provisional)" || !strings.Contains(list[0].Error, "not confirmed") {
		t.Fatalf("provisional: %+v", list[0])
	}
	if list[1].State != "removed" || list[1].Error != "" {
		t.Fatalf("final: %+v", list[1])
	}
}

// Review 2, finding 4 / spec §12r: repeated per-tick problems are logged once.
func TestTickLogsForgetFailureOnce(t *testing.T) {
	e := newEnv(t, testDevice(1))
	putPool(t, e, store.Pool{ID: "BAD-ID", Name: "bad", Path: filepath.Join(e.home, "b"), Status: store.StatusLeaving, LeftAt: e.clock.Now().Add(-e.m.cfg.LeaveNotifyTimeout())})
	log := captureLog(e)
	tick(t, e)
	tick(t, e)
	if n := strings.Count(log.String(), "cannot forget pool"); n != 1 {
		t.Fatalf("logged %d times, want once:\n%s", n, log)
	}
}

func TestTickLogsGatedAcceptOnce(t *testing.T) {
	a, self, joiner := testDevice(1), testDevice(2), testDevice(5)
	e := newEnv(t, self)
	id := "abcdabcdabcdabcd"
	secret := []byte("secret")
	memberOfForeignPool(t, e, id, a, secret)
	e.fake.PendingDev[joiner] = syncthing.PendingDevice{Name: "lap"}
	tick(t, e)
	log := captureLog(e)
	e.fake.PendingFld[JoinFolderID(id)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{joiner: {Label: invite.JoinLabel(invite.Proof(secret, id, joiner))}}}
	tick(t, e)
	tick(t, e)
	if n := strings.Count(log.String(), "new member must wait"); n != 1 {
		t.Fatalf("logged %d times, want once:\n%s", n, log)
	}
}

// A pool whose own log is behind the mark stops a rename before anything is
// written, like a gated one.
func TestSetDeviceNameAllOrNothingWithOwnLogBehind(t *testing.T) {
	e, id, ctl, _ := ownLogEnv(t)
	putPool(t, e, store.Pool{ID: id, Name: "z-behind", Path: filepath.Join(e.home, "b"), Status: store.StatusMember, OwnSeq: 4})
	res := mustCreate(t, e, "own", filepath.Join(e.home, "own"))
	if err := e.m.SetDeviceName(context.Background(), "neu"); !errors.Is(err, ledger.ErrOwnLogBehind) {
		t.Fatalf("err = %v, want ErrOwnLogBehind", err)
	}
	if got := ownLog(t, ctl, e.m.d.Self); len(got) != 0 {
		t.Fatalf("pool behind got events: %+v", got)
	}
	if state(t, e, res.Pool.ID).Members[e.m.d.Self].Name == "neu" {
		t.Fatal("other pool renamed")
	}
	if cfg, _ := config.Load(e.paths.ConfigFile); cfg.DeviceName == "neu" {
		t.Fatal("config saved")
	}
}

// A candidate first waits for the gate (logged at Info), then cannot be
// recorded at all (the pool log reached a limit): the error must still be
// logged, at Error level, and not as waiting.
func TestTickLogsErrorAfterWaitingForGate(t *testing.T) {
	e, id, ctl, a := ownLogEnv(t)
	noErr(t, os.MkdirAll(filepath.Join(e.home, "p"), 0o755))
	putPool(t, e, store.Pool{ID: id, Name: "p", Path: filepath.Join(e.home, "p"), Status: store.StatusMember})
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "syncing"}
	joiner := testDevice(5)
	e.fake.PendingDev[joiner] = syncthing.PendingDevice{Name: "lap"}
	tick(t, e)
	log := captureLog(e)
	e.fake.PendingFld[JoinFolderID(id)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{joiner: {Label: invite.JoinLabel(invite.Proof([]byte("s"), id, joiner))}}}
	tick(t, e)
	if !strings.Contains(log.String(), "new member must wait") {
		t.Fatalf("no wait message: %s", log)
	}
	raw, err := json.Marshal(ledger.Event{V: ledger.FormatVersion, Seq: 3, Lamport: ledger.MaxLamport, Device: a, At: e.clock.Now(), Type: ledger.TypeOpened})
	noErr(t, err)
	f, err := os.OpenFile(filepath.Join(ctl, ledger.LogDirName, a+".jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	noErr(t, err)
	_, err = f.Write(append(raw, '\n'))
	noErr(t, err)
	noErr(t, f.Close())
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle"}
	tick(t, e)
	if !strings.Contains(log.String(), "level=ERROR msg=\"cannot record new member\"") || strings.Count(log.String(), "new member must wait") != 1 {
		t.Fatalf("error after waiting not logged at Error: %s", log)
	}
}
