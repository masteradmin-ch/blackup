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
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/fsmove"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// ExtractOptions steer Extract. Only (nil = everything) picks the entries to
// restore by their cleaned path.
type ExtractOptions struct {
	InPlace bool
	Now     time.Time
	Only    func(rel string) bool
}

const (
	// maxName is the longest entry name Extract accepts (PATH_MAX).
	maxName = 4096
	// maxDepth caps the folder depth of an entry; deeper paths only cost time.
	maxDepth = 512
	// maxTmpBase keeps the temporary name below NAME_MAX for long names.
	maxTmpBase = 200
	// maxVersionSeconds bounds the search for a free second in .stversions.
	maxVersionSeconds = 60
	// maxLinkHops bounds following this restore's own links in a target.
	maxLinkHops = 40
	block       = 512 // tar block size

	outsideLink  = "symlink points outside the restore"
	internalLink = "symlink points into Syncthing's own files"
)

// Test seams: the atomic no-replace move and the hard link that keep the old
// version, and the rename that puts the new content in place.
var (
	noReplace  = fsmove.NoReplace
	hardLink   = (*os.Root).Link
	renameInto = (*os.Root).Rename
)

// Extract unpacks a tar stream below dest without ever writing outside it
// (spec §7a.6): every access goes through an os.Root, no entry is written
// through a symlink (neither an existing one nor one from the stream), and
// Syncthing's own files (.stversions, .stfolder, .stignore, temp files) are
// never touched. Only is applied to that real path.
//
// In place, the new content is written completely first; then the current
// file gets a second name in .stversions (Syncthing's version scheme) and the
// new content is renamed over it, so the pool never lacks the file and
// nothing is deleted. Entries that cannot be restored safely are skipped and
// named in the summary.
//
// A broken stream is an error, and so is a stream without tar's
// end-of-archive marker or with a sparse entry (blackup never writes one). A producer that fails after a complete archive
// cannot be seen in the stream: the caller must surface such a failure
// through r (e.g. io.Pipe's CloseWithError).
func Extract(r io.Reader, dest string, opt ExtractOptions) (model.RestoreSummary, error) {
	sum := model.RestoreSummary{Target: dest, Skipped: []string{}}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return sum, err
	}
	defer root.Close()
	x := &extractor{root: root, dest: dest, opt: opt, sum: &sum,
		realDirs: map[string]bool{".": true}, links: map[string]string{}, seen: map[string]bool{}}
	tail := &tailReader{r: r}
	tr := tar.NewReader(tail)
	for {
		// Read the rest of the previous entry, so that what Next reads
		// below is only padding and the next header (or the end marker).
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return sum, fmt.Errorf("the restore stream broke off: %w", err)
		}
		start := tail.n
		h, err := tr.Next()
		if err == io.EOF {
			if tail.n-start < block || !tail.zero() {
				return sum, errors.New("the restore stream broke off: no end-of-archive marker")
			}
			return sum, nil
		}
		if err != nil {
			return sum, fmt.Errorf("the restore stream broke off: %w", err)
		}
		if sparse(h) {
			return sum, fmt.Errorf("the restore stream holds a sparse entry (%s), which blackup never writes", display(h.Name))
		}
		if err := x.entry(tr, h); err != nil {
			return sum, err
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
	root *os.Root
	dest string
	opt  ExtractOptions
	sum  *model.RestoreSummary
	// realDirs are folders known to be real folders (no symlink on the way).
	realDirs map[string]bool
	// links are the symlinks this restore created, with their (checked)
	// targets relative to the root; link targets are resolved through them.
	links map[string]string
	// seen are the entries restored so far (to name duplicates).
	seen map[string]bool
}

func (x *extractor) skip(name, why string) {
	x.sum.Skipped = append(x.sum.Skipped, display(name)+": "+display(why))
}

