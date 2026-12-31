package pool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/pathguard"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/syncthing/stfake"
	"github.com/masteradmin-ch/blackup/internal/version"
)

type env struct {
	m     *Manager
	fake  *stfake.Fake
	clock *fakeClock
	home  string
	paths config.Paths
	store *store.Store
	kicks atomic.Int32
}

// newEnv builds a Manager for device self with its own BLACKUP_HOME-like layout.
func newEnv(t *testing.T, self string) *env {
	t.Helper()
	base, err := pathguard.Normalize(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	state := filepath.Join(base, "state")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := config.Paths{
		ConfigFile: filepath.Join(state, "config.json"), StateFile: filepath.Join(state, "state.json"),
		SyncthingHome: filepath.Join(state, "syncthing"), PoolsDir: filepath.Join(state, "pools"), Socket: filepath.Join(state, "s.sock"),
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DeviceName = "dev-" + self[:3]
	cfg.DefaultPoolDir = filepath.Join(home, "blackup") // never the real ~/blackup
	st, err := store.Open(paths.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{fake: stfake.New(self), clock: newClock(), home: home, paths: paths, store: st}
	e.m = NewManager(Deps{
		Self: self, Config: cfg, ConfigPath: paths.ConfigFile, Paths: paths, Store: st,
		Rules: pathguard.Rules{Home: home, StateDir: state}, API: e.fake,
		Kick: func() { e.kicks.Add(1) }, Now: e.clock.Now,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return e
}

func TestCreatePool(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	dir := filepath.Join(e.home, "Projekte")
	res, err := e.m.CreatePool(context.Background(), "projects", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Pool.Name != "projects" || res.Pool.Status != "member" || res.Pool.Path != dir || e.kicks.Load() == 0 {
		t.Fatalf("result = %+v kicks=%d", res, e.kicks.Load())
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatal("pool folder not created")
	}
	code, err := invite.Decode(res.Code)
	if err != nil || code.PoolID != res.Pool.ID || !slices.Equal(code.Devices, []string{self}) || code.Name != "projects" {
		t.Fatalf("code = %+v err=%v", code, err)
	}
	st, _ := ledger.Open(CtlDir(e.paths.PoolsDir, res.Pool.ID), self).State()
	if !st.Exists || !st.IsMember(self) || !st.Open || !slices.Equal(st.Ignores, DefaultIgnores) || string(st.Secret) != string(code.Secret) {
		t.Fatalf("ledger state = %+v", st)
	}
	if st.Members[self].Name != "dev-"+self[:3] {
		t.Fatalf("creator name = %q", st.Members[self].Name)
	}
	fi, _ := os.Stat(CtlDir(e.paths.PoolsDir, res.Pool.ID))
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("ctl dir perm %v", fi.Mode().Perm())
	}
	if p, ok := e.store.Get(res.Pool.ID); !ok || p.Status != store.StatusMember || !p.JoinedAt.Equal(e.clock.Now()) {
		t.Fatalf("store = %+v", p)
	}
}

// The build folders of software projects are in the list only when the user
// says that the folder has some.
func TestCreateSoftware(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	for name, want := range map[string][]string{"photos": DefaultIgnores, "code": append(slices.Clone(DefaultIgnores), "build", "dist", "target")} {
		res, err := e.m.CreatePool(context.Background(), name, filepath.Join(e.home, name), name == "code")
		if err != nil {
			t.Fatal(err)
		}
		st, err := ledger.Open(CtlDir(e.paths.PoolsDir, res.Pool.ID), self).State()
		if err != nil || !slices.Equal(st.Ignores, want) {
			t.Errorf("%s: %v, want %v (%v)", name, st.Ignores, want, err)
		}
	}
}

func TestCreateRejectsBadNames(t *testing.T) {
	e := newEnv(t, testDevice(1))
	ctx := context.Background()
	bad := []string{"", "   ", strings.Repeat("ä", 40), strings.Repeat("x", invite.MaxNameBytes+1), "a\nb", "tab\there", "esc\x1b[31m", "del\x7f", "nul\x00", "bad\xffutf8",
		"bidi\u202eevil", "zero\u200bwidth", "bom\ufeffname", "soft\u00adhyphen"}
	for _, n := range bad {
		_, err := e.m.CreatePool(ctx, n, filepath.Join(e.home, "x"), false)
		if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "invalid name") {
			t.Errorf("name %q: err = %v, want usage error about the name", n, err)
		}
	}
	if len(e.store.Pools()) != 0 {
		t.Fatal("a rejected name left a pool behind")
	}
	if _, err := os.Stat(filepath.Join(e.home, "x")); !os.IsNotExist(err) {
		t.Fatal("a rejected name created the folder")
	}
	for i, n := range []string{"Über Projekte 🚀", strings.Repeat("x", invite.MaxNameBytes), "  padded  "} {
		res, err := e.m.CreatePool(ctx, n, filepath.Join(e.home, fmt.Sprint("ok", i)), false)
		if err != nil {
			t.Errorf("name %q rejected: %v", n, err)
			continue
		}
		if res.Pool.Name != strings.TrimSpace(n) {
			t.Errorf("name %q stored as %q", n, res.Pool.Name)
		}
	}
}

// A name that is a valid pool ID could later be taken for another pool.
func TestNewPoolNamesMustNotLookLikeAPoolID(t *testing.T) {
	e := newEnv(t, testDevice(1))
	ctx := context.Background()
	const idLike = "abcdefgh23456777"
	_, err := e.m.CreatePool(ctx, idLike, filepath.Join(e.home, "x"), false)
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "invalid name") || !strings.Contains(err.Error(), "pool ID") {
		t.Errorf("create: %v", err)
	}
	_, code := newCode(t, testDevice(2))
	_, err = e.m.JoinPool(ctx, code, filepath.Join(e.home, "x"), idLike)
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "pool ID") || !strings.Contains(err.Error(), "--name") {
		t.Errorf("join: %v", err)
	}
	if len(e.store.Pools()) != 0 {
		t.Fatalf("pools = %+v", e.store.Pools())
	}
	if _, err := e.m.CreatePool(ctx, "abcdefgh2345677", filepath.Join(e.home, "x"), false); err != nil {
		t.Errorf("a name of 15 characters: %v", err)
	}
}

func TestCreateRejectsDuplicateNameAndNestedPath(t *testing.T) {
	e := newEnv(t, testDevice(1))
	ctx := context.Background()
	dir := filepath.Join(e.home, "p")
	if _, err := e.m.CreatePool(ctx, "p", dir, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.CreatePool(ctx, "p", filepath.Join(e.home, "q"), false); model.KindOf(err) != model.KindConflict {
		t.Errorf("duplicate name: %v", err)
	}
	for _, path := range []string{dir, filepath.Join(dir, "sub")} {
		if _, err := e.m.CreatePool(ctx, "other", path, false); model.KindOf(err) != model.KindConflict {
			t.Errorf("path %s: err = %v, want conflict", path, err)
		}
	}
	for _, path := range []string{e.home + "/..", e.home, "", filepath.Join(e.paths.PoolsDir, "x")} {
		if _, err := e.m.CreatePool(ctx, "other", path, false); model.KindOf(err) != model.KindUsage {
			t.Errorf("path %q: err = %v, want usage", path, err)
		}
	}
	if len(e.store.Pools()) != 1 {
		t.Fatalf("pools = %+v", e.store.Pools())
	}
}

// TestConcurrentCreatesAreSerialized checks R1: parallel use cases must not
// race on the store or the ledger, and a name can only be taken once.
func TestConcurrentCreatesAreSerialized(t *testing.T) {
	e := newEnv(t, testDevice(1))
	ctx := context.Background()
	var wg sync.WaitGroup
	var ok atomic.Int32
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.m.CreatePool(ctx, "same", filepath.Join(e.home, fmt.Sprint("s", i)), false); err == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 || len(e.store.Pools()) != 1 {
		t.Fatalf("successful creates = %d, pools = %d", ok.Load(), len(e.store.Pools()))
	}
}

func issueCode(t *testing.T, poolID string, secret []byte, devices ...string) string {
	t.Helper()
	c, err := invite.Encode(invite.Code{PoolID: poolID, Secret: secret, Name: "projects", Devices: devices})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newCode(t *testing.T, devices ...string) (id, code string) {
	t.Helper()
	secret, err := invite.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	id, err = invite.NewPoolID()
	if err != nil {
		t.Fatal(err)
	}
	return id, issueCode(t, id, secret, devices...)
}

func TestJoinPool(t *testing.T) {
	a, b := testDevice(1), testDevice(2)
	e := newEnv(t, b)
	id, code := newCode(t, a)
	dir := filepath.Join(e.home, "Beitritt")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "existing.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	sum, err := e.m.JoinPool(context.Background(), "  "+strings.ToLower(code)+"\n", dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Status != "joining" || sum.Name != "projects" || sum.State != "waiting-for-member" || sum.ID != id || e.kicks.Load() == 0 {
		t.Fatalf("summary = %+v", sum)
	}
	p, _ := e.store.Get(id)
	if p.Invite != code || p.Status != store.StatusJoining || p.Path != dir {
		t.Fatalf("store = %+v", p)
	}
	for _, d := range []string{CtlDir(e.paths.PoolsDir, id), JoinDir(e.paths.PoolsDir, id)} {
		if fi, err := os.Stat(d); err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v", d, err)
		}
	}
	if logs, _ := ledger.LoadDir(CtlDir(e.paths.PoolsDir, id)); len(logs) != 0 {
		t.Fatalf("joining device wrote to the ledger: %v", logs)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "existing.txt")); string(b) != "mine" {
		t.Fatal("existing data touched")
	}
	_, err = e.m.JoinPool(context.Background(), code, filepath.Join(e.home, "again"), "other")
	if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "blackup pool leave projects") {
		t.Fatalf("second join: %v", err)
	}
}

