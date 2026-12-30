// Package borgfake is an in-memory borg.Borg for tests. It reads the pool
// folder like borg would (same excludes), keeps file contents, and can be
// told to fail, to hold a stale lock or to block a create.
package borgfake

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
)

type archive struct {
	a     borg.Archive
	items []borg.Item
	data  map[string][]byte
}

type repo struct {
	archives []archive
	locked   bool
	chunks   map[[32]byte]bool
}

type Fake struct {
	mu    sync.Mutex
	now   func() time.Time
	repos map[string]*repo
	fail  map[string][]error
	calls []string
	hold  chan struct{}
}

var _ borg.Borg = (*Fake)(nil)

func New(now func() time.Time) *Fake {
	return &Fake{now: now, repos: map[string]*repo{}, fail: map[string][]error{}}
}

func (f *Fake) FailNext(op string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail[op] = append(f.fail[op], err)
}

func (f *Fake) LockStale(r string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if rp := f.repos[r]; rp != nil {
		rp.locked = true
	}
}

// Hold makes every Create wait until release is called (or ctx ends).
func (f *Fake) Hold() (release func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan struct{})
	f.hold = ch
	return sync.OnceFunc(func() {
		close(ch)
		f.mu.Lock()
		if f.hold == ch {
			f.hold = nil
		}
		f.mu.Unlock()
	})
}

func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *Fake) Names(r string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	if rp := f.repos[r]; rp != nil {
		for _, a := range rp.archives {
			out = append(out, a.a.Name)
		}
	}
	return out
}

func (f *Fake) Content(r, archiveName, p string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if rp := f.repos[r]; rp != nil {
		for _, a := range rp.archives {
			if a.a.Name == archiveName {
				b, ok := a.data[p]
				return slices.Clone(b), ok
			}
		}
	}
	return nil, false
}

// begin records the call and returns a scheduled failure. Caller holds mu.
func (f *Fake) begin(op, r string) error {
	f.calls = append(f.calls, op+" "+r)
	if q := f.fail[op]; len(q) > 0 {
		f.fail[op] = q[1:]
		return q[0]
	}
	return nil
}

func (f *Fake) get(op, r string) (*repo, error) {
	rp := f.repos[r]
	if rp == nil {
		return nil, &borg.Error{Op: op, RC: 2, MsgID: "Repository.DoesNotExist", Msg: "Repository " + r + " does not exist."}
	}
	return rp, nil
}

func (f *Fake) Probe(_ context.Context, target string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("probe", target); err != nil {
		return err
	}
	_, err := borg.ParseTarget(target)
	return err
}

func (f *Fake) Init(_ context.Context, r string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("init", r); err != nil {
		return err
	}
	if f.repos[r] != nil {
		return &borg.Error{Op: "init", RC: 2, MsgID: "Repository.AlreadyExists", Msg: "A repository already exists at " + r + "."}
	}
	f.repos[r] = &repo{chunks: map[[32]byte]bool{}}
	return nil
}

