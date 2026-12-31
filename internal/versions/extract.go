package versions

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/fsmove"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/realdir"
)

// ExtractOptions steer Extract. Only (nil = everything) picks the entries to
// restore by their cleaned path.
type ExtractOptions struct {
	InPlace bool
	Now     time.Time
	Only    func(rel string) bool
	// copy is set if what is unpacked becomes a copy beside its original.
	copy *copyRules
	// written, if set, counts the files as they are written.
	written *atomic.Int64
	// created, if set, is called for each folder, file and link that is made
	// where there was nothing.
	created func(rel string, dir bool)
}

const (
	// maxTmpBase keeps the temporary name below NAME_MAX for long names.
	maxTmpBase = 200
	// maxVersionSeconds bounds the search for a free second in .stversions.
	maxVersionSeconds = 60
	block             = 512 // tar block size
)

// Test seams: the atomic no-replace move and the hard link that keep the old
// version, the rename that puts the new content in place, the change of a file's
// time, the file that has no name until it is complete, the writing of all to the
// disk after such files, and the writing of content.
var (
	noReplace   = fsmove.NoReplace
	hardLink    = (*os.Root).Link
	renameInto  = (*os.Root).Rename
	chtimes     = (*os.Root).Chtimes
	unnamed     = fsmove.Unnamed
	nameFile    = fsmove.Name
	syncAll     = fsmove.SyncAll
	copyContent = io.Copy
)

// Extract unpacks a tar stream below dest without ever writing outside it
// (spec §7a.6): every access goes through an os.Root, no entry is written
// through a symlink (neither an existing one nor one from the stream), and
// Syncthing's own files (.stversions, .stfolder, .stignore, temp files) are
// never touched. Only is applied to that real path.
//
// In place, the new content is written completely first, where it can be to a
// file without a name (see fresh); then the current file gets a second name in
// .stversions (Syncthing's version scheme) and the new content is renamed over
// it, so the pool never lacks the file and nothing is deleted. A file or link that
// is the same version already (see item.isAt) is not written. Entries that cannot
// be restored safely are skipped and named in the summary.
//
// A broken stream is an error, and so is a stream without tar's
// end-of-archive marker or with a sparse entry (blackup never writes one). A producer that fails after a complete archive
// cannot be seen in the stream: the caller must surface such a failure
// through r (e.g. io.Pipe's CloseWithError).
func Extract(r io.Reader, dest string, opt ExtractOptions) (model.RestoreSummary, error) {
	root, err := os.OpenRoot(dest)
	if err != nil {
		return model.RestoreSummary{Target: dest, Skipped: []string{}, SkippedEntries: []model.SkippedEntry{}}, err
	}
	defer root.Close()
	x := newExtractor(root, dest, opt)
	err = x.run(r)
	if x.named { // also what was restored before an error is to last
		if serr := syncAll(root); err == nil && serr != nil {
			err = fmt.Errorf("the restore broke off in %s: %w", dest, serr)
		}
	}
	return *x.sum, err
}

func newExtractor(root *os.Root, dest string, opt ExtractOptions) *extractor {
	x := &extractor{root: root, dest: dest, sum: &model.RestoreSummary{Target: dest, Skipped: []string{}, SkippedEntries: []model.SkippedEntry{}}, seen: map[string]bool{}}
	x.rules = newRules(opt, lookIn(root), func(rel string) error { return x.mkdir(rel, 0o755) })
	return x
}

// run unpacks the stream, see Extract.
func (x *extractor) run(r io.Reader) error {
	tail := &tailReader{r: r}
	tr := tar.NewReader(tail)
	for {
		// Read the rest of the previous entry, so that what Next reads
		// below is only padding and the next header (or the end marker).
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return fmt.Errorf("the restore stream broke off: %w", err)
		}
		start := tail.n
		h, err := tr.Next()
		if err == io.EOF {
			if tail.n-start < block || !tail.zero() {
				return errors.New("the restore stream broke off: no end-of-archive marker")
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("the restore stream broke off: %w", err)
		}
		if sparse(h) {
			return fmt.Errorf("the restore stream holds a sparse entry (%s), which blackup never writes", display(h.Name))
		}
		if err := x.entry(tr, h); err != nil {
			return err
		}
	}
}

// sparse reports a GNU sparse entry (old format or PAX). Its size is the
// logical one; reading it expands holes, so a few bytes could make the
// restore read or write petabytes of zeros.
func sparse(h *tar.Header) bool {
	if h.Typeflag == tar.TypeGNUSparse {
		return true
	}
	for k := range h.PAXRecords {
		if strings.HasPrefix(k, "GNU.sparse.") {
			return true
		}
	}
	return false
}

