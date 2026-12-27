package pool

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/syncthing/stfake"
)

func TestDiffCreatesUpdatesDeletes(t *testing.T) {
	self, a, old := testDevice(1), testDevice(2), testDevice(7)
	want := Desired{
		Self: self,
		Devices: map[string]syncthing.Device{
			self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}},
			a:    {DeviceID: a, Name: "A", Addresses: []string{"dynamic"}},
		},
		Folders: map[string]syncthing.Folder{
			"bk-new": {ID: "bk-new", Path: "/n", Type: "sendreceive", Devices: []syncthing.FolderDevice{{DeviceID: a}}},
			"bk-chg": {ID: "bk-chg", Path: "/c2", Type: "sendreceive"},
			"bk-same": {ID: "bk-same", Path: "/s", Type: "sendreceive", Devices: []syncthing.FolderDevice{{DeviceID: a}},
				Versioning: syncthing.Versioning{Type: "staggered", Params: map[string]string{"maxAge": "1"}}},
		},
		Ignores: map[string][]string{"bk-new": {"x"}, "bk-same": {"y"}, "bk-chg": {}},
	}
	haveDevices := []syncthing.Device{
		{DeviceID: self, Name: "old-name", Addresses: []string{"dynamic"}},
		{DeviceID: old, Name: "gone"},
	}
	haveFolders := []syncthing.Folder{
		{ID: "bk-chg", Path: "/c1", Type: "sendreceive"},
		{ID: "bk-same", Path: "/s", Type: "sendreceive", Devices: []syncthing.FolderDevice{{DeviceID: a}},
			Versioning: syncthing.Versioning{Type: "staggered", Params: map[string]string{"maxAge": "1", "extra": "z"}, CleanupIntervalS: 3600, FSType: "basic"}},
		{ID: "default", Path: "/Sync"},
	}
	p := Diff(want, haveDevices, haveFolders, map[string][]string{"bk-same": {"old"}, "bk-chg": nil})

	putDev := map[string]bool{}
	for _, d := range p.PutDevices {
		putDev[d.DeviceID] = true
	}
	if !putDev[self] || !putDev[a] || len(p.PutDevices) != 2 {
		t.Errorf("PutDevices = %+v", p.PutDevices)
	}
	if !slices.Equal(p.DeleteDevices, []string{old}) {
		t.Errorf("DeleteDevices = %v", p.DeleteDevices)
	}
	var putF []string
	for _, f := range p.PutFolders {
		putF = append(putF, f.ID)
	}
	slices.Sort(putF)
	if !slices.Equal(putF, []string{"bk-chg", "bk-new"}) {
		t.Errorf("PutFolders = %v", putF)
	}
	if !slices.Equal(p.DeleteFolders, []string{"default"}) {
		t.Errorf("DeleteFolders = %v", p.DeleteFolders)
	}
	if !slices.Equal(p.WriteIgnoreFiles["/n"], []string{"x"}) || len(p.WriteIgnoreFiles) != 1 {
		t.Errorf("WriteIgnoreFiles = %v", p.WriteIgnoreFiles)
	}
	if !slices.Equal(p.SetIgnores["bk-same"], []string{"y"}) || len(p.SetIgnores) != 1 {
		t.Errorf("SetIgnores = %v", p.SetIgnores)
	}
}

func TestDiffIgnoresOwnDeviceInFolders(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	f := syncthing.Folder{ID: "bk-x", Path: "/x", Type: "sendreceive", Devices: []syncthing.FolderDevice{{DeviceID: a}}}
	have := f
	have.Devices = []syncthing.FolderDevice{{DeviceID: self}, {DeviceID: a}}
	want := Desired{Self: self, Devices: map[string]syncthing.Device{
		self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}},
		a:    {DeviceID: a, Name: "A", Addresses: []string{"dynamic"}},
	}, Folders: map[string]syncthing.Folder{"bk-x": f}, Ignores: map[string][]string{}}
	p := Diff(want, []syncthing.Device{want.Devices[self], want.Devices[a]}, []syncthing.Folder{have}, nil)
	if !p.Empty() {
		t.Fatalf("own device in folder list must not trigger an update: %+v", p)
	}
}

