package versions

import (
	"archive/tar"
	"context"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// What a restore will write, as far as the lists of this device tell, and
// whether there is room for it.

// item is one entry of a version: of an archive, a kept version or the pool.
type item struct {
	path, kind string // kind as in model, "" for what no restore writes
	target     string // of a link
	size       int64
	mtime      time.Time
}

// itemOf is an entry of a stream, without its path: that still has to be checked.
func itemOf(h *tar.Header) item {
	it := item{target: h.Linkname, size: h.Size, mtime: h.ModTime}
	switch h.Typeflag {
	case tar.TypeReg:
		it.kind = model.KindFile
	case tar.TypeDir:
		it.kind = model.KindDir
	case tar.TypeSymlink:
		it.kind = model.KindLink
	}
	return it
}

// isAt reports whether the file or link in root is the same version already:
// nothing is gained by writing it again. Permissions do not count, and a folder
// is never the same.
func (it item) isAt(root *os.Root) bool {
	fi, err := root.Lstat(rootPath(it.path))
	return err == nil && it.is(fi, func() (string, error) { return root.Readlink(it.path) })
}

// is is isAt for what was looked up already; readlink reads it if it is a link.
func (it item) is(fi fs.FileInfo, readlink func() (string, error)) bool {
	switch {
	case it.kind == model.KindFile && fi.Mode().IsRegular():
		return fi.Size() == it.size && SameTime(fi.ModTime(), it.mtime)
	case it.kind == model.KindLink && fi.Mode()&fs.ModeSymlink != 0:
		target, err := readlink()
		return err == nil && target == it.target
	}
	return false
}

// itemsOf lists what a group brings, under the paths it is restored to. ok is
// false if that is not known: the hub may have more than this device's list.
func (s *Service) itemsOf(ctx context.Context, p model.BackupPool, g group) (items iter.Seq[item], ok bool) {
	if len(g.local) > 0 {
		var all []item
		for _, e := range g.local {
			below, err := localItems(ctx, p.Path, e)
			if err != nil {
				return nil, false
			}
			all = append(all, below...)
		}
		return func(yield func(item) bool) {
			for _, it := range all {
				if !yield(it) {
					return
				}
			}
		}, true
	}
	l, err := s.lists(ctx, p, false)
	if err != nil {
		return nil, false
	}
	version := g.version()
	if strings.HasPrefix(version, model.SourceHub+":") {
		for _, k := range l.hub {
			if k.ID == version {
				return func(yield func(item) bool) {
					yield(item{path: g.paths[0], kind: model.KindFile, size: k.Size, mtime: k.Mtime})
				}, true
			}
		}
		return nil, false
	}
	st, ok := findState(l.cat, version)
	if !ok {
		return nil, false
	}
	return func(yield func(item) bool) {
		archived := newArchived(l.cat, st.Seq, g.paths)
		for _, rel := range g.paths {
			for _, v := range l.cat.Of(rel) {
				if v.Is(st.Seq) && !yield(archived.item(v)) {
					return
				}
			}
			for v := range l.cat.At(st.Seq, rel) {
				if !yield(archived.item(v)) {
					return
				}
			}
		}
	}, true
}

// version is the ID of the version that a group from an archive or a hub is of.
func (g group) version() string {
	if g.archive != "" {
		return model.SourceBackup + ":" + g.archive
	}
	return g.hubVersion
}

// archived turns versions of a state into what borg exports of them.
type archived struct {
	cat   *catalogue.Catalogue
	seq   int
	paths []string
	seen  map[string]bool // the contents that came under another path
}

func newArchived(c *catalogue.Catalogue, seq int, paths []string) *archived {
	return &archived{cat: c, seq: seq, paths: paths, seen: map[string]bool{}}
}

// item is what borg exports of a version. Its times are whole seconds, cut off.
// A further hard link is an entry of its own kind, which no restore writes,
// unless the path that has the content is not exported: then the first link gets
// it. (Which one comes first in the archive is not known here; it does not
// change how many there are.)
func (a *archived) item(v catalogue.Version) item {
	it := item{path: v.Path, kind: versionKind(v), target: v.Target, size: v.Size, mtime: v.Mtime.Truncate(time.Second)}
	if it.kind != model.KindFile || v.Target == "" {
		return it
	}
	if a.seen[v.Target] || slices.ContainsFunc(a.paths, func(p string) bool { return p == "" || v.Target == p || strings.HasPrefix(v.Target, p+"/") }) {
		it.kind = ""
		return it
	}
	a.seen[v.Target] = true
	it.target = ""
	for _, w := range a.cat.Of(v.Target) {
		if w.Is(a.seq) {
			it.size = w.Size
		}
	}
	return it
}

// localItems lists an entry that lies on this device, with all below it, in the
// order in which writeLocalTar packs it.
func localItems(ctx context.Context, poolDir string, e localEntry) ([]item, error) {
	at := func(rel string) string { return filepath.Join(poolDir, filepath.FromSlash(rel)) }
	fi, err := os.Lstat(at(e.src))
	if err != nil {
		return nil, err
	}
	var out []item
	add := func(src, kind string, size int64, mtime time.Time) {
		it := item{path: path.Join(e.name, strings.TrimPrefix(src, e.src)), kind: kind, size: size, mtime: mtime}
		if kind == model.KindLink {
			it.target, _ = os.Readlink(at(src))
		}
		out = append(out, it)
	}
	add(e.src, kindOf(fi.Mode()), fi.Size(), fi.ModTime())
	if !fi.IsDir() {
		return out, nil
	}
	nodes, err := diskNodes(ctx, poolDir, e.src)
	var addAll func([]*node)
	addAll = func(nodes []*node) {
		for _, n := range nodes {
			add(n.path, n.kind, n.size, n.mtime)
			addAll(n.children)
		}
	}
	addAll(nodes)
	return out, err
}

// spaceReserve stays free after a restore. It also covers what the sizes do
// not tell: blocks that are not full, folders, a list that is a little old.
const spaceReserve = 64 << 20

// fits reports whether a restore of that many bytes may begin. Unknown free
// space (-1) is no reason against it.
func fits(needs, free int64) bool {
	return needs == 0 || free < 0 || free-spaceReserve >= needs
}

// checkSpace refuses a restore into dir that does not fit. If the size or the
// free space is not known, the restore may try.
func (s *Service) checkSpace(ctx context.Context, p model.BackupPool, groups []group, dir string, inPlace bool) error {
	if s.d.FreeSpace == nil {
		return nil
	}
	needs, ok := s.bytesToWrite(ctx, p, groups, inPlace)
	if !ok {
		return ctx.Err()
	}
	free, err := s.d.FreeSpace(dir)
	if err != nil {
		s.d.Log.Debug("the free space for a restore is not known", "dir", dir, "err", err)
		return nil
	}
	if fits(needs, free) {
		return nil
	}
	return model.ErrorWithCode(model.KindConflict, model.CodeDiskFull, "not enough free space: needs %s, %s free", formatBytes(needs+spaceReserve), formatBytes(free))
}

// bytesToWrite adds up the files that a restore writes; in place without those
// that are the same version already.
func (s *Service) bytesToWrite(ctx context.Context, p model.BackupPool, groups []group, inPlace bool) (n int64, ok bool) {
	var now openFolders // the pool folder need not be there otherwise
	if inPlace {
		root, err := os.OpenRoot(p.Path)
		if err != nil {
			return 0, false
		}
		defer root.Close()
		now.root = root
		defer now.close()
	}
	isHere := func(it item) bool {
		_, same, _ := now.has(it)
		return same
	}
	for _, g := range groups {
		items, ok := s.itemsOf(ctx, p, g)
		if !ok {
			return 0, false
		}
		for it := range items {
			if ctx.Err() != nil {
				return 0, false
			}
			if it.kind == model.KindFile && !(inPlace && isHere(it)) {
				n += it.size
			}
		}
	}
	return n, true
}

// formatBytes writes a size as the command line does.
func formatBytes(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", n)
	}
	v, unit := float64(n)/1000, 0
	for ; v >= 1000; v /= 1000 {
		unit++
	}
	return fmt.Sprintf("%.1f %cB", v, "kMGTPE"[unit])
}
