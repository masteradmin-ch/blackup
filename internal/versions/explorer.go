package versions

import (
	"cmp"
	"context"
	"iter"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// The explorer shows a pool as it is now (browsenow.go) or was in a state
// (browsestate.go), and the history of a path (pathhistory.go). It answers
// from the lists this device has; only States asks the hub, and only if told to.

const (
	folderPage  = 500 // rows of a folder in one answer
	searchHits  = 200 // hits of a search, which has no second page
	historyPage = 20  // entries of a history in one answer
)

// SameTime reports whether two changed times can be of the same version. Borg
// lists times that went through a float: rounded to microseconds, and off by up
// to about 0.6 of one to either side, also into the next second. What it packs,
// and so what a restore writes, has whole seconds, cut off.
func SameTime(a, b time.Time) bool {
	if a.Sub(b).Abs() <= time.Microsecond {
		return true
	}
	return (a.Nanosecond() == 0 || b.Nanosecond() == 0) && a.Truncate(time.Second).Equal(b.Truncate(time.Second))
}

// sendable is t in UTC, or no time if an answer cannot hold it.
func sendable(t time.Time) time.Time {
	if t = t.UTC(); !inJSON(t) {
		return time.Time{}
	}
	return t
}

// States lists the states of a pool.
func (s *Service) States(ctx context.Context, req model.StatesRequest) (model.StatesView, error) {
	p, err := s.pool(ctx, req.Pool)
	if err != nil {
		return model.StatesView{}, err
	}
	l, err := s.listing(ctx, p, req.Refresh)
	if err != nil {
		return model.StatesView{}, err
	}
	v := model.StatesView{Pool: p.Name, PoolID: p.ID, States: []model.PoolState{}, List: l.info}
	if l.cat != nil {
		for _, st := range slices.Backward(l.cat.States) {
			if !st.Unknown {
				v.States = append(v.States, model.PoolState{ID: stateID(st), Time: st.Time})
			}
		}
	}
	return v, nil
}

func stateID(st catalogue.State) string { return model.SourceBackup + ":" + st.Archive }

// Browse lists a folder of a pool, or what a search finds below it.
func (s *Service) Browse(ctx context.Context, req model.BrowseRequest) (model.BrowseView, error) {
	p, dir, err := s.place(ctx, req.Pool, req.Dir, req.Offset)
	if err != nil {
		return model.BrowseView{}, err
	}
	l, err := s.lists(ctx, p, false)
	if err != nil {
		return model.BrowseView{}, err
	}
	var c *content
	if req.At == "" {
		if err := folderThere(p); err != nil {
			return model.BrowseView{}, err
		}
		if c, err = s.content(ctx, p); err != nil {
			return model.BrowseView{}, err
		}
	}
	dir = known(p, l, c, dir)
	pick := inFolder(dir)
	if req.Search != "" {
		pick = matching(dir, req.Search)
	}
	var v model.BrowseView
	if req.At == "" {
		v, err = s.browseNow(ctx, p, c, l, dir, pick, req)
	} else {
		v, err = s.browseState(ctx, p, l, dir, pick, req)
	}
	v.Dir, v.At = dir, req.At
	return v, err
}

// known is rel as the pool has it: rel, unless nothing is known of it but
// something of its other Unicode form (see unicode.go). c is nil for a state of
// the past, for which only the lists count.
func known(p model.BackupPool, l listing, c *content, rel string) string {
	is := func(rel string) bool {
		kept := [][]model.KeptVersion{l.hub}
		if c != nil {
			if _, err := poolLstat(p)(rel); err == nil || c.nodes[rel] != nil {
				return true
			}
			kept = append(kept, c.kept)
		}
		for _, k := range kept {
			if len(keptOf(k, rel)) > 0 || len(keptBelow(k, rel)) > 0 {
				return true
			}
		}
		return l.cat != nil && l.cat.Has(rel)
	}
	if !is(rel) {
		for _, f := range otherForms(rel) {
			if is(f) {
				return f
			}
		}
	}
	return rel
}

// place checks what every request about a path names.
func (s *Service) place(ctx context.Context, pool, in string, offset int) (model.BackupPool, string, error) {
	p, err := s.pool(ctx, pool)
	if err != nil {
		return p, "", err
	}
	rel, err := poolRel(p, in)
	if err != nil {
		return p, "", model.WithKind(model.KindUsage, err)
	}
	if offset < 0 {
		return p, "", model.Errorf(model.KindUsage, "the offset must not be negative")
	}
	return p, rel, nil
}

// picker decides whether a path below the folder is a row of the answer, and
// gives the key by which rows are sorted.
type picker struct {
	dir string
	// rest is the path from dir.
	pick func(rest string) (key string, ok bool)
	deep bool // rows can be at any depth
}

func inFolder(dir string) picker {
	return picker{dir: dir, pick: func(rest string) (string, bool) {
		if strings.Contains(rest, "/") {
			return "", false
		}
		return fold(rest), true
	}}
}

func matching(dir, text string) picker {
	text = fold(text)
	return picker{dir: dir, deep: true, pick: func(rest string) (string, bool) {
		rest = fold(rest)
		return rest[strings.LastIndex(rest, "/")+1:], strings.Contains(rest, text)
	}}
}

// key is pick for a path of the pool.
func (k picker) key(p string) (string, bool) {
	if k.dir != "" {
		rest, ok := strings.CutPrefix(p, k.dir+"/")
		if !ok {
			return "", false
		}
		p = rest
	}
	return k.pick(p)
}

// fold makes texts equal that differ only in case or Unicode form.
func fold(s string) string {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return strings.ToLower(toNFC(s))
		}
	}
	return strings.ToLower(s)
}

