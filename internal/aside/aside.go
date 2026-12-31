// Package aside keeps files that were in the way of Syncthing: when a folder was
// deleted on another device, the ignored files in it are moved to a set in
// .stversions instead of being deleted (spec v0.8.1 §4.2). They may be the only
// copies there are, so in doubt nothing is moved and nothing is deleted.
package aside

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsmove"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// Dir holds the sets. It is not called "ignored": in .stversions that is where
// the versions of a pool folder with this name are.
const Dir = ".stversions/.blackup-ignored"

const (
	stampLayout = "20060102-150405" // in UTC
	keptSuffix  = ".kept"
)

// ErrStays means that a file or folder cannot be moved aside. Nothing was
// changed.
var ErrStays = errors.New("cannot be moved aside")

// errNoFolder is for a link or a file where a folder should be.
var errNoFolder = errors.New("not a folder")

// Set is a folder in Dir with what was moved aside at one time.
type Set struct {
	Name string // like "20261231-115229", UTC
	At   time.Time
}

// Test seams.
var (
	move       = fsmove.NoReplaceTo
	sameDevice = haveSameDevice
)

// versionTag is a path in .stversions that Syncthing's cleanup takes for that of
// a version and deletes. It looks at the whole path, so that the time can also be
// in the name of a folder, and it reads a time with a fraction after a comma.
var versionTag = regexp.MustCompile(`~\d{8}-\d{6}(,\d+)?(\.[^.]+)?$`)

// safePath is the path under which Syncthing's cleanup leaves a file alone. One
// without an extension needs the suffix twice: the first is taken for one.
func safePath(rel string) string {
	for versionTag.MatchString(rel) {
		rel += keptSuffix
	}
	return rel
}

func setTime(name string) (time.Time, bool) {
	at, err := time.Parse(stampLayout, name)
	return at, err == nil && at.Format(stampLayout) == name // Parse also takes a fraction
}

// Move moves the file, link or folder rel of the pool, as a whole, to
// Dir/set/rel. It follows no link and replaces nothing. Files that look like a
// version get the suffix ".kept", because Syncthing would delete them there; it
// also deletes folders without any file, which hold nothing.
//
// The error is ErrStays if nothing was changed. Any other error means that files
// got the suffix and could not be given their name back; it says which.
func Move(root *os.Root, set, rel string) error {
	if _, ok := setTime(set); !ok {
		return stays(rel, fmt.Errorf("%q is not the name of a set", set))
	}
	if !syncname.ValidRel(rel) {
		return stays(rel, errors.New("not a path in the pool"))
	}
	dir, base := path.Dir(rel), path.Base(rel)
	from, _, err := openFolder(root, dir, false)
	if err != nil {
		return stays(rel, err)
	}
	defer from.Close()
	fi, err := from.Lstat(base)
	if err != nil {
		return stays(rel, err)
	}
	to, made, err := openFolder(root, path.Join(Dir, set, dir), true)
	if err != nil {
		return stays(rel, err)
	}
	defer to.Close()
	fail := func(err error) error {
		removeDirs(root, made)
		return stays(rel, err)
	}

	if !fi.IsDir() {
		if err := move(from, base, to, path.Base(safePath(rel))); err != nil {
			return fail(err)
		}
		return nil
	}
	target, err := to.Stat(".")
	if err != nil {
		return fail(err)
	}
	// All of it is looked at before the first change.
	unsafe, err := lookalikes(from, base, rel, target)
	if err != nil {
		return fail(err)
	}
	for i, p := range unsafe {
		if err = renameIn(root, p, safePath(p)); err != nil {
			unsafe = unsafe[:i]
			break
		}
	}
	if err == nil {
		if err = move(from, base, to, base); err == nil {
			return nil
		}
	}
	var undo error
	for _, p := range slices.Backward(unsafe) {
		if uerr := renameIn(root, safePath(p), p); uerr != nil {
			undo = errors.Join(undo, fmt.Errorf("%q could not be renamed back to %q: %w", safePath(p), path.Base(p), uerr))
		}
	}
	if undo != nil {
		removeDirs(root, made)
		return fmt.Errorf("moving %q aside failed: %w; %w", rel, err, undo)
	}
	return fail(err)
}

func stays(rel string, err error) error { return fmt.Errorf("%q %w: %w", rel, ErrStays, err) }

// lookalikes lists the files and links in the folder name of at, of which rel is
// the path in the pool, that need another name. It fails if something cannot be
// read, or is on another file system than target: that one would move along.
func lookalikes(at *os.Root, name, rel string, target fs.FileInfo) ([]string, error) {
	folder, entries, err := readFolder(at, name, target)
	if err != nil {
		return nil, fmt.Errorf("%q: %w", rel, err)
	}
	defer folder.Close()
	var out []string
	for _, e := range entries {
		p := path.Join(rel, e.Name())
		if e.IsDir() {
			below, err := lookalikes(folder, e.Name(), p, target)
			if err != nil {
				return nil, err
			}
			out = append(out, below...)
		} else if safePath(p) != p {
			out = append(out, p)
		}
	}
	return out, nil
}

// renameIn gives the file src the name of dst, which is in the same folder.
func renameIn(root *os.Root, src, dst string) error {
	folder, _, err := openFolder(root, path.Dir(src), false)
	if err != nil {
		return err
	}
	defer folder.Close()
	return move(folder, path.Base(src), folder, path.Base(dst))
}

