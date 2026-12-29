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
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/capped"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// Pools lists the pools of this device (pool.Manager).
type Pools interface {
	BackupPools(ctx context.Context) ([]model.BackupPool, error)
}

// Archives is this device's backup (backup.Manager): the archive index and
// export-tar.
type Archives interface {
	HasBackup(poolID string) bool
	IndexedArchives(poolID string) ([]borg.Archive, error)
	IndexedItems(poolID, archive string) ([]borg.Item, error)
	Export(ctx context.Context, poolID, archive string, paths []string, w io.Writer) error
}

type Deps struct {
	Pools      Pools
	Backup     Archives // nil: this device keeps no backup
	RestoreDir string
	Now        func() time.Time
	Log        *slog.Logger

	// Asking a hub (spec §7a.6): Self is this device's ID, DeviceName its
	// name (for the key comment), RemoteDir holds remote.json, KeyFile is
	// the restore key. KeyGen creates the key (nil: ssh-keygen).
	Self       string
	DeviceName string
	RemoteDir  string
	KeyFile    string
	KeyGen     func(ctx context.Context, keyFile, comment string) error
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
	s := &Service{d: d, poolsTimeout: poolsTimeout}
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
	return CleanRel(in)
}

// within returns p relative to root if p lies inside root, also when one of
// them is reached through a symlink (e.g. /home -> /var/home).
func within(root, p string) (string, bool) {
	roots := []string{filepath.Clean(root)}
	if r, err := filepath.EvalSymlinks(root); err == nil {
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
// (the rest may be deleted: that is what restores are for).
func evalExisting(p string) (string, bool) {
	p, rest := filepath.Clean(p), ""
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest), true
		}
		parent := filepath.Dir(p)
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
		as, err := s.d.Backup.IndexedArchives(p.ID)
		if err != nil {
			return v, err
		}
		files, points, dir, ferr := FromArchives(as, func(a string) ([]borg.Item, error) { return s.d.Backup.IndexedItems(p.ID, a) }, rel)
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
	return s.find(ctx, p, rel)
}

// view is everything this device can tell about rel: its own versions, its
// backup and, if it keeps no backup itself, the hub's (spec §7a.4). A hub
// that cannot be asked is a note; the local versions come all the same.
func (s *Service) view(ctx context.Context, p model.BackupPool, rel string) (model.VersionsView, error) {
	v, _, err := s.lookup(ctx, p, rel)
	return v, err
}

// lookup is view that also returns why the hub could not be asked (nil if
// it answered or no hub is set up), for callers that must not go on
// without the hub's versions.
func (s *Service) lookup(ctx context.Context, p model.BackupPool, rel string) (model.VersionsView, error, error) {
	v, err := s.local(p, rel)
	if err != nil || s.hasBackup(p.ID) || s.remoteTarget() == "" {
		return v, nil, err
	}
	buf := capped.New(maxHubAnswer)
	hctx, cancel := context.WithTimeout(ctx, hubListTimeout)
	err = s.hub(hctx, model.RemoteRequest{Op: "versions", Pool: p.ID, Path: rel}, buf)
	if err != nil && ctx.Err() == nil && errors.Is(hctx.Err(), context.DeadlineExceeded) {
		err = slowHub() // reached, but too slow: not "not reachable"
	}
	cancel()
	if errors.Is(err, ErrNoHub) {
		return v, nil, nil
	}
	// A hub is set up: instead of the hint to set one up, what it said.
	v.Notes = slices.DeleteFunc(v.Notes, func(n string) bool { return n == noHubNote })
	if err != nil {
		v.Notes = append(v.Notes, err.Error())
		return v, err, nil
	}
	var hv model.VersionsView
	if err := json.Unmarshal(buf.Bytes(), &hv); err != nil {
		herr := fmt.Errorf("the hub answered nonsense: %v", err)
		v.Notes = append(v.Notes, herr.Error())
		return v, herr, nil
	}
	for _, n := range hv.Notes {
		v.Notes = append(v.Notes, "hub: "+n)
	}
	// Only what the hub may contribute: its kept versions and its backups.
	files := slices.DeleteFunc(hv.Files, func(f model.FileVersion) bool { return f.Source != model.SourceHub && f.Source != model.SourceBackup })
	points := slices.DeleteFunc(hv.Points, func(pt model.FolderPoint) bool { return pt.Source != model.SourceBackup })
	switch {
	case hv.Kind == model.KindDir || v.Kind == model.KindDir:
		v.Kind, v.Files = model.KindDir, []model.FileVersion{}
		v.Points = append(v.Points, points...)
		slices.SortStableFunc(v.Points, func(a, b model.FolderPoint) int { return b.Time.Compare(a.Time) })
	case len(files) > 0:
		v.Kind, v.Points = model.KindFile, []model.FolderPoint{}
		v.Files = append(v.Files, files...)
		Sort(v.Files)
	}
	return v, nil, nil
}

