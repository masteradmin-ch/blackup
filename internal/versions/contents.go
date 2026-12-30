package versions

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// What a pool contains now, for the explorer: Syncthing's tree, and what is
// kept here. Reading both takes a moment, so the result serves all requests of
// a few seconds.

// treeFor is how long the contents of a pool are used.
const treeFor = 10 * time.Second

// releaseAfter is how long a content stays in memory after it was read. A var for
// tests.
var releaseAfter = treeFor

// Tree is what belongs to a pool according to Syncthing.
type Tree struct {
	Entries []syncthing.TreeEntry
	// MayHaveIgnored: some entries may be files this device ignores and
	// another member still shares.
	MayHaveIgnored bool
	// Idle: at no time while the tree was read was Syncthing scanning the pool or
	// syncing it. So no folder of this device is in the tree only in part.
	Idle bool
	// Ignores is the ignore list of the pool; also given with an error, as
	// Syncthing may still answer about single files.
	Ignores []string
}

// node is a file, folder or link that exists in the pool. For a folder, files
// and bytes are all below it; a link counts as neither.
type node struct {
	path, kind string
	mtime      time.Time // zero: not known
	size       int64
	files      int
	bytes      int64
	children   []*node
	reading    int // in extra: which reading of the disk it is from
}

// content is what a pool contained when it was read.
type content struct {
	at       time.Time        // when the reading began
	idle     bool             // as in Tree
	nodes    map[string]*node // by path; "" is the pool
	fromDisk bool             // Syncthing gave no tree: nodes are what the disk had
	// mayHaveIgnored as in Tree; from the disk always.
	mayHaveIgnored bool
	exceptions     exceptions          // of the ignore list
	kept           []model.KeptVersion // here, as Kept orders them

	mu    sync.Mutex
	knows map[string]record // answers of Syncthing so far
	// extra are folders that are here though the tree does not have them, with
	// all that is below them.
	extra map[string]*node
	// readings are when the readings for extra began.
	readings []time.Time
}

// record is what Syncthing knows of a path.
type record int

const (
	noAnswer      record = iota // it was not asked, or could not answer
	neverHeard                  // no device ever told it of the path
	onlyOthers                  // others have or had it, this device never did
	hasHere                     // when Syncthing last looked, it was here
	deletedHere                 // it was here before that
	ignoredRecord               // this device ignores it
)

// inPool reports whether the path belongs, or belonged, to the pool.
func (r record) inPool() bool { return r == onlyOthers || r == hasHere || r == deletedHere }

func recordOf(fi syncthing.FileInfo, ok bool) record {
	switch {
	case !ok:
		return neverHeard
	case fi.Ignored:
		return ignoredRecord
	case len(fi.Version) == 0: // it sends an empty record
		return onlyOthers
	case fi.Deleted:
		return deletedHere
	}
	return hasHere
}

// contents holds the last content of each pool.
type contents struct {
	mu    sync.Mutex
	pools map[string]*reading
}

// reading is one attempt to read a content. c and err are set before done is
// closed.
type reading struct {
	at   time.Time
	done chan struct{}
	c    *content
	err  error
}