// Sets lists the sets, the newest first. Whatever else is in Dir is left out.
func Sets(root *os.Root) ([]Set, error) {
	sets := []Set{}
	dir, _, err := openFolder(root, Dir, false)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNoFolder) {
		return sets, nil
	}
	if err != nil {
		return sets, err
	}
	defer dir.Close()
	entries, err := list(dir)
	for _, e := range entries {
		if at, ok := setTime(e.Name()); ok && e.IsDir() {
			sets = append(sets, Set{Name: e.Name(), At: at})
		}
	}
	slices.SortFunc(sets, func(a, b Set) int { return b.At.Compare(a.At) })
	return sets, err
}

// Sweep deletes the sets that are at least keep old and returns their names. A
// set from after now stays: one of the two clocks was wrong. What cannot be
// deleted is in the error and does not keep the other sets.
func Sweep(root *os.Root, now time.Time, keep time.Duration) (removed []string, err error) {
	removed = []string{}
	if keep <= 0 {
		return removed, fmt.Errorf("sets that were moved aside must be kept for some time, not %v", keep)
	}
	sets, err := Sets(root)
	if len(sets) == 0 {
		return removed, err
	}
	dir, _, oerr := openFolder(root, Dir, false)
	if oerr != nil {
		return removed, errors.Join(err, oerr)
	}
	defer dir.Close()
	device, serr := dir.Stat(".")
	if serr != nil {
		return removed, errors.Join(err, serr)
	}
	for _, s := range sets {
		if s.At.After(now) || now.Sub(s.At) < keep {
			continue
		}
		if rerr := removeFolder(dir, s.Name, device); rerr != nil {
			err = errors.Join(err, fmt.Errorf("deleting the set %s: %w", s.Name, rerr))
			continue
		}
		removed = append(removed, s.Name)
	}
	return removed, err
}

// removeFolder deletes the folder name in at with all that is in it. It goes on
// after an error, follows no link and does not enter another file system than
// that of device.
func removeFolder(at *os.Root, name string, device fs.FileInfo) error {
	fi, err := at.Lstat(name)
	if err != nil {
		return err
	}
	// Folders without write permission were moved like that. at is a folder of
	// the set, so that a link put here just now leads to nothing outside of it.
	if fi.IsDir() && fi.Mode().Perm()&0o700 != 0o700 && sameDevice(fi, device) {
		if err := at.Chmod(name, 0o700); err != nil {
			return err
		}
	}
	folder, entries, err := readFolder(at, name, device)
	if err != nil {
		return err
	}
	defer folder.Close()
	for _, e := range entries {
		var rerr error
		if e.IsDir() {
			rerr = removeFolder(folder, e.Name(), device)
		} else {
			rerr = folder.Remove(e.Name())
		}
		err = errors.Join(err, rerr)
	}
	if err != nil {
		return err
	}
	return at.Remove(name)
}

// readFolder opens and lists the folder name in at, which must be on the file
// system of device.
func readFolder(at *os.Root, name string, device fs.FileInfo) (*os.Root, []fs.DirEntry, error) {
	fi, err := at.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !sameDevice(fi, device) {
		return nil, nil, fmt.Errorf("%q is on another file system", name)
	}
	folder, err := enterFolder(at, name)
	if err != nil {
		return nil, nil, err
	}
	entries, err := list(folder)
	if err != nil {
		folder.Close()
		return nil, nil, err
	}
	return folder, entries, nil
}

func list(folder *os.Root) ([]fs.DirEntry, error) {
	f, err := folder.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

func haveSameDevice(a, b fs.FileInfo) bool {
	x, okX := a.Sys().(*syscall.Stat_t)
	y, okY := b.Sys().(*syscall.Stat_t)
	return !okX || !okY || x.Dev == y.Dev
}

// openFolder opens the folder dir of the pool, going only through real folders.
// Missing ones are made if create is set (made, deepest first; none after an
// error).
func openFolder(root *os.Root, dir string, create bool) (at *os.Root, made []string, err error) {
	if at, err = root.OpenRoot("."); err != nil || dir == "." {
		return at, nil, err
	}
	p := ""
	for seg := range strings.SplitSeq(dir, "/") {
		p = path.Join(p, seg)
		next, err := enterFolder(at, seg)
		if create && errors.Is(err, fs.ErrNotExist) {
			// What was in a private folder stays private.
			mode := fs.FileMode(0o700)
			if p == path.Dir(Dir) {
				mode = 0o755 // as Syncthing makes it
			}
			if err = at.Mkdir(seg, mode); err == nil {
				made = append([]string{p}, made...)
			}
			if err == nil || errors.Is(err, fs.ErrExist) {
				next, err = enterFolder(at, seg)
			}
		}
		at.Close()
		if err != nil {
			removeDirs(root, made)
			return nil, nil, fmt.Errorf("%q: %w", p, err)
		}
		at = next
	}
	return at, made, nil
}

// enterFolder opens the folder name in at, which must not be a link.
func enterFolder(at *os.Root, name string) (*os.Root, error) {
	named, err := at.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !named.IsDir() {
		return nil, errNoFolder
	}
	next, err := at.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	// It may have been replaced by a link in between.
	if opened, err := next.Stat("."); err != nil || !os.SameFile(named, opened) {
		next.Close()
		return nil, errors.Join(errNoFolder, err)
	}
	return next, nil
}

// removeDirs removes folders made here, as far as they are empty.
func removeDirs(root *os.Root, dirs []string) {
	for _, d := range dirs {
		_ = root.Remove(d)
	}
}