// tailReader counts the bytes read and keeps the last tar block of them.
type tailReader struct {
	r    io.Reader
	n    int64
	last [block]byte
}

func (t *tailReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	t.n += int64(n)
	if b := p[:n]; len(b) >= block {
		copy(t.last[:], b[len(b)-block:])
	} else {
		copy(t.last[:], t.last[len(b):])
		copy(t.last[block-len(b):], b)
	}
	return n, err
}

func (t *tailReader) zero() bool {
	for _, c := range t.last {
		if c != 0 {
			return false
		}
	}
	return true
}

type extractor struct {
	*rules
	root *os.Root
	dest string
	sum  *model.RestoreSummary
	// seen are the entries restored so far (to name duplicates).
	seen map[string]bool
	// named is set once a file without a name got one (see fsmove.SyncAll).
	named bool

	// Only for a copy beside (opt.copy): made are the folders created, dirs
	// those counted in the summary, late the files that get their name at the
	// end (see looksKept), changed is the time of the file or link that is
	// copied.
	made    []string
	dirs    []string
	late    []lateFile
	changed time.Time
}

func (x *extractor) skip(name string, why reason) {
	x.sum.Skip(1, refusal(name, why))
}

// failed handles an entry that could not be written. It is skipped, but a copy
// beside has everything or does not come about: there only a name that the file
// system does not take is a reason to skip.
func (x *extractor) failed(name string, err error) error {
	if x.endsAll(err) {
		return fmt.Errorf("writing %s failed: %w", display(name), err)
	}
	x.skip(name, because(err))
	return nil
}

// endsAll reports whether an error while writing one entry ends the restore.
func (x *extractor) endsAll(err error) bool {
	return x.opt.copy != nil && !errors.Is(err, syscall.ENAMETOOLONG) && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.EILSEQ)
}

// entry restores one tar entry; the returned error ends the restore, every
// other problem only skips the entry.
func (x *extractor) entry(tr *tar.Reader, h *tar.Header) error {
	it := itemOf(h)
	rel, why := x.admit(h.Name, it.kind)
	if rel == "" || why != fine {
		x.skipIf(h.Name, why)
		return nil
	}
	it.path = rel
	if why = x.follow(rel, it.kind, it.target); why != fine {
		// It is not made, but what is there already may stay. No later entry
		// goes through it: to the rules it is a link that this restore did not make.
		if x.opt.InPlace && realParents(x.root.Lstat, rel) == nil && it.isAt(x.root) {
			x.sum.Unchanged++
		} else {
			x.skip(h.Name, why)
		}
		return nil
	}
	if dir := path.Dir(rel); x.opt.InPlace && x.realDirs[dir] {
		if _, err := x.root.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
			x.forget(dir) // Syncthing has deleted it since
		}
	}
	if why, err := x.parents(path.Dir(rel)); err != nil {
		return x.failed(h.Name, err)
	} else if why != fine {
		x.skip(h.Name, why)
		return nil
	}
	if x.opt.copy != nil && rel == x.opt.copy.top {
		x.changed = h.ModTime
	}
	if x.opt.InPlace && it.isAt(x.root) {
		x.wrote(it)
		x.sum.Unchanged++
		return nil
	}
	switch h.Typeflag {
	case tar.TypeDir:
		return x.dir(h, rel)
	case tar.TypeReg:
		return x.file(tr, h, it)
	default:
		return x.symlink(h, it)
	}
}

// mkdir creates a folder. For a copy beside it is not left empty until finish:
// Syncthing removes empty folders in .stversions.
func (x *extractor) mkdir(rel string, mode fs.FileMode) error {
	if err := x.root.Mkdir(rel, mode); err != nil {
		return err
	}
	if x.opt.created != nil {
		x.opt.created(rel, true)
	}
	if x.opt.copy == nil {
		return nil
	}
	x.made = append(x.made, rel)
	return holdFolder(x.root, rel)
}

