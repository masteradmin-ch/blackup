package pool

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/conflict"
	"github.com/masteradmin-ch/blackup/internal/history"
	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/pathguard"
	"github.com/masteradmin-ch/blackup/internal/stats"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/version"
)

const maxNameBytes = invite.MaxNameBytes

// Deps are the collaborators of a Manager.
type Deps struct {
	Self           string
	Config         config.Config
	ConfigPath     string
	Paths          config.Paths
	Store          *store.Store
	Rules          pathguard.Rules
	API            syncthing.API
	Kick           func() // request a reconcile soon
	Now            func() time.Time
	SyncthingState func() model.SyncthingView
	// History is the local change history; nil opens it below
	// Paths.HistoryDir() with the default limits.
	History *history.Store
	// Stats holds the transfer statistics and when members were last in
	// sync; nil loads it from Paths.StatsFile().
	Stats *stats.Store
	// OnConflictsChanged, if set, is called after a resolve request that
	// resolved at least one copy (the daemon refreshes the conflict count).
	OnConflictsChanged func()
	// Pause is the pause as the status shows it, Paused whether this device
	// is paused now: Syncthing is stopped then and asked nothing. ResumedAt
	// is when the last pause ended, zero: never. Ready is why Syncthing
	// cannot be asked although the device is not paused, nil if it can. All
	// nil: never paused.
	Pause     func() model.PauseView
	Paused    func() bool
	ResumedAt func() time.Time
	Ready     func() error
	Log       *slog.Logger
}

// Manager implements all pool use cases and the reconcile cycle (Tick).
// Every public method takes mu, so use cases and Tick never interleave; in
// particular ledger appends and store mutations are serialized, because
// ledger.Ledger.Append is not safe for concurrent use.
type Manager struct {
	mu           sync.Mutex
	d            Deps
	cfg          config.Config
	guard        *Guard
	firstContact map[string]time.Time // joining pool -> first time an inviting device was online
	// joinNudges: joining pool -> nudgeJoin state, while an inviting device
	// offers us the pool's data folder (it has accepted us).
	joinNudges map[string]joinNudge
	warned     map[string]bool // warnings already logged (see Manager.warnOnce)
	// markerSeen: member pool -> whether its .stfolder marker was present
	// at the last Tick; absent = not checked yet (see rescanRecovered).
	markerSeen map[string]bool
	// issues: pool ID -> the problems that currently keep the pool from
	// syncing normally (held, paused, own log behind). Each is logged when
	// it appears and when it goes away (see Manager.views), and all are
	// shown as the pool's error in status.
	issues map[string][]string
	// historyFailed: pools whose last history write failed; the next
	// successful write starts with a gap entry (see appendHistory).
	historyFailed map[string]bool
	// lastSample: when sampleStats last recorded statistics.
	lastSample time.Time
	// lastChange: pool ID -> when a change of its data folder or a history
	// gap was last recorded; started stands in for pools without one, so
	// that a daemon start counts as a change (Phase-3 spec §4.1).
	lastChange map[string]time.Time
	started    time.Time
	// contentWait: pools admitted in this run that still wait for their
	// first content (see awaitingContent).
	contentWait map[string]*contentWait
	// resolving: pool ID -> the lock that runs its conflict resolves one
	// after the other (see Manager.resolveLock).
	resolving map[string]*sync.Mutex
	// syncthingSince is when Syncthing was back after a pause; zero: there
	// was none since the daemon started.
	syncthingSince time.Time
	// deviceStats is Syncthing's last answer, shown while paused.
	deviceStats map[string]syncthing.DeviceStat
	// clearable: the pools whose way may be cleared after this Tick;
	// asideIssues: pool ID -> what could not be moved aside (see clearWay).
	clearable   []store.Pool // nil: not known
	asideIssues map[string][]string
	clear       clearing
}