// find is view, trying rel's other Unicode normalization form (see
// unicode.go) when rel itself is unknown everywhere.
func (s *Service) find(ctx context.Context, p model.BackupPool, rel string) (model.VersionsView, error) {
	v, err := s.view(ctx, p, rel)
	if err != nil || v.Kind != model.KindMissing {
		return v, err
	}
	for _, f := range otherForms(rel) {
		if w, err := s.view(ctx, p, f); err == nil && w.Kind != model.KindMissing {
			return w, nil
		}
	}
	return v, nil
}

// spelling is rel as the pool stores it: rel, or its other normalization
// form if only that one is known.
func (s *Service) spelling(ctx context.Context, p model.BackupPool, rel string) (string, error) {
	if len(otherForms(rel)) == 0 {
		return rel, nil
	}
	v, err := s.find(ctx, p, rel)
	if err != nil {
		return "", err
	}
	return v.Path, nil
}

// group is one source of a restore: everything from one archive, or the
// local files to pack into a tar.
type group struct {
	archive    string       // backup:<archive> of this device
	hubVersion string       // a version the hub exports (hub:… or backup:…)
	paths      []string     // for an archive or the hub
	local      []localEntry // for current/local versions
	label      string
}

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

func (s *Service) Restore(ctx context.Context, req model.RestoreRequest) (model.RestoreSummary, error) {
	usage := func(f string, a ...any) (model.RestoreSummary, error) {
		return model.RestoreSummary{}, model.Errorf(model.KindUsage, f, a...)
	}
	p, err := s.pool(ctx, req.Pool)
	if err != nil {
		return model.RestoreSummary{}, err
	}
	switch {
	case len(req.Paths) == 0:
		return usage("name at least one path to restore")
	case (req.Version == "") == (req.At == nil):
		return usage("give exactly one of --at and --version")
	case req.InPlace && req.To != "":
		return usage("--to and --in-place exclude each other")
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
	if len(rels) > 1 && slices.Contains(rels, "") {
		return usage("the pool root (.) must be the only path to restore")
	}
	for i, rel := range rels {
		if rels[i], err = s.spelling(ctx, p, rel); err != nil {
			return model.RestoreSummary{}, err
		}
	}
	if overlap(rels) {
		return usage("paths overlap; name each file or folder once")
	}
	groups, when, skipped, err := s.plan(ctx, p, rels, req, true)
	if err != nil {
		return model.RestoreSummary{}, err
	}
	target, made, err := s.target(p, req, when)
	if err != nil {
		return model.RestoreSummary{}, err
	}
	total := model.RestoreSummary{Target: target, Skipped: skipped}
	var labels []string
	for _, g := range groups {
		sum, err := s.runGroup(ctx, p, g, target, req.InPlace)
		total.Files += sum.Files
		total.Dirs += sum.Dirs
		total.Links += sum.Links
		total.Replaced += sum.Replaced
		total.Bytes += sum.Bytes
		total.Skipped = append(total.Skipped, sum.Skipped...)
		labels = append(labels, g.label)
		total.Source = strings.Join(labels, ", ")
		if err != nil {
			for _, d := range made {
				_ = os.Remove(d) // only folders that stayed empty
			}
			return total, err
		}
	}
	s.d.Log.Info("restored", "pool", p.Name, "target", target, "source", total.Source, "files", total.Files, "replaced", total.Replaced)
	return total, nil
}

// runGroup streams one group through Extract. The producer (borg's export
// or the local tar) writes into a pipe; after Extract has read the end
// marker the rest (borg's padding) is read too, so the producer can finish,
// and its error reaches the restore through the pipe.
func (s *Service) runGroup(ctx context.Context, p model.BackupPool, g group, target string, inPlace bool) (model.RestoreSummary, error) {
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	var localSkipped []string // written before done is sent
	go func() {
		var err error
		switch {
		case g.hubVersion != "":
			// The pool root goes as [""] (F12); the hub exports it whole.
			err = s.hub(ctx, model.RemoteRequest{Op: "export", Pool: p.ID, Version: g.hubVersion, Paths: g.paths}, pw)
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
	opt := ExtractOptions{InPlace: inPlace, Now: s.d.Now()}
	if !slices.Contains(only, "") {
		opt.Only = func(rel string) bool {
			return slices.ContainsFunc(only, func(o string) bool { return rel == o || strings.HasPrefix(rel, o+"/") })
		}
	}
	sum, err := Extract(pr, target, opt)
	if err == nil {
		if _, derr := io.Copy(io.Discard, io.LimitReader(pr, drainLimit)); derr != nil {
			err = derr
		}
	}
	pr.CloseWithError(errRestoreEnded)
	perr := <-done
	sum.Skipped = append(localSkipped, sum.Skipped...)
	// The producer's error is the cause when the stream broke because of it.
	if perr != nil && (err == nil || errors.Is(err, perr)) {
		err = perr
	}
	return sum, err
}

// target prepares the folder to restore into (spec §7a.5): the pool itself,
// --to (new or empty), or a new folder <RestoreDir>/<pool>-<time>. A target
// that is not the pool must lie outside it (it would sync, and a restore of
// the current state would copy into itself). made are the folders the
// restore created, deepest first.
func (s *Service) target(p model.BackupPool, req model.RestoreRequest, when time.Time) (dir string, made []string, err error) {
	if req.InPlace {
		return p.Path, nil, nil
	}
	if req.To != "" {
		to := filepath.Clean(req.To)
		if _, inside := within(p.Path, to); inside {
			return "", nil, model.Errorf(model.KindUsage, "restore target must be outside the pool; use --in-place to write into the pool")
		}
		fi, err := os.Stat(to)
		switch {
		case err == nil && !fi.IsDir():
			return "", nil, model.Errorf(model.KindUsage, "target %s is not a folder", to)
		case err == nil:
			es, err := os.ReadDir(to)
			if err != nil {
				return "", nil, err
			}
			if len(es) > 0 {
				return "", nil, model.Errorf(model.KindUsage, "target %s is not empty", to)
			}
			return to, nil, nil
		case !errors.Is(err, fs.ErrNotExist):
			return "", nil, err
		}
		if link := danglingLink(to); link != "" {
			return "", nil, model.Errorf(model.KindUsage, "target %s: %s is a symlink to a missing folder", to, link)
		}
		made := missingFolders(to)
		if err := os.MkdirAll(to, 0o700); err != nil {
			removeEmpty(made)
			return "", nil, err
		}
		return to, made, nil
	}
	if s.d.RestoreDir == "" {
		return "", nil, model.Errorf(model.KindUsage, "no restore folder is configured; name one with --to")
	}
	if _, inside := within(p.Path, s.d.RestoreDir); inside {
		return "", nil, model.Errorf(model.KindUsage, "the restore folder %s lies inside the pool; name a target outside it with --to", s.d.RestoreDir)
	}
	made = missingFolders(s.d.RestoreDir)
	if err := os.MkdirAll(s.d.RestoreDir, 0o700); err != nil {
		removeEmpty(made)
		return "", nil, err
	}
	base := filepath.Join(s.d.RestoreDir, strings.ReplaceAll(p.Name, "/", "_")+"-"+when.Local().Format("2006-01-02T15-04-05"))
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
			return "", nil, err
		}
	}
	removeEmpty(made)
	return "", nil, model.Errorf(model.KindConflict, "no free restore folder %s-<n>", base)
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
// files, its own backup or, if useHub, the hub (spec §7a.6). It returns the
// groups, the time that names the default target, and the paths it leaves
// out (with the reason). The hub side (ServeExport) plans without the hub,
// so a request is never passed on to a hub of the hub.
func (s *Service) plan(ctx context.Context, p model.BackupPool, rels []string, req model.RestoreRequest, useHub bool) ([]group, time.Time, []string, error) {
	skipped := []string{}
	byKey := map[string]int{} // "archive:<a>" or "hub:<version>" -> index in groups
	var groups []group
	add := func(key string, g group, rel string) {
		if i, ok := byKey[key]; ok {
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
	hub := useHub && s.remoteTarget() != ""
	when := s.d.Now()
	if req.At != nil {
		when = *req.At
	}
	fail := func(err error) ([]group, time.Time, []string, error) { return nil, when, nil, err }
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
		name, at, ok := versionTarget(id, rels[0])
		if c, err := CleanRel(id); err != nil || c != id || !ok {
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
				skipped = append(skipped, rel+": not in "+req.Version)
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
		return model.Errorf(model.KindNotFound, "no version of %s at or before %s", orRoot(rel), req.At.Local().Format(time.DateTime))
	}
	var local []localEntry
	for _, rel := range rels {
		v, hubErr, err := s.lookup(ctx, p, rel)
		if err != nil {
			return fail(err)
		}
		if hubErr != nil {
			// Without the hub's list, --at could pick an older version of
			// this device than the hub has (I1): refuse instead.
			return fail(hubUnknown(hubErr))
		}
		if v.Kind == model.KindDir {
			// A consistent state of the whole folder: archives only.
			pts := slices.DeleteFunc(slices.Clone(v.Points), func(pt model.FolderPoint) bool { return pt.Source != model.SourceBackup })
			pt, ok := PickPoint(pts, *req.At)
			if !ok {
				return fail(notAt(rel))
			}
			if s.hasBackup(p.ID) {
				addArchive(strings.TrimPrefix(pt.ID, model.SourceBackup+":"), rel)
			} else {
				addHub(pt.ID, rel) // only the hub's points are listed then
			}
			continue
		}
		// A kept conflict copy was never rel's state: --at does not pick it.
		own := slices.DeleteFunc(slices.Clone(v.Files), func(f model.FileVersion) bool { return f.Name != "" })
		f, ok := PickAt(own, *req.At)
		if !ok {
			return fail(notAt(rel))
		}
		switch {
		case f.Source == model.SourceBackup && s.hasBackup(p.ID):
			addArchive(strings.TrimPrefix(f.ID, model.SourceBackup+":"), rel)
		case f.Source == model.SourceBackup || f.Source == model.SourceHub:
			addHub(f.ID, rel) // listed by the hub (view asks it only then)
		case f.Source == model.SourceCurrent:
			if req.InPlace {
				skipped = append(skipped, rel+": already the current state")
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
	return borg.Archive{}, model.Errorf(model.KindNotFound, "backup %q of pool %s not found (see blackup pool versions)", name, p.Name)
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