func TestDiffNeverDeletesSelfAndIsEmptyWhenInSync(t *testing.T) {
	self := testDevice(1)
	want := Desired{Self: self, Devices: map[string]syncthing.Device{self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}}}, Folders: map[string]syncthing.Folder{}, Ignores: map[string][]string{}}
	p := Diff(want, []syncthing.Device{{DeviceID: self, Name: "me", Addresses: []string{"tcp://x"}}}, nil, nil)
	if !p.Empty() {
		t.Fatalf("plan not empty: %+v (self addresses are Syncthing's business)", p)
	}
}

// TestDiffKeepsSyncthingSuppliedNameWhenWantedNameEmpty is a fix-round-1
// regression test: a joining peer or a removal-notice device is desired with
// an empty Name (blackup doesn't know it yet). Once Syncthing learns the
// device's real name from its Hello, Diff must not keep re-PUTting the
// device just to "clear" the name back to "".
func TestDiffKeepsSyncthingSuppliedNameWhenWantedNameEmpty(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	want := Desired{Self: self, Devices: map[string]syncthing.Device{
		self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}},
		a:    {DeviceID: a, Name: "", Addresses: []string{"dynamic"}},
	}, Folders: map[string]syncthing.Folder{}, Ignores: map[string][]string{}}
	have := []syncthing.Device{
		{DeviceID: self, Name: "me", Addresses: []string{"dynamic"}},
		{DeviceID: a, Name: "their-host", Addresses: []string{"dynamic"}},
	}
	p := Diff(want, have, nil, nil)
	if !p.Empty() {
		t.Fatalf("plan not empty: %+v (empty wanted name must not overwrite Syncthing's own name)", p)
	}
}

// TestDiffCarriesOverNameWhenPuttingForOtherReasons checks that a PUT
// triggered by something other than the name (e.g. an address change)
// still carries over the name Syncthing already learned, rather than
// clobbering it with the empty wanted name.
func TestDiffCarriesOverNameWhenPuttingForOtherReasons(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	want := Desired{Self: self, Devices: map[string]syncthing.Device{
		self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}},
		a:    {DeviceID: a, Name: "", Addresses: []string{"tcp://1.2.3.4:22000"}},
	}, Folders: map[string]syncthing.Folder{}, Ignores: map[string][]string{}}
	have := []syncthing.Device{
		{DeviceID: self, Name: "me", Addresses: []string{"dynamic"}},
		{DeviceID: a, Name: "their-host", Addresses: []string{"dynamic"}},
	}
	p := Diff(want, have, nil, nil)
	if len(p.PutDevices) != 1 || p.PutDevices[0].DeviceID != a || p.PutDevices[0].Name != "their-host" {
		t.Fatalf("PutDevices = %+v", p.PutDevices)
	}
}

// ignoreCheckingAPI wraps a stfake.Fake and, on PutFolder, asserts that the
// folder's .stignore already exists on disk at that moment -- i.e. that
// Apply really writes ignore files before creating the folders they belong
// to, not just that the calls happen to be recorded in the right order.
type ignoreCheckingAPI struct {
	*stfake.Fake
	t   *testing.T
	dir string
}

func (a *ignoreCheckingAPI) PutFolder(ctx context.Context, f syncthing.Folder) error {
	if f.Path == a.dir {
		if _, err := os.Stat(filepath.Join(a.dir, ".stignore")); err != nil {
			a.t.Errorf("PutFolder(%s) called before its .stignore existed: %v", f.ID, err)
		}
	}
	return a.Fake.PutFolder(ctx, f)
}

