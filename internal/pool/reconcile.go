package pool

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// Plan is the list of changes that turns the current into the desired config.
type Plan struct {
	PoolNames        map[string]string   // pool ID -> local name, for logs
	WriteIgnoreFiles map[string][]string // folder path -> lines, for folders about to be created
	IgnoreBackups    map[string]string   // folder path -> where a differing existing .stignore is kept
	PutDevices       []syncthing.Device
	DeleteDevices    []string
	PutFolders       []syncthing.Folder
	DeleteFolders    []string
	SetIgnores       map[string][]string // existing folder ID -> lines
}

func (p Plan) Empty() bool {
	return len(p.WriteIgnoreFiles) == 0 && len(p.PutDevices) == 0 && len(p.DeleteDevices) == 0 &&
		len(p.PutFolders) == 0 && len(p.DeleteFolders) == 0 && len(p.SetIgnores) == 0
}

// Diff compares wanted and current configuration. blackup owns the whole
// Syncthing instance: everything not wanted is deleted (except this device,
// held folders and the devices those are shared with).
func Diff(want Desired, haveDevices []syncthing.Device, haveFolders []syncthing.Folder, haveIgnores map[string][]string) Plan {
	p := Plan{PoolNames: want.PoolNames, WriteIgnoreFiles: map[string][]string{}, IgnoreBackups: map[string]string{}, SetIgnores: map[string][]string{}}

	have := map[string]syncthing.Device{}
	for _, d := range haveDevices {
		have[d.DeviceID] = d
	}
	heldDevices := map[string]bool{}
	for _, f := range haveFolders {
		if want.Hold[f.ID] {
			for _, fd := range f.Devices {
				heldDevices[fd.DeviceID] = true
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(want.Devices)) {
		w := want.Devices[id]
		h, ok := have[id]
		switch {
		case !ok:
			p.PutDevices = append(p.PutDevices, w)
		case id == want.Self:
			if w.Name != "" && h.Name != w.Name { // only the name is ours; addresses belong to Syncthing
				h.Name = w.Name
				p.PutDevices = append(p.PutDevices, h)
			}
		default:
			// An empty wanted name (a joining peer or a removal-notice
			// device we've never seen named) means "keep whatever name
			// Syncthing has already learned from that device's own Hello",
			// not "clear the name": comparing against "" would otherwise
			// make Diff re-PUT the device on every pass once Syncthing
			// fills it in. If we PUT for some other reason (address
			// change), carry that learned name over instead of clobbering
			// it with "".
			name := w.Name
			if name == "" {
				name = h.Name
			}
			if h.Name != name || !sameSet(h.Addresses, w.Addresses) {
				out := w
				out.Name = name
				p.PutDevices = append(p.PutDevices, out)
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(have)) {
		if _, ok := want.Devices[id]; !ok && id != want.Self && !heldDevices[id] {
			p.DeleteDevices = append(p.DeleteDevices, id)
		}
	}

	haveF := map[string]syncthing.Folder{}
	for _, f := range haveFolders {
		haveF[f.ID] = f
	}
	for _, id := range slices.Sorted(maps.Keys(want.Folders)) {
		if want.Hold[id] {
			continue
		}
		w := want.Folders[id]
		h, exists := haveF[id]
		if !exists || !folderEqual(h, w, want.Self) {
			p.PutFolders = append(p.PutFolders, w)
		}
		lines, managed := want.Ignores[id]
		switch {
		case !managed:
		case !exists:
			p.WriteIgnoreFiles[w.Path] = lines
			if pid := poolIDOf(id); want.IgnoreBackupDir != "" && pid != "" {
				p.IgnoreBackups[w.Path] = filepath.Join(want.IgnoreBackupDir, pid+".stignore")
			}
		case !slices.Equal(haveIgnores[id], lines):
			p.SetIgnores[id] = lines
		}
	}
	for _, id := range slices.Sorted(maps.Keys(haveF)) {
		if _, ok := want.Folders[id]; !ok && !want.Hold[id] {
			p.DeleteFolders = append(p.DeleteFolders, id)
		}
	}
	return p
}

func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

func peerIDs(ds []syncthing.FolderDevice, self string) []string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		if d.DeviceID != self {
			out = append(out, d.DeviceID)
		}
	}
	return out
}

// folderEqual compares only the fields blackup manages. Syncthing always lists
// the local device in a folder's devices, so self is ignored on both sides.
func folderEqual(h, w syncthing.Folder, self string) bool {
	return h.ID == w.ID && h.Label == w.Label && filepath.Clean(h.Path) == filepath.Clean(w.Path) && h.Type == w.Type &&
		sameSet(peerIDs(h.Devices, self), peerIDs(w.Devices, self)) && h.FSWatcherEnabled == w.FSWatcherEnabled &&
		h.FSWatcherDelayS == w.FSWatcherDelayS && h.RescanIntervalS == w.RescanIntervalS && h.Paused == w.Paused &&
		h.Versioning.Type == w.Versioning.Type && h.Versioning.Params["maxAge"] == w.Versioning.Params["maxAge"] &&
		h.MaxConflicts == w.MaxConflicts && h.IgnoreDelete == w.IgnoreDelete
}

// folderAttrs are the log attributes of a folder: its ID and, for a
// blackup folder, the pool ID and local pool name (if known). Labels are
// never logged: a join folder's label carries the join proof.
func (p Plan) folderAttrs(folderID string) []any {
	attrs := []any{"folder", folderID}
	if id := poolIDOf(folderID); id != "" {
		attrs = append(attrs, "pool_id", id)
		if name := p.PoolNames[id]; name != "" {
			attrs = append(attrs, "pool", name)
		}
	}
	return attrs
}

// Apply executes the plan in a safe order and keeps going after errors, so
// one broken folder does not block the others. All errors are returned
// joined. Each change that succeeded is logged at Info (log may be nil). If a folder's .stignore fails to write, that folder's PutFolder is
// skipped entirely (rather than creating the folder and letting Syncthing
// scan it with no ignores in effect, e.g. uploading node_modules); the next
// reconcile pass retries both the write and the PutFolder together.
func Apply(ctx context.Context, api syncthing.API, p Plan, log *slog.Logger) error {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	var errs []error
	failedIgnorePaths := map[string]bool{}
	for _, path := range slices.Sorted(maps.Keys(p.WriteIgnoreFiles)) {
		content := ignoreFile(p.WriteIgnoreFiles[path])
		file := filepath.Join(path, ".stignore")
		bak, err := backupIgnoreFile(file, content, p.IgnoreBackups[path])
		if err != nil {
			errs = append(errs, fmt.Errorf("back up ignores of %s: %w", path, err))
			failedIgnorePaths[path] = true
			continue
		}
		if bak != "" {
			log.Info("kept the folder's previous ignore file", "path", path, "backup", bak)
		}
		if err := fsutil.WriteFileAtomic(file, []byte(content), 0o644); err != nil {
			errs = append(errs, fmt.Errorf("write ignores for %s: %w", path, err))
			failedIgnorePaths[path] = true
			continue
		}
		log.Info("wrote ignore file", "path", path, "patterns", len(p.WriteIgnoreFiles[path]))
	}
	for _, d := range p.PutDevices {
		if err := api.PutDevice(ctx, d); err != nil {
			errs = append(errs, fmt.Errorf("put device %s: %w", d.DeviceID, err))
			continue
		}
		log.Info("configured device", "device", d.DeviceID, "name", d.Name)
	}
	for _, f := range p.PutFolders {
		if failedIgnorePaths[f.Path] {
			errs = append(errs, fmt.Errorf("put folder %s: skipped because its ignore file failed to write", f.ID))
			continue
		}
		if err := api.PutFolder(ctx, f); err != nil {
			errs = append(errs, fmt.Errorf("put folder %s: %w", f.ID, err))
			continue
		}
		log.Info("configured folder", append(p.folderAttrs(f.ID), "type", f.Type, "shared_with", peerIDs(f.Devices, ""), "paused", f.Paused)...)
	}
	for _, id := range slices.Sorted(maps.Keys(p.SetIgnores)) {
		if err := api.SetIgnores(ctx, id, p.SetIgnores[id]); err != nil {
			errs = append(errs, fmt.Errorf("set ignores %s: %w", id, err))
			continue
		}
		log.Info("set folder ignores", append(p.folderAttrs(id), "patterns", len(p.SetIgnores[id]))...)
	}
	for _, id := range p.DeleteFolders {
		if err := api.DeleteFolder(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("delete folder %s: %w", id, err))
			continue
		}
		log.Info("removed folder", p.folderAttrs(id)...)
	}
	for _, id := range p.DeleteDevices {
		if err := api.DeleteDevice(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("delete device %s: %w", id, err))
			continue
		}
		log.Info("removed device", "device", id)
	}
	return errors.Join(errs...)
}

