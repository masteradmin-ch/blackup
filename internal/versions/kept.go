package versions

import (
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"slices"
	"syscall"
	"time"

	"github.com/masteradmin-ch/blackup/internal/aside"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// WorkPrefix starts the name of a folder directly below .stversions in which
// a restore unpacks; what is in it is not a kept version (see isWork).
const WorkPrefix = ".blackup-restore-"

// Kept lists all versions Syncthing kept in the pool folder, by path and the
// newest first. For each file they are the ones Local finds, except that the
// version of a conflict copy comes once, for the file it conflicts with.
// Nothing is looked up through a symlink, and only folders are opened. Names
// that no file of a pool can have are left out, and so are files that were moved
// aside (aside.Dir).
//
// incomplete means that something is there but could not be read: the rest is
// listed all the same, and a file that could not be checked counts as existing,
// so that it never looks deleted. An error may also be that of ctx.
func Kept(ctx context.Context, poolDir, source string) (kept []model.KeptVersion, incomplete bool, err error) {
	kept, gap, err := keptUpTo(ctx, poolDir, source, math.MaxInt)
	return kept, gap != nil, err
}

// keptUpTo is Kept with a limit (ErrTooLarge above it); gap is the first
// reason why the list is incomplete.
func keptUpTo(ctx context.Context, poolDir, source string, limit int) (kept []model.KeptVersion, gap, err error) {
	root, err := os.OpenRoot(poolDir)
	if isMissing(err) { // then nobody can say what is kept in it
		return []model.KeptVersion{}, err, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	w := keptWalk{ctx: ctx, root: root, source: source, limit: limit, out: []model.KeptVersion{}}
	if w.look(".stversions") == isThere {
		if err := w.folder("", isThere); err != nil {
			return nil, nil, err
		}
	}
	sortKept(w.out)
	if limit < math.MaxInt && tooManyFolders(w.out) {
		return nil, nil, ErrTooLarge
	}
	return w.out, w.gap, nil
}

func sortKept(kept []model.KeptVersion) {
	slices.SortFunc(kept, func(a, b model.KeptVersion) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), b.Stored.Compare(a.Stored), cmp.Compare(a.ID, b.ID))
	})
}

type keptWalk struct {
	ctx    context.Context
	root   *os.Root
	source string
	limit  int
	out    []model.KeptVersion
	gap    error // the first thing that could not be read
}

// presence is what is known of a folder: whether it is a real one, not a link.
type presence int

const (
	isGone presence = iota
	isThere
	unchecked
)

// missed notes what could not be read, unless it is just not there (any more).
func (w *keptWalk) missed(err error) {
	if w.gap == nil && err != nil && !isMissing(err) {
		w.gap = err
	}
}

func (w *keptWalk) look(folder string) presence {
	fi, err := w.root.Lstat(folder)
	switch {
	case err == nil && fi.IsDir():
		return isThere
	case err == nil || isMissing(err):
		return isGone
	}
	w.missed(err)
	return unchecked
}

func (w *keptWalk) isWork(name string) bool {
	ours, err := isWork(w.root, path.Join(".stversions", name))
	w.missed(err)
	return ours || err != nil
}

// readFolder lists a folder below root; on an error the entries are those read
// until then. The folder may have been replaced since it was seen: the
// flags keep a pipe from blocking, but os.Root itself follows a link that
// stays in the pool, whatever the flags say, so the path is compared with
// what was opened.
func readFolder(root *os.Root, name string) ([]fs.DirEntry, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	named, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(opened, named) {
		return nil, fmt.Errorf("%s changed while it was read", name)
	}
	return f.ReadDir(-1)
}

// folder adds the versions in .stversions/<dir> and below it. inPool says
// whether dir is also a folder of the pool: only there can the originals be.
func (w *keptWalk) folder(dir string, inPool presence) error {
	entries, err := readFolder(w.root, path.Join(".stversions", dir))
	w.missed(err)
	exists := map[string]bool{} // each original is looked at once
	for _, e := range entries {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		if e.IsDir() {
			sub, ok := w.below(dir, e.Name())
			if !ok || dir == "" && (e.Name() == path.Base(aside.Dir) || w.isWork(e.Name())) {
				continue
			}
			subInPool := inPool
			if inPool == isThere {
				subInPool = w.look(sub)
			}
			if err := w.folder(sub, subInPool); err != nil {
				return err
			}
			continue
		}
		file, copied, at, ok := versionOf(e)
		if !ok || !inJSON(at.UTC()) { // Syncthing gives no such time
			continue
		}
		rel, ok := w.below(dir, file)
		if !ok {
			continue
		}
		id, ok := w.below(dir, e.Name()) // longer than rel
		if !ok {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			w.missed(err)
			continue
		}
		if len(w.out) >= w.limit {
			return ErrTooLarge
		}
		if _, seen := exists[file]; !seen {
			exists[file] = w.exists(rel, inPool)
		}
		v := model.KeptVersion{ID: w.source + ":" + id, Path: rel, Stored: at.UTC(),
			Mtime: sendable(fi.ModTime()), Size: fi.Size(), Exists: exists[file]}
		if copied != "" {
			v.Name = path.Join(dir, copied)
		}
		w.out = append(w.out, v)
	}
	return nil
}

// exists reports whether the file rel, in a folder of which inPool is known,
// is there or cannot be checked.
func (w *keptWalk) exists(rel string, inPool presence) bool {
	if inPool != isThere {
		return inPool == unchecked
	}
	fi, err := w.root.Lstat(rel)
	if err != nil {
		w.missed(err)
		return !isMissing(err)
	}
	return isFile(fi)
}

// below is the path of name in the folder dir of the pool; ok is false if no
// file of a pool can have it (an empty name, "..", Syncthing's own folders), or
// if it is over the limits: that makes the list incomplete.
func (w *keptWalk) below(dir, name string) (rel string, ok bool) {
	rel = name
	if dir != "" {
		rel = dir + "/" + name
	}
	if !syncname.Fits(rel) {
		w.missed(fmt.Errorf("a path in .stversions is too long or too deep: %s", refusal(rel, reason{text: "left out"}).Line()))
		return rel, false
	}
	return rel, syncname.ValidRel(rel)
}

// tooManyFolders: see syncname.MaxFolders. The list must be sorted.
func tooManyFolders(kept []model.KeptVersion) bool {
	n, prev := 0, ""
	for _, k := range kept {
		n += syncname.NewFolders(prev, k.Path)
		prev = k.Path
	}
	return n > maxServedFolders
}

// inJSON: one time outside these years would fail the whole answer.
func inJSON(t time.Time) bool { return t.Year() >= 0 && t.Year() <= 9999 }