func NewManager(d Deps) *Manager {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Kick == nil {
		d.Kick = func() {}
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.History == nil {
		d.History = history.Open(d.Paths.HistoryDir(), history.DefaultLimits, d.Now)
	}
	if d.Stats == nil {
		st, err := stats.Load(d.Paths.StatsFile(), d.Now)
		if err != nil { // st is still usable, starting empty
			d.Log.Warn("statistics could not be read, starting fresh", "err", err)
		}
		d.Stats = st
	}
	return &Manager{
		d:             d,
		cfg:           d.Config,
		guard:         NewGuard(GuardConfig{ProbeTimeout: d.Config.JoinProbeTimeout(), BanTime: d.Config.JoinBan()}, d.Now),
		firstContact:  map[string]time.Time{},
		joinNudges:    map[string]joinNudge{},
		warned:        map[string]bool{},
		markerSeen:    map[string]bool{},
		issues:        map[string][]string{},
		historyFailed: map[string]bool{},
		lastChange:    map[string]time.Time{},
		contentWait:   map[string]*contentWait{},
		started:       d.Now(),
		asideIssues:   map[string][]string{},
		clear:         newClearing(d),
	}
}

func (m *Manager) ledger(id string) *ledger.Ledger {
	l := ledger.Open(CtlDir(m.d.Paths.PoolsDir, id), m.d.Self)
	l.Now = m.d.Now
	return l
}

// appendOwn appends an event authored by this device to pool id's ledger
// and raises the pool's own-seq mark in the store. The caller must hold m.mu.
//
// Two checks keep this device from restarting its own log at seq 1 while an
// older, longer copy exists in the pool. Syncthing would treat the restarted
// file as a newer version of the old one and replace the old one on every
// member (ignoreDelete only stops deletions), losing everything this device
// ever recorded there.
//
//   - The own-seq mark (store.Pool.OwnSeq, kept outside the control folder):
//     the ledger refuses any seq at or below it (ledger.ErrOwnLogBehind), for
//     every event type. This catches a deleted or truncated own log.
//   - The own-log gate (ownLogSafe) for a device without a local own log and
//     without a mark, e.g. right after a re-join: its old log from an earlier
//     membership only arrives once Syncthing has synced it back, so the
//     append waits until the control folder is verifiably in sync with a
//     connected member. Once that was seen during a membership, it is
//     remembered (store.Pool.OwnLogVerified, see verifyOwnLog), so a member
//     left alone (e.g. a hub whose peers are offline) can still append.
//
// TypeLeft skips the gate: leaving must always work. A re-joined device that
// leaves before its old log arrived can therefore still restart its log with
// the `left` line (accepted, narrow window; see the spec, §12e). TypeCreated
// starts a brand-new pool without history.
func (m *Manager) appendOwn(ctx context.Context, id string, typ ledger.Type, data any) (ledger.Event, error) {
	l := m.ledger(id)
	p, known := m.d.Store.Get(id)
	l.OwnSeqMark = p.OwnSeq
	if typ != ledger.TypeLeft && typ != ledger.TypeCreated {
		if err := m.ownLogSafe(ctx, id, l); err != nil {
			return ledger.Event{}, err
		}
		p, known = m.d.Store.Get(id) // the gate may have recorded OwnLogVerified
	}
	e, err := l.Append(typ, data)
	switch {
	case errors.Is(err, ledger.ErrOwnLogBehind):
		return e, m.ownLogBehind(id, p.OwnSeq, err)
	case errors.Is(err, ledger.ErrLogLimit):
		return e, logLimit(p.Name, err)
	}
	if err != nil || !known {
		return e, err
	}
	p.OwnSeq = e.Seq
	if err := m.d.Store.Put(p); err != nil {
		// the event is written; the next Tick raises the mark from the log
		m.d.Log.Warn("cannot record own log position", "pool", p.Name, "err", err)
	}
	return e, nil
}

// logLimit turns a ledger.ErrLogLimit of pool name into a conflict that
// says what the user can do.
func logLimit(name string, err error) error {
	return model.WithKind(model.KindConflict, fmt.Errorf("%w; leave the pool ('blackup pool leave %s' still works) and create a new one, the folder can be reused", err, name))
}

// ownLogBehind adds what the user can do to an ledger.ErrOwnLogBehind of
// pool id, whose own-seq mark is mark. Only a copy that reaches the mark
// helps: an older copy (from a member that lags behind, or a backup) would
// replace the complete copy on every member once Syncthing sees it here.
func (m *Manager) ownLogBehind(id string, mark uint64, err error) error {
	own := filepath.Join(CtlDir(m.d.Paths.PoolsDir, id), ledger.LogDirName, m.d.Self+".jsonl")
	return fmt.Errorf("%w; copy the file %s from the member whose copy is the most complete (in its pools/%s/%s/ folder; "+
		"the copy whose last line has the highest seq, at least %d), or leave the pool. "+
		"Do not use a copy that ends below seq %d, nor an older backup: it would overwrite the complete copy on all other members",
		err, own, id, ledger.LogDirName, mark, mark)
}

// ownLogSafe reports (as error) whether this device may append to its own
// log. l.OwnSeqMark must be set: a missing own log with a mark is behind
// (ledger.ErrOwnLogBehind), and waiting for the control folder cannot help.
func (m *Manager) ownLogSafe(ctx context.Context, id string, l *ledger.Ledger) error {
	own := filepath.Join(l.Dir(), ledger.LogDirName, m.d.Self+".jsonl")
	if _, err := os.Stat(own); err == nil {
		return nil // seq continues from the local log
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := ledger.CheckOwnSeq(0, l.OwnSeqMark); err != nil {
		return m.ownLogBehind(id, l.OwnSeqMark, err)
	}
	p, known := m.d.Store.Get(id)
	if known && p.OwnLogVerified {
		return nil
	}
	st, err := l.State()
	if err != nil {
		return err
	}
	if m.ready() != nil || !m.ctlSynced(ctx, id, st, m.connections(ctx)) {
		return errNotSynced
	}
	if known {
		m.verifyOwnLog(p)
	}
	return nil
}

// ctlSynced reports whether pool id's control folder is verifiably in sync
// with a connected member: idle, nothing needed, and at least one other
// member of st connected.
func (m *Manager) ctlSynced(ctx context.Context, id string, st ledger.PoolState, conns map[string]syncthing.Connection) bool {
	fst, err := m.d.API.FolderStatus(ctx, CtlFolderID(id))
	if err != nil || fst.State != "idle" || fst.NeedFiles != 0 || fst.NeedBytes != 0 || fst.NeedTotalItems != 0 {
		return false
	}
	return slices.ContainsFunc(memberPeers(st, m.d.Self), func(peer string) bool { return conns[peer].Connected })
}

// verifyOwnLog records in the store that the own-log gate held once during
// p's current membership (see appendOwn). A failed write only means the
// gate is checked again later.
func (m *Manager) verifyOwnLog(p store.Pool) store.Pool {
	if p.Status != store.StatusMember || p.OwnLogVerified {
		return p
	}
	p.OwnLogVerified = true
	if err := m.d.Store.Put(p); err != nil {
		m.d.Log.Warn("cannot record that the control folder was in sync", "pool", p.Name, "err", err)
		p.OwnLogVerified = false
		return p
	}
	m.d.Log.Debug("control folder in sync with a member; own log verified for this membership", "pool", p.Name, "id", p.ID)
	return p
}

// errNotSynced is the own-log gate's answer while the control folder is not
// verifiably in sync with a connected member; retrying later can help.
var errNotSynced = model.Errorf(model.KindConflict, "control folder not yet synced with another member, try again shortly")

// validateName trims name and checks it fits an invite code: 1 to
// maxNameBytes bytes of valid UTF-8 without control or format characters
// (the latter covers bidi overrides and zero-width characters that make names
// look alike). Names are not Unicode-normalized (NFC/NFD): that would need
// golang.org/x/text, which the project does not use, so "ü" typed as one or
// two code points gives two different names.
func validateName(name string) (string, error) {
	name = strings.TrimSpace(name)
	bad := func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }
	if name == "" || len(name) > maxNameBytes || !utf8.ValidString(name) || strings.IndexFunc(name, bad) >= 0 {
		return "", model.Errorf(model.KindUsage, "invalid name %q: use 1-%d bytes of text without control or invisible formatting characters", name, maxNameBytes)
	}
	return name, nil
}

// newPoolName is validateName for the local name of a new pool: a name that
// is a valid pool ID could be taken for another pool. hint ends the message.
func newPoolName(name, hint string) (string, error) {
	name, err := validateName(name)
	if err == nil && invite.ValidPoolID(name) {
		return "", model.Errorf(model.KindUsage, "invalid name %q: it looks like a pool ID; choose another name%s", name, hint)
	}
	return name, err
}

func (m *Manager) nameTaken(name string) bool {
	return slices.ContainsFunc(m.d.Store.Pools(), func(p store.Pool) bool { return p.Name == name })
}

// checkPath normalizes and validates a folder for a new local pool.
func (m *Manager) checkPath(path string) (string, error) {
	norm, err := pathguard.Normalize(path)
	if err != nil {
		return "", model.Errorf(model.KindUsage, "invalid path %q: %v", path, err)
	}
	var existing []pathguard.Existing
	for _, p := range m.d.Store.Pools() {
		existing = append(existing, pathguard.Existing{PoolName: p.Name, Path: p.Path})
	}
	if err := m.d.Rules.Check(norm, existing); err != nil {
		var ce *pathguard.ConflictError
		if errors.As(err, &ce) {
			return "", model.Errorf(model.KindConflict, "%v", err)
		}
		return "", model.Errorf(model.KindUsage, "%v", err)
	}
	return norm, nil
}

func (m *Manager) resolve(ref string) (store.Pool, error) {
	p, err := m.d.Store.Resolve(ref)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.Pool{}, model.Errorf(model.KindNotFound, "no pool %q on this device", ref)
	case errors.Is(err, store.ErrAmbiguous):
		return store.Pool{}, model.Errorf(model.KindUsage, "%q matches several pools, use the full name", ref)
	}
	return p, err
}

