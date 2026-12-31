// Package stfake is an in-memory implementation of syncthing.API for unit tests.
package stfake

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// Fake records calls and keeps configuration in memory. Tests may read and
// write the exported maps directly (hold no lock while doing so from a
// single goroutine; use the methods from concurrent code).
type Fake struct {
	mu          sync.Mutex
	ID          string
	DevicesM    map[string]syncthing.Device
	FoldersM    map[string]syncthing.Folder
	IgnoresM    map[string][]string
	PendingDev  map[string]syncthing.PendingDevice
	PendingFld  map[string]syncthing.PendingFolder
	StatusM     map[string]syncthing.FolderStatus
	CompletionM map[string]syncthing.Completion    // key folder + "/" + device
	NeedM       map[string]syncthing.NeedPage      // key folder
	RemoteNeedM map[string][]syncthing.NeedFile    // key folder + "/" + device
	LocalFileM  map[string]syncthing.FileInfo      // key folder + "/" + file
	TreeM       map[string][]syncthing.TreeEntry   // key folder
	ErrorsM     map[string][]syncthing.FolderError // key folder
	Conns       map[string]syncthing.Connection
	Stats       map[string]syncthing.DeviceStat
	Options     map[string]any
	Scans       []string
	SubScans    []string // folder + "/" + sub
	// OnScanSub, if set, runs in every ScanSub and may change the maps.
	OnScanSub func(folder, sub string)
	Calls     []string
	// Fail makes the named method (e.g. "PutFolder") return the error once.
	Fail map[string]error
}

var _ syncthing.API = (*Fake)(nil)

func New(myID string) *Fake {
	return &Fake{
		ID:          myID,
		DevicesM:    map[string]syncthing.Device{myID: {DeviceID: myID, Name: "self", Addresses: []string{"dynamic"}}},
		FoldersM:    map[string]syncthing.Folder{},
		IgnoresM:    map[string][]string{},
		PendingDev:  map[string]syncthing.PendingDevice{},
		PendingFld:  map[string]syncthing.PendingFolder{},
		StatusM:     map[string]syncthing.FolderStatus{},
		CompletionM: map[string]syncthing.Completion{},
		NeedM:       map[string]syncthing.NeedPage{},
		RemoteNeedM: map[string][]syncthing.NeedFile{},
		LocalFileM:  map[string]syncthing.FileInfo{},
		TreeM:       map[string][]syncthing.TreeEntry{},
		ErrorsM:     map[string][]syncthing.FolderError{},
		Conns:       map[string]syncthing.Connection{},
		Stats:       map[string]syncthing.DeviceStat{},
		Options:     map[string]any{},
		Fail:        map[string]error{},
	}
}

// call records the call and, if a failure was injected for name, consumes it
// and returns it. It must be checked by every method before that method
// changes any state, so an injected failure never leaves partial writes.
func (f *Fake) call(name string) error {
	f.Calls = append(f.Calls, name)
	if err, ok := f.Fail[name]; ok {
		delete(f.Fail, name)
		return err
	}
	return nil
}

func noSuchFolder(folder string) error {
	return &syncthing.HTTPError{Status: 404, Body: fmt.Sprintf("folder %s does not exist", folder)}
}

func cloneDevice(d syncthing.Device) syncthing.Device {
	d.Addresses = slices.Clone(d.Addresses)
	return d
}

func cloneFolder(fl syncthing.Folder) syncthing.Folder {
	fl.Devices = slices.Clone(fl.Devices)
	fl.Versioning.Params = maps.Clone(fl.Versioning.Params)
	return fl
}

func (f *Fake) Ping(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.call("Ping")
}

func (f *Fake) Version(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Version"); err != nil {
		return "", err
	}
	return "v2.1.3", nil
}

func (f *Fake) MyID(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("MyID"); err != nil {
		return "", err
	}
	return f.ID, nil
}

func (f *Fake) SetOptions(_ context.Context, o map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("SetOptions"); err != nil {
		return err
	}
	maps.Copy(f.Options, o)
	return nil
}

// Devices returns the configured devices sorted by ID, deep-cloned so the
// caller cannot mutate the fake's internal state through the result.
func (f *Fake) Devices(context.Context) ([]syncthing.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Devices"); err != nil {
		return nil, err
	}
	ids := slices.Sorted(maps.Keys(f.DevicesM))
	out := make([]syncthing.Device, 0, len(ids))
	for _, id := range ids {
		out = append(out, cloneDevice(f.DevicesM[id]))
	}
	return out, nil
}

func (f *Fake) PutDevice(_ context.Context, d syncthing.Device) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("PutDevice"); err != nil {
		return err
	}
	f.DevicesM[d.DeviceID] = d
	delete(f.PendingDev, d.DeviceID)
	return nil
}

