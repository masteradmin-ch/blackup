package pool

import (
	"bytes"
	"context"
	"errors"
	"os"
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

// setPaused wires a pause into e that the test switches.
func setPaused(e *env) (set func(bool)) {
	on := false
	var resumed time.Time
	e.m.d.Paused = func() bool { return on }
	e.m.d.ResumedAt = func() time.Time { return resumed }
	return func(v bool) {
		if on && !v {
			resumed = e.clock.Now()
		}
		on = v
	}
}

func ctlFiles(t *testing.T, e *env, id string) map[string]string {
	t.Helper()
	out := map[string]string{}
	dir := filepath.Join(CtlDir(e.paths.PoolsDir, id), ledger.LogDirName)
	ents, err := os.ReadDir(dir)
	noErr(t, err)
	for _, f := range ents {
		b, err := os.ReadFile(filepath.Join(dir, f.Name()))
		noErr(t, err)
		out[f.Name()] = string(b)
	}
	return out
}

func sameFiles(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// pausedEnv has member pool "docs" shared with the returned device, ticked
// once and then paused.
func pausedEnv(t *testing.T) (e *env, set func(bool), id, peer string) {
	t.Helper()
	e = newEnv(t, testDevice(1))
	set = setPaused(e)
	res := mustCreate(t, e, "docs", filepath.Join(e.home, "docs"))
	id, peer = res.Pool.ID, testDevice(2)
	appendAs(t, e, id, testDevice(1), ledger.TypeJoined, ledger.JoinedData{Device: peer, Name: "laptop"})
	tick(t, e)
	set(true)
	return e, set, id, peer
}

// While paused every action that needs the others is refused with the typed
// error, before it wrote anything or asked Syncthing.
func TestPausedRefusals(t *testing.T) {
	e, _, id, peer := pausedEnv(t)
	checkRefusals(t, e, id, peer, model.CodePaused, "syncing is paused on this device; resume it first")
}

// The same while Syncthing is not back after a pause: the device is not
// paused then, and the error says so.
func TestStartingRefusals(t *testing.T) {
	e, set, id, peer := pausedEnv(t)
	set(false)
	e.m.d.Ready = func() error { return model.ErrSyncthingStarting }
	checkRefusals(t, e, id, peer, model.CodeSyncthingNotReady, "Syncthing is still starting, try again shortly")
	if _, err := e.m.DevicesSeen(context.Background()); model.CodeOf(err) != model.CodeSyncthingNotReady {
		t.Errorf("DevicesSeen: %v", err)
	}
	calls := len(e.fake.Calls)
	tick(t, e)
	if len(e.fake.Calls) != calls {
		t.Errorf("asked Syncthing %v", e.fake.Calls[calls:])
	}
}

func checkRefusals(t *testing.T, e *env, id, peer, wantCode, wantText string) {
	t.Helper()
	ctx := context.Background()
	other := newEnv(t, testDevice(3))
	code := mustCreate(t, other, "far", filepath.Join(other.home, "far")).Code
	conflictCopy := filepath.Join(e.home, "docs", "a.sync-conflict-20261228-120000-ABCDEFG.txt")
	noErr(t, os.WriteFile(conflictCopy, []byte("x"), 0o600))

	files, stateFile := ctlFiles(t, e, id), readFile(t, e.paths.StateFile)
	cfgFile, _ := os.ReadFile(e.paths.ConfigFile)
	calls, kicks := len(e.fake.Calls), e.kicks.Load()
	for name, call := range map[string]func() error{
		"CreatePool": func() error { _, err := e.m.CreatePool(ctx, "new", filepath.Join(e.home, "new"), false); return err },
		"JoinPool":   func() error { _, err := e.m.JoinPool(ctx, code, filepath.Join(e.home, "far"), ""); return err },
		"Invite":     func() error { _, err := e.m.Invite(ctx, "docs"); return err },
		"OpenPool":   func() error { return e.m.OpenPool(ctx, "docs") },
		"ClosePool":  func() error { return e.m.ClosePool(ctx, "docs") },
		"LeavePool":  func() error { _, err := e.m.LeavePool(ctx, "docs"); return err },
		"RemoveMember": func() error {
			return e.m.RemoveMember(ctx, "docs", peer)
		},
		"SetDeviceName":      func() error { return e.m.SetDeviceName(ctx, "desktop") },
		"SetDeviceAddresses": func() error { _, err := e.m.SetDeviceAddresses(ctx, []string{"tcp://203.0.113.5:22000"}); return err },
		"ResolveConflicts": func() error {
			_, err := e.m.ResolveConflicts(ctx, "docs", model.ResolveRequest{Keep: "current", Items: []model.ResolveItem{{Path: filepath.Base(conflictCopy)}}})
			return err
		},
		"Pending": func() error { _, err := e.m.Pending(ctx, "docs", "", 0); return err },
	} {
		err := call()
		if model.KindOf(err) != model.KindConflict || model.CodeOf(err) != wantCode ||
			err.Error() != wantText {
			t.Errorf("%s: %v", name, err)
		}
		if !sameFiles(files, ctlFiles(t, e, id)) {
			t.Fatalf("%s wrote to the pool log", name)
		}
	}
	if got := readFile(t, e.paths.StateFile); got != stateFile {
		t.Error("state.json changed")
	}
	if got, _ := os.ReadFile(e.paths.ConfigFile); !bytes.Equal(got, cfgFile) {
		t.Error("config.json changed")
	}
	if len(e.fake.Calls) != calls || e.kicks.Load() != kicks {
		t.Errorf("asked Syncthing %v, kicked %d", e.fake.Calls[calls:], e.kicks.Load()-kicks)
	}
	for _, p := range []string{conflictCopy, filepath.Join(e.home, "docs")} {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}
	for _, p := range []string{filepath.Join(e.home, "new"), filepath.Join(e.home, "far")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s was made", p)
		}
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	noErr(t, err)
	return string(b)
}

// A paused device asks Syncthing nothing at all, in no tick and no query,
// and says "paused" instead of an error.
func TestSummaryPaused(t *testing.T) {
	e, set, id, peer := pausedEnv(t)
	seen := e.clock.Now().Add(-time.Hour)
	set(false)
	e.fake.Conns[peer] = syncthing.Connection{Connected: true}
	e.fake.Stats[peer] = syncthing.DeviceStat{LastSeen: seen}
	e.fake.CompletionM[DataFolderID(id)+"/"+peer] = syncthing.Completion{Completion: 100}
	tick(t, e)
	set(true)
	log := captureLog(e)
	ctx, calls := context.Background(), len(e.fake.Calls)
	files := ctlFiles(t, e, id)
	e.m.cfg.AnnounceAddresses = []string{"tcp://203.0.113.5:22000"} // due, but not now
	e.clock.Advance(100 * 24 * time.Hour)
	for range 3 {
		tick(t, e)
	}
	sv, err := e.m.Status(ctx)
	noErr(t, err)
	d, err := e.m.ShowPool(ctx, "docs")
	noErr(t, err)
	for _, s := range []model.PoolSummary{sv.Pools[0], d.PoolSummary} {
		if s.State != "paused" || s.Completion != 0 || s.Error != "" || s.Online != 0 || s.MembersSynced != 0 || s.OtherMembers != 1 || s.Status != "member" {
			t.Errorf("%+v", s)
		}
	}
	list, err := e.m.ListPools(ctx)
	noErr(t, err)
	// the list, which the window shows, has the members too
	for from, members := range map[string][]model.MemberView{"show": d.MemberList, "list": list[0].MemberList} {
		if len(members) != 2 {
			t.Errorf("%s: %+v", from, members)
		}
		for _, mv := range members {
			if mv.Self {
				continue
			}
			if mv.Online || mv.Completion != nil || mv.NeedFiles != 0 || mv.LastSeen == nil || !mv.LastSeen.Equal(seen) {
				t.Errorf("%s: %+v", from, mv)
			}
		}
	}
	bps, err := e.m.BackupPools(ctx)
	if err != nil || len(bps) != 1 || bps[0].Complete || !bps[0].Member {
		t.Errorf("backup pools %+v %v", bps, err)
	}
	if _, err := e.m.DevicesSeen(ctx); model.CodeOf(err) != model.CodePaused {
		t.Errorf("devices seen: %v", err)
	}
	if _, err := e.m.Conflicts(ctx, "docs"); err != nil {
		t.Error(err)
	}
	if _, err := e.m.PoolStats(ctx, "docs"); err != nil {
		t.Error(err)
	}
	if got := e.fake.Calls[calls:]; len(got) != 0 {
		t.Errorf("asked Syncthing: %v", got)
	}
	if !sameFiles(files, ctlFiles(t, e, id)) {
		t.Error("wrote to the pool log")
	}
	if log.Len() != 0 {
		t.Errorf("logged: %s", log)
	}
}

// suspendedAPI is a Syncthing that is stopped after n more calls.
type suspendedAPI struct {
	syncthing.API
	left int
}

func (s *suspendedAPI) gone() bool { s.left--; return s.left < 0 }

func (s *suspendedAPI) PendingDevices(ctx context.Context) (map[string]syncthing.PendingDevice, error) {
	if s.gone() {
		return nil, syncthing.ErrSuspended
	}
	return s.API.PendingDevices(ctx)
}

func (s *suspendedAPI) PendingFolders(ctx context.Context) (map[string]syncthing.PendingFolder, error) {
	if s.gone() {
		return nil, syncthing.ErrSuspended
	}
	return s.API.PendingFolders(ctx)
}

func (s *suspendedAPI) Connections(ctx context.Context) (map[string]syncthing.Connection, error) {
	if s.gone() {
		return nil, syncthing.ErrSuspended
	}
	return s.API.Connections(ctx)
}

func (s *suspendedAPI) DeviceStats(ctx context.Context) (map[string]syncthing.DeviceStat, error) {
	if s.gone() {
		return nil, syncthing.ErrSuspended
	}
	return s.API.DeviceStats(ctx)
}

func (s *suspendedAPI) Devices(ctx context.Context) ([]syncthing.Device, error) {
	if s.gone() {
		return nil, syncthing.ErrSuspended
	}
	return s.API.Devices(ctx)
}

func (s *suspendedAPI) Folders(ctx context.Context) ([]syncthing.Folder, error) {
	if s.gone() {
		return nil, syncthing.ErrSuspended
	}
	return s.API.Folders(ctx)
}

func (s *suspendedAPI) Ignores(ctx context.Context, f string) ([]string, error) {
	if s.gone() {
		return nil, syncthing.ErrSuspended
	}
	return s.API.Ignores(ctx, f)
}

func (s *suspendedAPI) FolderStatus(ctx context.Context, f string) (syncthing.FolderStatus, error) {
	if s.gone() {
		return syncthing.FolderStatus{}, syncthing.ErrSuspended
	}
	return s.API.FolderStatus(ctx, f)
}

func (s *suspendedAPI) Completion(ctx context.Context, f, d string) (syncthing.Completion, error) {
	if s.gone() {
		return syncthing.Completion{}, syncthing.ErrSuspended
	}
	return s.API.Completion(ctx, f, d)
}

// Syncthing stopped on purpose in the middle of a tick, wherever that is, is
// neither an error nor a reason to change anything.
func TestTickSuspendedHalfway(t *testing.T) {
	e, set, id, _ := pausedEnv(t)
	set(false)
	log := captureLog(e)
	files, state := ctlFiles(t, e, id), readFile(t, e.paths.StateFile)
	folders, devices := len(e.fake.FoldersM), len(e.fake.DevicesM)
	for n := range 12 {
		e.m.d.API = &suspendedAPI{API: e.fake, left: n}
		if err := e.m.Tick(context.Background()); err != nil {
			t.Fatalf("after %d calls: %v", n, err)
		}
	}
	if !sameFiles(files, ctlFiles(t, e, id)) || readFile(t, e.paths.StateFile) != state ||
		len(e.fake.FoldersM) != folders || len(e.fake.DevicesM) != devices {
		t.Fatal("something changed")
	}
	if s := log.String(); strings.Contains(s, "level=WARN") || strings.Contains(s, "level=ERROR") {
		t.Fatal(s)
	}
	// a Syncthing that is down for another reason stays an error
	e.m.d.API = e.fake
	e.fake.Fail["PendingDevices"] = errors.New("syncthing is not ready")
	if err := e.m.Tick(context.Background()); err == nil {
		t.Fatal("a real failure is hidden")
	}
}

// A leave that was not yet told goes on after the pause with the whole time
// to tell it, instead of counting the pause as silence of the others.
func TestPauseKeepsLeaving(t *testing.T) {
	e, set, id, peer := pausedEnv(t)
	set(false)
	mustLeave(t, e, "docs")
	e.clock.Advance(leaveSettle)
	tick(t, e)
	set(true)
	e.clock.Advance(1000 * e.m.cfg.LeaveNotifyTimeout())
	tick(t, e)
	set(false)
	e.m.SyncthingStarted()
	tick(t, e)
	if p, ok := e.store.Get(id); !ok || p.Status != store.StatusLeaving {
		t.Fatalf("forgotten without telling anybody: %+v", p)
	}
	e.fake.CompletionM[CtlFolderID(id)+"/"+peer] = syncthing.Completion{Completion: 100}
	e.clock.Advance(leaveSettle)
	tick(t, e)
	if _, ok := e.store.Get(id); ok {
		t.Fatal("the leave did not finish")
	}
}

// The time in which nobody could answer does not make a join rejected.
func TestPauseKeepsJoining(t *testing.T) {
	e, id, a, _ := joinerEnv(t)
	set := setPaused(e)
	e.fake.Conns[a] = syncthing.Connection{Connected: true}
	tick(t, e) // first contact
	set(true)
	e.clock.Advance(10 * e.m.cfg.JoinRejectAfter())
	tick(t, e)
	set(false)
	e.m.SyncthingStarted()
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusJoining {
		t.Fatalf("status %s", p.Status)
	}
	e.clock.Advance(e.m.cfg.JoinRejectAfter())
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusRejected {
		t.Fatalf("status %s, want rejected as without a pause", p.Status)
	}
}

// A device trying to join when the pause began has its probe time anew.
func TestPauseKeepsCandidates(t *testing.T) {
	e, set, _, _ := pausedEnv(t)
	set(false)
	x := testDevice(9)
	e.fake.PendingDev[x] = syncthing.PendingDevice{Name: "x", Time: e.clock.Now()}
	tick(t, e)
	set(true)
	e.clock.Advance(10 * e.m.cfg.JoinProbeTimeout())
	set(false)
	e.m.SyncthingStarted()
	tick(t, e)
	if !e.m.guard.IsCandidate(x) {
		t.Fatal("dropped because of the pause")
	}
}

// Members that share an empty pool: the pause does not count as the time in
// which they would have sent their files.
func TestPauseKeepsContentWait(t *testing.T) {
	e, id, a := admittedJoiner(t)
	set := setPaused(e)
	e.fake.Conns[a] = syncthing.Connection{Connected: true} // of unknown start
	setRemoteState(e, id, a, syncthing.RemoteStateValid)
	wantState(t, e, id, "sync-waiting", 0)
	set(true)
	e.clock.Advance(time.Hour)
	if s, c := shownState(t, e, id); s != "paused" || c != 0 {
		t.Fatalf("%s %v", s, c)
	}
	set(false)
	e.m.SyncthingStarted()
	wantState(t, e, id, "sync-waiting", 0)
	e.clock.Advance(emptyPoolAfter)
	wantState(t, e, id, "idle", 100)
}

// Syncthing started after a pause counts as a change, like the start of the
// daemon: something may have changed that nobody saw.
func TestSyncthingStartedCountsAsChange(t *testing.T) {
	e, set, _, _ := pausedEnv(t)
	e.clock.Advance(time.Hour)
	set(false)
	e.m.SyncthingStarted()
	ps, err := e.m.BackupPools(context.Background())
	if err != nil || !ps[0].LastChange.Equal(e.clock.Now()) {
		t.Fatalf("%+v %v", ps, err)
	}
}

// Ignores changed while paused already hold when Syncthing starts again: it
// reads the folder's file before the first tick could tell it.
func TestPausedIgnores(t *testing.T) {
	e, _, _, _ := pausedEnv(t)
	dir, ctx := filepath.Join(e.home, "docs"), context.Background()
	before := readFile(t, filepath.Join(dir, ".stignore"))
	if _, err := e.m.AddIgnores(ctx, "docs", []string{"big"}); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dir, ".stignore")) != before {
		t.Fatal("written into a folder without Syncthing's marker, such as an empty mount point")
	}
	noErr(t, os.Mkdir(filepath.Join(dir, ".stfolder"), 0o700))
	_, err := e.m.AddIgnores(ctx, "docs", []string{"huge"})
	noErr(t, err)
	want := append(slices.Clone(DefaultIgnores), "big", "huge")
	if got := strings.Split(strings.TrimSuffix(readFile(t, filepath.Join(dir, ".stignore")), "\n"), "\n"); !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
	keep := 3600
	if _, err := e.m.SetPoolSettings(ctx, "docs", model.PoolSettingsPatch{KeepVersionsS: &keep}); err != nil {
		t.Fatal(err)
	}
}

