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
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsmove"
	"github.com/masteradmin-ch/blackup/internal/realdir"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// Dir holds the sets. It is not called "ignored": in .stversions that is where
// the versions of a pool folder with this name are.
const Dir = ".stversions/.blackup-ignored"

const (
	stampLayout = "20060102-150405" // in UTC
	keptSuffix  = ".kept"
	maxSuffixes = 100 // more of them than one file can ever need
)

// ErrStays means that a file or folder cannot be moved aside. Nothing was
// changed.
var ErrStays = errors.New("cannot be moved aside")

// Set is a folder in Dir with what was moved aside at one time.
type Set struct {
	Name string // like "20261231-115229", UTC
	At   time.Time
}

// Test seams.
var (
	move      = fsmove.NoReplaceTo
	sameMount = realdir.SameMount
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

// SetName is the name of a set made at the time t.
func SetName(t time.Time) string { return t.UTC().Format(stampLayout) }

func setTime(name string) (time.Time, bool) {
	at, err := time.Parse(stampLayout, name)
	return at, err == nil && SetName(at) == name // Parse also takes a fraction
}

// Move moves the file, link or folder rel of the pool, as a whole, to
// Dir/set/rel. It follows no link and replaces nothing. Files that look like a
// version get the suffix ".kept", because Syncthing would delete them there; it
// also deletes folders without any file, which hold nothing.
//
// A folder in which another one is mounted stays. Not so with a single file that
// is mounted by itself: it moves along, and as nobody can delete it while it is
// mounted, neither can Sweep the set. Looking for one would take many times as
// long as all the rest.
//
// If the device goes down between the renaming and the move, files with the suffix
// stay in the pool folder. The next try moves them like that; the content is safe.
//
// The error is ErrStays if nothing was changed. Any other error says what is left
// to do: files got the suffix and could not be given their name back, or the
// folder was moved, but not all files in it that need the suffix have it.
func Move(root *os.Root, set, rel string) error {
	if _, ok := setTime(set); !ok {
		return stays(rel, fmt.Errorf("%q is not the name of a set", set))
	}
	if !syncname.ValidRel(rel) {
		return stays(rel, errors.New("not a path in the pool"))
	}
	dir, base := path.Dir(rel), path.Base(rel)
	from, _, err := realdir.Open(root, dir, realdir.Fail, 0)
	if err != nil {
		return stays(rel, err)
	}
	defer from.Close()
	fi, err := from.Lstat(base)
	if err != nil {
		return stays(rel, err)
	}
	to, made, err := makeFolder(root, path.Join(Dir, set, dir))
	if err != nil {
		return stays(rel, err)
	}
	defer to.Close()
	fail := func(err error) error {
		realdir.Remove(root, made)
		return stays(rel, err)
	}

	if !fi.IsDir() {
		if err := move(from, base, to, path.Base(safePath(rel))); err != nil {
			return fail(err)
		}
		return nil
	}
	// All of it is looked at before the first change.
	unsafe, err := lookalikes(from, base, rel, to)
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
			return addSuffixes(root, to, set, rel)
		}
	}
	var undo error
	for _, p := range slices.Backward(unsafe) {
		if uerr := renameIn(root, safePath(p), p); uerr != nil {
			undo = errors.Join(undo, fmt.Errorf("%q could not be renamed back to %q: %w", safePath(p), path.Base(p), uerr))
		}
	}
	if undo != nil {
		realdir.Remove(root, made)
		return fmt.Errorf("moving %q aside failed: %w; %w", rel, err, undo)
	}
	return fail(err)
}

func stays(rel string, err error) error { return fmt.Errorf("%q %w: %w", rel, ErrStays, err) }

// makeFolder opens the folder dir in Dir and makes what is missing. What was in a
// private folder stays private.
func makeFolder(root *os.Root, dir string) (*os.Root, []string, error) {
	versions, made, err := realdir.Open(root, path.Dir(Dir), realdir.Make, 0o755) // as Syncthing makes it
	if err != nil {
		return nil, nil, err
	}
	versions.Close()
	at, below, err := realdir.Open(root, dir, realdir.Make, 0o700)
	if err != nil {
		realdir.Remove(root, made)
		return nil, nil, err
	}
	return at, append(below, made...), nil
}