// content returns what the pool contains, at most treeFor old. All who ask
// meanwhile share one reading, which goes on if ctx ends.
func (s *Service) content(ctx context.Context, p model.BackupPool) (*content, error) {
	s.contents.mu.Lock()
	now := s.d.Now()
	for id, r := range s.contents.pools { // keeps only what is in use
		if age := now.Sub(r.at); age < 0 || age >= treeFor || r.failed() {
			delete(s.contents.pools, id)
		}
	}
	r := s.contents.pools[p.ID]
	if r == nil {
		r = &reading{at: now, done: make(chan struct{})}
		if !s.inBackground(func(ctx context.Context) {
			defer close(r.done)
			r.c, r.err = s.readContent(ctx, p)
			// It can be large, and nobody may ask again.
			time.AfterFunc(releaseAfter, func() { s.contents.release(p.ID, r) })
		}) {
			s.contents.mu.Unlock()
			return nil, errors.New("the daemon is stopping")
		}
		if s.contents.pools == nil {
			s.contents.pools = map[string]*reading{}
		}
		s.contents.pools[p.ID] = r
	}
	s.contents.mu.Unlock()
	select {
	case <-r.done:
		return r.c, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// release forgets r, unless a later reading took its place.
func (c *contents) release(poolID string, r *reading) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pools[poolID] == r {
		delete(c.pools, poolID)
	}
}

// failed reports a reading that ended with an error, which is not kept.
func (r *reading) failed() bool {
	select {
	case <-r.done:
		return r.err != nil
	default:
		return false
	}
}

func (s *Service) readContent(ctx context.Context, p model.BackupPool) (*content, error) {
	c := &content{at: s.d.Now(), nodes: map[string]*node{}, knows: map[string]record{}, extra: map[string]*node{}}
	var keptErr, diskErr error
	var wg sync.WaitGroup
	wg.Go(func() { c.kept, _, keptErr = Kept(ctx, p.Path, model.SourceLocal) })
	root := &node{kind: model.KindDir}
	tree, err := s.tree(ctx, p.ID)
	c.exceptions = parseExceptions(tree.Ignores)
	if err == nil {
		root.children, c.mayHaveIgnored, c.idle = fromTree("", tree.Entries), tree.MayHaveIgnored, tree.Idle
	} else {
		// Syncthing refuses (HTTP 500) while the folder is paused, and has done so
		// at other times for reasons that are not known.
		if model.CodeOf(err) != model.CodePaused {
			s.d.Log.Debug("no tree from Syncthing, reading the pool folder", "pool_id", p.ID, "err", err)
		}
		c.fromDisk, c.mayHaveIgnored = true, true
		root.children, diskErr = diskNodes(ctx, p.Path, "")
	}
	wg.Wait()
	if err := errors.Join(keptErr, diskErr); err != nil {
		return nil, err
	}
	if err := folderThere(p); err != nil { // it went away while it was read
		return nil, err
	}
	addNodes(c.nodes, root)
	return c, nil
}

func (s *Service) tree(ctx context.Context, poolID string) (Tree, error) {
	if s.d.Tree == nil {
		return Tree{}, errors.New("there is no Syncthing to ask")
	}
	return s.d.Tree(ctx, poolID)
}

// addNodes enters n and all below it by path, and sums them up.
func addNodes(to map[string]*node, n *node) {
	to[n.path] = n
	for _, ch := range n.children {
		addNodes(to, ch)
		if ch.kind == model.KindFile {
			n.files++
			n.bytes += ch.size
		}
		n.files += ch.files
		n.bytes += ch.bytes
	}
}

func fromTree(dir string, es []syncthing.TreeEntry) []*node {
	out := make([]*node, 0, len(es))
	for _, e := range es {
		n := &node{path: path.Join(dir, e.Name), mtime: sendable(e.Modified), size: e.Size}
		switch e.Type {
		case "file":
			n.kind = model.KindFile
		case "dir":
			n.kind, n.size, n.children = model.KindDir, 0, fromTree(n.path, e.Children)
		case "symlink":
			n.kind, n.mtime = model.KindLink, time.Time{} // it says 1970
		default:
			continue
		}
		out = append(out, n)
	}
	return out
}

// diskNodes reads what is below the folder dir of the pool, without
// Syncthing's own files and following no link. What cannot be read is left out;
// an error is that of ctx.
func diskNodes(ctx context.Context, poolDir, dir string) ([]*node, error) {
	root, err := os.OpenRoot(poolDir)
	if err != nil {
		return nil, nil
	}
	defer root.Close()
	top := &node{}
	at := map[string]*node{rootPath(dir): top}
	err = fs.WalkDir(root.FS(), rootPath(dir), func(name string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || at[name] == top {
			return nil
		}
		if borg.IsInternal(name) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		kind := kindOf(d.Type())
		fi, err := d.Info()
		if kind == "" || err != nil {
			return nil
		}
		n := &node{path: name, kind: kind, mtime: sendable(fi.ModTime())}
		if kind == model.KindDir {
			at[name] = n
		} else {
			n.size = fi.Size()
		}
		parent := at[path.Dir(name)]
		parent.children = append(parent.children, n)
		return nil
	})
	return top.children, err
}

// kindOf is the kind of what belongs into a pool, "" for anything else.
func kindOf(m fs.FileMode) string {
	switch {
	case m.IsRegular():
		return model.KindFile
	case m.IsDir():
		return model.KindDir
	case m&fs.ModeSymlink != 0:
		return model.KindLink
	}
	return ""
}

// copied holds what restores added to a pool and Syncthing's tree may not have
// yet, or in part only: a big folder comes into it bit by bit. These are the
// copies made beside their originals, and what a restore in place made anew. The
// person looks for it at once.
type copied struct {
	mu    sync.Mutex
	pools map[string]map[string]newcomer // by pool ID and path
	last  int                            // the highest number given so far
}

// newcomer is something that a restore added, with all that is below it.
type newcomer struct {
	at time.Time // when it was complete
	// inPlace: it did not come in one step. While the restore runs, it is not
	// complete.
	inPlace, running bool
	last             string // the path that was made last in it
	number           int    // of that path, in the order they were made
}

const (
	// maxCopied is how much of a pool is remembered. If there is more, the
	// folders that have it take its place.
	maxCopied = 1000
	// waitAtMost is how long something is remembered that Syncthing does not
	// take: it ignores the name. It looks at the whole pool about once an hour, 75
	// minutes at most, should it not have been told of it.
	waitAtMost = 90 * time.Minute
	// settled is how long after a restore in place, and after the delay of its
	// watcher, Syncthing has looked at all of it, if it is idle: it may have
	// scanned a part while the restore still ran.
	settled = time.Minute
	// maxAsked is how many single files a restore in place asks Syncthing about,
	// one after the other. More are remembered without that.
	maxAsked = 1000
)

// add remembers a copy that came into the pool in one step.
func (c *copied) add(poolID, rel string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.put(poolID, rel, newcomer{at: now, last: rel})
}

// put enters a; the caller holds mu.
func (c *copied) put(poolID, rel string, a newcomer) {
	if c.pools == nil {
		c.pools = map[string]map[string]newcomer{}
	}
	of := c.pools[poolID]
	if of == nil {
		of = map[string]newcomer{}
		c.pools[poolID] = of
	}
	c.last++
	a.number = c.last
	of[rel] = a
	if len(of) > maxCopied {
		shorten(of, maxCopied/2)
	}
}

// shorten puts folders in the place of what is in them, those with the most
// first, until at most size are left.
func shorten(of map[string]newcomer, size int) {
	merge := func(rel, up string) {
		a, b := of[rel], of[up] // b can be empty
		if b.number > a.number {
			a.last, a.number = b.last, b.number
		}
		if b.at.After(a.at) {
			a.at = b.at
		}
		a.inPlace, a.running = true, a.running || b.running
		delete(of, rel)
		of[up] = a
	}
	for len(of) > size {
		in := map[string][]string{}
		deepest := 0
		for rel := range of {
			in[parentOf(rel)] = append(in[parentOf(rel)], rel)
			deepest = max(deepest, strings.Count(rel, "/"))
		}
		ups := slices.SortedFunc(maps.Keys(in), func(a, b string) int {
			return cmp.Or(len(in[b])-len(in[a]), strings.Compare(a, b))
		})
		alone := len(in[ups[0]]) == 1
		for _, up := range ups {
			if !alone && (len(in[up]) == 1 || len(of) <= size) {
				break
			}
			for _, rel := range in[up] {
				if !alone || strings.Count(rel, "/") == deepest {
					merge(rel, up)
				}
			}
		}
	}
}

// within notes that a running restore made rel, if that is in something that is
// remembered already.
func (c *copied) within(poolID, rel string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	of := c.pools[poolID]
	for up := rel; len(of) > 0; up = parentOf(up) {
		if a, ok := of[up]; ok {
			c.last++
			a.inPlace, a.running, a.last, a.number = true, true, rel, c.last
			of[up] = a
			return true
		}
		if up == "" {
			break
		}
	}
	return false
}

// ended says that the restore in place of a pool is over, in whatever way.
func (c *copied) ended(poolID string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for rel, a := range c.pools[poolID] {
		if a.running {
			a.running, a.at = false, now
			c.pools[poolID][rel] = a
		}
	}
}

// waiting is what the tree of a pool may lack something of. The rest is
// forgotten: Syncthing had put it into the tree and was through with that, or
// did not take it.
func (c *copied) waiting(poolID string, now *content, delay time.Duration) map[string]newcomer {
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.DeleteFunc(c.pools[poolID], func(rel string, a newcomer) bool {
		if now.fromDisk || !now.idle || !a.before(now.at) {
			return false // it says nothing about what Syncthing knows of it
		}
		age := now.at.Sub(a.at) - delay
		return now.nodes[a.last] != nil && (!a.inPlace || age >= settled) || age > waitAtMost
	})
	out := maps.Clone(c.pools[poolID])
	if out == nil {
		out = map[string]newcomer{}
	}
	return out
}

// before reports whether it was complete at a time.
func (a newcomer) before(at time.Time) bool { return !a.running && !a.at.After(at) }

// forget drops something, unless it was complete only after the time at.
func (c *copied) forget(poolID, rel string, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a, ok := c.pools[poolID][rel]; ok && a.before(at) {
		delete(c.pools[poolID], rel)
	}
}

// broughtBack gives what a restore in place calls for each path it makes where
// there was nothing. Only the topmost new folder is remembered, and no single
// file that Syncthing is known to know (see maxAsked): lists show that anyway.
func (s *Service) broughtBack(ctx context.Context, poolID string) func(rel string, dir bool) {
	left := maxAsked
	if s.d.File == nil {
		left = 0
	}
	return func(rel string, dir bool) {
		if s.copied.within(poolID, rel) {
			return
		}
		if left > 0 && !dir {
			left--
			ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			fi, ok, err := s.d.File(ctx, poolID, rel)
			cancel()
			if err == nil && recordOf(fi, ok).inPool() {
				return
			}
			if err != nil {
				left = 0 // it would hold up the restore again and again
			}
		}
		s.copied.mu.Lock()
		defer s.copied.mu.Unlock()
		s.copied.put(poolID, rel, newcomer{inPlace: true, running: true, last: rel})
	}
}

// askers is how many questions about single files Syncthing gets at a time.
const askers = 8

// onDisk is a folder that is here with all that is below it, though the tree
// does not have it. It is read together with the folders above it that the
// tree does not have either, once for each content.
func (c *content) onDisk(ctx context.Context, poolDir, dir string, now time.Time) (*node, error) {
	if n := c.read(dir); n != nil {
		return n, nil
	}
	return c.readFolder(ctx, poolDir, dir, now)
}

// read is what onDisk has read of a path so far; nil: nothing.
func (c *content) read(rel string) *node {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.extra[rel]
}

// walkFolder is a test seam: the step of readFolder that takes long.
var walkFolder = diskNodes

// readSince reports whether rel was read after the time at.
func (c *content) readSince(rel string, at time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.extra[rel]
	return n != nil && c.readings[n.reading].After(at)
}

// readFolder is onDisk for a folder of which something is newer than the last
// reading. Several can run at once, and none waits for another. Whichever ends
// last, what stays of a path is from the reading that began last: it has all
// that the earlier ones could find and that is still there.
func (c *content) readFolder(ctx context.Context, poolDir, dir string, now time.Time) (*node, error) {
	top := dir
	for up := parentOf(top); up != "" && c.nodes[up] == nil; up = parentOf(up) {
		top = up
	}
	c.mu.Lock()
	reading := len(c.readings)
	c.readings = append(c.readings, now)
	c.mu.Unlock()
	below, err := walkFolder(ctx, poolDir, top)
	if err != nil {
		return nil, err
	}
	found := map[string]*node{}
	addNodes(found, &node{path: top, kind: model.KindDir, children: below})
	if found[dir] == nil { // gone since
		found[dir] = &node{path: dir, kind: model.KindDir}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for p, n := range found {
		n.reading = reading
		if old := c.extra[p]; old == nil || old.reading < reading {
			c.extra[p] = n
		}
	}
	return c.extra[dir], nil
}

// ask finds out what Syncthing knows of the paths, for known. An error is that
// of ctx: a question without an answer stays noAnswer.
func (s *Service) ask(ctx context.Context, poolID string, c *content, paths []string) error {
	if s.d.File == nil {
		return nil
	}
	next := make(chan string, len(paths))
	c.mu.Lock()
	for _, p := range paths {
		if _, ok := c.knows[p]; !ok {
			next <- p
		}
	}
	c.mu.Unlock()
	close(next)
	var failed int
	var first error
	var wg sync.WaitGroup
	for range min(askers, len(next)) {
		wg.Go(func() {
			for p := range next {
				if ctx.Err() != nil {
					return
				}
				fi, ok, err := s.d.File(ctx, poolID, p)
				c.mu.Lock()
				if err == nil {
					c.knows[p] = recordOf(fi, ok)
				} else if failed++; first == nil {
					first = err
				}
				c.mu.Unlock()
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	if failed > 0 {
		s.d.Log.Debug("Syncthing did not answer about files of a pool", "pool_id", poolID, "questions", failed, "err", first)
	}
	return nil
}

// known is the answer to an earlier ask.
func (c *content) known(p string) record {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.knows[p]
}