// memberPool resolves ref and requires full membership.
func (m *Manager) memberPool(ref string) (store.Pool, *ledger.Ledger, ledger.PoolState, error) {
	p, err := m.resolve(ref)
	if err != nil {
		return store.Pool{}, nil, ledger.PoolState{}, err
	}
	if p.Status != store.StatusMember {
		return store.Pool{}, nil, ledger.PoolState{}, model.Errorf(model.KindConflict, "pool %q is not active on this device (status: %s)", p.Name, p.Status)
	}
	l := m.ledger(p.ID)
	st, err := l.State()
	if err != nil {
		return store.Pool{}, nil, ledger.PoolState{}, err
	}
	return p, l, st, nil
}

// CreatePool creates a new pool on folder path and returns its first invite code.
// With software, the build folders of software projects are ignored, too.
func (m *Manager) CreatePool(ctx context.Context, name, path string, software bool) (model.CreateResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ready(); err != nil {
		return model.CreateResult{}, err
	}
	name, err := newPoolName(name, "")
	if err != nil {
		return model.CreateResult{}, err
	}
	if m.nameTaken(name) {
		return model.CreateResult{}, model.Errorf(model.KindConflict, "a pool named %q already exists on this device", name)
	}
	norm, err := m.checkPath(path)
	if err != nil {
		return model.CreateResult{}, err
	}
	id, err := invite.NewPoolID()
	if err != nil {
		return model.CreateResult{}, err
	}
	secret, err := invite.NewSecret()
	if err != nil {
		return model.CreateResult{}, err
	}
	code, err := invite.Encode(invite.Code{PoolID: id, Secret: secret, Name: name, Devices: []string{m.d.Self}})
	if err != nil {
		return model.CreateResult{}, err
	}
	removeCreated, err := mkdirAllUndo(norm)
	if err != nil {
		return model.CreateResult{}, model.Errorf(model.KindUsage, "cannot create %s: %v", norm, err)
	}
	ctl := CtlDir(m.d.Paths.PoolsDir, id)
	rollback := func() {
		os.RemoveAll(ctl)
		removeCreated()
	}
	if err := os.MkdirAll(ctl, 0o700); err != nil {
		rollback()
		return model.CreateResult{}, err
	}
	ignores := slices.Clone(DefaultIgnores)
	if software {
		ignores = append(ignores, SoftwareIgnores...)
	}
	ev, err := m.appendOwn(ctx, id, ledger.TypeCreated, ledger.CreatedData{
		Name: name, Secret: secret, Ignores: ignores, CreatorName: m.cfg.DeviceName,
	})
	if err != nil {
		rollback()
		return model.CreateResult{}, err
	}
	p := store.Pool{ID: id, Name: name, Path: norm, Status: store.StatusMember, JoinedAt: m.d.Now(), OwnSeq: ev.Seq, OwnLogVerified: true, MarkerPending: true}
	if err := m.d.Store.Put(p); err != nil {
		rollback()
		return model.CreateResult{}, err
	}
	m.d.Log.Info("created pool", "pool", name, "id", id, "path", norm)
	m.d.Kick()
	return model.CreateResult{Pool: m.summary(ctx, p, nil), Code: code}, nil
}