// A device whose own log has not arrived yet cannot write to the pool
// without Syncthing: the same error as for what a pause refuses.
func TestPausedIgnoresBeforeOwnLogArrived(t *testing.T) {
	e := newEnv(t, testDevice(1))
	id := "abcdefghijklmnop"
	memberOfForeignPool(t, e, id, testDevice(2), []byte("0123456789abcdef"))
	files := ctlFiles(t, e, id)
	setPaused(e)(true)
	if _, err := e.m.SetIgnores(context.Background(), id, []string{"other"}); model.CodeOf(err) != model.CodePaused {
		t.Fatalf("err = %v", err)
	}
	if !sameFiles(files, ctlFiles(t, e, id)) {
		t.Fatal("wrote to the pool log")
	}
}

// The waiting times start again when Syncthing runs, not at the resume: in
// between nobody could answer either, however long the start took.
func TestSlowStartKeepsLeaving(t *testing.T) {
	e, set, id, peer := pausedEnv(t)
	set(false)
	mustLeave(t, e, "docs")
	set(true)
	set(false)
	e.fake.CompletionM[CtlFolderID(id)+"/"+peer] = syncthing.Completion{Completion: 100} // from before the leave
	e.clock.Advance(2 * e.m.cfg.LeaveNotifyTimeout())
	e.m.SyncthingStarted()
	tick(t, e)
	if p, ok := e.store.Get(id); !ok || p.Status != store.StatusLeaving {
		t.Fatalf("forgotten before anybody could know: %+v", p)
	}
	e.clock.Advance(leaveSettle)
	tick(t, e)
	if _, ok := e.store.Get(id); ok {
		t.Fatal("the leave did not finish")
	}
}