func (f *Fake) Create(ctx context.Context, r, name, dir string) (borg.CreateResult, error) {
	f.mu.Lock()
	if err := f.begin("create", r); err != nil {
		f.mu.Unlock()
		return borg.CreateResult{}, err
	}
	rp, err := f.get("create", r)
	if err == nil && rp.locked {
		err = &borg.Error{Op: "create", RC: 2, MsgID: "LockTimeout", Msg: "Failed to create/acquire the lock " + r + "/lock.exclusive (timeout)."}
	}
	if err == nil {
		err = rp.checkNew(name)
	}
	hold := f.hold
	f.mu.Unlock()
	if err != nil {
		return borg.CreateResult{}, err
	}
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
		}
	}
	if ctx.Err() != nil {
		return borg.CreateResult{}, fmt.Errorf("%w (create)", borg.ErrInterrupted)
	}
	a := archive{a: borg.Archive{Name: name, Time: f.now().UTC()}, data: map[string][]byte{}}
	var res borg.CreateResult
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if err != nil {
			if rel == "." {
				return err
			}
			// Like borg: warn (rc 1) and carry on with the rest.
			res.Warnings = append(res.Warnings, rel+": "+err.Error())
			return nil
		}
		if rel == "." {
			return nil
		}
		if borg.IsInternal(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := os.Lstat(p)
		if err != nil {
			res.Warnings = append(res.Warnings, rel+": "+err.Error())
			return nil
		}
		it := borg.Item{Path: rel, Mtime: info.ModTime().UTC()}
		switch {
		case info.IsDir():
			it.Type = "d"
		case info.Mode()&fs.ModeSymlink != 0:
			it.Type = "l"
			it.Target, _ = os.Readlink(p)
		case info.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				res.Warnings = append(res.Warnings, rel+": "+err.Error())
				res.Files++
				return nil
			}
			it.Type, it.Size = "-", int64(len(b))
			a.data[rel] = b
			res.Files++
			res.OriginalBytes += it.Size
		default:
			// FIFOs, sockets and devices are not backed up (and must
			// never be opened: a FIFO would block).
			return nil
		}
		a.items = append(a.items, it)
		return nil
	})
	if ctx.Err() != nil {
		return borg.CreateResult{}, fmt.Errorf("%w (create)", borg.ErrInterrupted)
	}
	if err != nil {
		return borg.CreateResult{}, &borg.Error{Op: "create", RC: 2, Msg: err.Error()}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := rp.checkNew(name); err != nil {
		return borg.CreateResult{}, err
	}
	for _, b := range a.data {
		h := sha256.Sum256(b)
		if !rp.chunks[h] {
			rp.chunks[h] = true
			res.DedupBytes += int64(len(b))
		}
	}
	rp.archives = append(rp.archives, a)
	return res, nil
}

// checkNew fails like borg when an archive of that name exists. Caller holds mu.
func (rp *repo) checkNew(name string) error {
	for _, a := range rp.archives {
		if a.a.Name == name {
			return &borg.Error{Op: "create", RC: 2, MsgID: "Archive.AlreadyExists", Msg: "Archive " + name + " already exists"}
		}
	}
	return nil
}

// Prune mirrors borg prune (verified against borg 1.4.5): everything within
// r.Within is kept first; then each rule (daily, weekly, monthly) walks the
// archives newest first and keeps the newest one of each period that is not
// kept already. A period whose archive was kept by an earlier rule still
// counts as "seen" but not toward this rule's quota. If a rule does not reach
// its quota, it also keeps the oldest archive. Checkpoint archives are
// dropped (the fake drops all of them; real borg keeps the newest checkpoint
// that no regular archive supersedes - nothing here depends on that). Pruned
// lists newest first. With no rule at all borg refuses.
func (f *Fake) Prune(_ context.Context, r string, ret borg.Retention) (borg.PruneResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("prune", r); err != nil {
		return borg.PruneResult{}, err
	}
	rp, err := f.get("prune", r)
	if err != nil {
		return borg.PruneResult{}, err
	}
	if rp.locked {
		return borg.PruneResult{}, &borg.Error{Op: "prune", RC: 2, MsgID: "LockTimeout", Msg: "lock"}
	}
	if ret.Within <= 0 && ret.Daily <= 0 && ret.Weekly <= 0 && ret.Monthly <= 0 {
		return borg.PruneResult{}, &borg.Error{Op: "prune", RC: 2, MsgID: "CommandError", Msg: "At least one of the \"keep-within\", \"keep-daily\", \"keep-weekly\" or \"keep-monthly\" settings must be specified."}
	}
	newestFirst := slices.Clone(rp.archives)
	slices.Reverse(newestFirst)
	var res borg.PruneResult
	var regular []archive
	for _, a := range newestFirst {
		if !borg.IsCheckpoint(a.a.Name) {
			regular = append(regular, a)
		}
	}
	keep := map[string]bool{}
	now := f.now()
	if ret.Within > 0 {
		for _, a := range regular {
			if now.Sub(a.a.Time) <= ret.Within {
				keep[a.a.Name] = true
			}
		}
	}
	rule := func(n int, period func(time.Time) string) {
		if n <= 0 {
			return
		}
		var last string
		var kept int
		var oldest *archive
		for i, a := range regular {
			oldest = &regular[i]
			if p := period(a.a.Time); p != last {
				last = p
				if !keep[a.a.Name] {
					keep[a.a.Name] = true
					if kept++; kept == n {
						return
					}
				}
			}
		}
		if oldest != nil && !keep[oldest.a.Name] {
			keep[oldest.a.Name] = true
		}
	}
	rule(ret.Daily, func(t time.Time) string { return t.Format("2006-01-02") })
	rule(ret.Weekly, func(t time.Time) string { y, w := t.ISOWeek(); return fmt.Sprint(y, "-", w) })
	rule(ret.Monthly, func(t time.Time) string { return t.Format("2006-01") })
	var kept []archive
	for _, a := range newestFirst {
		if keep[a.a.Name] {
			kept = append(kept, a)
		} else {
			res.Pruned = append(res.Pruned, a.a.Name)
		}
	}
	slices.Reverse(kept)
	rp.archives = kept
	return res, nil
}

