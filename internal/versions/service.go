package versions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// Pools lists the pools of this device (pool.Manager).
type Pools interface {
	BackupPools(ctx context.Context) ([]model.BackupPool, error)
}

// Archives is this device's backup (backup.Manager): the archive index, the
// catalogue made of it and export-tar.
type Archives interface {
	HasBackup(poolID string) bool
	IndexedArchives(poolID string) ([]borg.Archive, error)
	IndexedItems(poolID, archive string) ([]borg.Item, error)
	// Catalogue is shared: do not change it.
	Catalogue(poolID string) (*catalogue.Catalogue, error)
	Export(ctx context.Context, poolID, archive string, paths []string, w io.Writer) error
}

type Deps struct {
	Pools  Pools
	Backup Archives // nil: this device keeps no backup
	// Tree and File ask Syncthing for the explorer (pool.Manager's PoolTree
	// and PoolFile); nil: Syncthing cannot be asked.
	Tree       func(ctx context.Context, poolID string) (Tree, error)
	File       func(ctx context.Context, poolID, path string) (info syncthing.FileInfo, ok bool, err error)
	RestoreDir string
	// WatcherDelay is how long Syncthing waits after a change in a pool before it
	// scans that.
	WatcherDelay time.Duration
	// FreeSpace is how many bytes can be written to the file system of a
	// folder; nil: a restore does not check it.
	FreeSpace func(dir string) (int64, error)
	// Paused reports whether syncing is paused, Conflicts how many conflict
	// copies a pool had when they were last counted; for the preview of a
	// restore. nil: not known, which counts as no and none.
	Paused    func() bool
	Conflicts func(poolID string) int
	// JobEnded is called when a restore that ran as a job has ended; may be nil.
	JobEnded func()
	Now      func() time.Time
	Log      *slog.Logger

	// Asking a hub (spec §7a.6): Self is this device's ID, DeviceName its
	// name (for the key comment), RemoteDir holds remote.json, KeyFile is
	// the restore key. KeyGen creates the key (nil: ssh-keygen).
	Self       string
	DeviceName string
	RemoteDir  string
	KeyFile    string
	// CatalogueDir holds the copies of the hub's lists of versions ("": they
	// are lost when the daemon ends).
	CatalogueDir string
	KeyGen       func(ctx context.Context, keyFile, comment string) error
	// Dial builds the call to a hub (remote.Client in the daemon); nil:
	// this device cannot ask a hub.
	Dial func(target, keyFile string) func(ctx context.Context, req model.RemoteRequest, w io.Writer) error
}

// Service lists and restores versions on this device (spec §7a.4, §7a.5,
// §7a.7) and, on a hub, serves them to its clients (§7a.6).
type Service struct {
	d     Deps
	hub   func(ctx context.Context, req model.RemoteRequest, w io.Writer) error // s.HubCall; tests replace it
	serve func(ctx context.Context, device string, req model.RemoteRequest, w io.Writer) error
	// poolsTimeout bounds each pool listing (it asks Syncthing); tests
	// shorten it.
	poolsTimeout time.Duration
	started      time.Time // when it was made
	copies       *hubCopies
	contents     contents
	copied       copied
	jobs         restoreJobs
	served       served
}

// poolsTimeout bounds a pool listing like the backup's (spec §12p).
const poolsTimeout = 30 * time.Second

// backupPools asks the pool source with its own timeout, so a hung
// Syncthing does not stall a listing or remote-serve.
func (s *Service) backupPools(ctx context.Context) ([]model.BackupPool, error) {
	ctx, cancel := context.WithTimeout(ctx, s.poolsTimeout)
	defer cancel()
	ps, err := s.d.Pools.BackupPools(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot list the pools: %w", err)
	}
	return ps, nil
}

func NewService(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	s := &Service{d: d, poolsTimeout: poolsTimeout, started: d.Now(), copies: newHubCopies()}
	s.hub = s.HubCall
	return s
}

// noHubNote is shown when this device has only its own versions.
const noHubNote = "only the versions kept on this device are listed; older ones are on the hub (blackup backup remote set <hub>)"

// drainLimit is how much of the stream after the tar end marker a restore
// still reads (borg pads to a 10240-byte record); more means a broken
// producer, which then fails on its own.
const drainLimit = 1 << 20

var errRestoreEnded = errors.New("restore ended")

func (s *Service) pool(ctx context.Context, ref string) (model.BackupPool, error) {
	ps, err := s.backupPools(ctx)
	if err != nil {
		return model.BackupPool{}, err
	}
	var hits []model.BackupPool
	is := func(match func(model.BackupPool) bool) bool {
		i := slices.IndexFunc(ps, match)
		if i >= 0 {
			hits = []model.BackupPool{ps[i]}
		}
		return i >= 0
	}
	// the ID wins over a name that looks like it, a name over a prefix
	if !is(func(p model.BackupPool) bool { return p.ID == ref }) && !is(func(p model.BackupPool) bool { return p.Name == ref }) && len(ref) >= 4 {
		for _, p := range ps {
			if strings.HasPrefix(p.ID, ref) {
				hits = append(hits, p)
			}
		}
	}
	switch {
	case len(hits) == 0:
		return model.BackupPool{}, model.Errorf(model.KindNotFound, "pool %q not found", ref)
	case len(hits) > 1:
		return model.BackupPool{}, model.Errorf(model.KindUsage, "pool reference %q is ambiguous", ref)
	case !hits[0].Member:
		return model.BackupPool{}, model.Errorf(model.KindUsage, "this device is not a member of pool %q", hits[0].Name)
	}
	return hits[0], nil
}