func (x *extractor) dir(h *tar.Header, rel string) error {
	mode := fs.FileMode(0o755)
	if x.opt.copy != nil { // a private folder stays private in the copy
		mode = fs.FileMode(h.Mode&0o777) | 0o700
	}
	fi, err := x.root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		if err = x.mkdir(rel, mode); err == nil {
			fi, err = x.root.Lstat(rel)
		}
	}
	if err != nil {
		return x.failed(h.Name, err)
	}
	if why := blocked(model.KindDir, fi.Mode()); why != fine {
		x.skip(h.Name, why)
		return nil
	}
	x.realDirs[rel] = true
	x.sum.Dirs++
	if x.opt.copy != nil {
		x.dirs = append(x.dirs, rel)
	}
	return nil
}

// fresh is a file or link that has not got its place yet.
//
// In place, it has no name until then. Syncthing may be about to delete the
// folder, if that was deleted on another device: it then deletes all files with
// its temporary names, also ours. Only where the file system has no files without
// a name, and for a copy beside, a file is written under such a name.
type fresh struct {
	tmp  string   // the temporary name, if it has one
	file *os.File // without a name, if tmp is empty
	link string   // the target of a link that is still to be made, if both are empty
}

// file writes the entry completely, then installs it.
func (x *extractor) file(tr *tar.Reader, h *tar.Header, it item) error {
	rel := it.path
	if _, why, err := x.occupied(rel); err != nil || why != fine {
		x.skipIf(h.Name, why)
		return err
	}
	mode := fs.FileMode(h.Mode&0o777) | 0o600
	f, n, err := x.create(rel, mode)
	if x.opt.InPlace && errors.Is(err, fs.ErrNotExist) { // the folder has just gone
		x.forget(path.Dir(rel))
		why, perr := x.parents(path.Dir(rel))
		if why != fine {
			x.skip(h.Name, why)
			return nil
		}
		if err = perr; err == nil {
			f, n, err = x.create(rel, mode)
		}
	}
	if err != nil {
		return x.failed(h.Name, err)
	}
	defer f.Close()
	written, err := copyContent(f, tr)
	if err == nil {
		err = f.Sync()
	}
	if n.file == nil {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		x.discard(n)
		return fmt.Errorf("the restore broke off in %s: %w", rel, err)
	}
	// The content is what counts, but in a copy it is said if the time is wrong.
	var terr error
	if n.file != nil {
		_ = fsmove.SetTime(n.file, h.ModTime)
	} else {
		terr = chtimes(x.root, n.tmp, h.ModTime, h.ModTime)
	}
	if why, err := x.install(n, rel); err != nil || why != fine {
		x.skipIf(h.Name, why)
		return err
	}
	if terr != nil && x.opt.copy != nil {
		x.skip(h.Name, reason{text: "the changed time could not be set: " + terr.Error()})
	}
	x.wrote(it)
	x.sum.Files++
	if x.opt.written != nil {
		x.opt.written.Add(1)
	}
	x.sum.Bytes += written
	return nil
}

// create makes the file that the content of rel is written to.
func (x *extractor) create(rel string, mode fs.FileMode) (*os.File, fresh, error) {
	if x.opt.InPlace {
		if f, err := unnamed(x.root, path.Dir(rel), mode); err == nil {
			return f, fresh{file: f}, nil
		}
	}
	tmp := tmpName(rel)
	f, err := x.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	return f, fresh{tmp: tmp}, err
}

// symlink installs the (already checked) link. In place it is made there, else
// under a temporary name first.
func (x *extractor) symlink(h *tar.Header, it item) error {
	rel := it.path
	if _, why, err := x.occupied(rel); err != nil || why != fine {
		x.skipIf(h.Name, why)
		return err
	}
	n := fresh{link: h.Linkname}
	if !x.opt.InPlace {
		n.tmp = tmpName(rel)
		if err := x.root.Symlink(n.link, n.tmp); err != nil {
			return x.failed(h.Name, err)
		}
	}
	if why, err := x.install(n, rel); err != nil || why != fine {
		x.skipIf(h.Name, why)
		return err
	}
	x.wrote(it)
	x.sum.Links++
	return nil
}

// put gives n the name rel; free is false if something else has it. What has no
// name yet does not show that the folder is still the one it was: so it is entered
// once more, through real folders only.
func (x *extractor) put(n fresh, rel string) (free bool, err error) {
	if n.tmp != "" {
		return renameIfFree(x.root, n.tmp, rel)
	}
	dir, _, err := realdir.Open(x.root, path.Dir(rel), realdir.Fail, 0)
	if err != nil {
		return false, err
	}
	defer dir.Close()
	if n.file != nil {
		err = nameFile(n.file, dir, path.Base(rel))
		x.named = x.named || err == nil
	} else {
		err = dir.Symlink(n.link, path.Base(rel))
	}
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	return err == nil, err
}

