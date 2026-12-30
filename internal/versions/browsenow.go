package versions

import (
	"context"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// nowView answers for the present. The tree says what belongs to the pool, the
// disk what is here, and the lists what was there before. The tree is some
// seconds old, so the disk is looked at anew for each answer: something just
// restored is there though the tree does not have it.
type nowView struct {
	s       *Service
	p       model.BackupPool
	c       *content
	old     *past
	newest  int // Seq of the newest state that is known; 0: none
	folders map[string]presence
	hides   map[string]bool // for hidden
	below   map[string]bool // for sharedBelow
	deleted bool            // deleted files are asked for, too
	// copied is what the tree may lack something of (see copied).
	copied map[string]newcomer
	// around are the folders above them that the tree does not have either: a
	// copy brings back the folder of its original.
	around map[string]bool
	lacks  []*node // of the copies: what the tree lacks, without what is below
	// gain is what the lacks add to the sums of a folder.
	gain map[string]sums
	// names are the kinds of what is in the folder that is shown, "" for what
	// does not belong into a pool; nil: not read, each path is looked at.
	names    map[string]string
	namesOf  string // that folder
	mayAskOf int    // how many more questions about what is gone
}

// maxGone is how many questions about what is gone one answer may cost,
// unless ignored files are possible (see decide).
const maxGone = 1000

func (s *Service) newNow(p model.BackupPool, c *content, l listing) *nowView {
	n := &nowView{s: s, p: p, c: c, old: newPast(l), folders: map[string]presence{"": isThere}, copied: s.copied.waiting(p.ID, c, s.d.WatcherDelay), around: map[string]bool{}, gain: map[string]sums{}, hides: map[string]bool{"": false}, below: map[string]bool{}, mayAskOf: maxGone}
	n.old.addLocal(c.kept, l.info)
	if l.cat != nil {
		for _, st := range l.cat.States {
			if !st.Unknown {
				n.newest = st.Seq
			}
		}
	}
	return n
}

func (s *Service) browseNow(ctx context.Context, p model.BackupPool, c *content, l listing, dir string, pick picker, req model.BrowseRequest) (model.BrowseView, error) {
	n := s.newNow(p, c, l)
	n.deleted = req.Deleted
	var v model.BrowseView
	if top := c.nodes[dir]; top != nil {
		v.Files, v.Bytes = top.files, top.bytes
	}
	if err := n.readCopies(ctx, dir); err != nil {
		return model.BrowseView{}, err
	}
	rows, err := n.candidates(ctx, pick)
	if err != nil {
		return model.BrowseView{}, err
	}
	if pick.deep {
		v.Files += n.gain[dir].files
		v.Bytes += n.gain[dir].bytes
		rows, v.More, err = n.hits(ctx, rows, req.Deleted)
		v.Total = len(rows)
	} else if rows, err = n.shown(ctx, dir, rows); err == nil {
		if err = n.correct(ctx, &v, rows); err == nil {
			if !req.Deleted {
				rows = slices.DeleteFunc(rows, func(r row) bool { return r.Status == model.StatusDeleted })
			}
			sortRows(rows)
			v.Total = len(rows)
			rows, v.More = cut(rows, req.Offset, folderPage)
		}
	}
	if err != nil {
		return model.BrowseView{}, err
	}
	for i := range rows {
		if err := n.finish(ctx, &rows[i]); err != nil {
			return model.BrowseView{}, err
		}
	}
	v.Entries = entries(rows)
	return v, nil
}

// candidates are all rows there could be: what the tree has, and whatever else
// was there once.
func (n *nowView) candidates(ctx context.Context, pick picker) ([]row, error) {
	var rows []row
	add := func(nd *node) {
		if key, ok := pick.key(nd.path); ok {
			r := newRow(nd.path, key, nd.kind)
			r.node = nd
			rows = append(rows, r)
		}
	}
	if pick.deep {
		for p, nd := range n.c.nodes {
			if p != "" {
				add(nd)
			}
		}
	} else if top := n.c.nodes[pick.dir]; top != nil {
		for _, nd := range top.children {
			add(nd)
		}
	}
	seen := map[string]bool{}
	lost := func(rel string, t trace) {
		if key, ok := pick.key(rel); ok {
			r := newRow(rel, key, t.kind)
			r.trace = t
			rows = append(rows, r)
		}
	}
	if n.old.cat != nil {
		for rel, vs := range byPath(n.old.cat.Below(pick.dir)) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if n.c.nodes[rel] != nil || !pick.deep && strings.Contains(rel[len(pick.dir):][min(1, len(pick.dir)):], "/") {
				continue
			}
			seen[rel] = true
			if t, ok := n.old.trace(rel, vs); ok {
				lost(rel, t)
			}
		}
	}
	// Files that no state has, and the folders they were in.
	for _, kept := range n.old.kept {
		for _, k := range keptBelow(kept, pick.dir) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for rel := k.Path; rel != "." && rel != pick.dir && !seen[rel] && n.c.nodes[rel] == nil; rel = path.Dir(rel) {
				seen[rel] = true
				t, ok := n.old.trace(rel, nil)
				if !ok {
					t.kind = model.KindDir
				}
				lost(rel, t)
			}
		}
	}
	// What restores just added.
	var copied func(nd *node)
	copied = func(nd *node) {
		if key, ok := pick.key(nd.path); ok && !seen[nd.path] {
			seen[nd.path] = true
			r := newRow(nd.path, key, nd.kind)
			r.copied = true
			rows = append(rows, r)
		}
		if pick.deep || nd.path == pick.dir {
			for _, ch := range nd.children {
				copied(ch)
			}
		}
	}
	for _, nd := range n.lacks {
		copied(nd)
	}
	return rows, ctx.Err()
}

