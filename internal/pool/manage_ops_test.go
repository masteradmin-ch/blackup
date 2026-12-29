package pool

import (
	"bytes"
	"context"
	"errors"
	"maps"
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

func createWithPeer(t *testing.T, e *env, self, peer string) string {
	t.Helper()
	res, err := e.m.CreatePool(context.Background(), "p", filepath.Join(e.home, "p"))
	if err != nil {
		t.Fatal(err)
	}
	if peer != "" {
		ledger.Open(CtlDir(e.paths.PoolsDir, res.Pool.ID), self).Append(ledger.TypeJoined, ledger.JoinedData{Device: peer, Name: "peer"})
	}
	return res.Pool.ID
}

func state(t *testing.T, e *env, id string) ledger.PoolState {
	t.Helper()
	st, err := ledger.Open(CtlDir(e.paths.PoolsDir, id), "x").State()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestOpenClose(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, "")
	ctx := context.Background()
	if err := e.m.ClosePool(ctx, "p"); err != nil || state(t, e, id).Open {
		t.Fatalf("close: %v", err)
	}
	before := state(t, e, id).MaxLamport
	if err := e.m.ClosePool(ctx, "p"); err != nil || state(t, e, id).MaxLamport != before { // idempotent: no new event
		t.Fatal("closing a closed pool wrote an event")
	}
	if err := e.m.OpenPool(ctx, "p"); err != nil || !state(t, e, id).Open {
		t.Fatalf("open: %v", err)
	}
}

func TestRemoveMemberRotatesSecret(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	old := state(t, e, id).Secret
	ctx := context.Background()
	if err := e.m.RemoveMember(ctx, "p", "peer"); err != nil {
		t.Fatal(err)
	}
	st := state(t, e, id)
	if st.IsMember(peer) || bytes.Equal(st.Secret, old) || len(st.Secret) != 32 {
		t.Fatalf("state = %+v", st)
	}
	if err := e.m.RemoveMember(ctx, "p", "peer"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("removing non-member: %v", err)
	}
	if err := e.m.RemoveMember(ctx, "p", self[:7]); model.KindOf(err) != model.KindUsage {
		t.Fatalf("removing self: %v", err)
	}
}

func TestRemoveMemberByIDPrefix(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	createWithPeer(t, e, self, peer)
	if err := e.m.RemoveMember(context.Background(), "p", peer[:5]); err != nil {
		t.Fatal(err)
	}
}

func TestLeaveMemberGoesLeaving(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	if _, err := e.m.LeavePool(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
	p, _ := e.store.Get(id)
	if p.Status != store.StatusLeaving || p.LeftAt.IsZero() || state(t, e, id).IsMember(self) {
		t.Fatalf("after leave: %+v", p)
	}
	if !slices.Contains(e.fake.Scans, CtlFolderID(id)) {
		t.Fatal("ctl folder scan not requested")
	}
	if _, err := os.Stat(filepath.Join(e.home, "p")); err != nil {
		t.Fatal("data folder must stay")
	}
}

func TestLeaveJoiningDeletesImmediately(t *testing.T) {
	e := newEnv(t, testDevice(2))
	id := "abcdabcdabcdabcd"
	e.store.Put(store.Pool{ID: id, Name: "j", Path: filepath.Join(e.home, "j"), Status: store.StatusJoining})
	os.MkdirAll(CtlDir(e.paths.PoolsDir, id), 0o700)
	os.MkdirAll(JoinDir(e.paths.PoolsDir, id), 0o700)
	if _, err := e.m.LeavePool(context.Background(), "j"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.store.Get(id); ok {
		t.Fatal("store entry remains")
	}
	for _, d := range []string{CtlDir(e.paths.PoolsDir, id), JoinDir(e.paths.PoolsDir, id)} {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Fatalf("%s not removed", d)
		}
	}
}

func TestIgnoresEditing(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, "")
	ctx := context.Background()

	got, err := e.m.AddIgnores(ctx, "p", []string{"coverage", "!keep", "(?i)*.LOG", "coverage"})
	if err != nil {
		t.Fatal(err)
	}
	want := append(slices.Clone(DefaultIgnores), "(?d)coverage", "!keep", "(?i)*.LOG")
	if !slices.Equal(got, want) || !slices.Equal(state(t, e, id).Ignores, want) {
		t.Fatalf("after add: %v", got)
	}
	got, err = e.m.RemoveIgnores(ctx, "p", []string{"coverage", "(?d)build"})
	if err != nil || slices.Contains(got, "(?d)coverage") || slices.Contains(got, "(?d)build") {
		t.Fatalf("after remove: %v %v", got, err)
	}
	if _, err := e.m.RemoveIgnores(ctx, "p", []string{"nope"}); model.KindOf(err) != model.KindUsage {
		t.Fatalf("remove unknown: %v", err)
	}
	if _, err := e.m.SetIgnores(ctx, "p", []string{"a\nb"}); model.KindOf(err) != model.KindUsage {
		t.Fatalf("newline accepted: %v", err)
	}
	got, _ = e.m.SetIgnores(ctx, "p", []string{" x ", "", "x", "y"})
	if !slices.Equal(got, []string{"x", "y"}) {
		t.Fatalf("set: %v", got)
	}
	settings := func() model.PoolSummary {
		t.Helper()
		pools, err := e.m.ListPools(ctx)
		noErr(t, err)
		d, err := e.m.ShowPool(ctx, "p")
		noErr(t, err)
		if !slices.Equal(d.Ignores, pools[0].Ignores) || d.KeepVersionsS != pools[0].KeepVersionsS {
			t.Fatalf("list and details differ: %+v %+v", pools[0], d)
		}
		return pools[0]
	}
	if s := settings(); !slices.Equal(s.Ignores, got) || s.KeepVersionsS != DefaultKeepVersionsS {
		t.Fatalf("settings in the list: %+v", s)
	}
	breakLedger(t, e, id)
	if s := settings(); s.Ignores != nil || s.Error == "" {
		t.Fatalf("not known must not read as empty: %+v", s)
	}
}

func TestNormalizePattern(t *testing.T) {
	for in, want := range map[string]string{"node_modules": "(?d)node_modules", "(?d)x": "(?d)x", "(?i)X": "(?i)X", "!keep": "!keep", "// c": "// c"} {
		if got := NormalizePattern(in); got != want {
			t.Errorf("NormalizePattern(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConflicts(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	createWithPeer(t, e, self, "")
	dir := filepath.Join(e.home, "p")
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.MkdirAll(filepath.Join(dir, ".stversions"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "a.sync-conflict-20260927-120000-ABCDEFG.txt"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, ".stversions", "b.sync-conflict-20260927-120000-ABCDEFG.txt"), nil, 0o644)
	view, err := e.m.Conflicts(context.Background(), "p")
	got := view.Files
	if err != nil || !slices.Equal(got, []string{filepath.Join("sub", "a.sync-conflict-20260927-120000-ABCDEFG.txt")}) {
		t.Fatalf("conflicts = %v %v", got, err)
	}
}

func TestSetDeviceName(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, "")
	if err := e.m.SetDeviceName(context.Background(), "Laptop Büro"); err != nil {
		t.Fatal(err)
	}
	if state(t, e, id).Members[self].Name != "Laptop Büro" {
		t.Fatal("rename not in ledger")
	}
	cfg, _ := config.Load(e.paths.ConfigFile)
	if cfg.DeviceName != "Laptop Büro" {
		t.Fatalf("config = %+v", cfg)
	}
	if err := e.m.SetDeviceName(context.Background(), ""); model.KindOf(err) != model.KindUsage {
		t.Fatal("empty name accepted")
	}
}

func TestOpsRequireMembership(t *testing.T) {
	e := newEnv(t, testDevice(2))
	e.store.Put(store.Pool{ID: "abcdabcdabcdabcd", Name: "j", Path: filepath.Join(e.home, "j"), Status: store.StatusJoining})
	ctx := context.Background()
	for name, err := range map[string]error{
		"close":   e.m.ClosePool(ctx, "j"),
		"open":    e.m.OpenPool(ctx, "j"),
		"remove":  e.m.RemoveMember(ctx, "j", "x"),
		"ignores": func() error { _, err := e.m.AddIgnores(ctx, "j", []string{"x"}); return err }(),
	} {
		if model.KindOf(err) != model.KindConflict {
			t.Errorf("%s on joining pool: %v", name, err)
		}
	}
}

// TestRemoveMemberGatedWithoutOwnLog checks that remove goes through the
// own-log gate: without a local own log and an unsynced control folder
// nothing is written.
func TestRemoveMemberGatedWithoutOwnLog(t *testing.T) {
	e, id, ctl, a := ownLogEnv(t)
	e.store.Put(store.Pool{ID: id, Name: "p", Path: filepath.Join(e.home, "p"), Status: store.StatusMember})
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "syncing"}
	if err := e.m.RemoveMember(context.Background(), "p", a[:7]); model.KindOf(err) != model.KindConflict {
		t.Fatalf("err = %v, want conflict", err)
	}
	if got := ownLog(t, ctl, e.m.d.Self); len(got) != 0 {
		t.Fatalf("own log written: %+v", got)
	}
}

// TestRemoveMemberRemovesBeforeRotating: see TestMutualRemovalSurvivorSecretWins.
func TestRemoveMemberRemovesBeforeRotating(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	if err := e.m.RemoveMember(context.Background(), "p", "peer"); err != nil {
		t.Fatal(err)
	}
	log := ownLog(t, CtlDir(e.paths.PoolsDir, id), self)
	n := len(log)
	if n < 2 || log[n-2].Type != ledger.TypeRemoved || log[n-1].Type != ledger.TypeSecretRotated {
		t.Fatalf("log tail = %+v", log[max(0, n-2):])
	}
}

// TestMutualRemovalSurvivorSecretWins: A and B remove each other while
// partitioned. After merging both logs exactly one of them is left, and the
// pool secret is the one that survivor rotated to, so the removed device
// cannot rejoin with the secret it wrote itself.
func TestMutualRemovalSurvivorSecretWins(t *testing.T) {
	a, b := testDevice(1), testDevice(2)
	ea := newEnv(t, a)
	id := createWithPeer(t, ea, a, b)
	ctlA := CtlDir(ea.paths.PoolsDir, id)

	eb := newEnv(t, b)
	ctlB := CtlDir(eb.paths.PoolsDir, id)
	if err := os.CopyFS(ctlB, os.DirFS(ctlA)); err != nil {
		t.Fatal(err)
	}
	eb.store.Put(store.Pool{ID: id, Name: "p", Path: filepath.Join(eb.home, "p"), Status: store.StatusMember})
	eb.fake.FoldersM[CtlFolderID(id)] = syncthing.Folder{ID: CtlFolderID(id), Path: ctlB}
	eb.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle"}
	eb.fake.Conns[a] = syncthing.Connection{Connected: true}

	ctx := context.Background()
	if err := ea.m.RemoveMember(ctx, "p", b[:7]); err != nil {
		t.Fatal(err)
	}
	if err := eb.m.RemoveMember(ctx, "p", a[:7]); err != nil {
		t.Fatal(err)
	}
	secretOf := map[string][]byte{a: state(t, ea, id).Secret, b: state(t, eb, id).Secret}
	merged := ledger.Merge(map[string][]ledger.Event{a: ownLog(t, ctlA, a), b: ownLog(t, ctlB, b)})
	survivors := slices.Collect(maps.Keys(merged.Members))
	if len(survivors) != 1 {
		t.Fatalf("members after merge = %v", survivors)
	}
	if !bytes.Equal(merged.Secret, secretOf[survivors[0]]) {
		t.Fatalf("merged secret is not the survivor's (%s)", survivors[0][:7])
	}
}

func TestRemoveMemberRetriesMissingRotation(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	ctl := CtlDir(e.paths.PoolsDir, id)
	// Simulate a crash/I-O error right after the removal was written.
	if _, err := ledger.Open(ctl, self).Append(ledger.TypeRemoved, ledger.RemovedData{Device: peer}); err != nil {
		t.Fatal(err)
	}
	old := state(t, e, id).Secret
	ctx := context.Background()
	if err := e.m.RemoveMember(ctx, "p", "peer"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("retry by name (no longer known): %v", err)
	}
	if err := e.m.RemoveMember(ctx, "p", " "+strings.ToLower(peer[:6])); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(state(t, e, id).Secret, old) {
		t.Fatal("secret not rotated on retry")
	}
	log := ownLog(t, ctl, self)
	if log[len(log)-1].Type != ledger.TypeSecretRotated || log[len(log)-2].Type != ledger.TypeRemoved {
		t.Fatalf("log tail = %+v", log[len(log)-2:])
	}
	if err := e.m.RemoveMember(ctx, "p", peer[:6]); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("second retry: %v", err)
	}
}

func TestRemoveMemberNoRetryForOthersRemoval(t *testing.T) {
	self, peer, other := testDevice(1), testDevice(2), testDevice(3)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	ctl := CtlDir(e.paths.PoolsDir, id)
	ledger.Open(ctl, self).Append(ledger.TypeJoined, ledger.JoinedData{Device: other, Name: "other"})
	// other removed peer (without rotating); that is other's job, not ours.
	if _, err := ledger.Open(ctl, other).Append(ledger.TypeRemoved, ledger.RemovedData{Device: peer}); err != nil {
		t.Fatal(err)
	}
	before := state(t, e, id).MaxLamport
	if err := e.m.RemoveMember(context.Background(), "p", peer[:6]); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("err = %v", err)
	}
	if state(t, e, id).MaxLamport != before {
		t.Fatal("event written")
	}
}

