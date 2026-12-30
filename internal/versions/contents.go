package versions

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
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
}

// content is what a pool contained when it was read.
type content struct {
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
	c := &content{nodes: map[string]*node{}, knows: map[string]record{}, extra: map[string]*node{}}
	var keptErr, diskErr error
	var wg sync.WaitGroup
	wg.Go(func() { c.kept, _, keptErr = Kept(ctx, p.Path, model.SourceLocal) })
	root := &node{kind: model.KindDir}
	tree, err := s.tree(ctx, p.ID)
	c.exceptions = parseExceptions(tree.Ignores)
	if err == nil {
		root.children, c.mayHaveIgnored = fromTree("", tree.Entries), tree.MayHaveIgnored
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

// askers is how many questions about single files Syncthing gets at a time.
const askers = 8

// onDisk is a folder that is here with all that is below it, though the tree
// does not have it. It is read together with the folders above it that the
// tree does not have either, once for each content.
func (c *content) onDisk(ctx context.Context, poolDir, dir string) (*node, error) {
	top := dir
	for up := parentOf(top); up != "" && c.nodes[up] == nil; up = parentOf(up) {
		top = up
	}
	c.mu.Lock()
	n := c.extra[dir]
	c.mu.Unlock()
	if n != nil {
		return n, nil
	}
	below, err := diskNodes(ctx, poolDir, top)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	addNodes(c.extra, &node{path: top, kind: model.KindDir, children: below})
	if c.extra[dir] == nil { // gone since, or made after an earlier reading
		c.extra[dir] = &node{path: dir, kind: model.KindDir}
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