// entry restores one tar entry; the returned error ends the restore, every
// other problem only skips the entry.
func (x *extractor) entry(tr *tar.Reader, h *tar.Header) error {
	if len(h.Name) > maxName {
		x.skip(h.Name[:64]+"…", "name too long")
		return nil
	}
	rel, err := CleanRel(strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/"))
	if err != nil {
		x.skip(h.Name, err.Error())
		return nil
	}
	if rel == "" {
		return nil
	}
	if strings.Count(rel, "/") >= maxDepth {
		x.skip(h.Name, "path too deep")
		return nil
	}
	if borg.IsInternal(rel) {
		x.skip(h.Name, "Syncthing's own file")
		return nil
	}
	if x.opt.Only != nil && !x.opt.Only(rel) {
		return nil
	}
	switch h.Typeflag {
	case tar.TypeDir, tar.TypeReg:
	case tar.TypeSymlink:
		if why := x.checkLink(path.Dir(rel), h.Linkname); why != "" {
			x.skip(h.Name, why)
			return nil
		}
	default:
		x.skip(h.Name, "unsupported entry type")
		return nil
	}
	if why := x.parents(path.Dir(rel)); why != "" {
		x.skip(h.Name, why)
		return nil
	}
	switch h.Typeflag {
	case tar.TypeDir:
		x.dir(h, rel)
		return nil
	case tar.TypeReg:
		return x.file(tr, h, rel)
	default:
		return x.symlink(h, rel)
	}
}

// parents makes sure every folder of dir is a real folder, creating missing
// ones, so nothing is written through a symlink.
func (x *extractor) parents(dir string) string {
	if x.realDirs[dir] {
		return ""
	}
	p := ""
	for _, seg := range strings.Split(dir, "/") {
		p = path.Join(p, seg)
		if x.realDirs[p] {
			continue
		}
		fi, err := x.root.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			if err := x.root.Mkdir(p, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				return err.Error()
			}
			fi, err = x.root.Lstat(p)
		}
		switch {
		case err != nil:
			return err.Error()
		case fi.Mode()&fs.ModeSymlink != 0:
			return "below a symlink (" + p + ")"
		case !fi.IsDir():
			return "below a file (" + p + ")"
		}
		x.realDirs[p] = true
	}
	return ""
}

func (x *extractor) dir(h *tar.Header, rel string) {
	fi, err := x.root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		if err = x.root.Mkdir(rel, 0o755); err == nil {
			fi, err = x.root.Lstat(rel)
		}
	}
	switch {
	case err != nil:
		x.skip(h.Name, err.Error())
	case !fi.IsDir(): // includes a symlink
		x.skip(h.Name, "something other than a folder has this name")
	default:
		x.realDirs[rel] = true
		x.sum.Dirs++
	}
}

// file writes the entry completely under a temporary name, then installs it.
func (x *extractor) file(tr *tar.Reader, h *tar.Header, rel string) error {
	if _, why, err := x.occupied(rel); err != nil || why != "" {
		x.skipIf(h.Name, why)
		return err
	}
	tmp := tmpName(rel)
	f, err := x.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fs.FileMode(h.Mode&0o777)|0o600)
	if err != nil {
		x.skip(h.Name, err.Error())
		return nil
	}
	written, cerr := io.Copy(f, tr)
	if cerr == nil {
		cerr = f.Sync()
	}
	if err := f.Close(); cerr == nil {
		cerr = err
	}
	if cerr != nil {
		_ = x.root.Remove(tmp)
		return fmt.Errorf("the restore broke off in %s: %w", rel, cerr)
	}
	_ = x.root.Chtimes(tmp, h.ModTime, h.ModTime) // best effort, the content is what counts
	if why, err := x.install(tmp, rel); err != nil || why != "" {
		x.skipIf(h.Name, why)
		return err
	}
	delete(x.links, rel)
	x.sum.Files++
	x.sum.Bytes += written
	return nil
}

// symlink creates the (already checked) link under a temporary name, then
// installs it.
func (x *extractor) symlink(h *tar.Header, rel string) error {
	if _, why, err := x.occupied(rel); err != nil || why != "" {
		x.skipIf(h.Name, why)
		return err
	}
	tmp := tmpName(rel)
	if err := x.root.Symlink(h.Linkname, tmp); err != nil {
		x.skip(h.Name, err.Error())
		return nil
	}
	if why, err := x.install(tmp, rel); err != nil || why != "" {
		x.skipIf(h.Name, why)
		return err
	}
	x.links[rel] = path.Join(path.Dir(rel), h.Linkname)
	x.sum.Links++
	return nil
}

func (x *extractor) skipIf(name, why string) {
	if why != "" {
		x.skip(name, why)
	}
}

// occupied looks at what is at rel now: a folder means skip; anything else
// is an error unless the restore is in place (the caller promised an empty
// target).
func (x *extractor) occupied(rel string) (bool, string, error) {
	fi, err := x.root.Lstat(rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, "", nil
	case err != nil:
		return false, err.Error(), nil
	case fi.IsDir():
		return true, "a folder with this name exists", nil
	case !x.opt.InPlace && x.seen[rel]:
		return true, "", fmt.Errorf("the archive contains %s twice", rel)
	case !x.opt.InPlace:
		return true, "", fmt.Errorf("%s already exists in %s (the target must be empty)", rel, x.dest)
	}
	return true, "", nil
}