func TestJoinErrors(t *testing.T) {
	a := testDevice(1)
	e := newEnv(t, a)
	ctx := context.Background()
	if _, err := e.m.JoinPool(ctx, "BLK1-NOPE", filepath.Join(e.home, "x"), ""); model.KindOf(err) != model.KindUsage {
		t.Errorf("bad code: %v", err)
	}
	ownID, own := newCode(t, a)
	_, err := e.m.JoinPool(ctx, own, filepath.Join(e.home, "x"), "")
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "lists no device but this one") {
		t.Errorf("own code: %v", err)
	}
	otherID, other := newCode(t, testDevice(2))
	if _, err := e.m.JoinPool(ctx, other, e.home, ""); model.KindOf(err) != model.KindUsage {
		t.Errorf("home as path: %v", err)
	}
	if _, err := e.m.JoinPool(ctx, other, filepath.Join(e.home, "x"), "bad\nname"); model.KindOf(err) != model.KindUsage {
		t.Errorf("bad --name: %v", err)
	}
	if len(e.store.Pools()) != 0 {
		t.Fatalf("failed joins left pools: %+v", e.store.Pools())
	}
	assertNoPoolDirs(t, e, ownID, otherID)
	if _, err := os.Stat(filepath.Join(e.home, "x")); !os.IsNotExist(err) {
		t.Fatal("failed join created the data folder")
	}
}