// sums are the files below a folder and their bytes.
type sums struct {
	files int
	bytes int64
}

// readCopies finds what the tree lacks of what restores just added, as far as
// the rows of the folder dir and what is below it need that. Reading a big copy
// from the disk takes a moment, so those elsewhere are left alone. It forgets
// those that are gone, ignored or complete in the tree.
func (n *nowView) readCopies(ctx context.Context, dir string) error {
	now := n.s.d.Now() // what is made from here on stays remembered
	var near []string
	for _, rel := range slices.Sorted(maps.Keys(n.copied)) {
		if _, is := n.lstatKind(rel); is == isGone {
			n.forget(rel, now)
		} else if is == isThere && (isIn(rel, dir) || isIn(dir, rel)) {
			near = append(near, rel)
		}
	}
	var ask []string
	for _, rel := range near {
		if n.c.nodes[rel] == nil {
			ask = append(ask, rel)
		}
	}
	if err := n.s.ask(ctx, n.p.ID, n.c, ask); err != nil {
		return err
	}
	near = slices.DeleteFunc(near, func(rel string) bool {
		if n.c.known(rel) == ignoredRecord {
			n.forget(rel, now)
			return true
		}
		return n.c.fromDisk && n.c.nodes[rel] != nil && n.copied[rel].before(n.c.at) // it was read as a whole
	})
	// All are read before any is used: reading one can renew what was read of
	// another one around it.
	for _, rel := range near {
		top, err := n.copyNow(ctx, rel, dir)
		if err != nil {
			return err
		}
		// While the restore still ran, not all of it was there to be read.
		if a := n.copied[rel]; top != nil && top.kind == model.KindDir && a.inPlace && !a.running && !n.c.readSince(top.path, a.at) {
			if _, err := n.c.readFolder(ctx, n.p.Path, top.path, n.s.d.Now()); err != nil {
				return err
			}
		}
	}
	lacking := map[string]bool{}
	for _, rel := range near {
		top, err := n.copyNow(ctx, rel, dir)
		if err != nil {
			return err
		}
		for up := parentOf(rel); up != "" && n.c.nodes[up] == nil; up = parentOf(up) {
			n.around[up] = true
		}
		if top != nil && n.addLacks(top, lacking) && top.path == rel && !n.c.fromDisk {
			n.forget(rel, n.c.at)
		}
	}
	return nil
}