func (s *Service) hasBackup(id string) bool { return s.d.Backup != nil && s.d.Backup.HasBackup(id) }

// poolRel turns a user's path into one relative to the pool folder: either
// relative already, or absolute inside the pool folder (F14).
func poolRel(p model.BackupPool, in string) (string, error) {
	if filepath.IsAbs(in) {
		r, ok := within(p.Path, in)
		if !ok {
			return "", fmt.Errorf("%s is not inside the pool folder %s", in, p.Path)
		}
		in = r
	}
	if !syncname.Fits(in) {
		return "", errors.New("the path is too long or too deep")
	}
	return CleanRel(in)
}

// within returns p relative to root if p lies inside root, also when one of
// them is reached through a symlink (e.g. /home -> /var/home) or is not there.
func within(root, p string) (string, bool) {
	roots := []string{filepath.Clean(root)}
	if r, ok := evalExisting(root); ok {
		roots = append(roots, r)
	}
	ps := []string{filepath.Clean(p)}
	if r, ok := evalExisting(p); ok {
		ps = append(ps, r)
	}
	for _, r := range roots {
		for _, q := range ps {
			rel, err := filepath.Rel(r, q)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return filepath.ToSlash(rel), true
			}
		}
	}
	return "", false
}

// evalExisting resolves the symlinks in the longest existing prefix of p
// (the rest may be deleted: that is what restores are for). A symlink to
// something that is not there, like a disk that is not mounted, is followed too.
func evalExisting(p string) (string, bool) {
	p, rest := filepath.Clean(p), ""
	for links := 0; ; {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest), true
		}
		parent := filepath.Dir(p)
		if link, err := os.Readlink(p); err == nil && links < maxLinkHops {
			links++
			if real, err := filepath.EvalSymlinks(parent); err == nil && !filepath.IsAbs(link) {
				link = filepath.Join(real, link)
			}
			p = filepath.Clean(link)
			continue
		}
		if parent == p {
			return "", false
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

// local collects the versions this device has of rel (spec §7a.4).
func (s *Service) local(p model.BackupPool, rel string) (model.VersionsView, error) {
	v := model.VersionsView{Pool: p.Name, PoolID: p.ID, Path: rel, Files: []model.FileVersion{}, Points: []model.FolderPoint{}, Notes: []string{}}
	cur, kept, isDir, err := Local(p.Path, rel, model.SourceLocal)
	if err != nil {
		return v, err
	}
	if isDir {
		v.Points = append(v.Points, s.currentPoint(p, rel))
	}
	if cur != nil {
		v.Files = append(v.Files, *cur)
	}
	v.Files = append(v.Files, kept...)
	if s.hasBackup(p.ID) {
		c, err := s.d.Backup.Catalogue(p.ID)
		if err != nil {
			return v, err
		}
		files, points, dir, ferr := FromCatalogue(c, rel)
		if ferr != nil {
			v.Notes = append(v.Notes, ferr.Error())
		}
		v.Files, v.Points, isDir = append(v.Files, files...), append(v.Points, points...), isDir || dir
	} else {
		v.Notes = append(v.Notes, noHubNote)
	}
	switch {
	case isDir:
		v.Kind, v.Files = model.KindDir, []model.FileVersion{}
	case len(v.Files) > 0:
		v.Kind, v.Points = model.KindFile, []model.FolderPoint{}
		Sort(v.Files)
	default:
		v.Kind, v.Points = model.KindMissing, []model.FolderPoint{}
	}
	return v, nil
}

// currentPoint is the folder's state now (F15): its regular files below it,
// without Syncthing's own files. It walks through an os.Root on the pool
// folder (also right when the pool path itself is a symlink), so nothing
// outside the pool is counted. Unreadable parts are left out.
func (s *Service) currentPoint(p model.BackupPool, rel string) model.FolderPoint {
	pt := model.FolderPoint{ID: model.SourceCurrent, Source: model.SourceCurrent, Time: s.d.Now().UTC()}
	root, err := os.OpenRoot(p.Path)
	if err != nil {
		return pt
	}
	defer root.Close()
	_ = fs.WalkDir(root.FS(), rootPath(rel), func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if name != "." && borg.IsInternal(name) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				pt.Files++
				pt.Bytes += fi.Size()
			}
		}
		return nil
	})
	return pt
}

func (s *Service) Versions(ctx context.Context, req model.VersionsRequest) (model.VersionsView, error) {
	p, err := s.pool(ctx, req.Pool)
	if err != nil {
		return model.VersionsView{}, err
	}
	rel, err := poolRel(p, req.Path)
	if err != nil {
		return model.VersionsView{}, model.WithKind(model.KindUsage, err)
	}
	return find(ctx, s.lookup, p, rel)
}

// finder gathers what is known of the versions of rel. hubErr is why the hub's
// are not among them (nil if they are, or no hub is set up), for callers that
// must not go on without them; for the others it is also a note.
type finder func(ctx context.Context, p model.BackupPool, rel string) (v model.VersionsView, hubErr, err error)