// assertNoPoolDirs fails if control or join folders exist for the pools.
func assertNoPoolDirs(t *testing.T, e *env, ids ...string) {
	t.Helper()
	for _, id := range ids {
		for _, d := range []string{CtlDir(e.paths.PoolsDir, id), JoinDir(e.paths.PoolsDir, id)} {
			if _, err := os.Stat(d); !os.IsNotExist(err) {
				t.Errorf("%s exists after a rejected join (err=%v)", d, err)
			}
		}
	}
}

func TestJoinKnownPoolPointsToLeave(t *testing.T) {
	for _, status := range []store.Status{store.StatusJoining, store.StatusRejected, store.StatusRemoved, store.StatusLeaving} {
		e := newEnv(t, testDevice(2))
		id, code := newCode(t, testDevice(1))
		if err := e.store.Put(store.Pool{ID: id, Name: "old", Path: filepath.Join(e.home, "old"), Status: status}); err != nil {
			t.Fatal(err)
		}
		_, err := e.m.JoinPool(context.Background(), code, filepath.Join(e.home, "new"), "")
		if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "blackup pool leave old") {
			t.Errorf("status %s: err = %v", status, err)
		}
	}
}

func TestJoinNameClash(t *testing.T) {
	b := testDevice(2)
	e := newEnv(t, b)
	ctx := context.Background()
	if _, err := e.m.CreatePool(ctx, "projects", filepath.Join(e.home, "mine"), false); err != nil {
		t.Fatal(err)
	}
	id, code := newCode(t, testDevice(1))
	_, err := e.m.JoinPool(ctx, code, filepath.Join(e.home, "theirs"), "")
	if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "--name") || !strings.Contains(err.Error(), `"projects"`) {
		t.Fatalf("err = %v, want conflict naming the pool and mentioning --name", err)
	}
	if _, err := os.Stat(filepath.Join(e.home, "theirs")); !os.IsNotExist(err) {
		t.Fatal("clashing join created the folder")
	}
	assertNoPoolDirs(t, e, id)
	sum, err := e.m.JoinPool(ctx, code, filepath.Join(e.home, "theirs"), "projects-2")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Name != "projects-2" || sum.ID != id {
		t.Fatalf("summary = %+v", sum)
	}
}