func (n *nowView) forget(rel string, at time.Time) {
	n.s.copied.forget(n.p.ID, rel, at)
	delete(n.copied, rel)
}

// copyNow is the copy rel as it is on the disk, or only the folder dir if that
// is in it; nil if there is no such folder.
func (n *nowView) copyNow(ctx context.Context, rel, dir string) (*node, error) {
	if isIn(dir, rel) {
		rel = dir
	}
	fi, is := n.lstat(rel)
	if is != isThere {
		return nil, nil
	}
	if fi.IsDir() {
		return n.c.onDisk(ctx, n.p.Path, rel, n.s.d.Now())
	}
	if up := parentOf(rel); up != "" && n.c.nodes[up] == nil {
		// It has to be among what was read of the folder it is in.
		if n.c.read(rel) == nil {
			if _, err := n.c.readFolder(ctx, n.p.Path, up, n.s.d.Now()); err != nil {
				return nil, err
			}
		}
	}
	return &node{path: rel, kind: kindOf(fi.Mode()), size: fi.Size()}, nil
}

// addLacks adds to lacks and gain what the tree does not have of nd, unless it
// is lacking already, and reports whether it has all.
func (n *nowView) addLacks(nd *node, lacking map[string]bool) bool {
	if n.c.nodes[nd.path] != nil {
		all := true
		for _, ch := range nd.children {
			all = n.addLacks(ch, lacking) && all
		}
		return all
	}
	for up := nd.path; up != ""; up = parentOf(up) {
		if lacking[up] {
			return false
		}
	}
	lacking[nd.path] = true
	if now := n.c.read(nd.path); now != nil {
		nd = now
	}
	n.lacks = append(n.lacks, nd)
	add := sums{nd.files, nd.bytes}
	if nd.kind == model.KindDir {
		n.gain[nd.path] = add
	} else if nd.kind == model.KindFile {
		add = sums{1, nd.size}
	}
	for up := nd.path; up != ""; {
		up = parentOf(up)
		g := n.gain[up]
		n.gain[up] = sums{g.files + add.files, g.bytes + add.bytes}
	}
	return false
}

// isIn reports whether rel is the folder dir or in it.
func isIn(rel, dir string) bool {
	return dir == "" || rel == dir || strings.HasPrefix(rel, dir+"/")
}

// isCopied reports whether a restore just added rel, or a folder it is in.
func (n *nowView) isCopied(rel string) bool {
	for ; len(n.copied) > 0; rel = parentOf(rel) {
		if _, ok := n.copied[rel]; ok || rel == "" {
			return ok
		}
	}
	return false
}

// correct brings the sums of the tree up to date with the rows of the folder.
func (n *nowView) correct(ctx context.Context, v *model.BrowseView, rows []row) error {
	for i := range rows {
		r := &rows[i]
		switch {
		case r.node != nil && r.Status == model.StatusDeleted:
			v.Files -= r.node.files
			v.Bytes -= r.node.bytes
			if r.node.kind == model.KindFile {
				v.Files--
				v.Bytes -= r.node.size
			}
		case r.node != nil && r.Status == model.StatusHere:
			v.Files += n.gain[r.Path].files
			v.Bytes += n.gain[r.Path].bytes
		case r.node == nil && r.Status == model.StatusHere:
			if err := n.stat(ctx, r); err != nil {
				return err
			}
			if r.disk != nil {
				v.Files += r.disk.files
				v.Bytes += r.disk.bytes
			} else if r.Kind == model.KindFile {
				v.Files++
				v.Bytes += r.Size
			}
		}
	}
	return nil
}