// addSuffixes gives the suffix to files that a program wrote into the folder rel
// after it was looked at. to is the folder in the set that it was moved to.
func addSuffixes(root, to *os.Root, set, rel string) error {
	late, err := lookalikes(to, path.Base(rel), rel, to)
	if err = errors.Join(err, suffix(root, set, late)); err != nil {
		return fmt.Errorf("%q was moved aside, but %w: %w", rel, errAtRisk, err)
	}
	return nil
}

var errAtRisk = errors.New("files in it that look like versions may be deleted by Syncthing")

// FinishSet does what Move could not finish in the set, or a crash prevented: it
// gives the suffix to all files that need it. A set that is gone needs nothing. If a
// folder of the pool is itself called .blackup-ignored/<time of a set>, its versions
// are in the same place and can get the suffix, too, after a start of the daemon.
func FinishSet(root *os.Root, set string) error {
	if _, ok := setTime(set); !ok {
		return fmt.Errorf("%q is not the name of a set", set)
	}
	dir, _, err := realdir.Open(root, path.Join(Dir, set), realdir.Fail, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var late []string
	if err == nil {
		defer dir.Close()
		var entries []fs.DirEntry
		entries, err = list(dir)
		for _, e := range entries {
			if e.IsDir() {
				below, berr := lookalikes(dir, e.Name(), e.Name(), dir)
				late, err = append(late, below...), errors.Join(err, berr)
			} else if safePath(e.Name()) != e.Name() {
				late = append(late, e.Name())
			}
		}
	}
	if err = errors.Join(err, suffix(root, set, late)); err != nil {
		return fmt.Errorf("the set %s: %w: %w", set, errAtRisk, err)
	}
	return nil
}

// suffix renames the files of the set. What is gone needs nothing.
func suffix(root *os.Root, set string, files []string) (err error) {
	for _, p := range files {
		src := path.Join(Dir, set, p)
		dst := safePath(src)
		rerr := renameIn(root, src, dst)
		// The file may have been written anew after the first one got the suffix.
		for i := 0; i < maxSuffixes && errors.Is(rerr, fs.ErrExist); i++ {
			dst += keptSuffix
			rerr = renameIn(root, src, dst)
		}
		if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = errors.Join(err, rerr)
		}
	}
	return err
}

// lookalikes lists the files and links in the folder name of at, of which rel is
// the path in the pool, that need another name. The error is for what cannot be
// read, or is mounted there and would move along; the rest is listed all the
// same. What is gone in the meantime needs nothing.
func lookalikes(at *os.Root, name, rel string, target *os.Root) ([]string, error) {
	folder, entries, err := readFolder(at, name, target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%q: %w", rel, err)
	}
	defer folder.Close()
	var out []string
	for _, e := range entries {
		p := path.Join(rel, e.Name())
		if e.IsDir() {
			below, berr := lookalikes(folder, e.Name(), p, target)
			out, err = append(out, below...), errors.Join(err, berr)
		} else if safePath(p) != p {
			out = append(out, p)
		}
	}
	return out, err
}

// renameIn gives the file src the name of dst, which is in the same folder.
func renameIn(root *os.Root, src, dst string) error {
	folder, _, err := realdir.Open(root, path.Dir(src), realdir.Fail, 0)
	if err != nil {
		return err
	}
	defer folder.Close()
	return move(folder, path.Base(src), folder, path.Base(dst))
}