// DeleteDevice removes a device. Like real Syncthing, deleting a device ID
// that does not exist succeeds (HTTP 200) rather than erroring.
func (f *Fake) DeleteDevice(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("DeleteDevice"); err != nil {
		return err
	}
	delete(f.DevicesM, id)
	for fid, fl := range f.FoldersM { // Syncthing drops the device from folders
		fl.Devices = slices.DeleteFunc(slices.Clone(fl.Devices), func(d syncthing.FolderDevice) bool { return d.DeviceID == id })
		f.FoldersM[fid] = fl
	}
	return nil
}

// Folders returns the configured folders sorted by ID, deep-cloned so the
// caller cannot mutate the fake's internal state through the result.
func (f *Fake) Folders(context.Context) ([]syncthing.Folder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Folders"); err != nil {
		return nil, err
	}
	ids := slices.Sorted(maps.Keys(f.FoldersM))
	out := make([]syncthing.Folder, 0, len(ids))
	for _, id := range ids {
		out = append(out, cloneFolder(f.FoldersM[id]))
	}
	return out, nil
}

// PutFolder mirrors real Syncthing's behaviour when a folder config is
// saved: device IDs it does not know about are silently dropped (not an
// error) rather than rejected, the local device is always kept in the
// folder, a zero watcher delay is normalized to the 10s default, a nil
// versioning params map becomes an empty map, and an empty versioning
// fsType defaults to "basic" (same filesystem as the folder).
func (f *Fake) PutFolder(_ context.Context, fl syncthing.Folder) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("PutFolder"); err != nil {
		return err
	}

	kept := make([]syncthing.FolderDevice, 0, len(fl.Devices)+1)
	for _, d := range fl.Devices {
		if _, ok := f.DevicesM[d.DeviceID]; ok {
			kept = append(kept, d)
		}
	}
	if !slices.ContainsFunc(kept, func(d syncthing.FolderDevice) bool { return d.DeviceID == f.ID }) {
		kept = append(kept, syncthing.FolderDevice{DeviceID: f.ID})
	}
	fl.Devices = kept

	if fl.FSWatcherDelayS == 0 {
		fl.FSWatcherDelayS = 10
	}
	if fl.Versioning.Params == nil {
		fl.Versioning.Params = map[string]string{}
	}
	if fl.Versioning.FSType == "" {
		fl.Versioning.FSType = "basic"
	}

	f.FoldersM[fl.ID] = fl
	return nil
}

func (f *Fake) DeleteFolder(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("DeleteFolder"); err != nil {
		return err
	}
	delete(f.FoldersM, id)
	delete(f.IgnoresM, id)
	return nil
}

func (f *Fake) PendingDevices(context.Context) (map[string]syncthing.PendingDevice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("PendingDevices"); err != nil {
		return nil, err
	}
	return maps.Clone(f.PendingDev), nil
}

func (f *Fake) PendingFolders(context.Context) (map[string]syncthing.PendingFolder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("PendingFolders"); err != nil {
		return nil, err
	}
	return maps.Clone(f.PendingFld), nil
}

// DismissPendingFolder forgets device's offer of folder; a folder without
// offers disappears. Like real Syncthing, an unknown offer is not an error.
func (f *Fake) DismissPendingFolder(_ context.Context, folder, device string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("DismissPendingFolder"); err != nil {
		return err
	}
	pf, ok := f.PendingFld[folder]
	if !ok {
		return nil
	}
	offers := maps.Clone(pf.OfferedBy)
	delete(offers, device)
	if len(offers) == 0 {
		delete(f.PendingFld, folder)
		return nil
	}
	f.PendingFld[folder] = syncthing.PendingFolder{OfferedBy: offers}
	return nil
}

func (f *Fake) DismissPendingDevice(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("DismissPendingDevice"); err != nil {
		return err
	}
	delete(f.PendingDev, id)
	return nil
}

// Ignores returns a folder's ignore patterns. Like real Syncthing, an
// unknown folder is an error.
func (f *Fake) Ignores(_ context.Context, folder string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Ignores"); err != nil {
		return nil, err
	}
	if _, ok := f.FoldersM[folder]; !ok {
		return nil, noSuchFolder(folder)
	}
	return slices.Clone(f.IgnoresM[folder]), nil
}

// SetIgnores replaces a folder's ignore patterns. Like real Syncthing, an
// unknown folder is an error.
func (f *Fake) SetIgnores(_ context.Context, folder string, lines []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("SetIgnores"); err != nil {
		return err
	}
	if _, ok := f.FoldersM[folder]; !ok {
		return noSuchFolder(folder)
	}
	f.IgnoresM[folder] = slices.Clone(lines)
	return nil
}