// mkdirAllUndo creates dir with all missing parents and returns a function
// that removes exactly the directories this call created, as long as they are
// still empty (os.Remove never deletes content).
func mkdirAllUndo(dir string) (undo func(), err error) {
	var created []string
	for p := dir; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(p); err == nil || filepath.Dir(p) == p {
			break
		}
		created = append(created, p) // deepest first
	}
	undo = func() {
		for _, p := range created {
			if os.Remove(p) != nil {
				return
			}
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		undo()
		return func() {}, err
	}
	return undo, nil
}

// JoinPool records a pending join with an invite code. Membership is granted
// later by an existing member (see Tick); existing files in path are kept.
// name overrides the pool name from the code as local name.
func (m *Manager) JoinPool(ctx context.Context, code, path, name string) (model.PoolSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ready(); err != nil {
		return model.PoolSummary{}, err
	}
	c, err := invite.Decode(code)
	if err != nil {
		return model.PoolSummary{}, model.Errorf(model.KindUsage, "invalid invite code: %v", err)
	}
	if existing, ok := m.d.Store.Get(c.PoolID); ok {
		if existing.Status == store.StatusMember {
			return model.PoolSummary{}, model.Errorf(model.KindConflict, "this device is already in pool %q", existing.Name)
		}
		return model.PoolSummary{}, model.Errorf(model.KindConflict, "pool %q is still known here (status: %s); run 'blackup pool leave %s' first", existing.Name, existing.Status, existing.Name)
	}
	// A code may list this device: its removal may not have reached the
	// member that issued the code. Joining through the other devices then
	// works as usual (they still share the control folder with us).
	if len(sortedWithout(c.Devices, m.d.Self)) == 0 {
		return model.PoolSummary{}, model.Errorf(model.KindUsage, "this invite code lists no device but this one")
	}
	if name == "" {
		name = c.Name
	}
	if name, err = newPoolName(name, " with --name"); err != nil {
		return model.PoolSummary{}, err
	}
	if m.nameTaken(name) {
		return model.PoolSummary{}, model.Errorf(model.KindConflict, "a pool named %q already exists on this device; choose another local name with --name", name)
	}
	if path == "" {
		if path, err = m.defaultJoinPath(name, c.PoolID); err != nil {
			return model.PoolSummary{}, err
		}
	}
	norm, err := m.checkPath(path)
	if err != nil {
		return model.PoolSummary{}, err
	}
	canonical, err := invite.Encode(c)
	if err != nil {
		return model.PoolSummary{}, err
	}
	if err := os.MkdirAll(norm, 0o755); err != nil {
		return model.PoolSummary{}, model.Errorf(model.KindUsage, "cannot create %s: %v", norm, err)
	}
	for _, dir := range []string{CtlDir(m.d.Paths.PoolsDir, c.PoolID), JoinDir(m.d.Paths.PoolsDir, c.PoolID)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return model.PoolSummary{}, err
		}
	}
	p := store.Pool{ID: c.PoolID, Name: name, Path: norm, Status: store.StatusJoining, Invite: canonical, JoinedAt: m.d.Now(), MarkerPending: true}
	if err := m.d.Store.Put(p); err != nil {
		return model.PoolSummary{}, err
	}
	m.d.Log.Info("joining pool", "pool", name, "id", c.PoolID, "path", norm, "via", sortedWithout(c.Devices, m.d.Self))
	m.d.Kick()
	return m.summary(ctx, p, nil), nil
}