func TestApplyOrderAndIgnoreFileFirst(t *testing.T) {
	fake := stfake.New(testDevice(1))
	a := testDevice(2)
	dir := filepath.Join(t.TempDir(), "data")
	wrapped := &ignoreCheckingAPI{Fake: fake, t: t, dir: dir}
	p := Plan{
		WriteIgnoreFiles: map[string][]string{dir: {"(?d)node_modules"}},
		PutDevices:       []syncthing.Device{{DeviceID: a}},
		PutFolders:       []syncthing.Folder{{ID: "bk-x", Path: dir, Devices: []syncthing.FolderDevice{{DeviceID: a}}}},
	}
	if err := Apply(context.Background(), wrapped, p, nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, ".stignore"))
	if err != nil || string(b) != "(?d)node_modules\n" {
		t.Fatalf(".stignore = %q, %v", b, err)
	}
	if i, j := slices.Index(fake.Calls, "PutDevice"), slices.Index(fake.Calls, "PutFolder"); i < 0 || j < i {
		t.Fatalf("calls = %v", fake.Calls)
	}
}

func TestApplyContinuesAfterErrorAndReportsIt(t *testing.T) {
	f := stfake.New(testDevice(1))
	boom := errors.New("boom")
	f.Fail["PutDevice"] = boom
	p := Plan{PutDevices: []syncthing.Device{{DeviceID: testDevice(2)}, {DeviceID: testDevice(3)}}}
	err := Apply(context.Background(), f, p, nil)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if _, ok := f.DevicesM[testDevice(3)]; !ok {
		t.Fatal("second device not applied after first failed")
	}
}

// TestApplySkipsPutFolderWhenIgnoreWriteFails is the fix-round-1 regression
// test for finding 1: if a folder's .stignore fails to write, Apply must not
// PutFolder it anyway (that would let Syncthing scan it once with no
// ignores in effect, e.g. uploading node_modules); it must report an error
// so the next reconcile pass retries both together. Other, unrelated
// actions in the same plan must still happen.
func TestApplySkipsPutFolderWhenIgnoreWriteFails(t *testing.T) {
	f := stfake.New(testDevice(1))
	a := testDevice(2)
	bad := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(bad, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	good := t.TempDir()
	p := Plan{
		WriteIgnoreFiles: map[string][]string{bad: {"(?d)node_modules"}},
		PutDevices:       []syncthing.Device{{DeviceID: a}},
		PutFolders: []syncthing.Folder{
			{ID: "bk-bad", Path: bad, Devices: []syncthing.FolderDevice{{DeviceID: a}}},
			{ID: "bk-good", Path: good, Devices: []syncthing.FolderDevice{{DeviceID: a}}},
		},
	}
	err := Apply(context.Background(), f, p, nil)
	if err == nil {
		t.Fatal("expected an error when the ignore file could not be written")
	}
	if _, ok := f.FoldersM["bk-bad"]; ok {
		t.Fatal("PutFolder must be skipped when its ignore file failed to write")
	}
	if _, ok := f.FoldersM["bk-good"]; !ok {
		t.Fatal("other folders in the same plan must still be applied")
	}
	if _, ok := f.DevicesM[a]; !ok {
		t.Fatal("other kinds of actions in the same plan must still happen")
	}
}

func TestReconcileConverges(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	f := stfake.New(self)
	f.FoldersM["default"] = syncthing.Folder{ID: "default"}
	dir := t.TempDir()
	want := Desired{
		Self:    self,
		Devices: map[string]syncthing.Device{self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}}, a: {DeviceID: a, Name: "A", Addresses: []string{"dynamic"}}},
		Folders: map[string]syncthing.Folder{"bk-p": {ID: "bk-p", Path: dir, Type: "sendreceive", FSWatcherDelayS: 10, Devices: []syncthing.FolderDevice{{DeviceID: a}}}},
		Ignores: map[string][]string{"bk-p": {"(?d)x"}},
	}
	ctx := context.Background()
	if _, err := Reconcile(ctx, f, want, nil); err != nil {
		t.Fatal(err)
	}
	f.IgnoresM["bk-p"] = []string{"(?d)x"} // real Syncthing reads the .stignore we wrote
	p, err := Reconcile(ctx, f, want, nil)
	if err != nil || !p.Empty() {
		t.Fatalf("second reconcile not empty: %+v %v", p, err)
	}
	if _, ok := f.FoldersM["default"]; ok {
		t.Fatal("foreign folder not removed")
	}
}

