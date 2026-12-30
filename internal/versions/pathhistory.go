package versions

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// PathHistory lists the versions of a file, or the states in which a folder
// changed.
func (s *Service) PathHistory(ctx context.Context, req model.PathHistoryRequest) (model.PathHistoryView, error) {
	p, rel, err := s.place(ctx, req.Pool, req.Path, req.Offset)
	if err != nil {
		return model.PathHistoryView{}, err
	}
	if err := folderThere(p); err != nil {
		return model.PathHistoryView{}, err
	}
	l, err := s.lists(ctx, p, false)
	if err != nil {
		return model.PathHistoryView{}, err
	}
	c, err := s.content(ctx, p)
	if err != nil {
		return model.PathHistoryView{}, err
	}
	rel = known(p, l, c, rel)
	cur, kept, isDir, err := Local(p.Path, rel, model.SourceLocal)
	if err != nil {
		return model.PathHistoryView{}, err
	}
	v := model.PathHistoryView{Path: rel, Kind: model.KindDir, There: isDir || cur != nil, Entries: []model.PathHistoryEntry{}}
	old := newPast(l)
	old.addLocal(c.kept, l.info)
	old.kept = append(old.kept, nowKept(rel, kept)) // c is some seconds old
	var vs []catalogue.Version
	if l.cat != nil {
		vs = l.cat.Of(rel)
	}
	gone := old.lastKind(rel, vs, c.nodes[rel])
	if !isDir && (cur != nil || gone != model.KindDir) {
		all, err := fileHistory(ctx, p.Path, rel, cur, kept, l, old, vs)
		if err != nil {
			return model.PathHistoryView{}, err
		}
		switch {
		case (cur != nil || gone == "") && len(all) > 0:
			v.Kind = all[0].Kind // the current one is the first
		case gone != "":
			v.Kind = gone
		default:
			v.Kind = model.KindMissing
		}
		slices.SortStableFunc(all, func(a, b fileEntry) int {
			return cmp.Or(b.Time.Compare(a.Time), sourceRank[a.Source]-sourceRank[b.Source])
		})
		page, more := cut(all, req.Offset, historyPage)
		for _, e := range page {
			v.Entries = append(v.Entries, e.PathHistoryEntry)
		}
		v.More = more
		return v, nil
	}
	if l.cat != nil {
		states, err := folderHistory(ctx, l.cat, rel, vs, l.info.Reachable)
		if err != nil {
			return model.PathHistoryView{}, err
		}
		page, more := cut(states, req.Offset, historyPage)
		v.Entries, v.More = append(v.Entries, page...), more
	}
	return v, nil
}

// lastKind says what a path was that is not there, as browse does: what
// Syncthing's tree still has (nd), else the last that is known, else a folder if
// versions are kept of something in it; "" if nothing is known.
func (p *past) lastKind(rel string, vs []catalogue.Version, nd *node) string {
	if nd != nil {
		return nd.kind
	}
	if t, ok := p.trace(rel, vs); ok {
		return t.kind
	}
	for _, kept := range p.kept {
		if len(keptBelow(kept, rel)) > 0 {
			return model.KindDir
		}
	}
	return ""
}

// nowKept gives the versions that Local found of rel the form Kept has.
func nowKept(rel string, files []model.FileVersion) []model.KeptVersion {
	var out []model.KeptVersion
	for _, f := range files {
		out = append(out, model.KeptVersion{ID: f.ID, Path: rel, Name: f.Name, Stored: f.Replaced, Mtime: f.Mtime, Size: f.Size})
	}
	sortKept(out)
	return out
}

// fileEntry is an entry with what tells whether another one is the same.
type fileEntry struct {
	model.PathHistoryEntry
	target string // of a link
}

// distinct finds out whether an entry is the same version as an earlier one: a
// link with the same target, or a file with the same size and time. SameTime is
// not transitive, so times cannot be keys; instead they lie in groups of one
// second and one microsecond, and only the groups next to a time are looked at.
type distinct struct {
	links   map[entryKey]bool
	seconds map[entryKey]secondGroup
	micros  map[entryKey][]time.Time // at most two in each: the others are the same
}

type entryKey struct {
	name, target string
	size, at     int64 // at: second or microsecond
}

// secondGroup says of the entries in one second whether there are any, and one
// with whole seconds, which is the same as all others.
type secondGroup struct{ any, whole bool }

func newDistinct() *distinct {
	return &distinct{links: map[entryKey]bool{}, seconds: map[entryKey]secondGroup{}, micros: map[entryKey][]time.Time{}}
}