// hits are the first rows that are shown, and whether there are more.
func (n *nowView) hits(ctx context.Context, rows []row, deleted bool) ([]row, bool, error) {
	sortRows(rows)
	var out []row
	for len(rows) > 0 && len(out) <= searchHits {
		some, _ := cut(rows, 0, searchHits+1)
		rows = rows[len(some):]
		visible := some[:0]
		for _, r := range some {
			hidden, err := n.hidden(ctx, parentOf(r.Path))
			if err != nil {
				return nil, false, err
			}
			if !hidden || len(n.c.exceptions) > 0 { // then decide judges each row
				visible = append(visible, r)
			}
		}
		visible, err := n.decide(ctx, visible)
		if err != nil {
			return nil, false, err
		}
		for _, r := range visible {
			if deleted || r.Status != model.StatusDeleted {
				out = append(out, r)
			}
		}
	}
	out, more := cut(out, 0, searchHits)
	sortRows(out) // a file can be a folder by now, and the reverse
	return out, more, nil
}

// shown are the rows of the folder dir that are shown, in any order.
func (n *nowView) shown(ctx context.Context, dir string, rows []row) ([]row, error) {
	hidden, err := n.hidden(ctx, dir)
	if hidden && len(n.c.exceptions) == 0 || err != nil {
		return nil, err
	}
	n.readNames(dir)
	return n.decide(ctx, rows)
}

// readNames reads the folder dir of the pool at once, for look.
func (n *nowView) readNames(dir string) {
	if n.folder(dir) != isThere {
		return
	}
	root, err := os.OpenRoot(n.p.Path)
	if err != nil {
		return
	}
	defer root.Close()
	es, err := readFolder(root, rootPath(dir))
	if err != nil {
		return
	}
	n.names, n.namesOf = make(map[string]string, len(es)), dir
	for _, e := range es {
		n.names[e.Name()] = kindOf(e.Type())
	}
}

// look says what is on the disk now.
func (n *nowView) look(rel string) (kind string, is presence) {
	if n.names != nil && parentOf(rel) == n.namesOf {
		if kind = n.names[path.Base(rel)]; kind == "" {
			return "", isGone
		}
		return kind, isThere
	}
	return n.lstatKind(rel)
}

func (n *nowView) lstatKind(rel string) (kind string, is presence) {
	fi, is := n.lstat(rel)
	if is == isThere {
		kind = kindOf(fi.Mode())
	}
	return kind, is
}