// TestFoldersStableAfterApply is the R1 regression test: Desire's output for
// every folder kind (data, ctl, join, removal-notice) must survive a round
// trip through stfake's PutFolder normalization (fsWatcherDelayS 0->10,
// versioning params nil->{}, fsType ""->"basic") without producing a second,
// non-empty plan. Before the fix, the join and removal-notice folders left
// FSWatcherDelayS at its zero value, so every reconcile re-issued PutFolder.
func TestFoldersStableAfterApply(t *testing.T) {
	self, a, gone := testDevice(1), testDevice(2), testDevice(9)
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	dataDir := t.TempDir()

	st := memberState(self, a)
	st.Removed = map[string]time.Time{gone: now.Add(-time.Hour)}
	s := settings(self)
	s.Now, s.RemovalNotice = now, 7*24*time.Hour
	memberView := PoolView{Local: store.Pool{ID: "pid", Name: "P", Path: dataDir, Status: store.StatusMember}, State: st}

	secret := make([]byte, 32)
	joinView := PoolView{Local: store.Pool{ID: "jid", Status: store.StatusJoining},
		Invite: invite.Code{PoolID: "jid", Secret: secret, Name: "j", Devices: []string{a}}}

	want := Desire(s, []PoolView{memberView, joinView}, nil)

	f := stfake.New(self)
	ctx := context.Background()
	if _, err := Reconcile(ctx, f, want, nil); err != nil {
		t.Fatal(err)
	}
	// Real Syncthing would now report back what Apply wrote to .stignore.
	f.IgnoresM[DataFolderID("pid")] = want.Ignores[DataFolderID("pid")]

	p, err := Reconcile(ctx, f, want, nil)
	if err != nil || !p.Empty() {
		t.Fatalf("second reconcile not empty: %+v %v", p, err)
	}
}

// TestReconcileSkipsIgnoresForVanishedDataFolder is the first R2 regression
// test: when a data folder's path no longer exists on disk, Reconcile must
// not call SetIgnores for it, and must not recreate the directory.
func TestReconcileSkipsIgnoresForVanishedDataFolder(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	f := stfake.New(self)
	dir := filepath.Join(t.TempDir(), "gone") // never created on disk
	f.FoldersM["bk-p"] = syncthing.Folder{ID: "bk-p", Path: dir, Type: "sendreceive", FSWatcherDelayS: 10,
		Devices: []syncthing.FolderDevice{{DeviceID: self}, {DeviceID: a}}}
	f.IgnoresM["bk-p"] = []string{"(?d)old"}

	want := Desired{
		Self:    self,
		Devices: map[string]syncthing.Device{self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}}, a: {DeviceID: a, Name: "A", Addresses: []string{"dynamic"}}},
		Folders: map[string]syncthing.Folder{"bk-p": {ID: "bk-p", Path: dir, Type: "sendreceive", FSWatcherDelayS: 10, Devices: []syncthing.FolderDevice{{DeviceID: a}}}},
		Ignores: map[string][]string{"bk-p": {"(?d)new"}},
	}
	p, err := Reconcile(context.Background(), f, want, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.SetIgnores["bk-p"]; ok {
		t.Fatalf("SetIgnores must be skipped for a vanished data folder: %+v", p.SetIgnores)
	}
	if slices.Contains(f.Calls, "SetIgnores") {
		t.Fatal("SetIgnores must not be called for a vanished data folder")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("a vanished folder's directory must not be recreated")
	}
	// The folder itself is already known to Syncthing: it must stay (not
	// be deleted just because its ignores could not be synced).
	if _, ok := f.FoldersM["bk-p"]; !ok {
		t.Fatal("an already-known folder must not be deleted because its path vanished")
	}
}