// lookup is everything this device can tell about rel: its own versions, its
// backup and, if it keeps no backup itself, the hub's (spec §7a.4), which is
// asked for them.
func (s *Service) lookup(ctx context.Context, p model.BackupPool, rel string) (model.VersionsView, error, error) {
	v, err := s.local(p, rel)
	if err != nil || s.hasBackup(p.ID) || s.remoteTarget() == "" {
		return v, nil, err
	}
	answer, err := s.askList(ctx, model.RemoteRequest{Op: "versions", Pool: p.ID, Path: rel})
	if errors.Is(err, ErrNoHub) {
		return v, nil, nil
	}
	// A hub is set up: instead of the hint to set one up, what it said.
	v.Notes = slices.DeleteFunc(v.Notes, func(n string) bool { return n == noHubNote })
	if err != nil {
		v.Notes = append(v.Notes, err.Error())
		v.HubUnknown = hubUnknown(err).Error()
		return v, err, nil
	}
	var hv model.VersionsView
	if err := json.Unmarshal(answer, &hv); err != nil {
		herr := fmt.Errorf("the hub answered nonsense: %v", err)
		v.Notes = append(v.Notes, herr.Error())
		v.HubUnknown = hubUnknown(herr).Error()
		return v, herr, nil
	}
	for _, n := range hv.Notes {
		v.Notes = append(v.Notes, "hub: "+n)
	}
	// Only what the hub may contribute: its kept versions and its backups.
	files := slices.DeleteFunc(hv.Files, func(f model.FileVersion) bool { return f.Source != model.SourceHub && f.Source != model.SourceBackup })
	points := slices.DeleteFunc(hv.Points, func(pt model.FolderPoint) bool { return pt.Source != model.SourceBackup })
	addHubVersions(&v, hv.Kind == model.KindDir, files, points)
	return v, nil, nil
}

// addHubVersions adds what the hub has of a path to what is known here.
func addHubVersions(v *model.VersionsView, dir bool, files []model.FileVersion, points []model.FolderPoint) {
	switch {
	case dir || v.Kind == model.KindDir:
		v.Kind, v.Files = model.KindDir, []model.FileVersion{}
		v.Points = append(v.Points, points...)
		slices.SortStableFunc(v.Points, func(a, b model.FolderPoint) int { return b.Time.Compare(a.Time) })
	case len(files) > 0:
		v.Kind, v.Points = model.KindFile, []model.FolderPoint{}
		v.Files = append(v.Files, files...)
		Sort(v.Files)
	}
}

// find is look, trying rel's other Unicode normalization form (see
// unicode.go) when rel itself is unknown everywhere.
func find(ctx context.Context, look finder, p model.BackupPool, rel string) (model.VersionsView, error) {
	v, _, err := look(ctx, p, rel)
	if err != nil || v.Kind != model.KindMissing {
		return v, err
	}
	for _, f := range otherForms(rel) {
		if w, _, err := look(ctx, p, f); err == nil && w.Kind != model.KindMissing {
			return w, nil
		}
	}
	return v, nil
}

// spelling is rel as the pool stores it: rel, or its other normalization
// form if only that one is known.
func spelling(ctx context.Context, look finder, p model.BackupPool, rel string) (string, error) {
	if len(otherForms(rel)) == 0 {
		return rel, nil
	}
	v, err := find(ctx, look, p, rel)
	if err != nil {
		return "", err
	}
	return v.Path, nil
}

// notBrought names a path of a request that brings nothing.
func notBrought(rel, why string) model.SkippedEntry { return model.SkippedEntry{Path: rel, Text: why} }

// group is one source of a restore: everything from one archive, or the
// local files to pack into a tar. An archive or a hub gives everything at or
// below paths, local entries come under their own names.
type group struct {
	archive    string       // backup:<archive> of this device
	hubVersion string       // a version the hub exports (hub:… or backup:…)
	paths      []string     // for an archive or the hub
	local      []localEntry // for current/local versions
	label      string
	file       bool // --at chose a file among them, which this device could have
}

func (g group) hasFile() bool { return g.file }

func overlap(ps []string) bool {
	for i, a := range ps {
		for j, b := range ps {
			if i != j && (a == b || a == "" || strings.HasPrefix(b, a+"/")) {
				return true
			}
		}
	}
	return false
}

// Restore brings back one version, or what was there at a time. It is tied to
// ctx; see RestoreStart for one that is not.
func (s *Service) Restore(ctx context.Context, req model.RestoreRequest) (model.RestoreSummary, error) {
	nothing := model.RestoreSummary{Skipped: []string{}, SkippedEntries: []model.SkippedEntry{}}
	p, err := s.pool(ctx, req.Pool)
	if err != nil {
		return nothing, err
	}
	if !s.jobs.enter(p.ID) {
		return nothing, errRestoring
	}
	defer s.jobs.leave(p.ID)
	return s.restore(ctx, p, req, nil)
}