func TestResolveMemberAmbiguous(t *testing.T) {
	st := ledger.PoolState{Members: map[string]ledger.Member{
		testDevice(1): {Device: testDevice(1), Name: "twin"},
		testDevice(2): {Device: testDevice(2), Name: "twin"},
	}}
	if _, err := resolveMember(st, " twin "); model.KindOf(err) != model.KindUsage {
		t.Fatalf("ambiguous name: %v", err)
	}
	if _, err := resolveMember(st, testDevice(1)[:4]); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("prefix shorter than 5 chars: %v", err)
	}
	if got, err := resolveMember(st, "  "+strings.ToLower(testDevice(2)[:6])+" "); err != nil || got != testDevice(2) {
		t.Fatalf("lower-case prefix: %q %v", got, err)
	}
}

// Review minor 16: a second `leave` while still leaving (e.g. all peers
// offline) forgets the pool now, so the user can join again without waiting
// for the notify timeout. It writes no second `left`.
func TestLeaveTwiceForgetsNow(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	ctx := context.Background()
	if _, err := e.m.LeavePool(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.store.Get(id); p.Status != store.StatusLeaving {
		t.Fatalf("first leave: status %s", p.Status)
	}
	logs, err := ledger.LoadDir(CtlDir(e.paths.PoolsDir, id))
	noErr(t, err)
	if _, err := e.m.LeavePool(ctx, "p"); err != nil {
		t.Fatalf("second leave: %v", err)
	}
	if _, ok := e.store.Get(id); ok {
		t.Fatal("second leave did not forget the pool")
	}
	if _, err := os.Stat(CtlDir(e.paths.PoolsDir, id)); !os.IsNotExist(err) {
		t.Fatal("ctl dir kept")
	}
	if n := len(logs[self]); n != 3 || logs[self][n-1].Type != ledger.TypeLeft { // created, joined(peer), left
		t.Fatalf("own log has %d events before the second leave", n)
	}
	if _, err := os.Stat(filepath.Join(e.home, "p")); err != nil {
		t.Fatal("pool folder must stay")
	}
}

// TestLeaveIsNotGated: leaving works even when the own-log gate would refuse.
func TestLeaveIsNotGated(t *testing.T) {
	e, id, _, _ := ownLogEnv(t)
	e.store.Put(store.Pool{ID: id, Name: "p", Path: filepath.Join(e.home, "p"), Status: store.StatusMember})
	e.fake.Fail["FolderStatus"] = errors.New("boom")
	if _, err := e.m.LeavePool(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
	if state(t, e, id).IsMember(e.m.d.Self) {
		t.Fatal("still a member")
	}
}

func TestLeaveRemovedPoolForgetsButKeepsFiles(t *testing.T) {
	e := newEnv(t, testDevice(2))
	id := "abcdabcdabcdabcd"
	dir := filepath.Join(e.home, "r")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("x"), 0o644)
	e.store.Put(store.Pool{ID: id, Name: "r", Path: dir, Status: store.StatusRemoved})
	os.MkdirAll(RemovedDir(e.paths.PoolsDir, id), 0o700)
	if _, err := e.m.LeavePool(context.Background(), "r"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.store.Get(id); ok {
		t.Fatal("store entry remains")
	}
	if _, err := os.Stat(RemovedDir(e.paths.PoolsDir, id)); !os.IsNotExist(err) {
		t.Fatal("removed notice dir not deleted")
	}
	if _, err := os.Stat(filepath.Join(dir, "keep.txt")); err != nil {
		t.Fatal("user file deleted")
	}
}

func TestAddIgnoresSkipsBlankPatterns(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	createWithPeer(t, e, self, "")
	got, err := e.m.AddIgnores(context.Background(), "p", []string{"", "  "})
	if err != nil || !slices.Equal(got, DefaultIgnores) {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestIgnoresReturnsCopy(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	createWithPeer(t, e, self, "")
	got, err := e.m.Ignores(context.Background(), "p")
	if err != nil || !slices.Equal(got, DefaultIgnores) {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestSetIgnoresUnchangedWritesNothing(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, "")
	before := state(t, e, id).MaxLamport
	if _, err := e.m.SetIgnores(context.Background(), "p", DefaultIgnores); err != nil || state(t, e, id).MaxLamport != before {
		t.Fatalf("unchanged ignores wrote an event: %v", err)
	}
}

func TestConflictsFolderMissing(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	createWithPeer(t, e, self, "")
	os.RemoveAll(filepath.Join(e.home, "p"))
	if _, err := e.m.Conflicts(context.Background(), "p"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("err = %v", err)
	}
}

func TestConflictsNoneIsEmptyNotNil(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	createWithPeer(t, e, self, "")
	got, err := e.m.Conflicts(context.Background(), "p")
	if err != nil || got.Files == nil || len(got.Files) != 0 || got.Items == nil || len(got.Items) != 0 {
		t.Fatalf("got %#v %v", got, err)
	}
}

// TestSetDeviceNameAllOrNothing: if one member pool cannot take the rename
// yet, neither the config nor any ledger is changed.
func TestSetDeviceNameAllOrNothing(t *testing.T) {
	e, id, ctl, _ := ownLogEnv(t)
	e.store.Put(store.Pool{ID: id, Name: "gated", Path: filepath.Join(e.home, "g"), Status: store.StatusMember})
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "syncing"}
	res, err := e.m.CreatePool(context.Background(), "own", filepath.Join(e.home, "own"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.SetDeviceName(context.Background(), "neu"); model.KindOf(err) != model.KindConflict {
		t.Fatalf("err = %v, want conflict", err)
	}
	if got := ownLog(t, ctl, e.m.d.Self); len(got) != 0 {
		t.Fatalf("gated pool got events: %+v", got)
	}
	if state(t, e, res.Pool.ID).Members[e.m.d.Self].Name == "neu" {
		t.Fatal("other pool renamed")
	}
	if cfg, _ := config.Load(e.paths.ConfigFile); cfg.DeviceName == "neu" {
		t.Fatal("config saved")
	}
}

func TestSetDeviceNameSkipsPoolsWithSameName(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, "")
	name := state(t, e, id).Members[self].Name
	before := state(t, e, id).MaxLamport
	if err := e.m.SetDeviceName(context.Background(), name); err != nil || state(t, e, id).MaxLamport != before {
		t.Fatalf("same name wrote an event: %v", err)
	}
}

// TestForgetRejectsBadPoolID: a corrupted store entry must never make forget
// delete anything outside the pool's own directories.
func TestForgetRejectsBadPoolID(t *testing.T) {
	for _, id := range []string{"", "../evil", "..", "abcdabcdabcdabc/"} {
		t.Run(id, func(t *testing.T) {
			e := newEnv(t, testDevice(1))
			sibling := filepath.Join(filepath.Dir(e.paths.PoolsDir), "evil")
			for _, d := range []string{e.paths.PoolsDir, sibling, filepath.Join(e.paths.PoolsDir, "keep")} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			p := store.Pool{ID: id, Name: "x", Path: filepath.Join(e.home, "x"), Status: store.StatusJoining}
			if err := e.m.forget(p); model.KindOf(err) != model.KindInternal || err == nil {
				t.Fatalf("err = %v", err)
			}
			for _, d := range []string{e.paths.PoolsDir, sibling, filepath.Join(e.paths.PoolsDir, "keep")} {
				if _, err := os.Stat(d); err != nil {
					t.Fatalf("%s deleted", d)
				}
			}
		})
	}
}

func TestIgnoresRejectInclude(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, "")
	ctx := context.Background()
	before := state(t, e, id).MaxLamport
	if _, err := e.m.SetIgnores(ctx, "p", []string{"a", " #include /etc/passwd"}); model.KindOf(err) != model.KindUsage {
		t.Fatalf("set: %v", err)
	}
	if _, err := e.m.AddIgnores(ctx, "p", []string{"#include x"}); model.KindOf(err) != model.KindUsage {
		t.Fatalf("add: %v", err)
	}
	if state(t, e, id).MaxLamport != before {
		t.Fatal("event written")
	}
}

func TestRemoveIgnoresDuplicateInput(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	createWithPeer(t, e, self, "")
	got, err := e.m.RemoveIgnores(context.Background(), "p", []string{"build", "(?d)build", " build "})
	if err != nil || slices.Contains(got, "(?d)build") || len(got) != len(DefaultIgnores)-1 {
		t.Fatalf("got %v %v", got, err)
	}
}

// Review finding 2: forget takes a folder's .stfolder marker away before
// anything else, so a Syncthing scan still running on the control folder
// can never announce the logs as deleted. If the marker cannot be removed,
// the logs stay.
func TestForgetRemovesMarkerBeforeLogs(t *testing.T) {
	skipIfRoot(t)
	self := testDevice(2)
	e := newEnv(t, self)
	id := "abcdabcdabcdabcd"
	memberOfForeignPool(t, e, id, testDevice(1), []byte("s"))
	p, _ := e.store.Get(id)
	p.Status = store.StatusRemoved
	putPool(t, e, p)
	marker := filepath.Join(CtlDir(e.paths.PoolsDir, id), ".stfolder")
	noErr(t, os.MkdirAll(marker, 0o700))
	noErr(t, os.WriteFile(filepath.Join(marker, "x"), nil, 0o600))
	noErr(t, os.Chmod(marker, 0o500))
	t.Cleanup(func() { os.Chmod(marker, 0o700) })

	if _, err := e.m.LeavePool(context.Background(), "p"); err == nil {
		t.Fatal("forget reported success although the marker is still there")
	}
	logs, err := ledger.LoadDir(CtlDir(e.paths.PoolsDir, id))
	noErr(t, err)
	if len(logs) == 0 {
		t.Fatal("logs deleted while the control folder marker was still present")
	}

	noErr(t, os.Chmod(marker, 0o700))
	noErr(t, e.m.forget(p))
	if _, err := os.Stat(CtlDir(e.paths.PoolsDir, id)); !os.IsNotExist(err) {
		t.Fatalf("ctl dir not removed: %v", err)
	}
}
