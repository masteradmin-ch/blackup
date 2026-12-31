package stfake

import (
	"context"
	"errors"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// TestFakePutFolderDropsUnknownDevices covers real Syncthing's behaviour:
// device IDs a folder config references that are not known devices are
// silently dropped rather than rejected, and the local device is always
// kept in the folder.
func TestFakePutFolderDropsUnknownDevices(t *testing.T) {
	f := New("SELF")
	ctx := context.Background()

	if err := f.PutFolder(ctx, syncthing.Folder{ID: "x", Devices: []syncthing.FolderDevice{{DeviceID: "D"}}}); err != nil {
		t.Fatalf("unknown device must not error: %v", err)
	}
	if got := f.FoldersM["x"].Devices; len(got) != 1 || got[0].DeviceID != "SELF" {
		t.Fatalf("unknown device not dropped / local device missing: %+v", got)
	}

	if err := f.PutDevice(ctx, syncthing.Device{DeviceID: "D"}); err != nil {
		t.Fatal(err)
	}
	if err := f.PutFolder(ctx, syncthing.Folder{ID: "x", Devices: []syncthing.FolderDevice{{DeviceID: "D"}}}); err != nil {
		t.Fatal(err)
	}
	if len(f.FoldersM["x"].Devices) != 2 {
		t.Fatalf("own device not added like Syncthing does: %+v", f.FoldersM["x"].Devices)
	}
	f.DeleteDevice(ctx, "D")
	if len(f.FoldersM["x"].Devices) != 1 {
		t.Fatal("device not removed from folder")
	}
}

func TestFakePutFolderNormalizesDefaults(t *testing.T) {
	f := New("SELF")
	if err := f.PutFolder(context.Background(), syncthing.Folder{ID: "x"}); err != nil {
		t.Fatal(err)
	}
	got := f.FoldersM["x"]
	if got.FSWatcherDelayS != 10 {
		t.Fatalf("fsWatcherDelayS not normalized to 10: %v", got.FSWatcherDelayS)
	}
	if got.Versioning.Params == nil {
		t.Fatal("versioning params not normalized to a non-nil empty map")
	}
	if got.Versioning.FSType != "basic" {
		t.Fatalf("versioning fsType not normalized to basic: %q", got.Versioning.FSType)
	}
}

func TestFakePutFolderKeepsExplicitValues(t *testing.T) {
	f := New("SELF")
	fl := syncthing.Folder{
		ID:              "x",
		FSWatcherDelayS: 2,
		Versioning:      syncthing.Versioning{Params: map[string]string{"maxAge": "1"}, FSType: "fake"},
	}
	if err := f.PutFolder(context.Background(), fl); err != nil {
		t.Fatal(err)
	}
	got := f.FoldersM["x"]
	if got.FSWatcherDelayS != 2 {
		t.Fatalf("explicit fsWatcherDelayS overwritten: %v", got.FSWatcherDelayS)
	}
	if got.Versioning.FSType != "fake" {
		t.Fatalf("explicit fsType overwritten: %q", got.Versioning.FSType)
	}
	if got.Versioning.Params["maxAge"] != "1" {
		t.Fatalf("explicit versioning params lost: %+v", got.Versioning.Params)
	}
}

// TestFakeDeleteUnknownDeviceIsNoop covers real Syncthing's behaviour:
// deleting a device ID that does not exist succeeds (HTTP 200).
func TestFakeDeleteUnknownDeviceIsNoop(t *testing.T) {
	f := New("SELF")
	if err := f.DeleteDevice(context.Background(), "nope"); err != nil {
		t.Fatalf("deleting unknown device should succeed like real Syncthing: %v", err)
	}
}

// TestFakeUnknownFolderErrors covers real Syncthing's behaviour: folder
// status, ignores and set-ignores all error for a folder ID that is not
// configured.
func TestFakeUnknownFolderErrors(t *testing.T) {
	f := New("SELF")
	ctx := context.Background()
	if _, err := f.FolderStatus(ctx, "nope"); err == nil {
		t.Fatal("expected error for status of unknown folder")
	}
	if _, err := f.Ignores(ctx, "nope"); err == nil {
		t.Fatal("expected error for ignores of unknown folder")
	}
	if err := f.SetIgnores(ctx, "nope", []string{"a"}); err == nil {
		t.Fatal("expected error for set-ignores of unknown folder")
	}
}

func TestFakeFailOnce(t *testing.T) {
	f := New("SELF")
	boom := errors.New("boom")
	f.Fail["PutDevice"] = boom
	ctx := context.Background()
	if err := f.PutDevice(ctx, syncthing.Device{DeviceID: "D"}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if err := f.PutDevice(ctx, syncthing.Device{DeviceID: "D"}); err != nil {
		t.Fatal(err)
	}
}

// TestFakeFailBeforeStateChange covers methods that used to mutate state
// before checking for an injected failure; the failure must now be checked
// first so it never leaves a partial write behind.
func TestFakeFailBeforeStateChange(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")

	f := New("SELF")
	f.Fail["SetOptions"] = boom
	if err := f.SetOptions(ctx, map[string]any{"a": 1}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if len(f.Options) != 0 {
		t.Fatal("SetOptions mutated state despite injected failure")
	}

	f = New("SELF")
	f.PendingDev["D"] = syncthing.PendingDevice{Name: "d"}
	f.Fail["DismissPendingDevice"] = boom
	if err := f.DismissPendingDevice(ctx, "D"); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, ok := f.PendingDev["D"]; !ok {
		t.Fatal("DismissPendingDevice mutated state despite injected failure")
	}

	f = New("SELF")
	f.PendingFld["F"] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{"D": {}}}
	f.Fail["DismissPendingFolder"] = boom
	if err := f.DismissPendingFolder(ctx, "F", "D"); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, ok := f.PendingFld["F"].OfferedBy["D"]; !ok {
		t.Fatal("DismissPendingFolder mutated state despite injected failure")
	}

	f = New("SELF")
	f.Fail["Scan"] = boom
	if err := f.Scan(ctx, "bk-x"); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if len(f.Scans) != 0 {
		t.Fatal("Scan mutated state despite injected failure")
	}
}

// TestFakeDevicesFoldersSortedAndCloned covers ordering (sorted by ID) and
// isolation (mutating a returned Device/Folder must not affect the fake).
func TestFakeDevicesFoldersSortedAndCloned(t *testing.T) {
	ctx := context.Background()
	f := New("SELF")
	if err := f.PutDevice(ctx, syncthing.Device{DeviceID: "B", Addresses: []string{"addr"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.PutDevice(ctx, syncthing.Device{DeviceID: "A"}); err != nil {
		t.Fatal(err)
	}
	if err := f.PutFolder(ctx, syncthing.Folder{ID: "b"}); err != nil {
		t.Fatal(err)
	}
	if err := f.PutFolder(ctx, syncthing.Folder{ID: "a"}); err != nil {
		t.Fatal(err)
	}

	devs, err := f.Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 3 || devs[0].DeviceID != "A" || devs[1].DeviceID != "B" || devs[2].DeviceID != "SELF" {
		t.Fatalf("devices not sorted by ID: %+v", devs)
	}
	devs[1].Addresses[0] = "mutated"
	if f.DevicesM["B"].Addresses[0] != "addr" {
		t.Fatal("mutating a returned device's addresses leaked into fake state")
	}

	fls, err := f.Folders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(fls) != 2 || fls[0].ID != "a" || fls[1].ID != "b" {
		t.Fatalf("folders not sorted by ID: %+v", fls)
	}
	fls[0].Versioning.Params["x"] = "y"
	if _, ok := f.FoldersM["a"].Versioning.Params["x"]; ok {
		t.Fatal("mutating a returned folder's versioning params leaked into fake state")
	}
}

func TestFakeDismissPendingFolder(t *testing.T) {
	ctx := context.Background()
	f := New("SELF")
	f.PendingFld["F"] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{"D": {}, "E": {}}}
	offers := f.PendingFld["F"].OfferedBy
	if err := f.DismissPendingFolder(ctx, "F", "D"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.PendingFld["F"].OfferedBy["D"]; ok || len(f.PendingFld["F"].OfferedBy) != 1 {
		t.Fatalf("offers = %+v", f.PendingFld["F"].OfferedBy)
	}
	if len(offers) != 2 {
		t.Fatal("DismissPendingFolder mutated a map the caller may still hold")
	}
	if err := f.DismissPendingFolder(ctx, "F", "E"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.PendingFld["F"]; ok {
		t.Fatal("folder without offers must disappear")
	}
	if err := f.DismissPendingFolder(ctx, "nope", "D"); err != nil {
		t.Fatalf("unknown offer: %v", err)
	}
}

func TestFakeNeedPaging(t *testing.T) {
	f := New("SELF")
	f.NeedM["bk-x"] = syncthing.NeedPage{
		Progress: []syncthing.NeedFile{{Name: "p1"}},
		Queued:   []syncthing.NeedFile{{Name: "q1"}, {Name: "q2"}},
		Rest:     []syncthing.NeedFile{{Name: "r1"}},
	}
	p1, _ := f.Need(context.Background(), "bk-x", 1, 2)
	p2, _ := f.Need(context.Background(), "bk-x", 2, 2)
	p3, _ := f.Need(context.Background(), "bk-x", 3, 2)
	if len(p1.Progress) != 1 || len(p1.Queued) != 1 || len(p2.Queued) != 1 || len(p2.Rest) != 1 || len(p3.Rest)+len(p3.Queued)+len(p3.Progress) != 0 {
		t.Fatalf("%+v %+v %+v", p1, p2, p3)
	}
	f.RemoteNeedM["bk-x/D"] = []syncthing.NeedFile{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	r2, _ := f.RemoteNeed(context.Background(), "bk-x", "D", 2, 2)
	if len(r2) != 1 || r2[0].Name != "c" {
		t.Fatalf("%+v", r2)
	}
}

func TestFakeFolderErrorsAndScanSub(t *testing.T) {
	f := New("SELF")
	ctx := context.Background()
	if _, err := f.FolderErrors(ctx, "nope"); err == nil {
		t.Fatal("expected error for errors of unknown folder")
	}
	f.FoldersM["x"] = syncthing.Folder{ID: "x"}
	f.ErrorsM["x"] = []syncthing.FolderError{{Path: "a", Error: "e"}}
	f.OnScanSub = func(folder, sub string) { delete(f.ErrorsM, folder) }
	if st, err := f.FolderStatus(ctx, "x"); err != nil || st.PullErrors != 1 {
		t.Fatalf("status = %+v, err = %v", st, err)
	}
	if err := f.ScanSub(ctx, "x", "a b"); err != nil {
		t.Fatal(err)
	}
	if got, err := f.FolderErrors(ctx, "x"); err != nil || len(got) != 0 || f.SubScans[0] != "x/a b" {
		t.Fatalf("errors = %v, scans = %v, err = %v", got, f.SubScans, err)
	}
}