// restorePaths checks what a request tells by itself, and returns its paths
// below the pool folder.
func restorePaths(p model.BackupPool, req model.RestoreRequest) ([]string, error) {
	usage := func(f string, a ...any) ([]string, error) {
		return nil, model.Errorf(model.KindUsage, f, a...)
	}
	switch {
	case len(req.Paths) == 0:
		return usage("name at least one path to restore")
	case (req.Version == "") == (req.At == nil):
		return usage("give exactly one of --at and --version")
	case req.InPlace && req.To != "":
		return usage("--to and --in-place exclude each other")
	case req.Beside && (req.InPlace || req.To != ""):
		return usage("a copy beside the original excludes --to and --in-place")
	case req.Beside && len(req.Paths) != 1:
		return usage("a copy beside the original is made of exactly one file or folder")
	case req.Beside && req.Version == "":
		return usage("a copy beside the original needs --version")
	case req.InPlace && req.Version == model.SourceCurrent:
		return usage("restoring the current state in place changes nothing")
	case req.To != "" && !filepath.IsAbs(req.To):
		return usage("the target %s must be an absolute path", req.To)
	}
	var rels []string
	for _, x := range req.Paths {
		rel, err := poolRel(p, x)
		if err != nil {
			return usage("%s: %v", x, err)
		}
		rels = append(rels, rel)
	}
	if req.NewFolder && req.To == "" {
		return usage("a new folder needs --to")
	}
	if len(rels) > 1 && slices.Contains(rels, "") {
		return usage("the pool root (.) must be the only path to restore")
	}
	if req.Beside && rels[0] == "" {
		return usage("the whole pool cannot be copied beside itself")
	}
	return rels, nil
}

// choose decides where each path of a request comes from, see plan. look must
// not be nil.
func (s *Service) choose(ctx context.Context, p model.BackupPool, req model.RestoreRequest, look finder) ([]group, time.Time, []model.SkippedEntry, error) {
	rels, err := restorePaths(p, req)
	if err != nil {
		return nil, time.Time{}, nil, err
	}
	for i, rel := range rels {
		if rels[i], err = spelling(ctx, look, p, rel); err != nil {
			return nil, time.Time{}, nil, err
		}
	}
	if overlap(rels) {
		return nil, time.Time{}, nil, model.Errorf(model.KindUsage, "paths overlap; name each file or folder once")
	}
	return s.plan(ctx, p, rels, req, look)
}

// restore does what Restore says. written, if not nil, counts the files as they
// are written.
func (s *Service) restore(ctx context.Context, p model.BackupPool, req model.RestoreRequest, written *atomic.Int64) (sum model.RestoreSummary, err error) {
	defer func() {
		if sum.Skipped == nil { // also with an error it is a list
			sum.Skipped = []string{}
		}
		if sum.SkippedEntries == nil {
			sum.SkippedEntries = []model.SkippedEntry{}
		}
	}()
	if needsFolder(req) {
		if err := folderThere(p); err != nil {
			return model.RestoreSummary{}, err
		}
	}
	look := s.lookup
	if req.Version != "" { // it says where to go, the hub need not be asked first
		look = s.listedFirst
	}
	groups, when, skipped, err := s.choose(ctx, p, req, look)
	if err != nil {
		return model.RestoreSummary{}, err
	}
	if req.Beside {
		return s.restoreBeside(ctx, p, groups[0], s.stateTime(ctx, p, req.Version, when), written)
	}
	target, made, err := s.target(ctx, p, req, when)
	if err != nil {
		return model.RestoreSummary{}, err
	}
	if err := s.checkSpace(ctx, p, groups, target, req.InPlace); err != nil {
		removeEmpty(made)
		return model.RestoreSummary{}, err
	}
	total := model.RestoreSummary{Target: target, PoolFolderMissing: req.At != nil && slices.ContainsFunc(groups, group.hasFile) && unseen(p)}
	total.Skip(len(skipped), skipped...)
	var created func(rel string, dir bool)
	if req.InPlace {
		created = s.broughtBack(ctx, p.ID)
		defer func() { s.copied.ended(p.ID, s.d.Now()) }()
	}
	var labels []string
	for _, g := range groups {
		sum, err := s.runGroup(ctx, p, g, func(r io.Reader, opt ExtractOptions) (model.RestoreSummary, error) {
			if req.InPlace { // finding out what to write can take long
				if err := folderThere(p); err != nil {
					return model.RestoreSummary{}, err
				}
			}
			opt.InPlace, opt.written, opt.created = req.InPlace, written, created
			return Extract(r, target, opt)
		})
		total.Files += sum.Files
		total.Dirs += sum.Dirs
		total.Links += sum.Links
		total.Replaced += sum.Replaced
		total.Unchanged += sum.Unchanged
		total.Bytes += sum.Bytes
		total.Skip(sum.SkippedCount(), sum.SkippedEntries...)
		labels = append(labels, g.label)
		total.Source = strings.Join(labels, ", ")
		if err != nil {
			removeEmpty(made)
			if n := total.Files + total.Links; req.InPlace && n > 0 {
				err = brokenOff(err, n)
			}
			return total, err
		}
	}
	s.d.Log.Info("restored", "pool", p.Name, "target", target, "source", total.Source, "files", total.Files, "replaced", total.Replaced, "unchanged", total.Unchanged)
	return total, nil
}

// unseen reports that nothing in the pool folder could be looked at: it is not
// there, or is the empty folder of a disk that is not mounted. Without only the
// marker the files are found all the same.
func unseen(p model.BackupPool) bool {
	if folderThere(p) == nil {
		return false
	}
	es, err := os.ReadDir(p.Path)
	return err != nil || len(es) == 0
}