// FolderStatus returns a folder's sync status. Like real Syncthing, an
// unknown folder is an error.
func (f *Fake) FolderStatus(_ context.Context, folder string) (syncthing.FolderStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("FolderStatus"); err != nil {
		return syncthing.FolderStatus{}, err
	}
	if _, ok := f.FoldersM[folder]; !ok {
		return syncthing.FolderStatus{}, noSuchFolder(folder)
	}
	fs := f.StatusM[folder]
	fs.PullErrors = len(f.ErrorsM[folder])
	return fs, nil
}

// FolderErrors returns ErrorsM[folder]. Like real Syncthing, an unknown folder
// is an error.
func (f *Fake) FolderErrors(_ context.Context, folder string) ([]syncthing.FolderError, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("FolderErrors"); err != nil {
		return nil, err
	}
	if _, ok := f.FoldersM[folder]; !ok {
		return nil, noSuchFolder(folder)
	}
	return slices.Clone(f.ErrorsM[folder]), nil
}

func (f *Fake) Completion(_ context.Context, folder, device string) (syncthing.Completion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Completion"); err != nil {
		return syncthing.Completion{}, err
	}
	return f.CompletionM[folder+"/"+device], nil
}

// window returns the slice bounds of page (1-based) with perPage items.
func window(n, page, perPage int) (int, int) {
	lo := min(max(page-1, 0)*perPage, n)
	return lo, min(lo+perPage, n)
}

// Need pages like Syncthing over the concatenation progress, queued, rest,
// splitting each page back into the three groups.
func (f *Fake) Need(_ context.Context, folder string, page, perPage int) (syncthing.NeedPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Need"); err != nil {
		return syncthing.NeedPage{}, err
	}
	np := f.NeedM[folder]
	groups := [][]syncthing.NeedFile{np.Progress, np.Queued, np.Rest}
	lo, hi := window(len(np.Progress)+len(np.Queued)+len(np.Rest), page, perPage)
	var out syncthing.NeedPage
	dst := []*[]syncthing.NeedFile{&out.Progress, &out.Queued, &out.Rest}
	start := 0
	for g, fs := range groups {
		a, b := max(lo-start, 0), min(hi-start, len(fs))
		if a < b {
			*dst[g] = slices.Clone(fs[a:b])
		}
		start += len(fs)
	}
	return out, nil
}

// RemoteNeed pages over RemoteNeedM[folder+"/"+device] like Syncthing.
func (f *Fake) RemoteNeed(_ context.Context, folder, device string, page, perPage int) ([]syncthing.NeedFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("RemoteNeed"); err != nil {
		return nil, err
	}
	all := f.RemoteNeedM[folder+"/"+device]
	lo, hi := window(len(all), page, perPage)
	return slices.Clone(all[lo:hi]), nil
}

// Browse returns TreeM[folder]. Like real Syncthing, an unknown folder and a
// paused one are an error, with status 500.
func (f *Fake) Browse(_ context.Context, folder string) ([]syncthing.TreeEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Browse"); err != nil {
		return nil, err
	}
	if fl, ok := f.FoldersM[folder]; !ok || fl.Paused {
		return nil, &syncthing.HTTPError{Status: 500, Body: "no such folder"}
	}
	return f.TreeM[folder], nil
}

func (f *Fake) LocalFile(_ context.Context, folder, file string) (syncthing.FileInfo, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("LocalFile"); err != nil {
		return syncthing.FileInfo{}, false, err
	}
	info, ok := f.LocalFileM[folder+"/"+file]
	return info, ok, nil
}

func (f *Fake) Connections(context.Context) (map[string]syncthing.Connection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Connections"); err != nil {
		return nil, err
	}
	return maps.Clone(f.Conns), nil
}

func (f *Fake) DeviceStats(context.Context) (map[string]syncthing.DeviceStat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("DeviceStats"); err != nil {
		return nil, err
	}
	return maps.Clone(f.Stats), nil
}

func (f *Fake) Events(ctx context.Context, _ int, _ []string, timeout time.Duration) ([]syncthing.Event, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(min(timeout, 10*time.Millisecond)):
		return nil, nil
	}
}

func (f *Fake) Scan(_ context.Context, folder string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Scan"); err != nil {
		return err
	}
	f.Scans = append(f.Scans, folder)
	return nil
}

func (f *Fake) ScanSub(_ context.Context, folder, sub string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("ScanSub"); err != nil {
		return err
	}
	f.SubScans = append(f.SubScans, folder+"/"+sub)
	if f.OnScanSub != nil {
		f.OnScanSub(folder, sub)
	}
	return nil
}