// copyOut writes n.file once more, under a temporary name, where a file without a
// name can be made but gets none later, for whatever reason.
func (x *extractor) copyOut(n *fresh, rel string) error {
	fi, err := n.file.Stat()
	if err != nil {
		return err
	}
	if _, err := n.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	tmp := tmpName(rel)
	f, err := x.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = copyContent(f, n.file)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = x.root.Remove(tmp)
		return err
	}
	_ = chtimes(x.root, tmp, fi.ModTime(), fi.ModTime())
	n.tmp = tmp
	return nil
}

// discard removes what has a temporary name; the rest goes by itself.
func (x *extractor) discard(n fresh) {
	if n.tmp != "" {
		_ = x.root.Remove(n.tmp)
	}
}

// forget makes parents look at dir again, and make it again if it is gone.
func (x *extractor) forget(dir string) {
	for ; dir != "."; dir = path.Dir(dir) {
		delete(x.realDirs, dir)
	}
}

func (x *extractor) skipIf(name string, why reason) {
	if why != fine {
		x.skip(name, why)
	}
}

// occupied looks at what is at rel now: a folder means skip; anything else
// is an error unless the restore is in place (the caller promised an empty
// target).
func (x *extractor) occupied(rel string) (bool, reason, error) {
	if !x.opt.InPlace && x.seen[rel] { // also one of x.late, which is not there yet
		return true, fine, fmt.Errorf("the archive contains %s twice", rel)
	}
	fi, err := x.root.Lstat(rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, fine, nil
	case err != nil:
		return false, because(err), nil
	case fi.IsDir():
		return true, blocked(model.KindFile, fi.Mode()), nil
	case !x.opt.InPlace:
		return true, fine, fmt.Errorf("%s already exists in %s (the target must be empty)", rel, x.dest)
	}
	return true, fine, nil
}

// install puts the complete n in place of rel. A current rel is first kept
// in .stversions, and never replaced unseen; on any failure it stays and n
// is removed.
func (x *extractor) install(n fresh, rel string) (reason, error) {
	// Another look if something came to be there in between, or the folder went.
	for try := 0; ; try++ {
		exists, why, err := x.occupied(rel)
		if err != nil || why != fine {
			x.discard(n)
			return why, err
		}
		if x.opt.copy != nil && looksKept(rel) {
			x.late = append(x.late, lateFile{tmp: n.tmp, rel: rel})
			x.seen[rel] = true
			return fine, nil
		}
		if exists && n.tmp != "" {
			return x.replace(n.tmp, rel), nil
		}
		to := rel
		if exists { // only what has a name can replace something
			to = tmpName(rel)
		}
		free, err := x.put(n, to)
		switch {
		case err == nil && free && exists:
			return x.replace(to, rel), nil
		case err == nil && free:
			x.seen[rel] = true
			if x.opt.created != nil {
				x.opt.created(rel, false)
			}
			return fine, nil
		case n.tmp == "" && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, realdir.ErrNoFolder)) && try < maxInstall:
			// Syncthing has deleted the folder, which was empty without n. Now there
			// may be something else.
			x.forget(path.Dir(rel))
			if why, err = x.parents(path.Dir(rel)); why != fine {
				return why, nil
			}
			if err == nil || errors.Is(err, fs.ErrNotExist) {
				continue
			}
		case err == nil && try < maxInstall:
			continue
		}
		// Never where a link may be in the way.
		if err != nil && n.file != nil && n.tmp == "" && !isFull(err) && !errors.Is(err, realdir.ErrNoFolder) {
			if err = x.copyOut(&n, rel); err == nil {
				continue
			}
			if isFull(err) {
				return fine, fmt.Errorf("the restore broke off in %s: %w", rel, err)
			}
		}
		x.discard(n)
		if err == nil {
			return reason{text: "something else is made there again and again"}, nil
		}
		if x.endsAll(err) {
			return fine, x.failed(rel, err)
		}
		return because(err), nil
	}
}

// maxInstall is how many more times install looks.
const maxInstall = 3

// replace puts tmp in place of the file or link rel, which is kept in
// .stversions; the answer is why it was not possible.
func (x *extractor) replace(tmp, rel string) reason {
	undo, err := x.keep(rel)
	if err != nil {
		_ = x.root.Remove(tmp)
		return because(err)
	}
	if err := renameInto(x.root, tmp, rel); err != nil {
		why := because(err)
		if uerr := undo(); uerr != nil {
			why.text += "; " + uerr.Error()
		}
		_ = x.root.Remove(tmp)
		return why
	}
	x.sum.Replaced++
	x.seen[rel] = true
	return fine
}