func (f *Fake) Compact(_ context.Context, r string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("compact", r); err != nil {
		return err
	}
	_, err := f.get("compact", r)
	return err
}

func (f *Fake) Archives(_ context.Context, r string) ([]borg.Archive, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("archives", r); err != nil {
		return nil, err
	}
	rp, err := f.get("list", r)
	if err != nil {
		return nil, err
	}
	out := []borg.Archive{}
	for _, a := range rp.archives {
		if !borg.IsCheckpoint(a.a.Name) {
			out = append(out, a.a)
		}
	}
	return out, nil
}

func (f *Fake) find(op, r, name string) (archive, error) {
	rp, err := f.get(op, r)
	if err != nil {
		return archive{}, err
	}
	for _, a := range rp.archives {
		if a.a.Name == name {
			return a, nil
		}
	}
	return archive{}, &borg.Error{Op: op, RC: 2, MsgID: "Archive.DoesNotExist", Msg: "Archive " + name + " does not exist"}
}

func (f *Fake) Items(_ context.Context, r, name string) ([]borg.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("items", r); err != nil {
		return nil, err
	}
	a, err := f.find("list", r, name)
	if err != nil {
		return nil, err
	}
	return slices.Clone(a.items), nil
}

func (f *Fake) ExportTar(_ context.Context, r, name string, paths []string, w io.Writer) error {
	f.mu.Lock()
	if err := f.begin("export", r); err != nil {
		f.mu.Unlock()
		return err
	}
	a, err := f.find("export-tar", r, name)
	f.mu.Unlock()
	if err != nil {
		return err
	}
	tw := tar.NewWriter(w)
	for _, it := range a.items {
		if !matches(it.Path, paths) {
			continue
		}
		// borg writes whole seconds, cut off; Go would round them
		h := &tar.Header{Name: it.Path, ModTime: it.Mtime.Truncate(time.Second), Mode: 0o644}
		switch it.Type {
		case "d":
			h.Typeflag, h.Name, h.Mode = tar.TypeDir, it.Path+"/", 0o755
		case "l":
			h.Typeflag, h.Linkname = tar.TypeSymlink, it.Target
		default:
			h.Typeflag, h.Size = tar.TypeReg, int64(len(a.data[it.Path]))
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write(a.data[it.Path]); err != nil {
				return err
			}
		}
	}
	return tw.Close()
}

// matches reports whether p is one of paths or below one; no paths means
// the whole archive. Paths are literal path prefixes, never patterns, like
// borg's pp: style that Exec.ExportTar passes them as.
func matches(p string, paths []string) bool {
	if len(paths) == 0 {
		return true
	}
	for _, q := range paths {
		if p == q || strings.HasPrefix(p, q+"/") {
			return true
		}
	}
	return false
}

func (f *Fake) RepoInfo(_ context.Context, r string) (borg.RepoInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("info", r); err != nil {
		return borg.RepoInfo{}, err
	}
	rp, err := f.get("info", r)
	if err != nil {
		return borg.RepoInfo{}, err
	}
	var n int64
	for _, a := range rp.archives {
		for _, b := range a.data {
			n += int64(len(b))
		}
	}
	return borg.RepoInfo{DedupBytes: n}, nil
}

func (f *Fake) BreakLock(_ context.Context, r string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("break-lock", r); err != nil {
		return err
	}
	if rp := f.repos[r]; rp != nil {
		rp.locked = false
	}
	return nil
}

func (f *Fake) KeyExportPaper(_ context.Context, r string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("key-export", r); err != nil {
		return "", err
	}
	if _, err := f.get("key", r); err != nil {
		return "", err
	}
	return "BORG PAPER KEY v1\nid: fake / " + r + "\n", nil
}