// brokenOff adds to err that n files are restored already: what is the same
// version is not written once more.
func brokenOff(err error, n int) error {
	were := "files were"
	if n == 1 {
		were = "file was"
	}
	msg := fmt.Errorf("%w; %d %s already restored; run it again to finish", err, n, were)
	return model.WithCode(model.KindOf(err), model.CodeOf(err), brokenOffError{msg, err})
}

// brokenOffError is the text of brokenOff; cause is what it adds to.
type brokenOffError struct {
	error
	cause error
}

func (e brokenOffError) Unwrap() error { return e.cause }

// runGroup streams one group through extract (Extract, with options that pick
// what belongs to the group), until ctx ends. The producer (borg's export
// or the local tar) writes into a pipe; after Extract has read the end
// marker the rest (borg's padding) is read too, so the producer can finish,
// and its error reaches the restore through the pipe.
func (s *Service) runGroup(ctx context.Context, p model.BackupPool, g group, extract func(io.Reader, ExtractOptions) (model.RestoreSummary, error)) (model.RestoreSummary, error) {
	pr, pw := io.Pipe()
	// Not every producer looks at ctx: the restore ends with it all the same.
	defer context.AfterFunc(ctx, func() { pw.CloseWithError(ctx.Err()) })()
	done := make(chan error, 1)
	var localSkipped []model.SkippedEntry // written before done is sent
	go func() {
		var err error
		switch {
		case g.hubVersion != "":
			// The pool root goes as [""] (F12); the hub exports it whole.
			err = s.hub(ctx, model.RemoteRequest{Op: "export", Pool: p.ID, Version: g.hubVersion, Paths: g.paths}, pw)
			if errors.Is(err, model.ErrHubUnreachable) {
				err = model.WithCode(model.KindConflict, model.CodeHubUnreachable, err)
			}
		case g.archive != "":
			var paths []string
			if !slices.Contains(g.paths, "") {
				paths = g.paths
			}
			err = s.d.Backup.Export(ctx, p.ID, g.archive, paths, pw)
		default:
			var root *os.Root
			if root, err = os.OpenRoot(p.Path); err == nil {
				localSkipped, err = writeLocalTar(pw, root, g.local)
				root.Close()
			}
		}
		pw.CloseWithError(err)
		done <- err
	}()
	only := slices.Clone(g.paths)
	for _, e := range g.local {
		only = append(only, e.name)
	}
	opt := ExtractOptions{Now: s.d.Now()}
	if !slices.Contains(only, "") {
		opt.Only = func(rel string) bool {
			return slices.ContainsFunc(only, func(o string) bool { return rel == o || strings.HasPrefix(rel, o+"/") })
		}
	}
	sum, err := extract(untilDone{ctx, pr}, opt)
	if err == nil {
		if _, derr := io.Copy(io.Discard, io.LimitReader(pr, drainLimit)); derr != nil {
			err = derr
		}
	}
	pr.CloseWithError(errRestoreEnded)
	var perr error
	select {
	case perr = <-done:
	case <-ctx.Done():
		select {
		case perr = <-done:
		case <-time.After(producerGrace): // localSkipped is not ours yet
			if err == nil {
				err = ctx.Err()
			}
			return sum, err
		}
	}
	// What could not be read here, or was replaced while it was read, is named
	// like everything else that is left out. That does not stop a copy beside
	// either: the rest is worth having. (A file that shrinks while it is read
	// breaks the stream.)
	all := model.RestoreSummary{Skipped: []string{}, SkippedEntries: []model.SkippedEntry{}}
	all.Skip(len(localSkipped), localSkipped...)
	all.Skip(sum.SkippedCount(), sum.SkippedEntries...)
	sum.Skipped, sum.SkippedTotal, sum.SkippedEntries = all.Skipped, all.SkippedTotal, all.SkippedEntries
	// The producer's error is the cause when the stream broke because of it.
	if perr != nil && (err == nil || errors.Is(err, perr)) {
		err = perr
	}
	return sum, err
}

// producerGrace is how long a restore whose ctx has ended waits for the end of
// what gives it the data: borg may need a while to stop. A var for tests.
var producerGrace = 3 * time.Second

// untilDone is r until ctx ends: not every producer looks at ctx.
type untilDone struct {
	ctx context.Context
	r   io.Reader
}

func (u untilDone) Read(b []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	return u.r.Read(b)
}