// defaultJoinPath is <default_pool_dir>/<folder name> for a join without
// --path. An existing folder there must be empty: it might belong to
// something else, and joining never mixes unrelated files into a pool by
// accident (an explicit --path still may).
func (m *Manager) defaultJoinPath(name, poolID string) (string, error) {
	base := m.cfg.DefaultPoolDir
	if base == "" || !filepath.IsAbs(base) {
		return "", model.Errorf(model.KindUsage, "no default folder for pools configured (default_pool_dir); pass --path")
	}
	dir := filepath.Join(base, folderName(name, poolID))
	ents, err := os.ReadDir(dir)
	switch {
	case err == nil && len(ents) > 0:
		return "", model.Errorf(model.KindUsage, "%s exists and is not empty; pass --path to join into it", dir)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return "", model.Errorf(model.KindUsage, "cannot use %s: %v; pass --path", dir, err)
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", model.Errorf(model.KindUsage, "cannot create %s: %v", base, err)
	}
	return dir, nil
}

// folderName turns a pool name into a single, visible folder name: "." and
// ".." and the empty name become "pool-<pool-id>" (checked before any
// character replacement, so replacement never manufactures one of these from
// something else); otherwise path separators, control and invisible
// formatting characters and leading dots become "_", at most 64 bytes (cut
// at a character boundary).
func folderName(name, poolID string) string {
	if name == "." || name == ".." || name == "" {
		return "pool-" + poolID
	}
	var b strings.Builder
	leading := true
	for _, r := range name {
		bad := r == '/' || r == '\\' || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || (leading && r == '.')
		leading = leading && r == '.'
		if bad {
			r = '_'
		}
		if b.Len()+utf8.RuneLen(r) > 64 {
			break
		}
		b.WriteRune(r)
	}
	if b.Len() == 0 {
		return "pool-" + poolID
	}
	return b.String()
}