// ignoreFile is the content of a .stignore with lines.
func ignoreFile(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// backupIgnoreFile copies an existing ignore file whose content differs
// from content, by more than the form in which v0.8.0 wrote the same list, to
// the first free "<dest>[.N]" and returns that name ("" if there was nothing to
// keep, an earlier copy has it or dest is ""). The copy
// lives outside the data folder, so it never syncs to the other members;
// copying (not renaming) works across filesystems.
func backupIgnoreFile(file, content, dest string) (string, error) {
	if dest == "" {
		return "", nil
	}
	old, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && (string(old) == content || diskContent(string(old)) == content)) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return "", err
	}
	for n := 0; ; n++ {
		bak := dest
		if n > 0 {
			bak += fmt.Sprintf(".%d", n)
		}
		if _, err := os.Lstat(bak); errors.Is(err, fs.ErrNotExist) {
			return bak, fsutil.WriteFileAtomic(bak, old, 0o600)
		} else if err != nil {
			return "", err
		}
		if have, err := os.ReadFile(bak); err == nil && string(have) == string(old) {
			return "", nil
		}
	}
}

// pathExists reports whether path exists on the local filesystem. Only a
// definite "does not exist" (fs.ErrNotExist) is reported as false, nil; any
// other Stat error (e.g. permission denied on a parent directory) is
// returned so the caller surfaces it instead of silently treating the
// folder as vanished.
func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, err
	}
}

