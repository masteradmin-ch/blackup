package versions

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// What a restore may write. Extract asks these rules about every entry that it
// unpacks, the preview about every entry in the lists, so both come to the same
// answer.

const (
	// maxLinkHops bounds following this restore's own links in a target.
	maxLinkHops = 40

	outsideLink  = "symlink points outside the restore"
	internalLink = "symlink points into Syncthing's own files"
)

// rules judge the entries of one restore, in the order in which they come.
type rules struct {
	opt ExtractOptions
	// look is what has the name rel now; a link is not followed.
	look func(rel string) (fs.FileMode, error)
	// makeDir makes a folder that an entry is in.
	makeDir func(rel string) error
	// realDirs are folders known to be real folders (no symlink on the way).
	realDirs map[string]bool
	// links are the symlinks this restore created, with their (checked)
	// targets relative to the root; link targets are resolved through them.
	links map[string]string
	// leaves are, for a copy beside (opt.copy), the links whose target is
	// outside the copy.
	leaves map[string]bool
}

func newRules(opt ExtractOptions, look func(string) (fs.FileMode, error), makeDir func(string) error) *rules {
	return &rules{opt: opt, look: look, makeDir: makeDir,
		realDirs: map[string]bool{".": true}, links: map[string]string{}, leaves: map[string]bool{}}
}

// lookIn is rules.look for what is on the disk.
func lookIn(root *os.Root) func(string) (fs.FileMode, error) {
	return func(rel string) (fs.FileMode, error) {
		fi, err := root.Lstat(rel)
		if err != nil {
			return 0, err
		}
		return fi.Mode(), nil
	}
}

// refusal is the line in which a restore names an entry that it leaves out.
func refusal(name, why string) string {
	if len(name) > syncname.MaxPath {
		name = name[:64] + "…"
	}
	return display(name) + ": " + display(why)
}

// admit looks at an entry alone: rel is its clean path, why the reason if it is
// refused. Both are empty if it does not belong to the restore.
func (r *rules) admit(name, kind, target string) (rel, why string) {
	name = strings.TrimSuffix(strings.TrimPrefix(name, "./"), "/")
	if len(name) > syncname.MaxPath {
		return "", "name too long"
	}
	rel, err := CleanRel(name)
	switch {
	case err != nil:
		return "", err.Error()
	case rel == "":
		return "", ""
	case !syncname.Fits(rel):
		return rel, "path too deep"
	case borg.IsInternal(rel):
		return rel, "Syncthing's own file"
	case r.opt.Only != nil && !r.opt.Only(rel):
		return "", ""
	case kind == "":
		return rel, "unsupported entry type"
	case kind != model.KindLink:
		return rel, ""
	}
	judge := r
	if r.leaves[rel] = r.opt.copy != nil && r.opt.copy.leaves(rel, target); r.leaves[rel] {
		judge = r.opt.copy.pool.rules
	}
	return rel, judge.checkLink(path.Dir(rel), target)
}

// blocked is the reason if an entry of this kind cannot replace what has its
// name.
func blocked(kind string, there fs.FileMode) string {
	switch {
	case kind == model.KindDir && !there.IsDir(): // includes a symlink
		return "something other than a folder has this name"
	case kind != model.KindDir && there.IsDir():
		return "a folder with this name exists"
	}
	return ""
}

// wrote notes that a file or link is in place, for the links after it.
func (r *rules) wrote(it item) {
	delete(r.links, it.path)
	if it.kind == model.KindLink {
		r.links[it.path] = path.Join(path.Dir(it.path), it.target)
	}
}

// parents makes sure every folder of dir is a real folder, creating missing
// ones, so nothing is written through a symlink. why is the reason if one is
// something else.
func (r *rules) parents(dir string) (why string, err error) {
	if r.realDirs[dir] {
		return "", nil
	}
	p := ""
	for _, seg := range strings.Split(dir, "/") {
		p = path.Join(p, seg)
		if r.realDirs[p] {
			continue
		}
		mode, err := r.look(p)
		if errors.Is(err, fs.ErrNotExist) {
			if err := r.makeDir(p); err != nil && !errors.Is(err, fs.ErrExist) {
				return "", err
			}
			mode, err = r.look(p)
		}
		switch {
		case err != nil:
			return "", err
		case mode&fs.ModeSymlink != 0:
			return "below a symlink (" + p + ")", nil
		case !mode.IsDir():
			return "below a file (" + p + ")", nil
		}
		r.realDirs[p] = true
	}
	return "", nil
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
func (r *rules) checkLink(dir, link string) string {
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
	resolved, why := r.resolve(p)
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
func (r *rules) resolve(p string) (string, string) {
	for range maxLinkHops {
		next, why, done := r.resolveStep(p)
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
func (r *rules) resolveStep(p string) (string, string, bool) {
	if p == "." {
		return p, "", true
	}
	segs := strings.Split(p, "/")
	start, q := 0, ""
	if d := path.Dir(p); d != "." && r.realDirs[d] {
		start, q = len(segs)-1, d
	}
	for i := start; i < len(segs); i++ {
		q = path.Join(q, segs[i])
		if t, ok := r.links[q]; ok {
			next := path.Join(append([]string{t}, segs[i+1:]...)...)
			if r.leaves[q] { // from here on it is about what the pool has
				next, why := r.opt.copy.pool.resolve(next)
				return next, why, true
			}
			return next, "", false
		}
		if r.realDirs[q] {
			continue
		}
		mode, err := r.look(q) // every folder before q is real: nothing is followed
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return p, "", true // the rest does not exist (yet)
		}
		switch {
		case err != nil:
			return "", err.Error(), true
		case mode&fs.ModeSymlink != 0:
			return "", "symlink leads through an existing symlink (" + q + ")", true
		case !mode.IsDir():
			return p, "", true
		}
		r.realDirs[q] = true
	}
	return p, "", true
}