// targetDir is the folder of a restore (spec §7a.5): the pool itself, --to (new
// or empty), or the restore folder, in which target makes a new one. A target
// that is not the pool must lie outside of all pools (it would sync, and a
// restore of the current state would copy into itself). It may not exist yet,
// and must not with NewFolder.
func (s *Service) targetDir(ctx context.Context, p model.BackupPool, req model.RestoreRequest) (string, error) {
	if req.InPlace || req.Beside {
		return p.Path, nil
	}
	if req.To == "" {
		if s.d.RestoreDir == "" {
			return "", model.Errorf(model.KindUsage, "no restore folder is configured; name one with --to")
		}
		if _, inside := within(p.Path, s.d.RestoreDir); inside {
			return "", model.ErrorWithCode(model.KindUsage, model.CodeInsidePool, "the restore folder %s lies inside the pool; name a target outside it with --to", s.d.RestoreDir)
		}
		if other, err := s.poolAround(ctx, s.d.RestoreDir); err != nil {
			return "", err
		} else if other != "" {
			return "", model.ErrorWithCode(model.KindUsage, model.CodeInsidePool, "the restore folder %s lies inside the pool %q, whose devices would all get the copy; name a target outside of all pools with --to", s.d.RestoreDir, other)
		}
		return s.d.RestoreDir, nil
	}
	to := filepath.Clean(req.To)
	if _, inside := within(p.Path, to); inside {
		return "", model.ErrorWithCode(model.KindUsage, model.CodeInsidePool, "restore target must be outside the pool; use --in-place to write into the pool")
	}
	if other, err := s.poolAround(ctx, to); err != nil {
		return "", err
	} else if other != "" {
		return "", model.ErrorWithCode(model.KindUsage, model.CodeInsidePool, "the target %s lies inside the pool %q, whose devices would all get the copy; name one outside of all pools", to, other)
	}
	if req.NewFolder {
		if _, err := os.Lstat(to); err == nil {
			return "", targetExists(to)
		}
	}
	fi, err := os.Stat(to)
	switch {
	case err == nil && !fi.IsDir():
		return "", model.Errorf(model.KindUsage, "target %s is not a folder", to)
	case err == nil:
		es, err := os.ReadDir(to)
		if err != nil {
			return "", ofTarget(err)
		}
		if len(es) > 0 {
			return "", model.Errorf(model.KindUsage, "target %s is not empty", to)
		}
		return to, nil
	case !errors.Is(err, fs.ErrNotExist):
		return "", ofTarget(err)
	}
	if link := danglingLink(to); link != "" {
		return "", model.Errorf(model.KindUsage, "target %s: %s is a symlink to a missing folder", to, link)
	}
	return to, nil
}

// poolAround is the name of the pool, member or not yet, in whose folder dir is
// or would be; "" if in none.
func (s *Service) poolAround(ctx context.Context, dir string) (string, error) {
	ps, err := s.backupPools(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range ps {
		if p.Path == "" {
			continue
		}
		if _, inside := within(p.Path, dir); inside {
			return p.Name, nil
		}
	}
	return "", nil
}

func targetExists(to string) error {
	return model.ErrorWithCode(model.KindConflict, model.CodeTargetExists, "%s exists already", to)
}

// ofTarget gives an error of the folder to restore into its code.
func ofTarget(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return model.WithCode(model.KindOf(err), model.CodeNoPermission, err)
	}
	return err
}

// typed is the time as somebody typed it: one to the minute stands for the whole
// minute, and is sent as its last nanosecond.
func typed(t time.Time) time.Time {
	if isWholeMinute(t) {
		return t.Add(time.Nanosecond - time.Minute)
	}
	return t
}

func isWholeMinute(t time.Time) bool {
	return t.Second() == 59 && t.Nanosecond() == 999_999_999
}

// TimeText writes the time of a restore as it was typed, in local time.
func TimeText(t time.Time) string {
	if isWholeMinute(t) {
		return t.Local().Format("2006-01-02 15:04")
	}
	return t.Local().Format(time.DateTime)
}

// target makes targetDir ready to restore into; without --to and in place it is
// a new folder <RestoreDir>/<pool>-<time>. made are the folders the restore
// created, deepest first.
func (s *Service) target(ctx context.Context, p model.BackupPool, req model.RestoreRequest, when time.Time) (dir string, made []string, err error) {
	if dir, err = s.targetDir(ctx, p, req); err != nil || req.InPlace {
		return dir, nil, err
	}
	if made, err = makeFolder(dir, missingFolders(dir), req.NewFolder); err != nil {
		removeEmpty(made)
		return "", nil, ofTarget(err)
	}
	if req.To != "" {
		return dir, made, nil
	}
	base := filepath.Join(s.d.RestoreDir, strings.ReplaceAll(p.Name, "/", "_")+"-"+typed(when).Local().Format("2006-01-02T15-04-05"))
	for i := 1; i <= 100; i++ {
		t := base
		if i > 1 {
			t = fmt.Sprintf("%s-%d", base, i)
		}
		err := os.Mkdir(t, 0o700)
		if err == nil {
			return t, append([]string{t}, made...), nil
		}
		if !errors.Is(err, fs.ErrExist) {
			removeEmpty(made)
			return "", nil, ofTarget(err)
		}
	}
	removeEmpty(made)
	return "", nil, model.Errorf(model.KindConflict, "no free restore folder %s-<n>", base)
}

// makeFolder makes dir and the folders above it that are missing. With isNew it
// fails if dir is there by now, and takes it out of missing: it is somebody
// else's, and not to be removed.
func makeFolder(dir string, missing []string, isNew bool) ([]string, error) {
	if !isNew {
		return missing, os.MkdirAll(dir, 0o700)
	}
	err := os.MkdirAll(filepath.Dir(dir), 0o700)
	if err == nil {
		err = os.Mkdir(dir, 0o700)
	}
	if errors.Is(err, fs.ErrExist) {
		return slices.DeleteFunc(missing, func(d string) bool { return d == dir }), targetExists(dir)
	}
	return missing, err
}