// TestReconcileSkipsIgnoresOnReadError is the second R2 regression test,
// extended in fix round 1 (finding 2): a failed Ignores read for one folder
// must not abort the whole reconcile (other actions still happen), and the
// read error must now be surfaced to the caller instead of being dropped.
func TestReconcileSkipsIgnoresOnReadError(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	f := stfake.New(self)
	dir := t.TempDir()
	f.FoldersM["bk-p"] = syncthing.Folder{ID: "bk-p", Path: dir, Type: "sendreceive", FSWatcherDelayS: 10,
		Devices: []syncthing.FolderDevice{{DeviceID: self}, {DeviceID: a}}}
	boom := errors.New("boom")
	f.Fail["Ignores"] = boom

	want := Desired{
		Self: self,
		Devices: map[string]syncthing.Device{
			self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}},
			a:    {DeviceID: a, Name: "A", Addresses: []string{"dynamic"}},
		},
		Folders: map[string]syncthing.Folder{"bk-p": {ID: "bk-p", Path: dir, Type: "sendreceive", FSWatcherDelayS: 10, Devices: []syncthing.FolderDevice{{DeviceID: a}}}},
		Ignores: map[string][]string{"bk-p": {"(?d)new"}},
	}
	p, err := Reconcile(context.Background(), f, want, nil)
	if !errors.Is(err, boom) {
		t.Fatalf("read error must be surfaced: %v", err)
	}
	if _, ok := p.SetIgnores["bk-p"]; ok {
		t.Fatalf("SetIgnores must be skipped when the read failed: %+v", p.SetIgnores)
	}
	if _, ok := f.DevicesM[a]; !ok {
		t.Fatal("other actions (e.g. PutDevice) must still have happened despite the read error")
	}
}

// TestReconcileLeavesAbsentDataFolderForMemberPoolWithMissingPath is the
// finding-4 regression test: a member pool's data folder whose path has
// never existed on disk (or has vanished) and that Syncthing does not know
// about yet must be left entirely absent -- Reconcile must not write
// .stignore (which would create the directory via MkdirAll) and must not
// PutFolder it (Syncthing would recreate the directory itself).
func TestReconcileLeavesAbsentDataFolderForMemberPoolWithMissingPath(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	f := stfake.New(self)
	missingDir := filepath.Join(t.TempDir(), "never-created")

	want := Desired{
		Self:    self,
		Devices: map[string]syncthing.Device{self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}}, a: {DeviceID: a, Name: "A", Addresses: []string{"dynamic"}}},
		Folders: map[string]syncthing.Folder{
			DataFolderID("pid"): {ID: DataFolderID("pid"), Path: missingDir, Type: "sendreceive", Devices: []syncthing.FolderDevice{{DeviceID: a}}},
		},
		Ignores: map[string][]string{DataFolderID("pid"): {"(?d)node_modules"}},
	}
	p, err := Reconcile(context.Background(), f, want, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.FoldersM[DataFolderID("pid")]; ok {
		t.Fatal("data folder must not be created while its path is missing")
	}
	if len(p.PutFolders) != 0 || len(p.WriteIgnoreFiles) != 0 {
		t.Fatalf("plan must leave the never-created data folder absent: %+v", p)
	}
	if _, err := os.Stat(missingDir); err == nil {
		t.Fatal("the missing data folder directory must not be created")
	}
}

// TestReconcileCreatesJoinFolderRegardlessOfPathExistence is the second half
// of the finding-4 regression test: unlike a member pool's data folder, a
// join folder's path is always meant to be created on demand, so it must
// not be gated by pathExists (join folders are never ignore-managed).
func TestReconcileCreatesJoinFolderRegardlessOfPathExistence(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	f := stfake.New(self)
	joinDir := filepath.Join(t.TempDir(), "jid-join") // never created ahead of time

	want := Desired{
		Self:    self,
		Devices: map[string]syncthing.Device{self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}}, a: {DeviceID: a, Name: "A", Addresses: []string{"dynamic"}}},
		Folders: map[string]syncthing.Folder{
			JoinFolderID("jid"): {ID: JoinFolderID("jid"), Path: joinDir, Type: "sendreceive", Devices: []syncthing.FolderDevice{{DeviceID: a}}},
		},
		Ignores: map[string][]string{},
	}
	if _, err := Reconcile(context.Background(), f, want, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.FoldersM[JoinFolderID("jid")]; !ok {
		t.Fatal("join folder must be created even though its path does not exist yet")
	}
}

