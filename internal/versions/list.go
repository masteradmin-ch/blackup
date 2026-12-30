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

	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// isMissing reports a path that does not exist, including one below a parent
// that is now a regular file (ENOTDIR).
func isMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// isFile reports what counts as a file of the pool: a regular file or a link.
func isFile(fi fs.FileInfo) bool { return fi.Mode().IsRegular() || fi.Mode()&fs.ModeSymlink != 0 }

// versionOf reads an entry of a folder in .stversions: at is when it was
// kept, file the name of the file it belongs to. For the version of a
// conflict copy (syncname.Conflict) that is the file the copy conflicts with,
// and copied is the copy's own name. Only regular files are versions.
func versionOf(e fs.DirEntry) (file, copied string, at time.Time, ok bool) {
	if !e.Type().IsRegular() {
		return "", "", time.Time{}, false
	}
	orig, at, ok := ParseVersionName(e.Name())
	if !ok {
		return "", "", time.Time{}, false
	}
	if current, _, isCopy := syncname.Conflict(orig); isCopy {
		return current, orig, at, true
	}
	return orig, "", at, true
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
		} else if isFile(fi) {
			cur = &model.FileVersion{ID: model.SourceCurrent, Source: model.SourceCurrent, Mtime: sendable(fi.ModTime()), Size: fi.Size()}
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
		file, copied, at, ok := versionOf(e)
		if !ok {
			continue
		}
		name := ""
		switch path.Base(rel) {
		case copied: // rel is a conflict copy itself
		case file:
			if copied != "" { // a resolve kept it under its own name
				name = path.Join(dir, copied)
			}
		default:
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue // vanished between ReadDir and Info (Syncthing cleans up): skip
		}
		kept = append(kept, model.FileVersion{ID: source + ":" + path.Join(dir, e.Name()), Source: source,
			Mtime: sendable(fi.ModTime()), Size: fi.Size(), Replaced: at.UTC(), Name: name})
	}
	return cur, kept, false, nil
}

// FromCatalogue lists rel's versions in the archives: a file's versions with
// one entry per run of archives that have the same size and time, or a folder's
// points with what is below it, both newest first. Archives whose list cannot
// be read do not end a run; they are left out and named in the returned error.
func FromCatalogue(c *catalogue.Catalogue, rel string) ([]model.FileVersion, []model.FolderPoint, bool, error) {
	var missing []string
	var known []catalogue.State // oldest to newest
	pos := map[int]int{}        // Seq -> position in known
	for _, st := range c.States {
		if st.Unknown {
			missing = append(missing, st.Archive)
			continue
		}
		pos[st.Seq] = len(known)
		known = append(known, st)
	}

	isDir := rel == ""
	hits := make([]*catalogue.Version, len(known)) // the file in each state
	// For a folder: what begins (added) and ends (subtracted) at each state;
	// entries counts everything, also the folder itself.
	type change struct {
		entries, files int
		bytes          int64
	}
	changes := make([]change, len(known)+1)
	for v := range c.All() {
		self := v.Path == rel
		if !self && rel != "" && !strings.HasPrefix(v.Path, rel+"/") {
			continue
		}
		isDir = isDir || self && v.Type == "d"
		for _, r := range v.In {
			first, end := pos[r[0]], pos[r[1]]+1
			if self && v.Type != "d" {
				for i := first; i < end; i++ {
					hits[i] = &v
				}
				continue
			}
			changes[first].entries++
			changes[end].entries--
			if v.Type == "-" {
				changes[first].files++
				changes[first].bytes += v.Size
				changes[end].files--
				changes[end].bytes -= v.Size
			}
		}
	}

	files := []model.FileVersion{}
	points := []model.FolderPoint{}
	var sum change
	for i, st := range known {
		id := model.SourceBackup + ":" + st.Archive
		sum.entries += changes[i].entries
		sum.files += changes[i].files
		sum.bytes += changes[i].bytes
		if sum.entries > 0 {
			points = append(points, model.FolderPoint{ID: id, Source: model.SourceBackup, Time: st.Time, Files: sum.files, Bytes: sum.bytes})
		}
		hit := hits[i]
		if hit == nil {
			continue
		}
		if i > 0 && hits[i-1] != nil && files[len(files)-1].Size == hit.Size && SameTime(files[len(files)-1].Mtime, hit.Mtime) {
			cur := &files[len(files)-1]
			cur.ID, cur.Last = id, st.Time
			cur.Archives++
			continue
		}
		files = append(files, model.FileVersion{ID: id, Source: model.SourceBackup,
			Mtime: hit.Mtime, Size: hit.Size, First: st.Time, Last: st.Time, Archives: 1})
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
		if !f.Mtime.IsZero() && !f.Mtime.After(t) {
			return f, true
		}
	}
	return model.FileVersion{}, false
}

// PickVersion is what a restore by time takes of a path, of which v tells what
// is known. A folder gets the newest backup at or before t, since only that is a
// consistent state of the whole of it (of the answer just ID and Source are
// set). A file gets the version in place at t; a kept conflict copy was never its
// state.
func PickVersion(v model.VersionsView, t time.Time) (model.FileVersion, bool) {
	if v.Kind == model.KindDir {
		pts := slices.DeleteFunc(slices.Clone(v.Points), func(pt model.FolderPoint) bool { return pt.Source != model.SourceBackup })
		pt, ok := PickPoint(pts, t)
		return model.FileVersion{ID: pt.ID, Source: pt.Source}, ok
	}
	return PickAt(slices.DeleteFunc(slices.Clone(v.Files), func(f model.FileVersion) bool { return f.Name != "" }), t)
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