// Ignores set while Syncthing starts hold for its first scan, too, and
// a file that is not blackup's is kept first.
func TestIgnoresWhileStartingKeepUserFile(t *testing.T) {
	e, set, id, _ := pausedEnv(t)
	set(false)
	e.m.d.Ready = func() error { return model.ErrSyncthingStarting }
	dir := filepath.Join(e.home, "docs")
	noErr(t, os.Mkdir(filepath.Join(dir, ".stfolder"), 0o700))
	noErr(t, os.WriteFile(filepath.Join(dir, ".stignore"), []byte("mine\n"), 0o600))
	want := slices.Clone(DefaultIgnores)
	for _, pat := range []string{"big", "huge"} {
		_, err := e.m.AddIgnores(context.Background(), "docs", []string{pat})
		noErr(t, err)
		want = append(want, pat)
		if got := readFile(t, filepath.Join(dir, ".stignore")); got != ignoreFile(want) {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	kept, err := filepath.Glob(filepath.Join(e.paths.StateDir(), "ignore-backups", id+".stignore*"))
	noErr(t, err)
	if len(kept) != 1 || readFile(t, kept[0]) != "mine\n" { // blackup's own list is not kept
		t.Fatalf("%v", kept)
	}
}

// failingStartAPI answers as the blocked client does after a failed start.
type failingStartAPI struct{ syncthing.API }

func (failingStartAPI) PendingDevices(context.Context) (map[string]syncthing.PendingDevice, error) {
	return nil, model.ErrorWithCode(model.KindConflict, model.CodeSyncthingNotReady, "Syncthing does not start: exit status 1")
}

// Syncthing may also fail to start again in the middle of a tick; the engine
// reports that, not the reconcile.
func TestTickNotReadyIsNoFailure(t *testing.T) {
	e, set, _, _ := pausedEnv(t)
	set(false)
	e.m.d.API = failingStartAPI{e.m.d.API}
	if err := e.m.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// An exclusion that no tick has given to Syncthing before the pause is in
// the file before Syncthing starts again: it scans before the first tick.
func TestIgnoresBeforeSyncthingStarts(t *testing.T) {
	e, set, id, _ := pausedEnv(t)
	dir := filepath.Join(e.home, "docs")
	file := filepath.Join(dir, ".stignore")
	noErr(t, os.Mkdir(filepath.Join(dir, ".stfolder"), 0o700))
	set(false)
	_, err := e.m.AddIgnores(context.Background(), "docs", []string{"big"})
	noErr(t, err)
	want := append(slices.Clone(DefaultIgnores), "big")
	if strings.Contains(readFile(t, file), "big") {
		t.Fatal("the tick does that while Syncthing runs")
	}
	set(true) // before that tick
	e.m.WriteIgnores()
	got := readFile(t, file)
	if got != strings.Join(want, "\n")+"\n" {
		t.Fatalf("%q, want %q", got, want)
	}
	copies := func() int {
		fs, _ := filepath.Glob(filepath.Join(e.m.settings().IgnoreBackupDir, id+"*"))
		return len(fs)
	}
	n := copies()
	e.m.WriteIgnores() // nothing to do
	if readFile(t, file) != got || copies() != n {
		t.Fatal("written again")
	}
	// not this device's any more
	noErr(t, os.WriteFile(file, []byte("mine\n"), 0o644))
	set(false)
	mustLeave(t, e, "docs")
	e.m.WriteIgnores()
	if readFile(t, file) != "mine\n" {
		t.Fatal("wrote into the folder of a pool this device left")
	}
}

// Whoever adds an exclusion while Syncthing is stopped must hear that it
// will not hold: the files could be sent before the next tick.
func TestPausedIgnoresThatCannotBeWritten(t *testing.T) {
	e, _, _, _ := pausedEnv(t)
	dir, ctx := filepath.Join(e.home, "docs"), context.Background()
	noErr(t, os.Mkdir(filepath.Join(dir, ".stfolder"), 0o700))
	file := filepath.Join(dir, ".stignore")
	if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	noErr(t, os.MkdirAll(filepath.Join(file, "x"), 0o700)) // also fails for root
	_, err := e.m.AddIgnores(ctx, "docs", []string{"big"})
	if err == nil || !strings.Contains(err.Error(), "saved") || !strings.Contains(err.Error(), ".stignore") {
		t.Fatalf("err = %v", err)
	}
	have, err := e.m.Ignores(ctx, "docs")
	if err != nil || !slices.Contains(have, "big") {
		t.Fatalf("%v %v", have, err)
	}
	// the list has it now, the folder still does not
	if _, again := e.m.AddIgnores(ctx, "docs", []string{"big"}); again == nil || model.KindOf(again) != model.KindConflict ||
		!strings.Contains(again.Error(), "saved") || !strings.Contains(again.Error(), ".stignore") {
		t.Fatalf("second try: %v", again)
	}
	// and again at the start, where only the pool can tell
	e.m.WriteIgnores()
	d, err := e.m.ShowPool(ctx, "docs")
	if err != nil || !strings.Contains(d.Error, ".stignore") {
		t.Fatalf("%q %v", d.Error, err)
	}
	noErr(t, os.RemoveAll(file))
	_, err = e.m.AddIgnores(ctx, "docs", []string{"big"})
	noErr(t, err)
	want := append(slices.Clone(DefaultIgnores), "big")
	if got := readFile(t, file); got != strings.Join(want, "\n")+"\n" {
		t.Fatalf("after the repair: %q, want %q", got, want)
	}
}

// Every try to write the list keeps the folder's own file first, but only
// once while that stays the same.
func TestPausedIgnoresKeepOneCopy(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	e, _, id, _ := pausedEnv(t)
	dir := filepath.Join(e.home, "docs")
	noErr(t, os.Mkdir(filepath.Join(dir, ".stfolder"), 0o700))
	file := filepath.Join(dir, ".stignore")
	noErr(t, os.WriteFile(file, []byte("mine\n"), 0o644))
	noErr(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	copies := func() []string {
		fs, _ := filepath.Glob(filepath.Join(e.m.settings().IgnoreBackupDir, id+"*"))
		return fs
	}
	for i := range 5 {
		if _, err := e.m.AddIgnores(context.Background(), "docs", []string{"big"}); err == nil {
			t.Fatalf("try %d: no error", i)
		}
	}
	if c := copies(); len(c) != 1 || readFile(t, c[0]) != "mine\n" {
		t.Fatalf("%q", c)
	}
	noErr(t, os.Chmod(dir, 0o700))
	noErr(t, os.WriteFile(file, []byte("other\n"), 0o644))
	e.m.WriteIgnores()
	if c := copies(); len(c) != 2 {
		t.Fatalf("another content is kept too: %q", c)
	}
}