// TestPathExistsReportsErrorsOtherThanNotExist is the finding-5 regression
// test: only a definite "does not exist" is reported as (false, nil); any
// other Stat error (here: permission denied on the parent) must be
// returned rather than silently treated the same as not-exist.
func TestPathExistsReportsErrorsOtherThanNotExist(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission checks don't apply")
	}
	parent := t.TempDir()
	blocked := filepath.Join(parent, "blocked")
	if err := os.Mkdir(blocked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(blocked, 0o700) }) // let TempDir cleanup succeed

	exists, err := pathExists(filepath.Join(blocked, "child"))
	if err == nil {
		t.Fatalf("expected a permission error, got exists=%v", exists)
	}
	if errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a permission error must not be treated as not-exist: %v", err)
	}
}

// TestReconcileSurfacesStatErrorsOtherThanNotExist checks the same scenario
// through Reconcile: a Stat error other than not-exist must be surfaced and
// ignore sync skipped for that folder, not silently swallowed.
func TestReconcileSurfacesStatErrorsOtherThanNotExist(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission checks don't apply")
	}
	self, a := testDevice(1), testDevice(2)
	f := stfake.New(self)
	parent := t.TempDir()
	blocked := filepath.Join(parent, "blocked")
	if err := os.Mkdir(blocked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(blocked, 0o700) })
	dir := filepath.Join(blocked, "data")

	f.FoldersM["bk-p"] = syncthing.Folder{ID: "bk-p", Path: dir, Type: "sendreceive", FSWatcherDelayS: 10,
		Devices: []syncthing.FolderDevice{{DeviceID: self}, {DeviceID: a}}}
	f.IgnoresM["bk-p"] = []string{"(?d)old"}

	want := Desired{
		Self:    self,
		Devices: map[string]syncthing.Device{self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}}, a: {DeviceID: a, Name: "A", Addresses: []string{"dynamic"}}},
		Folders: map[string]syncthing.Folder{"bk-p": {ID: "bk-p", Path: dir, Type: "sendreceive", FSWatcherDelayS: 10, Devices: []syncthing.FolderDevice{{DeviceID: a}}}},
		Ignores: map[string][]string{"bk-p": {"(?d)new"}},
	}
	p, err := Reconcile(context.Background(), f, want, nil)
	if err == nil {
		t.Fatal("expected a stat error to be surfaced")
	}
	if _, ok := p.SetIgnores["bk-p"]; ok {
		t.Fatalf("ignore sync must be skipped when stat fails: %+v", p.SetIgnores)
	}
}

// TestReconcileLeavesAbsentUnknownDataFolderOnStatError is the fix-round-2
// regression test for the gap in finding 4: a data folder Syncthing does
// not know about yet, whose path Stat fails on (not a clean "does not
// exist", e.g. permission denied on a parent directory), must be left
// absent -- Stat failing is not proof the directory is safe to create, so
// neither .stignore nor PutFolder must go out for it. Before this fix, only
// the managedIgnores entry was dropped on a Stat error, not the folder
// entry itself, so an unknown folder in this situation was still
// PutFolder'd with .stignore never written.
func TestReconcileLeavesAbsentUnknownDataFolderOnStatError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission checks don't apply")
	}
	self, a := testDevice(1), testDevice(2)
	f := stfake.New(self)
	parent := t.TempDir()
	blocked := filepath.Join(parent, "blocked")
	if err := os.Mkdir(blocked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(blocked, 0o700) })
	dir := filepath.Join(blocked, "data") // Stat fails with EACCES, not ErrNotExist

	want := Desired{
		Self:    self,
		Devices: map[string]syncthing.Device{self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}}, a: {DeviceID: a, Name: "A", Addresses: []string{"dynamic"}}},
		Folders: map[string]syncthing.Folder{
			DataFolderID("pid"): {ID: DataFolderID("pid"), Path: dir, Type: "sendreceive", Devices: []syncthing.FolderDevice{{DeviceID: a}}},
		},
		Ignores: map[string][]string{DataFolderID("pid"): {"(?d)node_modules"}},
	}
	p, err := Reconcile(context.Background(), f, want, nil)
	if err == nil {
		t.Fatal("expected a stat error to be surfaced")
	}
	if _, ok := f.FoldersM[DataFolderID("pid")]; ok {
		t.Fatal("unknown data folder must not be created when its path could not be checked")
	}
	if len(p.PutFolders) != 0 || len(p.WriteIgnoreFiles) != 0 {
		t.Fatalf("plan must leave the folder absent on a stat error: %+v", p)
	}
}