// missingFolders lists the folders of dir (absolute, clean) that do not
// exist yet, deepest first.
func missingFolders(dir string) []string {
	var out []string
	for p := dir; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) || p == filepath.Dir(p) {
			return out
		}
		out = append(out, p)
	}
}

// danglingLink returns the nearest existing name on the way to dir if it is
// a symlink whose target is missing ("" otherwise).
func danglingLink(dir string) string {
	for p := dir; p != filepath.Dir(p); p = filepath.Dir(p) {
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
				return p
			}
		}
		return ""
	}
	return ""
}

// removeEmpty removes the folders (deepest first) as far as they are empty.
func removeEmpty(dirs []string) {
	for _, d := range dirs {
		_ = os.Remove(d)
	}
}

// plan decides where each path comes from (spec §7a.5): this device's
// files, its own backup or the hub (spec §7a.6). It returns the
// groups, the time that names the default target, and the paths it leaves
// out (with the reason). look finds the version for a time. The hub side
// (ServeExport), which has no such request, plans with nil and without the
// hub, so a request is never passed on to a hub of the hub.
func (s *Service) plan(ctx context.Context, p model.BackupPool, rels []string, req model.RestoreRequest, look finder) ([]group, time.Time, []model.SkippedEntry, error) {
	skipped := []model.SkippedEntry{}
	byKey := map[string]int{} // "archive:<a>" or "hub:<version>" -> index in groups
	var groups []group
	aFile := false // set once --at has chosen a version of a file
	add := func(key string, g group, rel string) {
		g.file = aFile
		if i, ok := byKey[key]; ok {
			groups[i].file = groups[i].file || aFile
			groups[i].paths = append(groups[i].paths, rel)
			return
		}
		byKey[key] = len(groups)
		g.paths = []string{rel}
		groups = append(groups, g)
	}
	addArchive := func(a, rel string) {
		add("archive:"+a, group{archive: a, label: model.SourceBackup + ":" + a}, rel)
	}
	addHub := func(version, rel string) {
		add("hub:"+version, group{hubVersion: version, label: version + " (hub)"}, rel)
	}
	hub := look != nil && s.remoteTarget() != ""
	when := s.d.Now()
	if req.At != nil {
		when = *req.At
	}
	fail := func(err error) ([]group, time.Time, []model.SkippedEntry, error) { return nil, when, nil, err }
	src, id, _ := strings.Cut(req.Version, ":")
	switch {
	case req.Version == model.SourceCurrent:
		var es []localEntry
		for _, rel := range rels {
			if err := s.inPool(p, rel); err != nil {
				return fail(err)
			}
			es = append(es, localEntry{src: rel, name: rel})
		}
		return []group{{local: es, label: model.SourceCurrent}}, when, skipped, nil
	case src == model.SourceLocal:
		if len(rels) != 1 {
			return fail(model.Errorf(model.KindUsage, "a local version belongs to exactly one file"))
		}
		name, at, ok := versionTarget(id, rels[0])
		if _, err := CleanRel(id); err != nil || !ok {
			return fail(model.Errorf(model.KindUsage, "%s is not a version of %s", req.Version, rels[0]))
		}
		src := path.Join(".stversions", id)
		lstat := poolLstat(p)
		err := realParents(lstat, src)
		var fi fs.FileInfo
		if err == nil {
			fi, err = lstat(src)
		}
		if isMissing(err) || errors.Is(err, errBehindLink) || (err == nil && fi.IsDir()) {
			return fail(model.Errorf(model.KindNotFound, "version %s not found (see blackup pool versions)", req.Version))
		} else if err != nil {
			return fail(err)
		}
		return []group{{local: []localEntry{{src: src, name: name}}, label: req.Version}}, at, skipped, nil
	case src == model.SourceHub:
		if !hub {
			return fail(model.WithKind(model.KindUsage, ErrNoHub))
		}
		if len(rels) != 1 {
			return fail(model.Errorf(model.KindUsage, "a hub version belongs to exactly one file"))
		}
		name, at, ok := hubVersionTarget(id, rels[0])
		if !ok {
			return fail(model.Errorf(model.KindUsage, "%s is not a version of %s", req.Version, rels[0]))
		}
		addHub(req.Version, name)
		return groups, at, skipped, nil
	case src == model.SourceBackup && !s.hasBackup(p.ID):
		if !hub {
			return fail(model.Errorf(model.KindUsage, "this device keeps no backup of %q and asks no hub (blackup backup remote set <hub>)", p.Name))
		}
		// The hub checks the archive and the paths; it is not asked for a
		// list first.
		for _, rel := range rels {
			addHub(req.Version, rel)
		}
		if t, ok := archiveTime(id); ok {
			when = t
		}
		return groups, when, skipped, nil
	case src == model.SourceBackup:
		a, err := s.archive(p, id)
		if err != nil {
			return fail(err)
		}
		has := s.inArchive(p, id)
		for _, rel := range rels {
			if has != nil && !has(rel) {
				skipped = append(skipped, notBrought(rel, "not in "+req.Version))
				continue
			}
			addArchive(id, rel)
		}
		if len(groups) == 0 {
			return fail(model.Errorf(model.KindNotFound, "%s is not in %s", strings.Join(rels, ", "), req.Version))
		}
		return groups, a.Time, skipped, nil
	case req.Version != "":
		return fail(model.Errorf(model.KindUsage, "unknown version %q (see blackup pool versions)", req.Version))
	}
	notAt := func(rel string) error {
		return model.Errorf(model.KindNotFound, "no version of %s at or before %s", orRoot(rel), TimeText(*req.At))
	}
	var local []localEntry
	for _, rel := range rels {
		v, hubErr, err := look(ctx, p, rel)
		if err != nil {
			return fail(err)
		}
		if hubErr != nil {
			// Without the hub's list, --at could pick an older version of
			// this device than the hub has (I1): refuse instead.
			return fail(hubUnknown(hubErr))
		}
		f, ok := PickVersion(v, *req.At)
		if !ok {
			return fail(notAt(rel))
		}
		if v.Kind == model.KindDir {
			if s.hasBackup(p.ID) {
				addArchive(strings.TrimPrefix(f.ID, model.SourceBackup+":"), rel)
			} else {
				addHub(f.ID, rel) // only the hub's points are listed then
			}
			continue
		}
		aFile = true // only a file is ever taken from this device's versions
		switch {
		case f.Source == model.SourceBackup && s.hasBackup(p.ID):
			addArchive(strings.TrimPrefix(f.ID, model.SourceBackup+":"), rel)
		case f.Source == model.SourceBackup || f.Source == model.SourceHub:
			addHub(f.ID, rel) // listed by the hub (view asks it only then)
		case f.Source == model.SourceCurrent:
			if req.InPlace {
				skipped = append(skipped, notBrought(rel, "already the current state"))
				continue
			}
			local = append(local, localEntry{src: rel, name: rel})
		case f.Source == model.SourceLocal:
			local = append(local, localEntry{src: path.Join(".stversions", strings.TrimPrefix(f.ID, model.SourceLocal+":")), name: rel})
		default:
			return fail(model.Errorf(model.KindUsage, "%s cannot be restored on this device", f.ID))
		}
	}
	if len(local) > 0 {
		groups = append(groups, group{local: local, label: "this device"})
	}
	return groups, when, skipped, nil
}