// add reports whether no earlier entry is the same as e; only then e counts for
// later ones. A file without a time is the same as none.
func (d *distinct) add(e fileEntry) bool {
	if e.Kind == model.KindLink {
		k := entryKey{name: e.Name, target: e.target}
		known := d.links[k]
		d.links[k] = true
		return !known
	}
	if e.Time.IsZero() { // it could not be sent: see sendable
		return true
	}
	second := entryKey{name: e.Name, size: e.Size, at: e.Time.Unix()}
	g, whole := d.seconds[second], e.Time.Nanosecond() == 0
	if g.whole || whole && g.any {
		return false
	}
	micro := entryKey{name: e.Name, size: e.Size, at: e.Time.UnixMicro()}
	for _, at := range []int64{micro.at - 1, micro.at, micro.at + 1} {
		k := micro
		k.at = at
		for _, t := range d.micros[k] {
			if SameTime(e.Time, t) {
				return false
			}
		}
	}
	d.seconds[second] = secondGroup{any: true, whole: whole}
	d.micros[micro] = append(d.micros[micro], e.Time)
	return true
}

// fileHistory lists the versions of a file or link from all places, the
// nearest place first. The same version is there once, for the nearest.
func fileHistory(ctx context.Context, poolDir, rel string, cur *model.FileVersion, kept []model.FileVersion, l listing, old *past, vs []catalogue.Version) ([]fileEntry, error) {
	var out []fileEntry
	seen := newDistinct()
	add := func(e fileEntry) {
		if seen.add(e) {
			out = append(out, e)
		}
	}
	entry := func(id, source string, at time.Time, size int64, name string) fileEntry {
		return fileEntry{PathHistoryEntry: model.PathHistoryEntry{ID: id, Source: source, Kind: model.KindFile, Time: sendable(at), Size: size, Name: name,
			Current: source == model.SourceCurrent, Reachable: source == model.SourceCurrent || source == model.SourceLocal || l.info.Reachable}}
	}
	if cur != nil {
		e := entry(cur.ID, cur.Source, cur.Mtime, cur.Size, "")
		if target, err := os.Readlink(filepath.Join(poolDir, filepath.FromSlash(rel))); err == nil {
			e.Kind, e.target = model.KindLink, target
		}
		add(e)
	}
	for _, k := range kept {
		add(entry(k.ID, k.Source, k.Mtime, k.Size, k.Name))
	}
	for _, k := range l.hub {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if k.Path == rel {
			add(entry(k.ID, model.SourceHub, k.Mtime, k.Size, k.Name))
		} else if k.Name == rel { // rel is the conflict copy itself
			add(entry(k.ID, model.SourceHub, k.Mtime, k.Size, ""))
		}
	}
	for _, v := range vs { // the one seen last comes first
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if v.Type != "d" {
			last := old.states[v.In[len(v.In)-1][1]]
			e := entry(stateID(last), model.SourceBackup, v.Mtime, v.Size, "")
			e.Kind, e.target = versionKind(v), ""
			if e.Kind == model.KindLink {
				e.target = v.Target
			}
			add(e)
		}
	}
	return out, nil
}

// folderHistory lists the states that have the folder rel (vs are its versions)
// and differ in something below it from the known state before, the newest first.
func folderHistory(ctx context.Context, c *catalogue.Catalogue, rel string, vs []catalogue.Version, reachable bool) ([]model.PathHistoryEntry, error) {
	var known []catalogue.State // oldest to newest
	pos := map[int]int{}        // Seq -> position in known
	for _, st := range c.States {
		if !st.Unknown {
			pos[st.Seq] = len(known)
			known = append(known, st)
		}
	}
	if len(known) == 0 {
		return nil, nil
	}
	// What begins at a state, less what ended before it.
	type change struct {
		any   bool
		is    int // the folder itself
		files int
		bytes int64
	}
	changes := make([]change, len(known)+1)
	at := func(v catalogue.Version, is, files int, bytes int64) {
		for _, r := range v.In {
			b, e := &changes[pos[r[0]]], &changes[pos[r[1]]+1]
			b.any, e.any = true, true
			b.is, b.files, b.bytes = b.is+is, b.files+files, b.bytes+bytes
			e.is, e.files, e.bytes = e.is-is, e.files-files, e.bytes-bytes
		}
	}
	if rel == "" {
		changes[0].any, changes[0].is = true, 1
	}
	for _, v := range vs {
		if v.Type == "d" {
			at(v, 1, 0, 0)
		}
	}
	for v := range c.Below(rel) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if v.Type == "-" {
			at(v, 0, 1, v.Size)
		} else {
			at(v, 0, 0, 0)
		}
	}
	var out []model.PathHistoryEntry
	var sum change
	for i, st := range known {
		ch := changes[i]
		sum.is, sum.files, sum.bytes = sum.is+ch.is, sum.files+ch.files, sum.bytes+ch.bytes
		if ch.any && sum.is > 0 {
			out = append(out, model.PathHistoryEntry{ID: stateID(st), Source: model.SourceBackup, Kind: model.KindDir, Time: st.Time,
				Size: sum.bytes, Files: sum.files, Reachable: reachable})
		}
	}
	slices.Reverse(out)
	return out, nil
}