func TestDiffLeavesHeldFoldersAndTheirDevicesAlone(t *testing.T) {
	self, a, b := testDevice(1), testDevice(2), testDevice(3)
	held := syncthing.Folder{ID: "bk-held", Path: "/h", Type: "sendreceive", Devices: []syncthing.FolderDevice{{DeviceID: a}}}
	want := Desired{
		Self:    self,
		Devices: map[string]syncthing.Device{self: {DeviceID: self, Name: "me", Addresses: []string{"dynamic"}}},
		Folders: map[string]syncthing.Folder{"bk-held": {ID: "bk-held", Path: "/other", Type: "sendreceive"}},
		Ignores: map[string][]string{"bk-held": {"x"}},
		Hold:    map[string]bool{"bk-held": true, "bk-held-ctl": true},
	}
	haveDevices := []syncthing.Device{want.Devices[self], {DeviceID: a, Name: "A"}, {DeviceID: b, Name: "B"}}
	haveFolders := []syncthing.Folder{held, {ID: "bk-held-ctl", Path: "/c"}, {ID: "bk-gone", Path: "/g"}}
	p := Diff(want, haveDevices, haveFolders, map[string][]string{"bk-held": {"old"}})
	if len(p.PutFolders) != 0 || len(p.SetIgnores) != 0 || len(p.WriteIgnoreFiles) != 0 {
		t.Fatalf("held folder modified: %+v", p)
	}
	if !slices.Equal(p.DeleteFolders, []string{"bk-gone"}) {
		t.Fatalf("DeleteFolders = %v", p.DeleteFolders)
	}
	if !slices.Equal(p.DeleteDevices, []string{b}) {
		t.Fatalf("DeleteDevices = %v (devices of held folders must stay)", p.DeleteDevices)
	}
}

func TestFolderEqualComparesConflictAndDeletePolicy(t *testing.T) {
	base := syncthing.Folder{ID: "f", Path: "/f", Type: "sendreceive", MaxConflicts: -1, IgnoreDelete: true}
	if !folderEqual(base, base, "") {
		t.Fatal("equal folders differ")
	}
	for _, mod := range []func(*syncthing.Folder){
		func(f *syncthing.Folder) { f.MaxConflicts = 10 },
		func(f *syncthing.Folder) { f.IgnoreDelete = false },
	} {
		h := base
		mod(&h)
		if folderEqual(h, base, "") {
			t.Fatalf("difference not detected: %+v", h)
		}
	}
}

// Review finding 4: every change Apply makes to Syncthing is logged at Info
// with the pool name where known; failed actions are not logged as done and
// folder labels (a join label carries a proof) never reach the log.
func TestApplyLogsEachChange(t *testing.T) {
	f := stfake.New(testDevice(1))
	a, gone := testDevice(2), testDevice(9)
	dir := t.TempDir()
	f.FoldersM["bk-oldpoolidoldpoo"] = syncthing.Folder{ID: "bk-oldpoolidoldpoo"}
	f.FoldersM["bk-abcdabcdabcdabcd"] = syncthing.Folder{ID: "bk-abcdabcdabcdabcd"}
	f.Fail["DeleteDevice"] = errors.New("boom")
	p := Plan{
		PoolNames:        map[string]string{"abcdabcdabcdabcd": "Projekte"},
		WriteIgnoreFiles: map[string][]string{dir: {"(?d)x"}},
		PutDevices:       []syncthing.Device{{DeviceID: a, Name: "lap"}},
		PutFolders: []syncthing.Folder{{ID: "bk-abcdabcdabcdabcd-join", Label: "blackup-join:v1:SECRETPROOF", Path: dir, Type: "sendreceive",
			Devices: []syncthing.FolderDevice{{DeviceID: a}}}},
		SetIgnores:    map[string][]string{"bk-abcdabcdabcdabcd": {"(?d)y"}},
		DeleteFolders: []string{"bk-oldpoolidoldpoo"},
		DeleteDevices: []string{gone},
	}
	var buf bytes.Buffer
	_ = Apply(context.Background(), f, p, slog.New(slog.NewTextHandler(&buf, nil)))
	out := buf.String()
	for _, want := range []string{
		"wrote ignore file", dir,
		"configured device", a,
		"configured folder", "bk-abcdabcdabcdabcd-join", "pool=Projekte",
		"set folder ignores", "bk-abcdabcdabcdabcd",
		"removed folder", "bk-oldpoolidoldpoo",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "SECRETPROOF") {
		t.Errorf("folder label logged:\n%s", out)
	}
	if strings.Contains(out, "removed device") {
		t.Errorf("failed delete logged as done:\n%s", out)
	}
	if n := strings.Count(out, "\n"); n != 5 {
		t.Errorf("%d log lines, want one per successful change:\n%s", n, out)
	}
}