// keep gives rel a second name in .stversions under Syncthing's version
// scheme, without removing it; the following rename over rel retires it. An
// existing version is never replaced: a taken name moves the stamp on by a
// second, so the name stays one Syncthing and ParseVersionName understand.
// The hard link fails atomically if the name is taken. The returned undo
// drops the version again (and the folders keep made) if the new content
// cannot be put in place; its error says where the old file is.
func (x *extractor) keep(rel string) (func() error, error) {
	dir := path.Join(".stversions", path.Dir(rel))
	made := missingDirs(x.root, dir)
	if err := x.root.MkdirAll(dir, 0o755); err != nil {
		realdir.Remove(x.root, made)
		return nil, err
	}
	kept, moved, err := versionSlot(x.root, rel, rel, x.opt.Now)
	if err != nil {
		realdir.Remove(x.root, made)
		return nil, err
	}
	if moved {
		return func() error {
			if err := x.root.Rename(kept, rel); err != nil {
				return fmt.Errorf("putting the old file back failed, it is in %s: %w", kept, err)
			}
			realdir.Remove(x.root, made)
			return nil
		}, nil
	}
	return func() error {
		defer realdir.Remove(x.root, made)
		if err := x.root.Remove(kept); err != nil {
			return fmt.Errorf("removing the extra version %s failed: %w", kept, err)
		}
		return nil
	}, nil
}

// versionSlot gives src a second name in .stversions as VersionName(as, ...)
// for the first free second from now on (the folder must exist). The hard
// link fails atomically if the name is taken; without link support src is
// moved instead (moved = true). Nothing is ever replaced.
func versionSlot(root *os.Root, src, as string, now time.Time) (kept string, moved bool, err error) {
	for i := range maxVersionSeconds {
		kept = path.Join(".stversions", VersionName(as, now.Add(time.Duration(i)*time.Second)))
		err := hardLink(root, src, kept)
		switch {
		case err == nil:
			return kept, false, nil
		case errors.Is(err, fs.ErrExist):
			continue
		case linkUnsupported(err):
			moved, err := renameIfFree(root, src, kept)
			if err != nil {
				return "", false, err
			}
			if moved {
				return kept, true, nil
			}
		default:
			return "", false, err
		}
	}
	return "", false, fmt.Errorf("no free name in .stversions within %d seconds", maxVersionSeconds)
}

// missingDirs lists the folders of dir that do not exist yet, deepest first.
func missingDirs(root *os.Root, dir string) []string {
	var out []string
	for p := dir; p != "."; p = path.Dir(p) {
		if _, err := root.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		out = append(out, p)
	}
	return out
}

// linkUnsupported reports a file system (or policy) that refuses hard links.
func linkUnsupported(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EXDEV) ||
		errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP)
}

// renameIfFree moves rel to kept unless kept exists; it is the step of
// versionSlot (used by keep and StashAs's fallback) on a file system without
// hard links. It tries renameat2(RENAME_NOREPLACE) first, which cannot
// replace anything. Only where that is unsupported does it fall back to
// Lstat plus Rename, with a residual race: a version Syncthing creates under
// exactly this name between the two calls would be replaced (it needs the
// same second and the same file).
func renameIfFree(root *os.Root, rel, kept string) (bool, error) {
	err := noReplace(root, rel, kept)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrExist):
		return false, nil
	case !errors.Is(err, fsmove.ErrUnsupported):
		return false, err
	}
	_, err = root.Lstat(kept)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return true, root.Rename(rel, kept)
}

// tmpName is where an entry is written before it is renamed into place, unless it
// has no name until then (see fresh). It uses Syncthing's own temp pattern
// (.syncthing.*.tmp), so during an in-place restore Syncthing never syncs it and
// borg leaves it out (borg.Excludes).
// The base is cut so the name stays below NAME_MAX.
func tmpName(rel string) string {
	base := path.Base(rel)
	if len(base) > maxTmpBase {
		base = base[:maxTmpBase]
	}
	return path.Join(path.Dir(rel), ".syncthing."+base+"."+strconv.FormatUint(rand.Uint64(), 36)+".tmp")
}

// display quotes text that would garble a terminal (control characters,
// broken UTF-8) when the summary is printed.
func display(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return s
	}
	return strconv.Quote(s)
}
