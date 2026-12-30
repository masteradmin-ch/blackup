package versions

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/fsmove"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// A copy beside the original: a version is unpacked in a working folder in
// .stversions, which Syncthing does not scan, and gets its name in the pool in
// one step when it is complete. So other devices never receive half of it, and a
// restore that fails leaves nothing.
//
// Syncthing does clean .stversions up, though, once an hour: it deletes files
// that look like old versions (see looksKept) and empty folders. Until a copy is
// complete, such files keep their temporary name, and folders have a file in
// them (see holdFolder).

const (
	maxNameLen = 255 // NAME_MAX
	// maxBeside is how many copies of one version there can be.
	maxBeside = 100
	// holdName is a file name that no stream can bring (borg.IsInternal) and
	// that Syncthing's cleanup leaves alone.
	holdName = ".syncthing.blackup-restore.tmp"
)

// workNameRE is what newWorkFolder calls a working folder.
var workNameRE = regexp.MustCompile(`^` + regexp.QuoteMeta(WorkPrefix) + `[0-9a-z]{1,13}$`)

// isWork reports whether the folder at dir is a working folder of a restore: by
// its name and by what holdFolder put into it. A folder of the pool that has
// such a name, too, is none.
func isWork(root *os.Root, dir string) (bool, error) {
	if !workNameRE.MatchString(path.Base(dir)) {
		return false, nil
	}
	fi, err := root.Lstat(path.Join(dir, holdName))
	if err != nil {
		if isMissing(err) {
			err = nil
		}
		return false, err
	}
	return fi.Mode().IsRegular(), nil
}

// removeWork deletes a working folder and follows no link. What shows that it is
// one goes last, so that the next start goes on if this one is cut short.
func removeWork(root *os.Root, dir string) error {
	entries, err := readFolder(root, dir)
	for _, e := range entries {
		if e.Name() != holdName {
			err = errors.Join(err, root.RemoveAll(path.Join(dir, e.Name())))
		}
	}
	if err != nil && !isMissing(err) {
		return err
	}
	return root.RemoveAll(dir)
}

// ownWork holds the names of the working folders that this process made. The
// sweep leaves them alone: their time may look old, with a clock that was set
// back or a disk that keeps it roughly.
var ownWork sync.Map

// Test seams: the step that gives a copy its name, and whether two folders are on
// one file system, so that it can work.
var (
	moveTo     = fsmove.NoReplaceTo
	sameDevice = haveSameDevice
)

// BesideName is the name of a copy beside the original called name: it has the
// time t, in local time, before the extension, or at the end for a folder and a
// name without one. n counts the copies with this time from 1. The copy of a
// conflict copy is named like that of the file it conflicts with: it is no
// conflict.
func BesideName(name string, t time.Time, dir bool, n int) string {
	stamp := t.Local().Format("_2006-01-02_15-04")
	if n > 1 {
		stamp += "_" + strconv.Itoa(n)
	}
	if !dir {
		name = withoutConflict(name)
	}
	stem, ext := name, ""
	if e := path.Ext(name); !dir && len(e) < len(name) {
		stem, ext = name[:len(name)-len(e)], e
	}
	if len(stem)+len(stamp)+len(ext) > maxNameLen {
		if maxNameLen-len(stamp)-len(ext) < utf8.UTFMax { // nothing would be left of the stem
			stem, ext = name, ""
		}
		stem = cutName(stem, maxNameLen-len(stamp)-len(ext))
	}
	name = stem + stamp + ext
	if !dir { // a name that was nothing but the mark of a conflict still has it
		name = withoutConflict(name)
	}
	return name
}

// withoutConflict takes the marks of a conflict copy out of a name, as long as
// something is left.
func withoutConflict(name string) string {
	for {
		current, _, ok := syncname.Conflict(name)
		if !ok {
			return name
		}
		name = current
	}
}

// cutName shortens s to at most n bytes without splitting a character.
func cutName(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for i := n; i > n-utf8.UTFMax && i > 0; i-- {
		if utf8.RuneStart(s[i]) {
			return s[:i]
		}
	}
	return s[:n] // not UTF-8 anyway
}

// syncthingTag is what Syncthing's cleanup looks for in the whole path of
// everything in .stversions, not only in names.
var syncthingTag = regexp.MustCompile(`~[^~.]+(\.[^.]+)?$`)

// looksKept reports whether Syncthing may take the path of a file in .stversions
// for that of a version it kept, and delete it.
func looksKept(rel string) bool { return syncthingTag.MatchString(rel) }

// lateFile is a complete file or link that still has a temporary name.
type lateFile struct {
	tmp, rel string
	info     fs.FileInfo // set by finish
}