// row is a BrowseEntry in the making.
type row struct {
	model.BrowseEntry
	key   string
	node  *node // where it comes from: the pool now …
	trace trace // … or the past
	disk  *node // a folder that is here though the tree does not have it
	// copied: only from reading a copy made just now, some seconds ago.
	copied bool
	// ignored: a folder that is shown only because something below it is shared.
	ignored bool
}

func newRow(p, key, kind string) row {
	return row{BrowseEntry: model.BrowseEntry{Name: path.Base(p), Path: p, Kind: kind}, key: key}
}

// sortRows puts folders first, then goes by name.
func sortRows(rows []row) {
	rank := func(r row) int {
		if r.Kind == model.KindDir {
			return 0
		}
		return 1
	}
	slices.SortFunc(rows, func(a, b row) int {
		return cmp.Or(rank(a)-rank(b), strings.Compare(a.key, b.key), strings.Compare(a.Path, b.Path))
	})
}

// cut takes size rows from offset, and says whether rows follow.
func cut[T any](rows []T, offset, size int) ([]T, bool) {
	rows = rows[min(offset, len(rows)):]
	return rows[:min(size, len(rows))], len(rows) > size
}

func entries(rows []row) []model.BrowseEntry {
	out := make([]model.BrowseEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.BrowseEntry)
	}
	return out
}

// past is what the lists say about the time before a state, or before now.
type past struct {
	cat    *catalogue.Catalogue // nil: none
	states map[int]catalogue.State
	before int       // only states with a lower Seq count
	until  time.Time // only what was stored until then counts; zero: all
	// kept are lists as Kept orders them, the nearest first; onHub is the one
	// of the device that keeps the backup, which says what was deleted when.
	kept  [][]model.KeptVersion
	onHub []model.KeptVersion
}

func newPast(l listing) *past {
	p := &past{cat: l.cat, before: math.MaxInt, states: map[int]catalogue.State{}, kept: [][]model.KeptVersion{l.hub}, onHub: l.hub}
	if l.cat != nil {
		for _, st := range l.cat.States {
			p.states[st.Seq] = st
		}
	}
	return p
}

// addLocal adds what is kept here.
func (p *past) addLocal(kept []model.KeptVersion, info model.ListInfo) {
	p.kept = slices.Insert(p.kept, 0, kept)
	if info.Origin == model.OriginOwn {
		p.onHub = kept
	}
}

// trace is the last that is known of a path.
type trace struct {
	kind  string
	mtime time.Time
	size  int64
	last  catalogue.State // the last one that has the path; Seq 0: none has
}