// Sets lists the sets, the newest first. Whatever else is in Dir is left out.
func Sets(root *os.Root) ([]Set, error) {
	sets := []Set{}
	dir, _, err := realdir.Open(root, Dir, realdir.Fail, 0)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, realdir.ErrNoFolder) {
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
// set from after now stays: the clock was wrong then or is now. What cannot be
// deleted is in the error and does not keep the other sets.
//
// goOn is asked again and again whether to go on, also within a set, which can be
// very large. What is left of a set is deleted the next time. The oldest set goes
// first, so that the newest one, which the user is told about, stays until last.
//
// A file that looks like a version is left to Syncthing, and its set stays until it
// is gone: a folder of the pool can have the name of Dir and of a set, and then its
// versions are here. What Move brought here has the suffix.
//
// The caller must not simply pass time.Now: now must be a time that a clock which
// jumps ahead does not push ahead, too. Otherwise sets are deleted early, and
// nothing here can tell.
func Sweep(root *os.Root, now time.Time, keep time.Duration, goOn func() bool) (removed []string, err error) {
	removed = []string{}
	if keep <= 0 {
		return removed, fmt.Errorf("sets that were moved aside must be kept for some time, not %v", keep)
	}
	sets, err := Sets(root)
	if len(sets) == 0 {
		return removed, err
	}
	dir, _, oerr := realdir.Open(root, Dir, realdir.Fail, 0)
	if errors.Is(oerr, fs.ErrNotExist) { // Syncthing just removed it, being empty
		return removed, err
	}
	if oerr != nil {
		return removed, errors.Join(err, oerr)
	}
	defer dir.Close()
	for _, s := range slices.Backward(sets) {
		if s.At.After(now) || now.Sub(s.At) < keep {
			continue
		}
		if !goOn() {
			break
		}
		left, rerr := sweeper{dir, goOn}.remove(dir, s.Name, s.Name)
		if errors.Is(rerr, errStopped) {
			break
		}
		if rerr != nil {
			err = errors.Join(err, fmt.Errorf("deleting the set %s: %w", s.Name, rerr))
			continue
		}
		if !left {
			removed = append(removed, s.Name)
		}
	}
	return removed, err
}

// errStopped is for what goOn has ended.
var errStopped = errors.New("stopped")

// askEvery is after how many entries of a folder goOn is asked again.
const askEvery = 1000

// sweeper deletes sets.
type sweeper struct {
	dir  *os.Root // Dir
	goOn func() bool
}

// remove deletes the folder name in at, which is rel in Dir, with all that is in it.
// It goes on after an error, but not after errStopped, follows no link and enters
// nothing that is mounted below Dir. What is gone already is fine: Syncthing removes
// empty folders here, too. left reports whether something stays that is not ours.
func (s sweeper) remove(at *os.Root, name, rel string) (left bool, err error) {
	left, err = s.clear(at, name, rel)
	if err == nil && !left {
		err = at.Remove(name)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return left, err
}

// clear deletes what is in the folder. Its error matches fs.ErrNotExist only if the
// folder itself is gone.
func (s sweeper) clear(at *os.Root, name, rel string) (left bool, err error) {
	fi, err := at.Lstat(name)
	if err != nil {
		return false, err
	}
	// Folders without write permission were moved like that. at is a folder of
	// the set, so that a link put here just now leads to nothing outside of it.
	if fi.IsDir() && fi.Mode().Perm()&0o700 != 0o700 {
		if err := notMounted(at, name, s.dir); err != nil {
			return false, err
		}
		if err := at.Chmod(name, 0o700); err != nil {
			return false, err
		}
	}
	folder, entries, err := readFolder(at, name, s.dir)
	if err != nil {
		return false, err
	}
	defer folder.Close()
	for i, e := range entries {
		if i%askEvery == 0 && !s.goOn() {
			return left, errStopped
		}
		p := path.Join(rel, e.Name())
		if e.IsDir() {
			below, rerr := s.remove(folder, e.Name(), p)
			if errors.Is(rerr, errStopped) {
				return left, errStopped
			}
			left, err = left || below, errors.Join(err, rerr)
			continue
		}
		if versionTag.MatchString(p) { // what was moved aside has the suffix
			left = true
			continue
		}
		if rerr := folder.Remove(e.Name()); !errors.Is(rerr, fs.ErrNotExist) {
			err = errors.Join(err, rerr)
		}
	}
	return left, err
}

// readFolder opens and lists the folder name in at, which must be on the same
// mount as top.
func readFolder(at *os.Root, name string, top *os.Root) (*os.Root, []fs.DirEntry, error) {
	if err := notMounted(at, name, top); err != nil {
		return nil, nil, err
	}
	folder, err := realdir.Enter(at, name)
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

func notMounted(at *os.Root, name string, top *os.Root) error {
	same, err := sameMount(at, name, top)
	if err == nil && !same {
		err = fmt.Errorf("%q is on another file system or mounted there", name)
	}
	return err
}

func list(folder *os.Root) ([]fs.DirEntry, error) {
	f, err := folder.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}