// hidden reports whether a folder, or one above it, is not shown because it is
// ignored. What is below it is then not shown either, unless the ignore list has
// exceptions: a folder below an ignored one can be shared.
func (n *nowView) hidden(ctx context.Context, dir string) (bool, error) {
	if h, ok := n.hides[dir]; ok {
		return h, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	h, err := n.hidden(ctx, parentOf(dir))
	if err != nil {
		return false, err
	}
	if !h || len(n.c.exceptions) > 0 {
		r := row{node: n.c.nodes[dir]}
		r.Path = dir
		if r.node == nil && n.old.cat != nil {
			r.trace, _ = n.old.trace(dir, n.old.cat.Of(dir))
		}
		rows, err := n.decide(ctx, []row{r})
		if err != nil {
			return false, err
		}
		h = len(rows) == 0 || rows[0].ignored
	}
	n.hides[dir] = h
	return h, nil
}

// decide gives the rows their status, and the kind of what is on the disk, and
// leaves out what is ignored.
//
// Syncthing is asked about single files only where its answer matters. If the
// tree may have files that are ignored here, that is every row: neither the
// tree nor the disk tells them from the others, and no request gives them all
// at once. Otherwise it is what is here and not in the tree, and what is gone
// though the tree or the newest backup has it (see gone).
//
// If nothing can be ignored, more than maxGone questions about what is gone (a
// big folder was just deleted, for example) are not asked, and the state of the
// pool decides. Otherwise all are: what is ignored must not show.
func (n *nowView) decide(ctx context.Context, rows []row) ([]row, error) {
	there := make([]presence, len(rows))
	var ask, askGone []string
	folders := map[string]bool{} // those that are gone themselves
	// under: the row lies below an ignored folder (only with exceptions).
	under := make([]bool, len(rows))
	for i := range rows {
		r := &rows[i]
		var kind string
		if kind, there[i] = n.look(r.Path); kind != "" {
			r.Kind = kind
		}
		if len(n.c.exceptions) > 0 {
			var err error
			if under[i], err = n.hidden(ctx, parentOf(r.Path)); err != nil {
				return nil, err
			}
		}
		if under[i] {
			if at, _ := n.c.exceptions.match(r.Path); at { // nothing else is shared there
				ask = append(ask, r.Path)
			}
			continue
		}
		switch {
		case there[i] != isGone:
			// Of what a restore just added only the top was asked about, if nothing
			// can be ignored: it can be a big folder.
			if r.node == nil && !n.isCopied(r.Path) || n.c.mayHaveIgnored {
				ask = append(ask, r.Path)
			}
		case r.node != nil || n.inNewest(r.trace):
			dir := parentOf(r.Path)
			gone := n.folder(dir) == isGone
			// Its record is of use only as goneStatus says.
			if gone && n.placeOf(r.Path) == inTree && !folders[dir] {
				folders[dir] = true
				if n.mayAskOf > 0 {
					n.mayAskOf--
					ask = append(ask, dir)
				}
			}
			if !gone || r.node == nil || n.c.mayHaveIgnored {
				askGone = append(askGone, r.Path)
			}
		}
	}
	if len(askGone) <= n.mayAskOf || n.c.mayHaveIgnored {
		ask = append(ask, askGone...)
	}
	n.mayAskOf = max(0, n.mayAskOf-len(askGone))
	if err := n.s.ask(ctx, n.p.ID, n.c, ask); err != nil {
		return nil, err
	}
	out := rows[:0]
	for i, r := range rows {
		if r.copied && there[i] == isGone {
			continue // deleted from a copy since that was read
		}
		known := n.c.known(r.Path)
		if known == ignoredRecord || under[i] ||
			// It is ignored, or Syncthing has not looked at it yet. Only what was in
			// the pool before (and so has a record) is known not to be ignored. What
			// a restore just added is shown until Syncthing had the time to take it.
			there[i] != isGone && r.node == nil && !known.inPool() && !n.c.fromDisk && !n.isCopied(r.Path) && !n.around[r.Path] {
			if keep, err := n.except(ctx, &r, under[i]); err != nil {
				return nil, err
			} else if !keep {
				continue
			}
		}
		switch {
		case there[i] == isGone:
			r.Status = n.gone(r)
			if r.node != nil && r.Status == model.StatusDeleted {
				r.trace = n.traceOf(r.node)
			}
		default:
			r.Status = model.StatusHere
		}
		out = append(out, r)
	}
	return out, nil
}

// gone is the status of a row that is not on the disk.
func (n *nowView) gone(r row) string {
	at := n.placeOf(r.Path)
	if at != inTree && !n.inNewest(r.trace) {
		// Neither the tree nor the newest backup has it. Without a tree this may
		// be wrong for what others made after that backup: nobody was asked. A row
		// from a walk of the disk that vanished seconds ago also ends here.
		return model.StatusDeleted
	}
	folder := noAnswer
	if dir := parentOf(r.Path); at == inTree && n.folder(dir) == isGone {
		folder = n.c.known(dir)
	}
	return goneStatus(at, n.c.known(r.Path), folder, n.p.Complete)
}

// place says where a path is according to Syncthing's tree.
type place int

const (
	inTree    place = iota // it exists on some device
	notInTree              // it does not
	noTree                 // Syncthing gave no tree
)

func (n *nowView) placeOf(rel string) place {
	switch {
	case n.c.fromDisk:
		return noTree
	case n.c.nodes[rel] != nil:
		return inTree
	}
	return notInTree
}

// goneStatus tells what was deleted from what this device has not received yet,
// for something that is not on the disk but in the tree or the newest backup.
// Syncthing's record of it decides. Without an answer it is, for something in
// the tree, that of its folder: noAnswer unless the folder is gone too. If
// neither tells, it is deleted only if the pool is in sync.
func goneStatus(at place, own, folder record, inSync bool) string {
	unlessInSync := model.StatusMissing
	if inSync {
		unlessInSync = model.StatusDeleted
	}
	switch own {
	case hasHere: // Syncthing has not looked yet
		return model.StatusDeleted
	case deletedHere:
		if at == inTree {
			return unlessInSync // the tree is old, or another device made it anew
		}
		return model.StatusDeleted
	case onlyOthers, neverHeard:
		if at == inTree {
			return model.StatusMissing
		}
		if at == notInTree && own == onlyOthers {
			return model.StatusDeleted // by the others
		}
		return unlessInSync
	}
	// Outside the tree it does not show if the folder was made anew, with
	// something in it that is not here yet.
	if folder != noAnswer && at == inTree {
		return goneStatus(at, folder, noAnswer, inSync)
	}
	return unlessInSync
}

// traceOf is the trace of something in the tree that was deleted just now: its
// last content is known. Unless the newest backup has it, it came after that
// one, and older states and versions are about an earlier life.
func (n *nowView) traceOf(nd *node) trace {
	t := trace{kind: nd.kind, mtime: nd.mtime, size: nd.size}
	if n.old.cat != nil {
		if old, _ := n.old.trace(nd.path, n.old.cat.Of(nd.path)); n.inNewest(old) {
			t.last = old.last
		}
	}
	return t
}

func (n *nowView) inNewest(t trace) bool { return n.newest != 0 && t.last.Seq == n.newest }

// finish fills in a row that is shown.
func (n *nowView) finish(ctx context.Context, r *row) error {
	switch r.Status {
	case model.StatusDeleted:
		n.old.describe(r)
	case model.StatusMissing:
		if r.node != nil {
			r.Mtime, r.Size, r.Files = r.node.mtime, r.node.size, r.node.files
			break
		}
		r.Mtime, r.Size = r.trace.mtime, r.trace.size
		if r.Kind == model.KindDir {
			r.Files = n.old.filesIn(r.Path, r.trace)
		}
	default:
		return n.stat(ctx, r)
	}
	return nil
}

// stat fills in a row that is here, from the disk.
func (n *nowView) stat(ctx context.Context, r *row) error {
	r.Mtime, r.Size = r.trace.mtime, r.trace.size
	if r.node != nil {
		r.Mtime, r.Size = r.node.mtime, r.node.size
	}
	if fi, _ := n.lstat(r.Path); fi != nil && kindOf(fi.Mode()) == r.Kind {
		r.Mtime, r.Size = sendable(fi.ModTime()), fi.Size()
	}
	if r.Kind != model.KindDir {
		return nil
	}
	r.Size = 0
	if r.node != nil && r.node.kind == model.KindDir {
		r.Files = r.node.files + n.gain[r.Path].files
		return nil
	}
	if r.disk == nil {
		var err error
		if r.disk, err = n.c.onDisk(ctx, n.p.Path, r.Path, n.s.d.Now()); err != nil {
			return err
		}
	}
	r.Files = r.disk.files
	return nil
}

// lstat looks at a file, folder or link of the pool, through no link. Without
// an error fi is set if it is there.
func (n *nowView) lstat(rel string) (fi fs.FileInfo, is presence) {
	if is := n.folder(parentOf(rel)); is != isThere {
		return nil, is
	}
	fi, err := os.Lstat(filepath.Join(n.p.Path, filepath.FromSlash(rel)))
	switch {
	case err == nil && kindOf(fi.Mode()) != "":
		return fi, isThere
	case err == nil || isMissing(err):
		return nil, isGone
	}
	return nil, unchecked
}

// folder reports whether dir is a real folder of the pool.
func (n *nowView) folder(dir string) presence {
	is, ok := n.folders[dir]
	if !ok {
		var fi fs.FileInfo
		if fi, is = n.lstat(dir); is == isThere && !fi.IsDir() {
			is = isGone
		}
		n.folders[dir] = is
	}
	return is
}

// parentOf is the folder a path is in, "" for the pool.
func parentOf(rel string) string {
	i := strings.LastIndex(rel, "/")
	return rel[:max(i, 0)]
}