// Invite returns a fresh invite code listing this device first, then other members.
func (m *Manager) Invite(ctx context.Context, ref string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ready(); err != nil {
		return "", err
	}
	p, _, st, err := m.memberPool(ref)
	if err != nil {
		return "", err
	}
	devices := []string{m.d.Self}
	for _, id := range memberPeers(st, m.d.Self) {
		if len(devices) == invite.MaxDevices {
			break
		}
		devices = append(devices, id)
	}
	return invite.Encode(invite.Code{PoolID: p.ID, Secret: st.Secret, Name: st.Name, Devices: devices})
}

// ListPools summarizes every pool known on this device, sorted by name.
func (m *Manager) ListPools(ctx context.Context) ([]model.PoolSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	dctx, cancel := displayContext(ctx) // one deadline for all pools
	defer cancel()
	return m.summaries(dctx, m.connections(dctx), m.d.Store.Pools()...), nil
}

// ShowPool returns the detailed view of the pool ref (name or ID prefix).
func (m *Manager) ShowPool(ctx context.Context, ref string) (model.PoolDetail, error) {
	d, err := m.showLocked(ctx, ref)
	if err != nil {
		return model.PoolDetail{}, err
	}
	// The walk may be slow on big pools, so it runs without holding m.mu.
	if files, err := conflictFiles(ctx, d.Path); err != nil {
		d.ConflictsError = err.Error()
	} else {
		d.Conflicts, d.ConflictFiles = len(files), conflictedFiles(files)
	}
	return d, nil
}

