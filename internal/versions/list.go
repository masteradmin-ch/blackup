package versions

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// isMissing reports a path that does not exist, including one below a parent
// that is now a regular file (ENOTDIR).
func isMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// Local lists rel's current state and the versions Syncthing kept of it,
// including the versions of rel's conflict copies (one level, see
// syncname.Conflict) that resolving kept under the copy's own name; those
// carry the copy's path in Name.
// Nothing is looked up through a symlinked folder (it may point out of the
// pool): rel behind one has no current state, and versions in a symlinked
// .stversions folder are not listed.
func Local(poolDir, rel, source string) (*model.FileVersion, []model.FileVersion, bool, error) {
	lstat := func(p string) (fs.FileInfo, error) { return os.Lstat(filepath.Join(poolDir, filepath.FromSlash(p))) }
	kept := []model.FileVersion{}
	var cur *model.FileVersion
	isDir := false
	perr := realParents(lstat, rel)
	if perr != nil && !errors.Is(perr, errBehindLink) && !isMissing(perr) {
		return nil, nil, false, perr
	}
	// perr != nil: no current state (deleted, or behind a symlinked folder)
	current := func() (fs.FileInfo, error) {
		if perr != nil {
			return nil, fs.ErrNotExist
		}
		return lstat(rel)
	}
	if rel == "" {
		isDir = true
	} else if fi, err := current(); err == nil {
		if fi.IsDir() {
			isDir = true
		} else if fi.Mode().IsRegular() || fi.Mode()&fs.ModeSymlink != 0 {
			cur = &model.FileVersion{ID: model.SourceCurrent, Source: model.SourceCurrent, Mtime: fi.ModTime().UTC(), Size: fi.Size()}
		}
	} else if !isMissing(err) {
		return nil, nil, false, err
	}
	if isDir {
		return cur, kept, true, nil
	}
	dir := path.Dir(rel)
	if err := realParents(lstat, path.Join(".stversions", dir, "x")); errors.Is(err, errBehindLink) || isMissing(err) {
		return cur, kept, false, nil
	} else if err != nil {
		return nil, nil, false, err
	}
	es, err := os.ReadDir(filepath.Join(poolDir, ".stversions", filepath.FromSlash(dir)))
	if isMissing(err) {
		return cur, kept, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	for _, e := range es {
		if !e.Type().IsRegular() {
			continue
		}
		orig, at, ok := ParseVersionName(e.Name())
		if !ok {
			continue
		}
		name := ""
		if orig != path.Base(rel) {
			// A conflict copy of rel that a resolve kept under its own name.
			if current, _, isCopy := syncname.Conflict(orig); !isCopy || current != path.Base(rel) {
				continue
			}
			name = path.Join(dir, orig)
		}
		fi, err := e.Info()
		if err != nil {
			continue // vanished between ReadDir and Info (Syncthing cleans up): skip
		}
		kept = append(kept, model.FileVersion{ID: source + ":" + path.Join(dir, e.Name()), Source: source,
			Mtime: fi.ModTime().UTC(), Size: fi.Size(), Replaced: at.UTC(), Name: name})
	}
	return cur, kept, false, nil
}

type ItemsFunc func(archive string) ([]borg.Item, error)

// FromArchives lists rel's versions in the archives (newest first). Archives
// whose items cannot be read are skipped and named in the returned error.
func FromArchives(archives []borg.Archive, items ItemsFunc, rel string) ([]model.FileVersion, []model.FolderPoint, bool, error) {
	var missing []string
	files := []model.FileVersion{}
	points := []model.FolderPoint{}
	isDir := rel == ""
	var cur *model.FileVersion
	for i := len(archives) - 1; i >= 0; i-- { // oldest to newest
		a := archives[i]
		its, err := items(a.Name)
		if err != nil {
			// Presence in this archive is unknown, not absent: the merge
			// group stays open (a version is unique by size, mtime, source).
			missing = append(missing, a.Name)
			continue
		}
		var hit *borg.Item
		pt := model.FolderPoint{ID: model.SourceBackup + ":" + a.Name, Source: model.SourceBackup, Time: a.Time}
		inDir := false
		for k := range its {
			it := &its[k]
			switch {
			case it.Path == rel && it.Type == "d":
				isDir, inDir = true, true
			case it.Path == rel:
				if it.Type == "-" || it.Type == "l" {
					hit = it
				}
			case rel == "" || strings.HasPrefix(it.Path, rel+"/"):
				inDir = true
				if it.Type == "-" {
					pt.Files++
					pt.Bytes += it.Size
				}
			}
		}
		if inDir {
			points = append(points, pt)
		}
		if hit == nil {
			cur = nil
			continue
		}
		if cur != nil && cur.Size == hit.Size && cur.Mtime.Equal(hit.Mtime) {
			cur.ID, cur.Last = model.SourceBackup+":"+a.Name, a.Time
			cur.Archives++
			continue
		}
		files = append(files, model.FileVersion{ID: model.SourceBackup + ":" + a.Name, Source: model.SourceBackup,
			Mtime: hit.Mtime, Size: hit.Size, First: a.Time, Last: a.Time, Archives: 1})
		cur = &files[len(files)-1]
	}
	slices.Reverse(files)
	slices.Reverse(points)
	var err error
	if len(missing) > 0 {
		err = fmt.Errorf("not in the local index (run blackup backup reindex): %s", strings.Join(missing, ", "))
	}
	return files, points, isDir, err
}

var sourceRank = map[string]int{model.SourceCurrent: 0, model.SourceLocal: 1, model.SourceHub: 2, model.SourceBackup: 3}

// Sort orders versions newest Mtime first; on equal Mtime current comes before
// local before hub before backup.
func Sort(files []model.FileVersion) {
	slices.SortStableFunc(files, func(a, b model.FileVersion) int {
		if c := b.Mtime.Compare(a.Mtime); c != 0 {
			return c
		}
		return cmp.Compare(sourceRank[a.Source], sourceRank[b.Source])
	})
}

// PickAt returns the version that was in place at t (sorted input).
func PickAt(files []model.FileVersion, t time.Time) (model.FileVersion, bool) {
	for _, f := range files {
		if !f.Mtime.After(t) {
			return f, true
		}
	}
	return model.FileVersion{}, false
}

// PickPoint returns the newest point at or before t (newest-first input).
func PickPoint(points []model.FolderPoint, t time.Time) (model.FolderPoint, bool) {
	for _, p := range points {
		if !p.Time.After(t) {
			return p, true
		}
	}
	return model.FolderPoint{}, false
}