func TestInviteListsMembersSelfFirst(t *testing.T) {
	self, other := testDevice(9), testDevice(1)
	e := newEnv(t, self)
	ctx := context.Background()
	res, err := e.m.CreatePool(ctx, "p", filepath.Join(e.home, "p"), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Open(CtlDir(e.paths.PoolsDir, res.Pool.ID), self).Append(ledger.TypeJoined, ledger.JoinedData{Device: other, Name: "o"}); err != nil {
		t.Fatal(err)
	}
	s, err := e.m.Invite(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	c, _ := invite.Decode(s)
	if !slices.Equal(c.Devices, []string{self, other}) || c.PoolID != res.Pool.ID || c.Name != "p" {
		t.Fatalf("code = %+v", c)
	}
	if _, err := e.m.Invite(ctx, "nope"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("unknown pool: %v", err)
	}
}

func TestInviteRequiresMembership(t *testing.T) {
	e := newEnv(t, testDevice(2))
	ctx := context.Background()
	_, code := newCode(t, testDevice(1))
	if _, err := e.m.JoinPool(ctx, code, filepath.Join(e.home, "j"), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Invite(ctx, "projects"); model.KindOf(err) != model.KindConflict {
		t.Fatalf("invite while joining: %v", err)
	}
}

func TestListAndShow(t *testing.T) {
	self, other := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	ctx := context.Background()
	res, err := e.m.CreatePool(ctx, "p", filepath.Join(e.home, "p"), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Open(CtlDir(e.paths.PoolsDir, res.Pool.ID), self).Append(ledger.TypeJoined, ledger.JoinedData{Device: other, Name: "lap"}); err != nil {
		t.Fatal(err)
	}
	// The reconciler (Task 15) would have created the data folder; the fake,
	// like real Syncthing, reports no status for unknown folders.
	fid := DataFolderID(res.Pool.ID)
	e.fake.FoldersM[fid] = syncthing.Folder{ID: fid, Path: res.Pool.Path}
	e.fake.StatusM[fid] = syncthing.FolderStatus{State: "syncing", GlobalBytes: 200, InSyncBytes: 50}
	e.fake.Conns[other] = syncthing.Connection{Connected: true}
	if err := os.WriteFile(filepath.Join(e.home, "p", "a.sync-conflict-20260927-120000-ABCDEFG.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	list, err := e.m.ListPools(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	s := list[0]
	if s.State != "syncing" || s.Completion != 25 || s.Members != 2 || s.Online != 1 || !s.Open {
		t.Fatalf("summary = %+v", s)
	}
	d, err := e.m.ShowPool(ctx, res.Pool.ID[:6])
	if err != nil {
		t.Fatal(err)
	}
	if len(d.MemberList) != 2 || d.Conflicts != 1 || len(d.Ignores) != len(DefaultIgnores) {
		t.Fatalf("detail = %+v", d)
	}
	var selfSeen bool
	for _, m := range d.MemberList {
		if m.Device == self {
			selfSeen = m.Self
		}
		if m.Device == other && (!m.Online || m.Name != "lap" || m.Self) {
			t.Fatalf("member view = %+v", m)
		}
	}
	if !selfSeen {
		t.Fatal("self not marked")
	}
	if _, err := e.m.ShowPool(ctx, "nope"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("unknown pool: %v", err)
	}
}

func TestSummaryWithoutSyncthingFolder(t *testing.T) {
	e := newEnv(t, testDevice(1))
	ctx := context.Background()
	if _, err := e.m.CreatePool(ctx, "p", filepath.Join(e.home, "p"), false); err != nil {
		t.Fatal(err)
	}
	list, _ := e.m.ListPools(ctx)
	if len(list) != 1 || list[0].State != "unknown" || list[0].Completion != 0 {
		t.Fatalf("list = %+v", list)
	}
}

func TestStatus(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	e.m.d.SyncthingState = func() model.SyncthingView { return model.SyncthingView{Running: true, PID: 42} }
	ctx := context.Background()
	if _, err := e.m.CreatePool(ctx, "p", filepath.Join(e.home, "p"), false); err != nil {
		t.Fatal(err)
	}
	sv, err := e.m.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sv.DeviceID != self || sv.DeviceName != "dev-"+self[:3] || sv.Version != version.String() ||
		!sv.Syncthing.Running || sv.Syncthing.PID != 42 || sv.Syncthing.Version == "" || len(sv.Pools) != 1 {
		t.Fatalf("status = %+v", sv)
	}
	if sv.Paused {
		t.Fatalf("paused without a pause: %+v", sv)
	}
	since := e.clock.Now()
	e.m.d.Pause = func() model.PauseView { return model.PauseView{Paused: true, Since: &since} }
	if sv, err = e.m.Status(ctx); err != nil || !sv.Paused || sv.Since == nil || !sv.Since.Equal(since) {
		t.Fatalf("paused status = %+v %v", sv, err)
	}
}

// ownLogEnv is a pool that A created and admitted self into; self has not
// written its own log (yet) in this control folder.
func ownLogEnv(t *testing.T) (e *env, id, ctl, a string) {
	t.Helper()
	self, a := testDevice(2), testDevice(1)
	e = newEnv(t, self)
	id, _ = invite.NewPoolID()
	ctl = CtlDir(e.paths.PoolsDir, id)
	mustAppend(t, ctl, a, ledger.TypeCreated, ledger.CreatedData{Name: "p", Secret: []byte("s")})
	mustAppend(t, ctl, a, ledger.TypeJoined, ledger.JoinedData{Device: self, Name: "b"})
	e.fake.FoldersM[CtlFolderID(id)] = syncthing.Folder{ID: CtlFolderID(id), Path: ctl}
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle"}
	e.fake.Conns[a] = syncthing.Connection{Connected: true}
	return e, id, ctl, a
}

func ownLog(t *testing.T, ctl, self string) []ledger.Event {
	t.Helper()
	logs, err := ledger.LoadDir(ctl)
	if err != nil {
		t.Fatal(err)
	}
	return logs[self]
}

func TestAppendOwnWithLocalOwnLogSkipsSyncCheck(t *testing.T) {
	e, id, ctl, _ := ownLogEnv(t)
	self := e.m.d.Self
	mustAppend(t, ctl, self, ledger.TypeRenamed, ledger.RenamedData{Name: "old"})
	e.fake.FoldersM = map[string]syncthing.Folder{} // Syncthing knows nothing: must not matter
	e.fake.Calls = nil
	ev, err := e.m.appendOwn(context.Background(), id, ledger.TypeRenamed, ledger.RenamedData{Name: "new"})
	if err != nil || ev.Seq != 2 {
		t.Fatalf("event = %+v err = %v", ev, err)
	}
	if len(e.fake.Calls) != 0 {
		t.Fatalf("API calls = %v, want none", e.fake.Calls)
	}
}

// TestAppendOwnWaitsForSyncedControlFolder checks R2: without a local own log
// (e.g. right after a re-join) this device may only start its log once the
// control folder is in sync with a connected member, or it could reuse seq
// numbers of its old log.
func TestAppendOwnWaitsForSyncedControlFolder(t *testing.T) {
	cases := []struct {
		name  string
		setup func(e *env, id, ctl, a string)
	}{
		{"ctl folder unknown to syncthing", func(e *env, id, _, _ string) { delete(e.fake.FoldersM, CtlFolderID(id)) }},
		{"ctl folder syncing", func(e *env, id, _, _ string) {
			e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "syncing"}
		}},
		{"files still needed", func(e *env, id, _, _ string) {
			e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle", NeedFiles: 1}
		}},
		{"bytes still needed", func(e *env, id, _, _ string) {
			e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle", NeedBytes: 10}
		}},
		{"items still needed", func(e *env, id, _, _ string) {
			e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle", NeedTotalItems: 1}
		}},
		{"folder status fails", func(e *env, _, _, _ string) { e.fake.Fail["FolderStatus"] = errors.New("boom") }},
		{"no member connected", func(e *env, _, _, a string) { e.fake.Conns[a] = syncthing.Connection{} }},
		{"only a non-member connected", func(e *env, _, _, a string) {
			e.fake.Conns[a] = syncthing.Connection{}
			e.fake.Conns[testDevice(7)] = syncthing.Connection{Connected: true}
		}},
		// Reviewer scenario: B was a member before (admitted by C, wrote its
		// own log), left, and A re-admitted it. C's log and B's old log have
		// not arrived yet, so the local ledger looks like a first membership.
		{"re-admitted, old logs still missing", func(e *env, id, _, _ string) {
			e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "syncing", NeedFiles: 2, NeedBytes: 900}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, id, ctl, a := ownLogEnv(t)
			c.setup(e, id, ctl, a)
			_, err := e.m.appendOwn(context.Background(), id, ledger.TypeRenamed, ledger.RenamedData{Name: "x"})
			if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "not yet synced") {
				t.Fatalf("err = %v, want conflict", err)
			}
			if got := ownLog(t, ctl, e.m.d.Self); len(got) != 0 {
				t.Fatalf("own log written: %+v", got)
			}
		})
	}
}

func TestAppendOwnStartsLogWhenSyncedWithMember(t *testing.T) {
	e, id, ctl, _ := ownLogEnv(t)
	ev, err := e.m.appendOwn(context.Background(), id, ledger.TypeRenamed, ledger.RenamedData{Name: "x"})
	if err != nil || ev.Seq != 1 {
		t.Fatalf("event = %+v err = %v", ev, err)
	}
	if got := ownLog(t, ctl, e.m.d.Self); len(got) != 1 {
		t.Fatalf("own log = %+v", got)
	}
}

func TestAppendOwnNeverBlocksLeft(t *testing.T) {
	e, id, ctl, a := ownLogEnv(t)
	delete(e.fake.FoldersM, CtlFolderID(id))
	e.fake.Conns[a] = syncthing.Connection{}
	if _, err := e.m.appendOwn(context.Background(), id, ledger.TypeLeft, nil); err != nil {
		t.Fatal(err)
	}
	if got := ownLog(t, ctl, e.m.d.Self); len(got) != 1 || got[0].Type != ledger.TypeLeft {
		t.Fatalf("own log = %+v", got)
	}
}

func mustAppend(t *testing.T, ctl, dev string, typ ledger.Type, data any) {
	t.Helper()
	if _, err := ledger.Open(ctl, dev).Append(typ, data); err != nil {
		t.Fatal(err)
	}
}

func TestCreateRollsBackOnFailure(t *testing.T) {
	e := newEnv(t, testDevice(1))
	ctx := context.Background()
	// A directory where state.json belongs makes Store.Put fail after the
	// folders and the ledger were already written.
	if err := os.MkdirAll(e.paths.StateFile, 0o700); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(e.home, "new", "deep")
	if _, err := e.m.CreatePool(ctx, "a", fresh, false); err == nil {
		t.Fatal("create succeeded")
	}
	if _, err := os.Stat(filepath.Join(e.home, "new")); !os.IsNotExist(err) {
		t.Fatal("created data folders not removed")
	}
	existing := filepath.Join(e.home, "existing")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.CreatePool(ctx, "b", existing, false); err == nil {
		t.Fatal("create succeeded")
	}
	if _, err := os.Stat(existing); err != nil {
		t.Fatal("pre-existing data folder removed")
	}
	if entries, _ := os.ReadDir(e.paths.PoolsDir); len(entries) != 0 {
		t.Fatalf("control folders left behind: %v", entries)
	}
}

func TestSummaryKeepsLedgerErrorBesideFolderStatus(t *testing.T) {
	skipIfRoot(t)
	self := testDevice(1)
	e := newEnv(t, self)
	ctx := context.Background()
	res, err := e.m.CreatePool(ctx, "p", filepath.Join(e.home, "p"), false)
	if err != nil {
		t.Fatal(err)
	}
	fid := DataFolderID(res.Pool.ID)
	e.fake.FoldersM[fid] = syncthing.Folder{ID: fid}
	logFile := filepath.Join(CtlDir(e.paths.PoolsDir, res.Pool.ID), ledger.LogDirName, self+".jsonl")
	if err := os.Chmod(logFile, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(logFile, 0o600) })

	e.fake.StatusM[fid] = syncthing.FolderStatus{State: "idle"}
	list, _ := e.m.ListPools(ctx)
	if !strings.Contains(list[0].Error, "permission denied") {
		t.Fatalf("ledger error lost: %+v", list[0])
	}
	e.fake.StatusM[fid] = syncthing.FolderStatus{State: "error", Error: "folder marker missing"}
	list, _ = e.m.ListPools(ctx)
	if !strings.Contains(list[0].Error, "permission denied") || !strings.Contains(list[0].Error, "folder marker missing") {
		t.Fatalf("errors not joined: %q", list[0].Error)
	}
}

func TestShowCountsConflictsDespiteUnreadableSubfolder(t *testing.T) {
	skipIfRoot(t)
	e := newEnv(t, testDevice(1))
	ctx := context.Background()
	dir := filepath.Join(e.home, "p")
	if _, err := e.m.CreatePool(ctx, "p", dir, false); err != nil {
		t.Fatal(err)
	}
	conflict := "x.sync-conflict-20260927-120000-ABCDEFG.txt"
	for _, sub := range []string{"a", "z", ".stversions", ".stfolder", "locked"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, sub, conflict), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	locked := filepath.Join(dir, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	d, err := e.m.ShowPool(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if d.Conflicts != 2 || d.ConflictsError != "" {
		t.Fatalf("conflicts = %d (%q), want 2 (a and z)", d.Conflicts, d.ConflictsError)
	}
}

func TestShowReportsUnreadablePoolFolder(t *testing.T) {
	e := newEnv(t, testDevice(1))
	ctx := context.Background()
	dir := filepath.Join(e.home, "p")
	if _, err := e.m.CreatePool(ctx, "p", dir, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	d, err := e.m.ShowPool(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if d.Conflicts != 0 || d.ConflictsError == "" {
		t.Fatalf("detail = %+v, want a conflicts error", d)
	}
}

// Review finding 1: a device whose removal the other members never saw is
// still listed in their invite codes. It must be able to join again with
// such a code instead of being told the code lists itself.
func TestJoinWithCodeListingThisDeviceAndOthers(t *testing.T) {
	self, a := testDevice(2), testDevice(1)
	e := newEnv(t, self)
	id, code := newCode(t, a, self)
	if _, err := e.m.JoinPool(context.Background(), code, filepath.Join(e.home, "x"), ""); err != nil {
		t.Fatal(err)
	}
	tick(t, e)
	for _, fid := range []string{CtlFolderID(id), JoinFolderID(id)} {
		f := e.fake.FoldersM[fid]
		if !sharedWithDev(f, a) || len(f.Devices) != 2 { // a + self
			t.Fatalf("%s = %+v", fid, f)
		}
	}
}

// Empty lists must reach JSON as [] rather than null (E2E finding B2).
func TestEmptyListsMarshalAsArrays(t *testing.T) {
	e := newEnv(t, testDevice(2))
	ctx := context.Background()
	list, err := e.m.ListPools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sv, err := e.m.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, code := newCode(t, testDevice(1))
	if _, err := e.m.JoinPool(ctx, code, filepath.Join(e.home, "j"), ""); err != nil {
		t.Fatal(err)
	}
	d, err := e.m.ShowPool(ctx, "projects")
	if err != nil {
		t.Fatal(err)
	}
	for what, v := range map[string]any{"pool list": list, "status pools": sv.Pools, "joining member list": d.MemberList} {
		if b, _ := json.Marshal(v); string(b) != "[]" {
			t.Errorf("%s = %s, want []", what, b)
		}
	}
}