// install puts the complete tmp in place of rel. A current rel is first kept
// in .stversions; on any failure the current rel stays and tmp is removed.
func (x *extractor) install(tmp, rel string) (string, error) {
	exists, why, err := x.occupied(rel)
	if err != nil || why != "" {
		_ = x.root.Remove(tmp)
		return why, err
	}
	undo := func() error { return nil }
	if exists {
		if undo, err = x.keep(rel); err != nil {
			_ = x.root.Remove(tmp)
			return err.Error(), nil
		}
	}
	if err := renameInto(x.root, tmp, rel); err != nil {
		why := err.Error()
		if uerr := undo(); uerr != nil {
			why += "; " + uerr.Error()
		}
		_ = x.root.Remove(tmp)
		return why, nil
	}
	if exists {
		x.sum.Replaced++
	}
	x.seen[rel] = true
	return "", nil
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
		removeDirs(x.root, made)
		return nil, err
	}
	kept, moved, err := versionSlot(x.root, rel, rel, x.opt.Now)
	if err != nil {
		removeDirs(x.root, made)
		return nil, err
	}
	if moved {
		return func() error {
			if err := x.root.Rename(kept, rel); err != nil {
				return fmt.Errorf("putting the old file back failed, it is in %s: %w", kept, err)
			}
			removeDirs(x.root, made)
			return nil
		}, nil
	}
	return func() error {
		defer removeDirs(x.root, made)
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

// removeDirs removes folders made earlier, as far as they are empty.
func removeDirs(root *os.Root, dirs []string) {
	for _, d := range dirs {
		_ = root.Remove(d)
	}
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

// checkLink decides whether a symlink at dir/<name> may point to link. It
// must be relative, have no ".." after a name ("b/.." with "b -> ." would be
// the parent), stay below the root counted from dir (a real folder, see
// parents), and not reach Syncthing's own files: no .stversions/.stfolder
// anywhere and no .stignore as the last name (an alias created later could
// make it the root's), checked again on the target resolved through this
// restore's links. It may not lead through a symlink this restore did not
// create (an existing one may point anywhere). It returns why the link is
// refused ("" = fine).
func (x *extractor) checkLink(dir, link string) string {
	if link == "" || path.IsAbs(link) {
		return outsideLink
	}
	named := false
	for _, seg := range strings.Split(link, "/") {
		switch seg {
		case "", ".":
		case "..":
			if named {
				return outsideLink
			}
		case ".stversions", ".stfolder":
			return internalLink
		default:
			named = true
		}
	}
	p := path.Join(dir, link)
	if p == ".." || strings.HasPrefix(p, "../") {
		return outsideLink
	}
	resolved, why := x.resolve(p)
	if why != "" {
		return why
	}
	for _, q := range []string{p, resolved} {
		if q == "." {
			continue
		}
		if _, err := CleanRel(q); err != nil || borg.IsInternal(q) || path.Base(q) == ".stignore" {
			return internalLink
		}
	}
	return ""
}

// resolve follows the links this restore created in p (a clean path below
// the root without "..") and checks the existing rest: real folders only.
func (x *extractor) resolve(p string) (string, string) {
	for range maxLinkHops {
		next, why, done := x.resolveStep(p)
		if why != "" || done {
			return next, why
		}
		p = next
	}
	return "", "symlink target: too many levels of symlinks"
}

// resolveStep walks p from the root. At the first link this restore created
// it returns p with that link replaced by its target (done = false). Real
// folders on the way are cached in realDirs, so deep targets cost one walk.
func (x *extractor) resolveStep(p string) (string, string, bool) {
	if p == "." {
		return p, "", true
	}
	segs := strings.Split(p, "/")
	start, q := 0, ""
	if d := path.Dir(p); d != "." && x.realDirs[d] {
		start, q = len(segs)-1, d
	}
	for i := start; i < len(segs); i++ {
		q = path.Join(q, segs[i])
		if t, ok := x.links[q]; ok {
			return path.Join(append([]string{t}, segs[i+1:]...)...), "", false
		}
		if x.realDirs[q] {
			continue
		}
		fi, err := x.root.Lstat(q) // every folder before q is real: nothing is followed
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return p, "", true // the rest does not exist (yet)
		}
		switch {
		case err != nil:
			return "", err.Error(), true
		case fi.Mode()&fs.ModeSymlink != 0:
			return "", "symlink leads through an existing symlink (" + q + ")", true
		case !fi.IsDir():
			return p, "", true
		}
		x.realDirs[q] = true
	}
	return p, "", true
}

// tmpName is where an entry is written before it is renamed into place. It
// uses Syncthing's own temp pattern (.syncthing.*.tmp), so during an in-place
// restore Syncthing never syncs it and borg leaves it out (borg.Excludes).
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