func (m *Manager) showLocked(ctx context.Context, ref string) (model.PoolDetail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.resolve(ref)
	if err != nil {
		return model.PoolDetail{}, err
	}
	dctx, cancel := displayContext(ctx)
	defer cancel()
	conns := m.connections(dctx)
	return model.PoolDetail{PoolSummary: m.summary(dctx, p, conns)}, nil
}

// Status reports the daemon, Syncthing and all pools.
func (m *Manager) Status(ctx context.Context) (model.StatusView, error) {
	m.mu.Lock()
	sv := model.StatusView{Version: version.String(), DeviceID: m.d.Self, DeviceName: m.cfg.DeviceName}
	m.mu.Unlock()
	if m.d.SyncthingState != nil {
		sv.Syncthing = m.d.SyncthingState()
	}
	if m.ready() == nil {
		if v, err := m.d.API.Version(ctx); err == nil {
			sv.Syncthing.Version = v
		}
	}
	if m.d.Pause != nil {
		sv.PauseView = m.d.Pause()
	}
	pools, err := m.ListPools(ctx)
	sv.Pools = pools
	return sv, err
}

func (m *Manager) connections(ctx context.Context) map[string]syncthing.Connection {
	if m.ready() != nil {
		return map[string]syncthing.Connection{} // nobody is connected
	}
	conns, err := m.d.API.Connections(ctx)
	if err != nil || conns == nil {
		return map[string]syncthing.Connection{}
	}
	return conns
}

// summary is summaries for one pool.
func (m *Manager) summary(ctx context.Context, p store.Pool, conns map[string]syncthing.Connection) model.PoolSummary {
	return m.summaries(ctx, conns, p)[0]
}

// summaries builds the pools' views with their members. The Syncthing calls
// only feed the display: they run under the display deadline (a caller's
// shorter one still wins); conns nil queries the connections. Each member's
// completion is asked once, for counts and member list alike.
func (m *Manager) summaries(ctx context.Context, conns map[string]syncthing.Connection, pools ...store.Pool) []model.PoolSummary {
	ctx, cancel := displayContext(ctx)
	defer cancel()
	if conns == nil {
		conns = m.connections(ctx)
	}
	out := []model.PoolSummary{} // [] rather than null in JSON
	states := make([]ledger.PoolState, len(pools))
	syncs := make([]map[string]*syncthing.Completion, len(pools))
	for i, p := range pools {
		st, err := m.ledger(p.ID).State()
		states[i], syncs[i] = st, m.peerSync(ctx, p, st)
		out = append(out, m.summarize(ctx, p, st, err, conns, syncs[i]))
	}
	if len(pools) == 0 {
		return out
	}
	// One query for all devices, and the last one: if it hangs, only the
	// members' last_seen stays unknown.
	stats := m.lastStats(ctx)
	for i, p := range pools {
		out[i].MemberList = m.memberViews(p.ID, states[i], conns, stats, syncs[i])
	}
	return out
}