// versionTarget checks that the kept version id (its path below
// .stversions) is a version of rel, or of a conflict copy of rel that a
// resolve kept under the copy's own name, and returns the path it is
// restored to (rel, or the copy's path) and when it was kept.
func versionTarget(id, rel string) (string, time.Time, bool) {
	orig, at, ok := ParseVersionName(path.Base(id))
	if !ok || toNFD(path.Dir(id)) != toNFD(path.Dir(rel)) {
		return "", time.Time{}, false
	}
	if toNFD(orig) == toNFD(path.Base(rel)) {
		return rel, at, true
	}
	if current, _, isCopy := syncname.Conflict(orig); isCopy && toNFD(current) == toNFD(path.Base(rel)) {
		return path.Join(path.Dir(rel), orig), at, true
	}
	return "", time.Time{}, false
}

// hubVersionTarget is versionTarget for a version of the hub, whose id must
// also be a clean path.
func hubVersionTarget(id, rel string) (string, time.Time, bool) {
	if c, err := CleanRel(id); err != nil || c != id {
		return "", time.Time{}, false
	}
	return versionTarget(id, rel)
}

// poolLstat looks at a pool-relative path without following its last name.
func poolLstat(p model.BackupPool) func(string) (fs.FileInfo, error) {
	return func(rel string) (fs.FileInfo, error) {
		return os.Lstat(filepath.Join(p.Path, filepath.FromSlash(rel)))
	}
}

// inPool checks that rel exists now as part of the pool's own tree (not
// behind a symlinked folder).
func (s *Service) inPool(p model.BackupPool, rel string) error {
	lstat := poolLstat(p)
	err := realParents(lstat, rel)
	if err == nil && rel != "" {
		_, err = lstat(rel)
	}
	switch {
	case errors.Is(err, errBehindLink):
		return model.Errorf(model.KindUsage, "%v; name the path inside the pool instead", err)
	case isMissing(err):
		return model.Errorf(model.KindNotFound, "%s does not exist now", orRoot(rel))
	}
	return err
}

// archive finds an archive of the pool in the index.
func (s *Service) archive(p model.BackupPool, name string) (borg.Archive, error) {
	as, err := s.d.Backup.IndexedArchives(p.ID)
	if err != nil {
		return borg.Archive{}, err
	}
	for _, a := range as {
		if a.Name == name {
			return a, nil
		}
	}
	return borg.Archive{}, model.ErrorWithCode(model.KindNotFound, model.CodeStateGone, "backup %q of pool %s not found (see blackup pool versions)", name, p.Name)
}

// inArchive reports which paths the archive holds, or nil if its items are
// not in the index (then the export decides).
func (s *Service) inArchive(p model.BackupPool, name string) func(rel string) bool {
	its, err := s.d.Backup.IndexedItems(p.ID, name)
	if err != nil {
		return nil
	}
	return func(rel string) bool {
		return rel == "" || slices.ContainsFunc(its, func(it borg.Item) bool { return it.Path == rel || strings.HasPrefix(it.Path, rel+"/") })
	}
}

func orRoot(rel string) string {
	if rel == "" {
		return "."
	}
	return rel
}
