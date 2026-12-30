// Package catalogue merges the file lists of all archives of a pool into one:
// every distinct version of a path together with the archives it occurs in.
// The hub keeps it up to date and sends it to the devices, which answer
// browsing, search and history from it. The package knows neither the archive
// index (internal/backup) nor the listing of versions (internal/versions);
// both use it.
package catalogue

import (
	"errors"
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// ErrNotNewest is returned by Add for an archive that is not newer than every
// state, or whose name is already there. The catalogue must be built anew.
var ErrNotNewest = errors.New("archive is not newer than the catalogue")

// State is one archive: the pool as it was at that time. Seq identifies it
// inside the catalogue and is never given to another archive, not even after
// a Drop. Unknown means that the archive exists but its list cannot be read:
// nothing is said about what was in it.
type State struct {
	Seq     int
	Archive string
	Time    time.Time
	Unknown bool
}

// Version is one content of a path. Type is borg's: "-" file, "d" folder, "l"
// link. Folders have neither size, time nor target, so a folder is one version
// however often its time changes. A file with a target is a further hard link:
// borg lists it without size, and Target is the path that has the content.
type Version struct {
	Path, Type, Target string
	Size               int64
	Mtime              time.Time
	// In are the states with this version as ranges of Seq (first and last,
	// both included), ascending. They begin and end at known states, and at
	// least one known state lies between two ranges; an unknown state may lie
	// inside a range. Neither membership nor order in time follows from the Seq
	// of an unknown state: Reconcile gives it a higher one than known states
	// that are newer. The slice belongs to the catalogue: do not change it,
	// and do not use it after the next Add, Drop or Reconcile.
	In [][2]int
}

// Catalogue holds the states and versions of one pool. The zero value is an
// empty catalogue. In every state a path has at most one version.
//
// Any number of goroutines may read a catalogue at once. Add, Drop, Reconcile
// and setting a field need it for themselves, and iterators must be finished
// by then.
type Catalogue struct {
	// States are ordered from the oldest to the newest; equal times are
	// ordered by name, descending (the reverse of backup.Index.Archives). The
	// Seq of known states ascends; an unknown state that Reconcile put in
	// between has a higher one than its neighbours.
	States []State
	// Incomplete means that archives may exist which States does not name.
	Incomplete bool
	// LeftOut counts the entries that Add left out because their path or target
	// is longer than a list may have (syncname.Fits): the list is not complete then.
	// The encoded form does not have it, so whoever stores or sends the catalogue
	// says it beside it.
	LeftOut int

	last     int       // the highest Seq ever given
	versions []Version // ordered by compareVersions
}

// Build makes a catalogue of the archives, given in any order. An archive
// whose items cannot be read becomes an Unknown state.
func Build(as []borg.Archive, items func(string) ([]borg.Item, error)) *Catalogue {
	c := &Catalogue{}
	for _, a := range sorted(as) {
		its, err := items(a.Name)
		if err != nil {
			c.appendState(a, true)
			continue
		}
		// Refuses only a name that occurs twice; the first one stays.
		_ = c.Add(a, its)
	}
	return c
}

// Add appends the newest archive with its list. Entries that are neither file,
// folder nor link are left out, as are paths outside the pool or in
// Syncthing's own folders (no backup contains them). Those over the limits of
// syncname are counted in LeftOut: no restore writes them either. If a path
// occurs twice,
// the last entry counts: borg shows names that differ only in bytes that are
// not UTF-8 alike.
func (c *Catalogue) Add(a borg.Archive, items []borg.Item) error {
	if n := len(c.States); n > 0 && compareArchives(a, c.States[n-1].archive()) <= 0 {
		return ErrNotNewest
	}
	if _, ok := c.State(a.Name); ok {
		return ErrNotNewest
	}
	before := 0 // the newest known state so far
	for _, st := range c.States {
		if !st.Unknown {
			before = st.Seq
		}
	}
	seq := c.appendState(a, false)

	// Positions are sorted, not the much larger items: Build does this for
	// every archive.
	order := make([]int, 0, len(items))
	for i := range items {
		if t := items[i].Type; t == "-" || t == "d" || t == "l" {
			order = append(order, i)
		}
	}
	slices.SortFunc(order, func(a, b int) int {
		if n := strings.Compare(items[a].Path, items[b].Path); n != 0 {
			return n
		}
		return a - b
	})

	var fresh []Version
	next := 0 // both lists are sorted: walk them side by side
	for i, pos := range order {
		if i+1 < len(order) && items[order[i+1]].Path == items[pos].Path {
			continue
		}
		v := fromItem(items[pos])
		for next < len(c.versions) && c.versions[next].Path < v.Path {
			next++
		}
		known := false
		for k := next; k < len(c.versions) && c.versions[k].Path == v.Path; k++ {
			old := &c.versions[k]
			if old.content() != v.content() {
				continue
			}
			if r := &old.In[len(old.In)-1]; r[1] == before {
				r[1] = seq
			} else {
				old.In = append(old.In, [2]int{seq, seq})
			}
			known = true
			break
		}
		// What is already in the catalogue has been checked.
		if known {
			continue
		}
		if !syncname.Fits(v.Path) || !fitsTarget(v.Target) {
			c.LeftOut++
		} else if syncname.ValidRel(v.Path) {
			v.In = [][2]int{{seq, seq}}
			fresh = append(fresh, v)
		}
	}
	if len(fresh) > 0 {
		c.versions = merge(c.versions, fresh)
	}
	return nil
}

// Clone returns a copy that shares nothing with c that can change.
func (c *Catalogue) Clone() *Catalogue {
	out := *c
	out.States = slices.Clone(c.States)
	out.versions = slices.Clone(c.versions)
	n := 0
	for i := range c.versions {
		n += len(c.versions[i].In)
	}
	all := make([][2]int, 0, n) // one allocation instead of one per version
	for i := range out.versions {
		v := &out.versions[i]
		from := len(all)
		all = append(all, v.In...)
		v.In = all[from:len(all):len(all)] // appending to it must not reach the next one
	}
	return &out
}

// merge joins two sorted lists; at equal paths those of a come first.
func merge(a, b []Version) []Version {
	out := make([]Version, 0, len(a)+len(b))
	for _, v := range b {
		n := 0
		for n < len(a) && a[n].Path <= v.Path {
			n++
		}
		out = append(append(out, a[:n]...), v)
		a = a[n:]
	}
	return append(out, a...)
}

// Drop removes archives and the versions that occur in no other one. Names
// that are not there are ignored.
func (c *Catalogue) Drop(archives ...string) {
	gone := make(map[string]bool, len(archives))
	for _, a := range archives {
		gone[a] = true
	}
	n := len(c.States)
	c.States = slices.DeleteFunc(c.States, func(st State) bool { return gone[st.Archive] })
	if len(c.States) == n {
		return
	}
	known := c.known()
	for i := range c.versions {
		c.versions[i].In = trim(c.versions[i].In, known)
	}
	c.versions = slices.DeleteFunc(c.versions, func(v Version) bool { return len(v.In) == 0 })
	slices.SortFunc(c.versions, compareVersions)
}

// trim shortens ranges to the known states left (their Seq, ascending) and
// joins those that no known state separates any more.
func trim(in [][2]int, known []int) [][2]int {
	out := in[:0]
	prev := -2 // position in known where the last range of out ends
	for _, r := range in {
		first, _ := slices.BinarySearch(known, r[0])
		end, _ := slices.BinarySearch(known, r[1]+1)
		switch {
		case first == end:
			continue
		case first == prev+1:
			out[len(out)-1][1] = known[end-1]
		default:
			out = append(out, [2]int{known[first], known[end-1]})
		}
		prev = end - 1
	}
	return out
}

// Reconcile compares the states with the archives in the repository: it drops
// states that are no longer there, adds archives without a list as Unknown and
// clears Incomplete. missing reports whether any state is Unknown now, also
// one that was before.
func (c *Catalogue) Reconcile(repo []borg.Archive) (missing bool) {
	there := make(map[string]bool, len(repo))
	for _, a := range repo {
		there[a.Name] = true
	}
	var gone []string
	have := make(map[string]bool, len(c.States))
	for _, st := range c.States {
		have[st.Archive] = true
		if !there[st.Archive] {
			gone = append(gone, st.Archive)
		}
	}
	c.Drop(gone...)
	for _, a := range sorted(repo) {
		if !have[a.Name] {
			have[a.Name] = true
			c.appendState(a, true)
		}
	}
	slices.SortFunc(c.States, func(a, b State) int { return compareArchives(a.archive(), b.archive()) })
	c.Incomplete = false
	return slices.ContainsFunc(c.States, func(st State) bool { return st.Unknown })
}

// State finds the state of an archive.
func (c *Catalogue) State(archive string) (State, bool) {
	i := slices.IndexFunc(c.States, func(st State) bool { return st.Archive == archive })
	if i < 0 {
		return State{}, false
	}
	return c.States[i], true
}

// At lists everything below the folder dir (at any depth, without dir itself)
// in the state seq, in the order of All; "" is the pool. It lists nothing for
// a state that is Unknown or does not exist.
func (c *Catalogue) At(seq int, dir string) iter.Seq[Version] {
	return func(yield func(Version) bool) {
		if !slices.ContainsFunc(c.States, func(st State) bool { return st.Seq == seq && !st.Unknown }) {
			return
		}
		for _, v := range c.below(dir) {
			if v.Is(seq) && !yield(v) {
				return
			}
		}
	}
}

// Below lists every version below the folder dir (at any depth, without dir
// itself) of all states, in the order of All; "" is the pool.
func (c *Catalogue) Below(dir string) iter.Seq[Version] { return slices.Values(c.below(dir)) }

// Has reports whether any state has something at path or below it.
func (c *Catalogue) Has(path string) bool {
	return path == "" || len(c.of(path)) > 0 || len(c.below(path)) > 0
}

// Of lists the versions of a path, the one seen in the newest state first.
// Below a folder it does not look.
func (c *Catalogue) Of(path string) []Version {
	out := slices.Clone(c.of(path))
	slices.SortFunc(out, func(a, b Version) int { return b.In[len(b.In)-1][1] - a.In[len(a.In)-1][1] })
	return out
}

// Gone finds the first known state that follows the state with Seq after in
// time and does not contain path in any version: the path was deleted before
// it. If after is no longer there, the known states with a higher Seq count; 0
// means all. ok is false if there is none yet.
func (c *Catalogue) Gone(path string, after int) (State, bool) {
	if path == "" { // the pool itself, which no list names
		return State{}, false
	}
	// Known states ascend in Seq, but an unknown one may be out of line, so
	// its position counts and not its number.
	from := slices.IndexFunc(c.States, func(st State) bool { return st.Seq == after }) + 1
	there := from > 0
	vs := c.of(path)
	for _, st := range c.States[from:] {
		if st.Unknown || !there && st.Seq < after {
			continue
		}
		if !slices.ContainsFunc(vs, func(v Version) bool { return v.Is(st.Seq) }) {
			return st, true
		}
	}
	return State{}, false
}

// All lists every version, sorted by the bytes of Path; versions of one path
// from the one that appeared first to the one that appeared last. In this
// order everything below a folder is in one piece, but apart from the folder
// itself: "a", "a-b", "a.txt", "a/x", "a0".
func (c *Catalogue) All() iter.Seq[Version] { return slices.Values(c.versions) }

// of is the part of the versions with this path.
func (c *Catalogue) of(path string) []Version {
	i := c.search(path)
	n := i
	for n < len(c.versions) && c.versions[n].Path == path {
		n++
	}
	return c.versions[i:n]
}

// below is the part of the versions below dir: the paths that start with
// dir+"/" are those from there up to dir+"0", as "0" follows "/".
func (c *Catalogue) below(dir string) []Version {
	if dir == "" {
		return c.versions
	}
	return c.versions[c.search(dir+"/"):c.search(dir+"0")]
}

// search is the position of the first version whose path is not before path.
func (c *Catalogue) search(path string) int {
	i, _ := slices.BinarySearchFunc(c.versions, path, func(v Version, p string) int { return strings.Compare(v.Path, p) })
	return i
}

// known lists the Seq of the states that are not Unknown, ascending.
func (c *Catalogue) known() []int {
	out := make([]int, 0, len(c.States))
	for _, st := range c.States {
		if !st.Unknown {
			out = append(out, st.Seq)
		}
	}
	return out
}

func (c *Catalogue) appendState(a borg.Archive, unknown bool) int {
	c.last++
	c.States = append(c.States, State{Seq: c.last, Archive: a.Name, Time: plain(a.Time), Unknown: unknown})
	return c.last
}

func (st State) archive() borg.Archive { return borg.Archive{Name: st.Archive, Time: st.Time} }

// Is reports whether the state seq has this version.
func (v Version) Is(seq int) bool {
	for _, r := range v.In {
		if seq <= r[1] {
			return seq >= r[0]
		}
	}
	return false
}

// content is what makes two versions of a path the same. Times are comparable
// with == because all went through plain.
type content struct {
	typ, target string
	size        int64
	mtime       time.Time
}

func (v Version) content() content { return content{v.Type, v.Target, v.Size, v.Mtime} }

// fromItem expects a file, folder or link.
func fromItem(it borg.Item) Version {
	if it.Type == "d" {
		return Version{Path: it.Path, Type: "d"}
	}
	return Version{Path: it.Path, Type: it.Type, Size: it.Size, Mtime: plain(it.Mtime), Target: it.Target}
}

// MaxArchive is the longest name of an archive (as remote.archiveRE).
const MaxArchive = 200

func fitsTarget(target string) bool {
	return len(target) <= syncname.MaxPath && strings.IndexByte(target, 0) < 0
}

// plain is t in UTC without a monotonic clock reading.
func plain(t time.Time) time.Time { return t.UTC().Round(0) }

func sorted(as []borg.Archive) []borg.Archive {
	return slices.SortedFunc(slices.Values(as), compareArchives)
}

func compareArchives(a, b borg.Archive) int {
	if n := a.Time.Compare(b.Time); n != 0 {
		return n
	}
	return strings.Compare(b.Name, a.Name)
}

func compareVersions(a, b Version) int {
	if n := strings.Compare(a.Path, b.Path); n != 0 {
		return n
	}
	return a.In[0][0] - b.In[0][0]
}