// trace finds the last that is known of a path: vs are its versions in the
// catalogue, if any.
func (p *past) trace(rel string, vs []catalogue.Version) (t trace, ok bool) {
	for _, v := range vs {
		for _, r := range v.In {
			if end := min(r[1], p.before-1); r[0] < p.before && end >= t.last.Seq {
				t = trace{kind: versionKind(v), mtime: v.Mtime, size: v.Size, last: p.states[end]}
				ok = true
			}
		}
	}
	var newest model.KeptVersion
	for _, kept := range p.kept {
		for _, k := range keptOf(kept, rel) {
			if !p.until.IsZero() && k.Stored.After(p.until) {
				continue
			}
			// A version of a conflict copy says only that there was a file.
			if newest.ID == "" || newest.Name != "" && k.Name == "" || (newest.Name == "") == (k.Name == "") && k.Stored.After(newest.Stored) {
				newest = k
			}
		}
	}
	if newest.ID != "" && (!ok || newest.Name == "" && newest.Stored.After(t.last.Time)) {
		t.kind, t.mtime, t.size, ok = model.KindFile, newest.Mtime, newest.Size, true
	}
	return t, ok
}

// deletion says when something with this trace was deleted, or before which
// state. A version is also kept when a file is overwritten, so its time is that
// of the deletion only if the file is gone where the backup is made, and the
// version was stored after the last backup that has it.
func (p *past) deletion(rel string, t trace) (at, before *time.Time) {
	if t.last.Seq == 0 {
		return nil, nil
	}
	if t.kind == model.KindFile && p.lastSeq(rel) == t.last.Seq {
		for _, k := range keptOf(p.onHub, rel) {
			if k.Name != "" {
				continue
			}
			if !k.Exists && k.Stored.After(t.last.Time) && (p.until.IsZero() || !k.Stored.After(p.until)) {
				return &k.Stored, nil
			}
			break // only the newest one counts
		}
	}
	if st, ok := p.cat.Gone(rel, t.last.Seq); ok {
		return nil, &st.Time
	}
	return nil, nil
}

// lastSeq is the last state of all that has the path.
func (p *past) lastSeq(rel string) int {
	vs := p.cat.Of(rel)
	return vs[0].In[len(vs[0].In)-1][1]
}

// filesIn counts the files below a folder that is gone.
func (p *past) filesIn(rel string, t trace) int {
	n := 0
	if t.last.Seq != 0 {
		for v := range p.cat.At(t.last.Seq, rel) {
			if v.Type == "-" {
				n++
			}
		}
		return n
	}
	seen := map[string]bool{}
	for _, kept := range p.kept {
		for _, k := range keptBelow(kept, rel) {
			seen[k.Path] = true
		}
	}
	return len(seen)
}

// describe fills in what is known of something deleted.
func (p *past) describe(r *row) {
	r.Mtime, r.Size, r.Status = r.trace.mtime, r.trace.size, model.StatusDeleted
	if r.node != nil {
		r.Files = r.node.files
	} else if r.Kind == model.KindDir {
		r.Files = p.filesIn(r.Path, r.trace)
	}
	r.DeletedAt, r.DeletedBefore = p.deletion(r.Path, r.trace)
}

func versionKind(v catalogue.Version) string {
	switch v.Type {
	case "d":
		return model.KindDir
	case "l":
		return model.KindLink
	}
	return model.KindFile
}

// byPath groups versions in the order of All. The slice is good for one step.
func byPath(all iter.Seq[catalogue.Version]) iter.Seq2[string, []catalogue.Version] {
	return func(yield func(string, []catalogue.Version) bool) {
		var vs []catalogue.Version
		for v := range all {
			if len(vs) > 0 && vs[0].Path != v.Path {
				if !yield(vs[0].Path, vs) {
					return
				}
				vs = vs[:0]
			}
			vs = append(vs, v)
		}
		if len(vs) > 0 {
			yield(vs[0].Path, vs)
		}
	}
}

// keptOf is the part of a list with this path, the newest first.
func keptOf(kept []model.KeptVersion, rel string) []model.KeptVersion {
	return kept[searchKept(kept, rel):searchKept(kept, rel+"\x00")]
}

// keptBelow is the part of a list below the folder dir (as in the catalogue,
// "0" follows "/").
func keptBelow(kept []model.KeptVersion, dir string) []model.KeptVersion {
	if dir == "" {
		return kept
	}
	return kept[searchKept(kept, dir+"/"):searchKept(kept, dir+"0")]
}

func searchKept(kept []model.KeptVersion, rel string) int {
	i, _ := slices.BinarySearchFunc(kept, rel, func(k model.KeptVersion, p string) int { return strings.Compare(k.Path, p) })
	return i
}