// summarize is one pool's view without the member list; st and stErr are its
// ledger state, sync is peerSync's result.
func (m *Manager) summarize(ctx context.Context, p store.Pool, st ledger.PoolState, stErr error, conns map[string]syncthing.Connection, sync map[string]*syncthing.Completion) model.PoolSummary {
	s := model.PoolSummary{ID: p.ID, Name: p.Name, Path: p.Path, Status: string(p.Status), Open: st.Open, Members: len(st.Members), KeepVersionsS: KeepVersions(p)}
	if stErr != nil {
		s.Error = stErr.Error()
	} else {
		s.Ignores = shownList(st.Ignores)
	}
	if issues := m.issues[p.ID]; len(issues) > 0 {
		s.Error = joinErrors(issues...) // includes the ledger error when that is the cause
	}
	s.Error = joinErrors(append([]string{s.Error}, m.asideIssues[p.ID]...)...)
	for id := range st.Members {
		if id != m.d.Self && conns[id].Connected {
			s.Online++
		}
	}
	switch p.Status {
	case store.StatusMember:
		for _, c := range sync {
			s.OtherMembers++
			if c != nil && c.Completion >= 100 {
				s.MembersSynced++
			}
		}
		if m.paused() {
			s.State = "paused"
			break
		}
		fs, err := m.d.API.FolderStatus(ctx, DataFolderID(p.ID))
		if err != nil {
			s.State = "unknown"
			if m.paused() { // since just now
				s.State = "paused"
			}
			break
		}
		s.State = fs.State
		s.Error = joinErrors(s.Error, fs.Error)
		s.Completion = 100
		switch {
		case m.awaitingContent(p.ID, fs, st, sync, conns):
			s.Completion = 0
			if fs.State == "idle" {
				s.State = "sync-waiting"
			}
		case fs.GlobalBytes > 0:
			s.Completion = 100 * float64(fs.InSyncBytes) / float64(fs.GlobalBytes)
		}
	case store.StatusJoining:
		s.State = "waiting-for-member"
	case store.StatusRejected:
		s.State = string(p.Status)
		s.Error = joinErrors(s.Error, "join not accepted yet: "+rejectedReason) // last: the GUI cuts it off (poolReason.ts)
	case store.StatusRemoved:
		s.State = string(p.Status)
		if p.RemovedNotice != 0 {
			s.State = "removed (provisional)"
			s.Error = joinErrors(s.Error, "another member reports this device as removed, not confirmed by the pool log yet; "+
				"syncing stays stopped until the pool log confirms or refutes it ('leave' would forget the pool without telling the other members)")
		}
	default:
		s.State = string(p.Status)
	}
	return s
}

// joinErrors joins the non-empty messages with "; ".
func joinErrors(msgs ...string) string {
	return strings.Join(slices.DeleteFunc(msgs, func(e string) bool { return e == "" }), "; ")
}

// walkDir lets tests see that a path never walks a pool folder.
var walkDir = filepath.WalkDir

// conflictFiles lists Syncthing conflict copies below root (relative paths),
// without Syncthing temp files and copies of Syncthing's own files
// (conflict.Excluded). Unreadable entries below root are skipped; only an
// unreadable root is an error. The walk stops with ctx.Err() when ctx ends.
func conflictFiles(ctx context.Context, root string) ([]string, error) {
	var out []string
	err := walkDir(root, func(path string, d fs.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil {
			if path == root {
				return err
			}
			return nil // WalkDir skips an unreadable directory's contents by itself
		}
		if d.IsDir() && path != root && (d.Name() == ".stversions" || d.Name() == ".stfolder") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.Contains(d.Name(), ".sync-conflict-") {
			rel, _ := filepath.Rel(root, path)
			if !conflict.Excluded(filepath.ToSlash(rel)) {
				out = append(out, rel)
			}
		}
		return nil
	})
	slices.Sort(out)
	return out, err
}
