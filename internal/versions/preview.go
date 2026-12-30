package versions

import (
	"context"
	"errors"
	"io/fs"
	"iter"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// The preview of a restore goes through the same steps as the restore: the same
// choice of versions, and for every entry the same rules (rules.go) and the same
// comparison with what is there. Only the entries come from the lists instead of
// a stream, and what is written is just noted.
//
// Two things it cannot know. The lists have no order, but a link is judged by
// what was unpacked before it: one that leads through another link of the same
// version, which is also on the disk already, may be judged differently. And
// writing can fail, for example without the permission for a folder.

// maxReasons is how many refused entries a preview names.
const maxReasons = 50

// RestorePreview says what Restore would do with the same request.
func (s *Service) RestorePreview(ctx context.Context, req model.RestoreRequest) (model.RestorePreview, error) {
	v, err := s.preview(ctx, req)
	if err != nil {
		return model.RestorePreview{Reasons: []string{}, RefusedEntries: []model.SkippedEntry{}}, err
	}
	return v, nil
}

func (s *Service) preview(ctx context.Context, req model.RestoreRequest) (v model.RestorePreview, err error) {
	p, err := s.pool(ctx, req.Pool)
	if err != nil {
		return v, err
	}
	if _, err := restorePaths(p, req); err != nil { // before the hub is asked
		return v, err
	}
	if needsFolder(req) {
		if err := folderThere(p); err != nil {
			return v, err
		}
	}
	src, _, _ := strings.Cut(req.Version, ":")
	fromHub := !s.hasBackup(p.ID) && (req.At != nil || src == model.SourceHub || src == model.SourceBackup)
	l, err := s.lists(ctx, p, fromHub)
	if err != nil {
		return v, err
	}
	groups, when, skipped, err := s.choose(ctx, p, req, s.listed)
	if err != nil {
		return v, err
	}
	dir, err := s.targetDir(ctx, p, req)
	if err != nil {
		return v, err
	}
	var pool *os.Root // only a restore into the pool looks at it
	if req.InPlace || req.Beside {
		if pool, err = os.OpenRoot(p.Path); err != nil {
			return v, err
		}
		defer pool.Close()
	}
	v = model.RestorePreview{Reasons: []string{}, RefusedEntries: []model.SkippedEntry{}, FreeBytes: s.freeBytes(dir), Reachable: true,
		KeepVersionsS: p.KeepVersionsS, InSync: p.Complete, Paused: s.d.Paused != nil && s.d.Paused()}
	if s.d.Conflicts != nil {
		v.Conflicts = s.d.Conflicts(p.ID)
	}
	f := &forecast{v: &v, pool: pool, now: openFolders{root: pool}, poolDir: p.Path, req: req, there: map[string]fs.FileMode{}, has: map[string]item{}}
	defer f.now.close()
	for _, e := range skipped {
		f.refuse(e)
	}
	for _, g := range groups {
		if g.hubVersion != "" && !l.info.Reachable {
			v.Reachable = false
		}
		items, ok := s.itemsOf(ctx, p, g)
		if !ok {
			if err := ctx.Err(); err != nil {
				return v, err
			}
			return v, contentsUnknown(l, g)
		}
		n, err := f.group(ctx, g, items)
		if err != nil {
			return v, err
		}
		if n == 0 && !(len(g.paths) == 1 && g.paths[0] == "") { // an empty pool is a state, too
			return v, model.Errorf(model.KindNotFound, "%s is not in %s", strings.Join(g.paths, ", "), g.version())
		}
	}
	v.Fits = fits(f.needs, v.FreeBytes)
	switch {
	case req.Beside:
		v.Name, err = f.besideName(groups[0].top(), s.stateTime(ctx, p, req.Version, when))
		if v.Name == "" { // no copy, so no folders either
			v.Dirs = 0
		}
	case req.InPlace:
		err = s.previewInPlace(ctx, p, l, groups, f)
	}
	return v, err
}

// forecast notes what a restore would do.
type forecast struct {
	v       *model.RestorePreview
	pool    *os.Root
	now     openFolders // looks into pool
	poolDir string
	req     model.RestoreRequest
	// there is what the restore will have written so far.
	there map[string]fs.FileMode
	// has are the files and links of the version, also those that are refused.
	has map[string]item
	// needs is what bytesToWrite says: with files that are refused.
	needs int64
	dirs  int   // folders of the version that will be there
	top   *item // for a copy beside: what is copied, unless refused
}

func (f *forecast) refuse(e model.SkippedEntry) {
	f.v.Refused++
	if len(f.v.Reasons) < maxReasons {
		f.v.Reasons = append(f.v.Reasons, e.Line())
		f.v.RefusedEntries = append(f.v.RefusedEntries, e)
	}
}

// group goes through the items of a group, and returns how many there are.
func (f *forecast) group(ctx context.Context, g group, items iter.Seq[item]) (n int, err error) {
	opt := ExtractOptions{InPlace: f.req.InPlace}
	if f.req.Beside {
		opt.copy = &copyRules{top: g.top(), pool: newExtractor(f.pool, f.poolDir, ExtractOptions{})}
	}
	r := newRules(opt, f.look, func(rel string) error {
		f.there[rel] = fs.ModeDir
		f.created(g, rel)
		return nil
	})
	for it := range items {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		n++
		f.entry(g, r, it)
	}
	return n, nil
}

// created counts a folder that the restore would make. Of a copy beside only
// the folders of the copy count, not those on the way to it.
func (f *forecast) created(g group, rel string) {
	if !f.req.Beside || rel == g.top() || strings.HasPrefix(rel, g.top()+"/") {
		f.v.Dirs++
	}
}

// look is rules.look for the target as the restore will have left it.
func (f *forecast) look(rel string) (fs.FileMode, error) {
	if mode, ok := f.there[rel]; ok {
		return mode, nil
	}
	if !f.req.InPlace { // a new folder
		return 0, fs.ErrNotExist
	}
	fi, _, err := f.now.lstat(rel)
	if err != nil {
		return 0, err
	}
	return fi.Mode(), nil
}

// entry is extractor.entry without writing.
func (f *forecast) entry(g group, r *rules, it item) {
	name := it.path
	if it.kind == model.KindDir {
		name += "/" // as in the stream
	} else {
		f.has[it.path] = it
	}
	// Looked up once, for everything below.
	var fi fs.FileInfo
	same, err := false, fs.ErrNotExist // if the target is a new folder
	if f.req.InPlace {
		fi, same, err = f.now.has(it)
	}
	if it.kind == model.KindFile && !same {
		f.needs += it.size
	}
	rel, why := r.admit(name, it.kind)
	if rel == "" && why == fine {
		return
	}
	if why == fine {
		if why = r.follow(rel, it.kind, it.target); why != fine && same {
			f.v.Unchanged++
			return
		}
	}
	if why == fine {
		var err error
		if why, err = r.parents(path.Dir(rel)); err != nil {
			why = because(err)
		}
	}
	if why != fine {
		f.refuse(refusal(name, why))
		return
	}
	if f.req.Beside && rel == r.opt.copy.top {
		f.top = &it
	}
	if same {
		r.wrote(it)
		f.v.Unchanged++
		return
	}
	var mode fs.FileMode
	if written, ok := f.there[rel]; ok {
		mode, err = written, nil
	} else if err == nil {
		mode = fi.Mode()
	}
	missing := errors.Is(err, fs.ErrNotExist)
	if !missing {
		if err != nil {
			why = because(err)
		} else {
			why = blocked(it.kind, mode)
		}
		if why != fine {
			f.refuse(refusal(name, why))
			return
		}
	}
	switch it.kind {
	case model.KindDir:
		f.there[rel] = fs.ModeDir
		f.dirs++
		if missing {
			f.created(g, rel)
		}
		return
	case model.KindLink:
		f.there[rel] = fs.ModeSymlink
	default:
		f.there[rel] = 0
		f.v.Bytes += it.size
	}
	r.wrote(it)
	if missing {
		f.v.Back++
	} else {
		f.v.Changed++
	}
}

// besideName is the name that restoreBeside gives the copy of rel, or its error
// if there can be none.
func (f *forecast) besideName(rel string, state time.Time) (string, error) {
	beside, _, err := openFolder(f.pool, path.Dir(rel), false)
	if err != nil {
		return "", err
	}
	defer beside.Close()
	versions, _, err := openFolder(f.pool, ".stversions", false)
	if err != nil {
		return "", err
	}
	defer versions.Close()
	if !sameDevice(beside, versions) {
		return "", otherFileSystem(rel)
	}
	if f.v.Back == 0 && (f.dirs == 0 || f.v.Refused > 0) {
		return "", nil // there would be no copy
	}
	at, dir := state, true
	if f.top != nil && f.top.kind != model.KindDir {
		at, dir = f.top.mtime, false
	}
	for n := 1; n <= maxBeside; n++ {
		name := BesideName(path.Base(rel), at, dir, n)
		if _, err := f.pool.Lstat(path.Join(path.Dir(rel), name)); isMissing(err) {
			return name, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", allNamesTaken(rel)
}

// previewInPlace adds what is only told of a restore in place.
func (s *Service) previewInPlace(ctx context.Context, p model.BackupPool, l listing, groups []group, f *forecast) error {
	c, err := s.content(ctx, p)
	if err != nil {
		return err
	}
	n := s.newNow(p, c, l)
	newer := map[string]bool{}
	for _, g := range groups {
		paths := slices.Clone(g.paths)
		for _, e := range g.local {
			paths = append(paths, e.name)
		}
		st, known := findState(l.cat, g.version())
		for _, rel := range paths {
			stay, err := n.staying(ctx, rel, f.has)
			if err != nil {
				return err
			}
			f.v.Stay += stay
			if !known {
				continue
			}
			for _, kept := range n.old.kept {
				for _, k := range keptBelow(kept, rel) {
					if k.Name == "" && f.newer(k, st.Time) { // not that of a conflict copy
						newer[k.Path] = true
					}
				}
			}
		}
	}
	f.v.NewerKept = len(newer)
	return nil
}

// newer reports whether a kept version is newer than the one from the state of
// that time. A file that the state does not have came later, if the version was
// stored after it.
func (f *forecast) newer(k model.KeptVersion, state time.Time) bool {
	if it, ok := f.has[k.Path]; ok {
		return k.Mtime.After(it.mtime) && !SameTime(k.Mtime, it.mtime)
	}
	return k.Stored.After(state)
}

// staying counts the files and links at rel and below it that are here though
// has does not name them, without those that are ignored. As everywhere in the
// explorer, what Syncthing has not looked at yet may be missing.
func (n *nowView) staying(ctx context.Context, rel string, has map[string]item) (int, error) {
	top := &node{path: rel, kind: model.KindDir}
	if rel != "" {
		if hidden, err := n.hidden(ctx, parentOf(rel)); hidden && len(n.c.exceptions) == 0 || err != nil {
			return 0, err
		}
		if top.kind, _ = n.look(rel); top.kind == "" {
			return 0, nil
		}
	}
	if top.kind == model.KindDir { // not a link to one
		var err error
		if top.children, err = diskNodes(ctx, n.p.Path, rel); err != nil {
			return 0, err
		}
	}
	level := []*node{top}
	if rel == "" {
		level = top.children
	}
	count := 0
	for len(level) > 0 { // all of a depth at once: that asks Syncthing in parallel
		var rows []row
		at := map[string]*node{}
		for _, nd := range level {
			if _, ok := has[nd.path]; ok && nd.kind != model.KindDir {
				continue
			}
			r := newRow(nd.path, "", nd.kind)
			r.node = n.c.nodes[nd.path]
			rows, at[nd.path] = append(rows, r), nd
		}
		rows, err := n.decide(ctx, rows)
		if err != nil {
			return 0, err
		}
		level = nil
		for _, r := range rows {
			if nd := at[r.Path]; nd.kind == model.KindDir {
				level = append(level, nd.children...)
			} else if r.Status == model.StatusHere {
				count++
			}
		}
	}
	return count, nil
}

// freeBytes is what is free where dir is or will be, -1 if that is not known.
func (s *Service) freeBytes(dir string) int64 {
	if s.d.FreeSpace == nil {
		return -1
	}
	if made := missingFolders(dir); len(made) > 0 {
		dir = filepath.Dir(made[len(made)-1])
	}
	free, err := s.d.FreeSpace(dir)
	if err != nil {
		s.d.Log.Debug("the free space for a restore is not known", "dir", dir, "err", err)
		return -1
	}
	return free
}