func TestDiffCarriesPoolNames(t *testing.T) {
	want := Desired{Self: testDevice(1), PoolNames: map[string]string{"pid": "P"}}
	if p := Diff(want, nil, nil, nil); p.PoolNames["pid"] != "P" {
		t.Fatalf("pool names = %v", p.PoolNames)
	}
	d := Desire(settings(testDevice(1)), []PoolView{{Local: store.Pool{ID: "pid", Name: "P", Path: "/p", Status: store.StatusMember}, State: memberState(testDevice(1))}}, nil)
	if d.PoolNames["pid"] != "P" {
		t.Fatalf("Desire pool names = %v", d.PoolNames)
	}
}

// Deferred T11 / follow-up M3: joining with a folder that already has its
// own .stignore keeps the user's file in the state dir
// (<state>/ignore-backups/<pool-id>.stignore, numbered if taken), not in the
// data folder where it would sync to every member. An identical file is left
// alone.
func TestApplyBacksUpDifferingIgnoreFile(t *testing.T) {
	dir := t.TempDir()
	bak := filepath.Join(t.TempDir(), "ignore-backups", "pid.stignore")
	ign := filepath.Join(dir, ".stignore")
	noErr(t, os.WriteFile(ign, []byte("mine\n"), 0o644))
	noErr(t, os.MkdirAll(filepath.Dir(bak), 0o700))
	noErr(t, os.WriteFile(bak, []byte("older\n"), 0o600))
	write := func() {
		t.Helper()
		p := Plan{WriteIgnoreFiles: map[string][]string{dir: {"(?d)x"}}, IgnoreBackups: map[string]string{dir: bak}}
		noErr(t, Apply(context.Background(), stfake.New(testDevice(1)), p, nil))
	}
	write()
	for file, want := range map[string]string{ign: "(?d)x\n", bak: "older\n", bak + ".1": "mine\n"} {
		b, err := os.ReadFile(file)
		if err != nil || string(b) != want {
			t.Fatalf("%s = %q (%v), want %q", file, b, err, want)
		}
	}
	entries, err := os.ReadDir(dir)
	noErr(t, err)
	if len(entries) != 1 {
		t.Fatalf("data folder holds more than .stignore: %v", entries)
	}
	write() // same content: no further backup
	if _, err := os.Stat(bak + ".2"); !os.IsNotExist(err) {
		t.Fatal("identical ignore file backed up")
	}
}

func TestDiffPlansIgnoreBackupForDataFolders(t *testing.T) {
	want := Desired{Self: testDevice(1), IgnoreBackupDir: "/state/ignore-backups",
		Folders: map[string]syncthing.Folder{DataFolderID("pid"): {ID: DataFolderID("pid"), Path: "/p"}},
		Ignores: map[string][]string{DataFolderID("pid"): {"x"}}}
	p := Diff(want, nil, nil, nil)
	if got := p.IgnoreBackups["/p"]; got != "/state/ignore-backups/pid.stignore" {
		t.Fatalf("backup = %q", got)
	}
}