// Reconcile reads the current configuration, diffs and applies.
//
// A data folder's ignores (and, for a folder Syncthing does not know about
// yet, the folder itself) are only managed while its path exists on disk:
//
//   - If the folder already exists in Syncthing's config and its path has
//     since vanished, ignores are left alone: calling SetIgnores on it would
//     make Syncthing recreate the directory from scratch with nothing in it
//     but a fresh .stignore. The folder entry itself is kept (it is not
//     deleted), so nothing else about it changes.
//   - If the folder does not exist in Syncthing's config yet and its path
//     is not safely known to exist either -- Stat says it doesn't, or Stat
//     itself failed (e.g. permission denied on a parent directory, so we
//     cannot tell) -- the whole folder is left absent from the plan: writing
//     .stignore would create the directory via MkdirAll, and PutFolder-ing
//     it would make Syncthing recreate it too. (A join folder's path is
//     always created on demand; that is unaffected, since join folders are
//     never ignore-managed.) Recovering an already-vanished, already-known
//     folder is a later task.
//   - If reading a folder's current ignores fails outright (e.g. a benign
//     race with Syncthing forgetting the folder), that folder's ignores are
//     skipped for this round; the error is collected and returned alongside
//     any Apply error rather than aborting the whole reconcile.
//   - Any Stat error other than "does not exist" (e.g. permission denied)
//     is likewise collected and returned, never silently treated the same
//     as a definite "not there".
func Reconcile(ctx context.Context, api syncthing.API, want Desired, log *slog.Logger) (Plan, error) {
	devs, err := api.Devices(ctx)
	if err != nil {
		return Plan{}, err
	}
	folders, err := api.Folders(ctx)
	if err != nil {
		return Plan{}, err
	}
	haveF := map[string]bool{}
	for _, f := range folders {
		haveF[f.ID] = true
	}

	wantFolders := maps.Clone(want.Folders)
	managedIgnores := maps.Clone(want.Ignores)
	haveIgn := map[string][]string{}
	var readErrs []error
	for id := range want.Ignores {
		wf, ok := want.Folders[id]
		if !ok {
			delete(managedIgnores, id)
			continue
		}
		exists, statErr := pathExists(wf.Path)
		switch {
		case statErr != nil:
			readErrs = append(readErrs, fmt.Errorf("stat %s: %w", wf.Path, statErr))
			delete(managedIgnores, id)
			if !haveF[id] {
				// Not safely known to exist on disk, and Syncthing doesn't
				// know the folder yet either: don't write .stignore or
				// PutFolder it on the strength of an inconclusive Stat.
				delete(wantFolders, id)
			}
		case !exists && !haveF[id]:
			delete(managedIgnores, id)
			delete(wantFolders, id)
		case !exists: // haveF[id]: already known to Syncthing, path vanished since
			delete(managedIgnores, id)
		case !haveF[id]:
			// Path exists but Syncthing doesn't know the folder yet: Apply
			// will write .stignore and PutFolder it; nothing to compare yet.
		default:
			lines, err := api.Ignores(ctx, id)
			if err != nil {
				readErrs = append(readErrs, fmt.Errorf("read ignores for %s: %w", id, err))
				delete(managedIgnores, id)
				continue
			}
			haveIgn[id] = lines
		}
	}

	w := want
	w.Folders = wantFolders
	w.Ignores = managedIgnores
	p := Diff(w, devs, folders, haveIgn)
	applyErr := Apply(ctx, api, p, log)
	return p, errors.Join(append(readErrs, applyErr)...)
}