// holdFolder keeps a folder of a working folder from being empty.
func holdFolder(root *os.Root, dir string) error {
	f, err := root.OpenFile(path.Join(dir, holdName), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// copyRules are the rules for unpacking what becomes a copy beside its original.
type copyRules struct {
	top string // the path of the original
	// pool judges the links that lead out of the copy: they will point to what
	// the pool has now, not to what this restore brings.
	pool *extractor
}

// leaves reports whether the link rel leads out of the copy. A ".." after a
// name is refused anyway (checkLink), so that the ones at the start decide.
func (c *copyRules) leaves(rel, target string) bool {
	below, ok := strings.CutPrefix(rel, c.top+"/")
	if !ok {
		return true // the link itself is copied
	}
	up := 0
	for seg := range strings.SplitSeq(target, "/") {
		if seg == ".." {
			up++
		} else if seg != "" && seg != "." {
			break
		}
	}
	return up > strings.Count(below, "/")
}

// finish completes what was unpacked for a copy: afterwards the names are the
// final ones, and nothing is left in it that is not part of the version.
func (x *extractor) finish() error {
	for _, d := range x.made {
		if err := syncFolder(x.root, d); err != nil {
			return err
		}
	}
	// From here on Syncthing's cleanup could delete something again, so it goes
	// fast, and what may be missing is looked for at the end.
	for _, l := range x.late {
		free, err := renameIfFree(x.root, l.tmp, l.rel)
		if err != nil {
			return err
		}
		if !free {
			return fmt.Errorf("the archive contains %s twice", display(l.rel))
		}
	}
	for _, d := range x.made {
		if err := x.root.Remove(path.Join(d, holdName)); err != nil {
			return err
		}
	}
	look := func(rel string) (fs.FileInfo, error) {
		fi, err := x.root.Lstat(rel)
		if err != nil {
			return nil, model.Errorf(model.KindConflict, "Syncthing was cleaning up earlier versions at the same time; try again (%v)", err)
		}
		return fi, nil
	}
	for _, d := range x.made {
		if _, err := look(d); err != nil {
			return err
		}
	}
	for i := range x.late {
		var err error
		if x.late[i].info, err = look(x.late[i].rel); err != nil {
			return err
		}
	}
	return nil
}

// checkMoved looks once more, now that the copy has its name in the pool and
// Syncthing's cleanup cannot reach it any more, for what that could have deleted
// since finish. What is missing is named in sum and not counted.
func (x *extractor) checkMoved(pool *os.Root, name string, sum *model.RestoreSummary) {
	missing := func(rel string) bool {
		_, err := pool.Lstat(name + strings.TrimPrefix(rel, x.opt.copy.top))
		if !isMissing(err) {
			return false
		}
		sum.Skip(1, refusal(rel, reason{text: "deleted by Syncthing's cleanup of earlier versions; copy it once more"}))
		return true
	}
	for _, d := range x.dirs {
		if missing(d) {
			sum.Dirs--
		}
	}
	for _, l := range x.late {
		switch {
		case !missing(l.rel):
		case l.info.Mode().IsRegular():
			sum.Files--
			sum.Bytes -= l.info.Size()
		default:
			sum.Links--
		}
	}
}

// syncFolder writes the names in a folder to the disk, where the file system can.
func syncFolder(root *os.Root, dir string) error {
	f, err := root.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	return nil
}

// workFolder is a working folder in .stversions.
type workFolder struct {
	pool *os.Root
	name string // its path in the pool
	root *os.Root
	made []string // .stversions, if it was not there
}

// newWorkFolder makes a working folder for a copy beside rel. It fails if the
// copy could not be moved there from it.
func newWorkFolder(poolDir, rel string) (_ *workFolder, err error) {
	pool, err := os.OpenRoot(poolDir)
	if err != nil {
		return nil, err
	}
	w := &workFolder{pool: pool}
	defer func() {
		if err != nil {
			_ = w.remove()
		}
	}()
	beside, _, err := openFolder(pool, path.Dir(rel), false)
	if err != nil {
		return nil, err
	}
	defer beside.Close()
	var versions *os.Root
	if versions, w.made, err = openFolder(pool, ".stversions", true); err != nil {
		return nil, err
	}
	defer versions.Close()
	name := WorkPrefix + strconv.FormatUint(rand.Uint64(), 36)
	ownWork.Store(name, nil) // before the sweep can see the folder
	if err = versions.Mkdir(name, 0o700); err != nil {
		return nil, err
	}
	w.name = path.Join(".stversions", name)
	if err = holdFolder(versions, name); err != nil {
		return nil, err
	}
	if w.root, err = enterFolder(versions, name); err != nil {
		return nil, err
	}
	if !sameDevice(beside, w.root) {
		err = otherFileSystem(rel)
		return nil, err
	}
	return w, nil
}

// remove deletes the working folder with all that is still in it.
func (w *workFolder) remove() error {
	var err error
	if w.root != nil {
		w.root.Close()
	}
	if w.name != "" {
		err = removeWork(w.pool, w.name)
	}
	removeDirs(w.pool, w.made)
	w.pool.Close()
	return err
}

func otherFileSystem(rel string) error {
	return model.Errorf(model.KindConflict, "no copy beside %s is possible: .stversions is on another file system; restore to a folder outside the pool instead", display(rel))
}

func allNamesTaken(rel string) error {
	return model.Errorf(model.KindConflict, "there are %d copies of this version of %s already", maxBeside, display(rel))
}

func haveSameDevice(a, b *os.Root) bool {
	x, errX := a.Stat(".")
	y, errY := b.Stat(".")
	if errX != nil || errY != nil {
		return true // the move will tell
	}
	sx, okX := x.Sys().(*syscall.Stat_t)
	sy, okY := y.Sys().(*syscall.Stat_t)
	return !okX || !okY || sx.Dev == sy.Dev
}

// openFolder opens the folder dir of the pool, going only through real folders.
// Missing ones are made if create is set (made, deepest first; none after an
// error); otherwise it opens the last one that is there.
func openFolder(pool *os.Root, dir string, create bool) (at *os.Root, made []string, err error) {
	if at, err = pool.OpenRoot("."); err != nil || dir == "." {
		return at, nil, err
	}
	p := ""
	for seg := range strings.SplitSeq(dir, "/") {
		p = path.Join(p, seg)
		next, err := enterFolder(at, seg)
		if errors.Is(err, fs.ErrNotExist) {
			if !create {
				return at, nil, nil
			}
			if err = at.Mkdir(seg, 0o755); err == nil {
				made = append([]string{p}, made...)
			}
			if err == nil || errors.Is(err, fs.ErrExist) {
				next, err = enterFolder(at, seg)
			}
		}
		at.Close()
		if err != nil {
			removeDirs(pool, made)
			if errors.Is(err, errNoFolder) {
				err = model.Errorf(model.KindConflict, "%s is a link or a file, not a folder", display(p))
			}
			return nil, nil, err
		}
		at = next
	}
	return at, made, nil
}

var errNoFolder = errors.New("not a folder")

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

// restoreBeside puts the version that g brings beside its original. state is the
// time in the name of a folder; a file or link has its own changed time.
func (s *Service) restoreBeside(ctx context.Context, p model.BackupPool, g group, state time.Time, written *atomic.Int64) (model.RestoreSummary, error) {
	nothing := model.RestoreSummary{Source: g.label, Skipped: []string{}, SkippedEntries: []model.SkippedEntry{}}
	rel := g.top()
	if err := s.checkSpace(ctx, p, []group{g}, p.Path, false); err != nil {
		return nothing, err
	}
	if err := folderThere(p); err != nil { // finding out what to write can take long
		return nothing, err
	}
	w, err := newWorkFolder(p.Path, rel)
	if err != nil {
		return nothing, ofTarget(err)
	}
	defer func() {
		if err := w.remove(); err != nil {
			s.d.Log.Warn("cannot remove the working folder of a restore", "pool", p.Name, "folder", w.name, "err", err)
		}
	}()
	var x *extractor
	sum, err := s.runGroup(ctx, p, g, func(r io.Reader, opt ExtractOptions) (model.RestoreSummary, error) {
		opt.written = written
		opt.copy = &copyRules{top: rel, pool: newExtractor(w.pool, p.Path, ExtractOptions{})}
		x = newExtractor(w.root, p.Path, opt)
		err := x.run(r)
		return *x.sum, err
	})
	nothing.Skip(sum.SkippedCount(), sum.SkippedEntries...)
	if err != nil {
		return nothing, err
	}
	if sum.Files+sum.Links == 0 && (sum.Dirs == 0 || len(sum.Skipped) > 0) {
		if len(sum.Skipped) == 0 {
			nothing.Skip(1, refusal(rel, reason{text: "not in " + g.label}))
		}
		return nothing, nil
	}
	if err := x.finish(); err != nil {
		return nothing, err
	}
	if err := ctx.Err(); err != nil {
		return nothing, err
	}
	name, err := w.place(rel, state, x.changed)
	if err != nil {
		return nothing, ofTarget(err)
	}
	s.copied.add(p.ID, name, s.d.Now())
	x.checkMoved(w.pool, name, &sum)
	sum.Source, sum.Target = g.label, filepath.Join(p.Path, filepath.FromSlash(name))
	s.d.Log.Info("restored beside the original", "pool", p.Name, "target", sum.Target, "source", sum.Source, "files", sum.Files)
	return sum, nil
}

// top is the only path of a group with one.
func (g group) top() string {
	if len(g.local) > 0 {
		return g.local[0].name
	}
	return g.paths[0]
}

// place moves the complete copy of rel into the pool, under the first free name,
// and returns its path. Missing folders above it are made.
func (w *workFolder) place(rel string, state, changed time.Time) (string, error) {
	dir, base := path.Split(rel)
	dir = path.Clean(dir)
	from, _, err := openFolder(w.root, dir, false)
	if err != nil {
		return "", err
	}
	defer from.Close()
	fi, err := from.Lstat(base)
	if err != nil {
		return "", err
	}
	at := changed
	if fi.IsDir() {
		at = state
	}
	to, made, err := openFolder(w.pool, dir, true)
	if err != nil {
		return "", err
	}
	defer to.Close()
	for n := 1; n <= maxBeside; n++ {
		name := path.Join(dir, BesideName(base, at, fi.IsDir(), n))
		err = moveTo(from, base, to, path.Base(name))
		if errors.Is(err, fsmove.ErrUnsupported) {
			err = w.moveSimply(path.Join(w.name, rel), to, name, fi.IsDir())
		}
		if err == nil {
			_ = syncFolder(to, ".") // the copy is complete, whatever this says
			return name, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	removeDirs(w.pool, made)
	switch {
	case errors.Is(err, fs.ErrExist):
		return "", allNamesTaken(rel)
	case errors.Is(err, syscall.EXDEV):
		return "", otherFileSystem(rel)
	}
	return "", fmt.Errorf("moving the copy into the pool failed: %w", err)
}

// moveSimply is the move where the file system cannot rename without replacing.
// A file gets a second name instead, which fails if it is taken; the first one
// goes with the working folder. For a folder, and without hard links, the name
// is looked at before: something made at that very moment could be replaced, but
// never a folder with something in it. Both go by paths, so right before it is
// checked that the folder of dst still is the one that was opened as to.
func (w *workFolder) moveSimply(src string, to *os.Root, dst string, dir bool) error {
	if !dir {
		if err := w.isStill(to, path.Dir(dst)); err != nil {
			return err
		}
		if err := hardLink(w.pool, src, dst); err == nil || !linkUnsupported(err) {
			return err
		}
	}
	if err := w.isStill(to, path.Dir(dst)); err != nil {
		return err
	}
	free, err := renameIfFree(w.pool, src, dst)
	if err == nil && !free {
		return fs.ErrExist
	}
	return err
}

// isStill checks that the path dir of the pool, through real folders only, leads
// to the folder opened as to.
func (w *workFolder) isStill(to *os.Root, dir string) error {
	now, _, err := openFolder(w.pool, dir, false)
	if err != nil {
		return err
	}
	defer now.Close()
	a, errA := now.Stat(".")
	b, errB := to.Stat(".")
	if err := errors.Join(errA, errB); err != nil {
		return err
	}
	if !os.SameFile(a, b) {
		return model.Errorf(model.KindConflict, "the folder %s was replaced during the restore", display(dir))
	}
	return nil
}

// stateTime is the time of the backup that a version ID names; otherwise is for
// one that no list has, and for all other versions.
func (s *Service) stateTime(ctx context.Context, p model.BackupPool, version string, otherwise time.Time) time.Time {
	if l, err := s.lists(ctx, p, false); err == nil {
		if st, ok := findState(l.cat, version); ok {
			return st.Time
		}
	}
	return otherwise
}

// SweepWork removes working folders from before this service was made: a daemon
// left them behind when it died. Those of this process stay. It is for the start
// of the daemon.
func (s *Service) SweepWork(ctx context.Context) {
	pools, err := s.backupPools(ctx)
	if err != nil {
		s.d.Log.Warn("cannot look for working folders of earlier restores", "err", err)
		return
	}
	for _, p := range pools {
		if ctx.Err() != nil {
			return
		}
		if !p.Member {
			continue
		}
		if err := sweepWork(p.Path, s.started); err != nil && !isMissing(err) {
			s.d.Log.Warn("cannot remove working folders of earlier restores", "pool", p.Name, "err", err)
		}
	}
}

func sweepWork(poolDir string, started time.Time) error {
	pool, err := os.OpenRoot(poolDir)
	if err != nil {
		return err
	}
	defer pool.Close()
	versions, err := enterFolder(pool, ".stversions")
	if errors.Is(err, errNoFolder) {
		return nil
	}
	if err != nil {
		return err
	}
	defer versions.Close()
	entries, err := readFolder(versions, ".")
	for _, e := range entries {
		if _, own := ownWork.Load(e.Name()); own || !e.IsDir() {
			continue
		}
		ours, ierr := isWork(versions, e.Name())
		if ours {
			var fi fs.FileInfo
			if fi, ierr = e.Info(); ierr == nil && fi.ModTime().Before(started) {
				ierr = removeWork(versions, e.Name())
			}
		}
		if ierr != nil && !isMissing(ierr) {
			err = errors.Join(err, ierr)
		}
	}
	return err
}
