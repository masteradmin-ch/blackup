package pool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// writeCeilingLine makes dev write one valid line with lamport = MaxLamport
// to pool id's control folder, as a malicious or buggy member could.
func writeCeilingLine(t *testing.T, e *env, id, dev string) {
	t.Helper()
	raw, err := json.Marshal(ledger.Event{V: ledger.FormatVersion, Seq: 1, Lamport: ledger.MaxLamport, Device: dev,
		At: e.clock.Now(), Type: ledger.TypeRenamed, Data: json.RawMessage(`{"name":"m"}`)})
	noErr(t, err)
	dir := filepath.Join(CtlDir(e.paths.PoolsDir, id), ledger.LogDirName)
	noErr(t, os.WriteFile(filepath.Join(dir, dev+".jsonl"), append(raw, '\n'), 0o600))
}

// dataFoldersAt returns the IDs of the Syncthing folders with path.
func dataFoldersAt(e *env, path string) []string {
	var ids []string
	for id, f := range e.fake.FoldersM {
		if f.Path == path {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// Review 3, finding 1: one member writes lamport = MaxLamport. Every append
// of the honest member then fails, but leaving must still work (§12e), and
// the §10 remedy (recreate the pool on the same folder) must be possible.
func TestLeaveAtLamportCeilingForgetsAndFolderCanBeReused(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	dir := filepath.Join(e.home, "p")
	tick(t, e)
	writeCeilingLine(t, e, id, peer)
	tick(t, e)
	ctx := context.Background()

	for name, op := range map[string]func() error{
		"close":  func() error { return e.m.ClosePool(ctx, "p") },
		"remove": func() error { return e.m.RemoveMember(ctx, "p", peer) },
	} {
		err := op()
		if !errors.Is(err, ledger.ErrLogLimit) || model.KindOf(err) != model.KindConflict ||
			!strings.Contains(err.Error(), "blackup pool leave p") {
			t.Fatalf("%s: err = %v (kind %s), want a conflict pointing to leave", name, err, model.KindOf(err))
		}
	}

	log := captureLog(e)
	e.fake.Calls = nil
	res, err := e.m.LeavePool(ctx, "p")
	noErr(t, err)
	if _, ok := e.store.Get(id); ok {
		t.Fatal("pool not forgotten")
	}
	if !strings.Contains(res.Note, "not told") || !strings.Contains(res.Note, "limit") {
		t.Fatalf("note = %q, want the reason for the user", res.Note)
	}
	if slices.Contains(e.fake.Calls, "Scan") {
		t.Fatalf("`left` published: calls %v", e.fake.Calls)
	}
	if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "pool log reached a limit") {
		t.Fatalf("reason not logged at Warn: %s", log)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("pool folder gone: %v", err)
	}

	again, err := e.m.CreatePool(ctx, "p2", dir, false)
	if err != nil {
		t.Fatalf("recreating the pool on the same folder: %v", err)
	}
	tick(t, e)
	if got, want := dataFoldersAt(e, dir), []string{DataFolderID(again.Pool.ID)}; !slices.Equal(got, want) {
		t.Fatalf("Syncthing folders at %s = %v, want only %v", dir, got, want)
	}
}

// The own log at its size limit (or seq ceiling) is handled the same way;
// here via the seq ceiling, which only this device could reach.
func TestLeaveAtOwnSeqCeilingForgets(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	raw, err := json.Marshal(ledger.Event{V: ledger.FormatVersion, Seq: ledger.MaxSeq, Lamport: 10, Device: self,
		At: e.clock.Now(), Type: ledger.TypeOpened})
	noErr(t, err)
	own := filepath.Join(CtlDir(e.paths.PoolsDir, id), ledger.LogDirName, self+".jsonl")
	f, err := os.OpenFile(own, os.O_APPEND|os.O_WRONLY, 0)
	noErr(t, err)
	_, err = f.Write(append(raw, '\n'))
	noErr(t, err)
	noErr(t, f.Close())
	tick(t, e)
	res, err := e.m.LeavePool(context.Background(), "p")
	noErr(t, err)
	if _, ok := e.store.Get(id); ok || res.Note == "" {
		t.Fatalf("pool not forgotten with a note: %+v", res)
	}
}

// Other append errors still fail the leave: the device stays a member and
// can try again.
func TestLeaveKeepsPoolOnOtherAppendErrors(t *testing.T) {
	skipIfRoot(t)
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	own := filepath.Join(CtlDir(e.paths.PoolsDir, id), ledger.LogDirName, self+".jsonl")
	noErr(t, os.Chmod(own, 0o400))
	t.Cleanup(func() { os.Chmod(own, 0o600) })
	if _, err := e.m.LeavePool(context.Background(), "p"); err == nil {
		t.Fatal("leave succeeded without writing `left`")
	}
	if p, ok := e.store.Get(id); !ok || p.Status != store.StatusMember {
		t.Fatalf("pool = %+v, want still a member", p)
	}
}

// Review 3, finding 2: an ignore list too large for one log line is refused
// with a clear error; nothing is written and the pool keeps working.
func TestSetIgnoresTooLargeIsRefused(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	createWithPeer(t, e, self, peer)
	ctx := context.Background()
	before, err := e.m.Ignores(ctx, "p")
	noErr(t, err)
	var huge []string
	for i := range 40000 {
		huge = append(huge, fmt.Sprintf("some/rather/long/directory/name-%06d", i))
	}
	_, err = e.m.SetIgnores(ctx, "p", huge)
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "ignore list too large") {
		t.Fatalf("err = %v (kind %s), want a usage error", err, model.KindOf(err))
	}
	after, err := e.m.Ignores(ctx, "p")
	noErr(t, err)
	if !slices.Equal(after, before) {
		t.Fatal("ignore list changed")
	}
	noErr(t, e.m.ClosePool(ctx, "p")) // the own log is intact
}

// behindAndPausedEnv: self's own log was deleted after it wrote to it (the
// mark is ahead), and its pool folder overlaps another pool (paused).
func behindAndPausedEnv(t *testing.T) (e *env, id string) {
	t.Helper()
	e, id, ctl, _ := ownLogEnv(t)
	dir := filepath.Join(e.home, "p")
	noErr(t, os.MkdirAll(dir, 0o755))
	putPool(t, e, store.Pool{ID: id, Name: "p", Path: dir, Status: store.StatusMember})
	noErr(t, e.m.ClosePool(context.Background(), "p"))
	noErr(t, os.Remove(filepath.Join(ctl, ledger.LogDirName, e.m.d.Self+".jsonl")))
	putPool(t, e, store.Pool{ID: "bcdebcdebcdebcde", Name: "inner", Path: filepath.Join(dir, "sub"), Status: store.StatusJoining})
	return e, id
}

// Review 3, finding 3: two problems of one pool are each logged once, and
// status shows both.
func TestTickLogsEachOfTwoPoolProblemsOnce(t *testing.T) {
	e, _ := behindAndPausedEnv(t)
	log := captureLog(e)
	for range 4 {
		tick(t, e)
	}
	for _, msg := range []string{"own pool log is missing or behind", "pool paused"} {
		if n := strings.Count(log.String(), "level=ERROR msg=\""+msg); n != 1 {
			t.Fatalf("%q logged %d times at Error, want once:\n%s", msg, n, log)
		}
	}
	list, err := e.m.ListPools(context.Background())
	noErr(t, err)
	i := slices.IndexFunc(list, func(s model.PoolSummary) bool { return s.Name == "p" })
	if i < 0 || !strings.Contains(list[i].Error, "own pool log is missing") || !strings.Contains(list[i].Error, "overlaps another pool") {
		t.Fatalf("status does not show both problems: %+v", list)
	}

	// one problem goes away: logged as resolved, the other stays
	noErr(t, e.store.Delete("bcdebcdebcdebcde"))
	tick(t, e)
	if !strings.Contains(log.String(), "pool problem resolved") {
		t.Fatalf("resolution not logged:\n%s", log)
	}
	list, _ = e.m.ListPools(context.Background())
	if len(list) != 1 || !strings.Contains(list[0].Error, "own pool log is missing") || strings.Contains(list[0].Error, "overlaps") {
		t.Fatalf("status after resolution: %+v", list)
	}
	if n := strings.Count(log.String(), "level=ERROR msg=\"own pool log is missing or behind"); n != 1 {
		t.Fatalf("remaining problem logged again (%d):\n%s", n, log)
	}
}

// Review 3, findings 4 and 6: with the own log gone and the mark ahead, the
// user gets the precise error (not "try again shortly"), even when no member
// is connected, and the hint names the seq a usable copy must reach.
func TestOwnLogBehindWinsOverGateAndNamesTheSeq(t *testing.T) {
	e, id, ctl, a := ownLogEnv(t)
	dir := filepath.Join(e.home, "p")
	noErr(t, os.MkdirAll(dir, 0o755))
	putPool(t, e, store.Pool{ID: id, Name: "p", Path: dir, Status: store.StatusMember})
	ctx := context.Background()
	noErr(t, e.m.ClosePool(ctx, "p"))
	noErr(t, e.m.OpenPool(ctx, "p"))
	own := filepath.Join(ctl, ledger.LogDirName, e.m.d.Self+".jsonl")
	noErr(t, os.Remove(own))
	e.fake.Conns[a] = syncthing.Connection{}
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "syncing"}

	err := e.m.ClosePool(ctx, "p")
	if !errors.Is(err, ledger.ErrOwnLogBehind) || strings.Contains(err.Error(), "try again shortly") {
		t.Fatalf("err = %v, want ErrOwnLogBehind", err)
	}
	for _, want := range []string{own, "highest seq", "at least 2", "ends below seq 2", "older backup"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("hint %q lacks %q", err, want)
		}
	}
}

// A pool at the ledger limit stops a rename before anything is written, so
// the rename stays all-or-nothing.
func TestSetDeviceNameAllOrNothingAtLogLimit(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	stuck := createWithPeer(t, e, self, peer)
	writeCeilingLine(t, e, stuck, peer)
	other := mustCreate(t, e, "other", filepath.Join(e.home, "other"))
	err := e.m.SetDeviceName(context.Background(), "neu")
	if !errors.Is(err, ledger.ErrLogLimit) || model.KindOf(err) != model.KindConflict {
		t.Fatalf("err = %v (kind %s), want a limit conflict", err, model.KindOf(err))
	}
	for _, id := range []string{stuck, other.Pool.ID} {
		if state(t, e, id).Members[self].Name == "neu" {
			t.Fatalf("pool %s renamed", id)
		}
	}
	if cfg, _ := config.Load(e.paths.ConfigFile); cfg.DeviceName == "neu" {
		t.Fatal("config saved")
	}
}
