package pool

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/pathguard"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// errNoPoolLog marks a member pool whose control folder holds no readable
// `created` event (e.g. its log dir was deleted); it is held like a pool
// with an unreadable ledger.
var errNoPoolLog = errors.New("control folder has no pool log (missing or deleted)")

// leaveSettle gives Syncthing time to scan the "left" event before we trust
// a peer's 100 % completion of the control folder.
const leaveSettle = 5 * time.Second

// Tick runs one full reconcile cycle. It is idempotent and safe to call often.
//
// While this device is paused, and until Syncthing is back, it does nothing.
// Syncthing may also be stopped in the middle of a cycle; that is no failure,
// the first one after the pause does the rest.
func (m *Manager) Tick(ctx context.Context) error {
	pools, err := m.tickLocked(ctx)
	m.clearWay(ctx, pools) // takes a while, others need m.mu meanwhile
	return err
}

// tickLocked is the part of Tick that holds m.mu. It returns the pools for
// clearWay.
func (m *Manager) tickLocked(ctx context.Context) ([]store.Pool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clearable = nil
	if m.ready() != nil {
		return nil, nil
	}
	err := m.tick(ctx)
	if syncthing.IsNotReady(err) {
		return nil, nil
	}
	return m.clearable, err
}

func (m *Manager) tick(ctx context.Context) error {
	pendingDev, err := m.d.API.PendingDevices(ctx)
	if err != nil {
		return err
	}
	pendingFld, err := m.d.API.PendingFolders(ctx)
	if err != nil {
		return err
	}
	views, hold, err := m.views(ctx, pendingFld)
	if err != nil {
		return err
	}
	if m.guardStep(ctx, views, pendingDev, pendingFld) {
		if views, hold, err = m.views(ctx, pendingFld); err != nil {
			return err
		}
	}
	m.clearable = []store.Pool{}
	for _, v := range views {
		if v.Local.Status == store.StatusMember && !v.Paused {
			m.clearable = append(m.clearable, v.Local)
		}
	}
	m.announceAddresses(ctx, views)
	m.recordOwnName(ctx, views)
	m.warnDroppedAddresses(views)
	want := Desire(m.settings(), views, m.guard.Candidates())
	want.Hold = hold
	plan, err := Reconcile(ctx, m.d.API, want, m.d.Log)
	if syncthing.IsNotReady(err) {
		return err
	}
	if plan.Empty() && err == nil {
		m.d.Log.Debug("reconcile: Syncthing configuration already as wanted")
	}
	m.rescanRecovered(ctx)
	m.sampleStats(ctx, views)
	return err
}

// rescanTimeout bounds the Scan request of rescanRecovered, which runs with
// m.mu held. /rest/db/scan only returns once the scan is done; when the
// request gives up earlier, Syncthing still finishes the scan on its own.
const rescanTimeout = 5 * time.Second

// rescanRecovered lets Syncthing resume a member data folder whose
// .stfolder marker has come back. Syncthing stops a folder whose path or
// marker vanished (e.g. an unplugged disk) and only re-checks it on its
// next scan; with rescanIntervalS 3600 and a file watcher that lost its
// directory, that can be an hour away.
//
// It is edge-triggered to stay cheap on the frequent Ticks: only a Stat of
// the marker runs every time. FolderStatus (expensive in Syncthing) is only
// asked when the marker turned from missing to present, or for a pool not
// checked since the daemon started, and a folder in "error" is then scanned
// once. A failed Scan forgets the pool, so the next Tick checks it again.
func (m *Manager) rescanRecovered(ctx context.Context) {
	seen := map[string]bool{}
	for _, p := range m.d.Store.Pools() {
		if p.Status != store.StatusMember {
			continue
		}
		_, err := os.Stat(filepath.Join(p.Path, ".stfolder"))
		present := err == nil
		seen[p.ID] = present
		if present && p.MarkerPending {
			p.MarkerPending = false
			if err := m.d.Store.Put(p); err != nil {
				m.d.Log.Warn("cannot note that the pool folder is set up", "pool", p.Name, "err", err)
			}
		}
		if was, known := m.markerSeen[p.ID]; !present || (known && was) {
			continue // still missing: Syncthing's marker check keeps the folder stopped
		}
		id := DataFolderID(p.ID)
		fs, err := m.d.API.FolderStatus(ctx, id)
		if err != nil || fs.State != "error" {
			continue
		}
		m.d.Log.Info("pool folder is back, rescanning", "pool", p.Name, "error", fs.Error)
		sctx, cancel := context.WithTimeout(ctx, rescanTimeout)
		err = m.d.API.Scan(sctx, id)
		cancel()
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			m.d.Log.Warn("rescan of recovered pool folder failed", "pool", p.Name, "err", err)
			delete(seen, p.ID)
		}
	}
	m.markerSeen = seen
}

func (m *Manager) settings() Settings {
	return Settings{
		Self: m.d.Self, SelfName: m.cfg.DeviceName, PoolsDir: m.d.Paths.PoolsDir,
		PeerAddresses: m.cfg.PeerAddresses, FSWatcherDelayS: m.cfg.FSWatcherDelayS,
		Now: m.d.Now(), RemovalNotice: m.cfg.RemovalNotice(),
		IgnoreBackupDir: filepath.Join(m.d.Paths.StateDir(), "ignore-backups"),
	}
}

// views loads every local pool, applies status transitions and returns the
// pools sorted by ID, so that Desire (where a device's name comes from the
// first pool naming it) does not depend on local pool names.
//
// A pool that cannot be evaluated (unreadable ledger or invite) gets no view;
// its folder IDs are returned in hold instead, so Reconcile leaves its
// Syncthing folders untouched rather than deleting them. A leaving pool with
// an unreadable ledger is held until the leave notify timeout, then
// forgotten: without the ledger we cannot see who acknowledged the leave.
func (m *Manager) views(ctx context.Context, pendingFld map[string]syncthing.PendingFolder) ([]PoolView, map[string]bool, error) {
	conns := m.connections(ctx)
	stats, err := m.queryDeviceStats(ctx)
	if err != nil {
		stats = map[string]syncthing.DeviceStat{}
	}
	now := m.d.Now()
	pools := m.d.Store.Pools()
	slices.SortFunc(pools, func(a, b store.Pool) int { return cmp.Compare(a.ID, b.ID) })
	var views []PoolView
	hold := map[string]bool{}
	issues := map[string][]string{}
	report := func(p store.Pool, msg string, err error) {
		text := msg + ": " + err.Error()
		if !slices.Contains(m.issues[p.ID], text) {
			m.d.Log.Error(msg, "pool", p.Name, "id", p.ID, "err", err)
		}
		issues[p.ID] = append(issues[p.ID], text)
	}
	paused := func(p store.Pool) bool {
		err := m.pathConflict(p)
		if err != nil {
			report(p, "pool paused", err)
		}
		return err != nil
	}
	holdPool := func(id string) {
		for _, f := range []string{DataFolderID(id), CtlFolderID(id), JoinFolderID(id), RemovedFolderID(id)} {
			hold[f] = true
		}
	}
	for _, p := range pools {
		st, err := m.ledger(p.ID).State()
		if err == nil && !st.Exists && (p.Status == store.StatusMember || p.Status == store.StatusLeaving || p.RemovedNotice != 0) {
			// Logs deleted or not yet back from a restore: reconciling would
			// share the data folder with nobody and clear its ignores.
			err = errNoPoolLog
		}
		if err != nil {
			if p.Status == store.StatusLeaving && now.Sub(m.waitingSince(p.LeftAt)) >= m.cfg.LeaveNotifyTimeout() {
				m.d.Log.Error("cannot read pool ledger; leave notify timeout passed, forgetting the pool", "pool", p.Name, "err", err)
				m.forgetLogged(p)
				continue
			}
			report(p, "cannot read pool ledger; leaving its Syncthing folders as they are", err)
			holdPool(p.ID)
			continue
		}
		if own := st.LastSeq[m.d.Self]; own > p.OwnSeq {
			p.OwnSeq = own
			if err := m.d.Store.Put(p); err != nil {
				return nil, nil, err
			}
		} else if err := ledger.CheckOwnSeq(own, p.OwnSeq); err != nil && p.Status == store.StatusMember {
			// Appends are refused; syncing goes on.
			report(p, "own pool log is missing or behind, appends are refused", m.ownLogBehind(p.ID, p.OwnSeq, err))
		}
		st.Ignores = m.safeIgnores(p, st.Ignores)
		v := PoolView{Local: p, State: st}
		switch p.Status {
		case store.StatusJoining, store.StatusRejected:
			code, err := invite.Decode(p.Invite)
			if err != nil {
				report(p, "stored invite is unreadable; leaving its Syncthing folders as they are", err)
				holdPool(p.ID)
				continue
			}
			v.Invite = code
			if st.IsMember(m.d.Self) {
				p.Status, p.Invite = store.StatusMember, ""
				if err := m.d.Store.Put(p); err != nil {
					return nil, nil, err
				}
				delete(m.firstContact, p.ID)
				m.endJoinNudge(p.ID)
				m.contentWait[p.ID] = newContentWait(now)
				if validPoolID(p.ID) {
					if err := os.RemoveAll(JoinDir(m.d.Paths.PoolsDir, p.ID)); err != nil {
						m.d.Log.Warn("cannot remove join folder", "pool", p.Name, "err", err)
					}
				}
				m.d.Log.Info("joined pool", "pool", p.Name, "id", p.ID)
				v.Local = p
				v.Paused = paused(p)
				break
			}
			// contact = an inviting device is (or was, since we started
			// joining) connected; lastSeen catches connections too short to
			// be observed directly
			if slices.ContainsFunc(code.Devices, func(d string) bool { return conns[d].Connected || stats[d].LastSeen.After(p.JoinedAt) }) {
				if _, ok := m.firstContact[p.ID]; !ok {
					m.firstContact[p.ID] = now
				}
			}
			m.nudgeJoin(ctx, p, code.Devices, pendingFld, conns, now)
			if fc, ok := m.firstContact[p.ID]; ok && p.Status == store.StatusJoining && now.Sub(fc) >= m.cfg.JoinRejectAfter() {
				p.Status = store.StatusRejected
				if err := m.d.Store.Put(p); err != nil {
					return nil, nil, err
				}
				m.d.Log.Warn("join not accepted yet: "+rejectedReason, "pool", p.Name, "id", p.ID, "after", m.cfg.JoinRejectAfter())
				v.Local = p
			}
		case store.StatusMember:
			if leftAt, ok := st.Left[m.d.Self]; ok && !st.IsMember(m.d.Self) && !leftAt.Before(p.JoinedAt) {
				// Our own `left` is in the ledger, but the store was not
				// updated (crash or write error in LeavePool): finish leaving.
				// A `left` from before this membership began (JoinedAt) is
				// not ours to resume: a member with a stale lamport clock
				// re-admitted us below it, which ends like a removal.
				p.Status, p.LeftAt = store.StatusLeaving, leftAt
				if err := m.d.Store.Put(p); err != nil {
					return nil, nil, err
				}
				m.d.Log.Info("resuming interrupted leave", "pool", p.Name, "id", p.ID)
				v.Local = p
				break
			}
			if !st.IsMember(m.d.Self) {
				p.Status, p.RemovedNotice, p.RemovedNoticeAt, p.OwnLogVerified = store.StatusRemoved, 0, time.Time{}, false
				if err := m.d.Store.Put(p); err != nil {
					return nil, nil, err
				}
				m.d.Log.Warn("this device was removed from the pool", "pool", p.Name, "id", p.ID)
				m.dismissOffers(ctx, pendingFld, RemovedFolderID(p.ID), nil)
				v.Local = p
				break
			}
			if lamport, ok := m.removalNoticed(ctx, pendingFld, p, st); ok {
				p.Status, p.RemovedNotice, p.RemovedNoticeAt, p.OwnLogVerified = store.StatusRemoved, lamport, now, false
				if err := m.d.Store.Put(p); err != nil {
					return nil, nil, err
				}
				m.d.Log.Warn("another member reports this device as removed; stopping sync until the pool log confirms it",
					"pool", p.Name, "id", p.ID, "removal", lamport)
				m.dismissOffers(ctx, pendingFld, RemovedFolderID(p.ID), nil)
				v.Local = p
				break
			}
			if p.OwnSeq == 0 && !p.OwnLogVerified && m.ctlSynced(ctx, p.ID, st, conns) {
				p = m.verifyOwnLog(p)
				v.Local = p
			}
			v.Paused = paused(p)
		case store.StatusRemoved:
			if p.RemovedNotice == 0 {
				break
			}
			switch {
			case !st.IsMember(m.d.Self):
				p.RemovedNotice, p.RemovedNoticeAt = 0, time.Time{}
				if err := m.d.Store.Put(p); err != nil {
					return nil, nil, err
				}
				m.d.Log.Warn("pool log confirms this device was removed from the pool", "pool", p.Name, "id", p.ID)
			case slices.Contains(st.RemovalEvents[m.d.Self], p.RemovedNotice):
				p.Status, p.RemovedNotice, p.RemovedNoticeAt = store.StatusMember, 0, time.Time{}
				if err := m.d.Store.Put(p); err != nil {
					return nil, nil, err
				}
				m.d.Log.Info("the reported removal did not take effect (a concurrent removal won); pool active again", "pool", p.Name, "id", p.ID)
				v.Paused = paused(p)
			case now.Sub(m.waitingSince(p.RemovedNoticeAt)) >= m.cfg.RemovalNotice():
				// Nobody refuted the notice in time: stop offering the
				// control folder to members that no longer share it.
				p.RemovedNotice, p.RemovedNoticeAt = 0, time.Time{}
				if err := m.d.Store.Put(p); err != nil {
					return nil, nil, err
				}
				m.d.Log.Warn("reported removal neither confirmed nor refuted by the pool log in time; treating the removal as final",
					"pool", p.Name, "id", p.ID)
			}
			v.Local = p
		case store.StatusLeaving:
			if m.leaveDone(ctx, p, st) {
				if m.forgetLogged(p) {
					m.d.Log.Info("left pool", "pool", p.Name)
				}
				continue
			}
		}
		if v.Local.Status != store.StatusMember {
			delete(m.contentWait, p.ID)
		}
		views = append(views, v)
	}
	for id, olds := range m.issues {
		p, ok := m.d.Store.Get(id)
		for _, old := range olds {
			if ok && !slices.Contains(issues[id], old) {
				m.d.Log.Info("pool problem resolved", "pool", p.Name, "id", id, "was", old)
			}
		}
	}
	m.issues = issues
	return views, hold, nil
}

// joinNudgeAfter is how long a joiner waits, once an inviting device offers
// it the pool's data folder (that member has accepted it), for anything of
// the control folder to arrive before it announces its folders to that
// member again (nudgeJoin). The control folder normally arrives within
// seconds of the acceptance. Each further nudge waits twice as long as the
// one before, up to joinNudgeMaxWait.
const (
	joinNudgeAfter   = 10 * time.Second
	joinNudgeMaxWait = 10 * time.Minute
)

// joinNudge is the nudgeJoin state of a joining pool.
type joinNudge struct {
	due  time.Time     // next look at the control folder
	wait time.Duration // from one nudge to the next
}

const joinNudgeMsg = "a member accepted this device but sends no pool log; announcing the join to it again"

// nudgeJoin works around a gap in Syncthing's index exchange (2.1.3,
// lib/model/indexhandler.go): a member keeps our ClusterConfig for a folder
// it does not share with us yet, but forgets it as soon as it restarts that
// folder, e.g. when it accepts another device first. After it then accepts
// us it never sends us the control folder's index, until we send a new
// ClusterConfig (reconnect, or a change of a folder we share with it). The
// join would hang as "rejected" for good.
//
// Signal: a connected inviting device offers us the pool's data folder, yet
// our control folder has received no index at all (no global files) for
// joinNudgeAfter. Pausing and resuming our control folder (still empty,
// nothing of it is lost; the data folder is not touched) then makes
// Syncthing send that member two ClusterConfigs, and the second one
// restarts its index sending, without dropping the connection (other pools
// with that member keep syncing). Repeated while the signal lasts, with a
// backoff (joinNudgeAfter doubling up to joinNudgeMaxWait, reset when the
// signal ends); logged once per such stuck period, repeats at Debug. A
// failed step is left to Reconcile, which puts the folder back as wanted in
// the same Tick.
func (m *Manager) nudgeJoin(ctx context.Context, p store.Pool, inviting []string, pendingFld map[string]syncthing.PendingFolder, conns map[string]syncthing.Connection, now time.Time) {
	offers := pendingFld[DataFolderID(p.ID)].OfferedBy
	accepted := slices.ContainsFunc(inviting, func(dev string) bool {
		_, offered := offers[dev]
		return offered && dev != m.d.Self && conns[dev].Connected
	})
	if !accepted {
		m.endJoinNudge(p.ID)
		return
	}
	n, ok := m.joinNudges[p.ID]
	if !ok {
		m.joinNudges[p.ID] = joinNudge{due: now.Add(joinNudgeAfter), wait: joinNudgeAfter}
		return
	}
	if now.Before(n.due) {
		return
	}
	n.due = now.Add(joinNudgeAfter)
	if fs, err := m.d.API.FolderStatus(ctx, CtlFolderID(p.ID)); err != nil || fs.GlobalFiles > 0 {
		m.joinNudges[p.ID] = n
		return // unknown, or the control folder is arriving: nothing is stuck
	}
	n.wait = min(2*n.wait, joinNudgeMaxWait)
	n.due = now.Add(n.wait)
	m.joinNudges[p.ID] = n
	key := joinNudgeKey(p.ID)
	m.logOnce(slog.LevelInfo, key, joinNudgeMsg, "pool", p.Name, "id", p.ID)
	f := ctlFolder(m.settings(), p.ID, sortedWithout(inviting, m.d.Self))
	f.Paused = true
	err := m.d.API.PutFolder(ctx, f)
	if err == nil {
		f.Paused = false
		err = m.d.API.PutFolder(ctx, f)
	}
	if err != nil && !syncthing.IsNotReady(err) {
		m.logOnce(slog.LevelWarn, key, "cannot announce the join again", "pool", p.Name, "id", p.ID, "err", err)
	}
}

func joinNudgeKey(id string) string { return id + "\x00join-nudge" }

// endJoinNudge forgets the nudgeJoin state of a pool: the join went on, or
// the pool is gone.
func (m *Manager) endJoinNudge(id string) {
	delete(m.joinNudges, id)
	m.forgetOnce(joinNudgeKey(id))
}

// rejectedReason explains the rejected status: the joiner cannot tell why no
// member accepted it, only that one was reachable.
const rejectedReason = "a member was reachable but none accepted this device: the invite code may be wrong or outdated, " +
	"the pool closed, or this device is blocked for a while after an invalid attempt; the join is still offered " +
	"and completes as soon as a member accepts it"

// forgetLogged forgets p and logs a failure instead of aborting the Tick, so
// one broken pool never blocks the others. It reports success.
func (m *Manager) forgetLogged(p store.Pool) bool {
	if err := m.forget(p); err != nil {
		m.logOnce(slog.LevelError, p.ID+"\x00forget\x00"+err.Error(), "cannot forget pool", "pool", p.Name, "id", p.ID, "err", err)
		return false
	}
	return true
}

// safeIgnores is a pool's shared ignore list as it goes to the disk (see
// diskPattern), without "#include" lines: any member could otherwise make this
// device read an arbitrary local file into its ignores. The CLI already refuses
// them; this catches other members' logs. Patterns with embedded line breaks
// are split into their lines first (each line becomes one line of .stignore),
// so an "#include" cannot hide behind one. Each dropped line is logged once per
// pool.
func (m *Manager) safeIgnores(p store.Pool, patterns []string) []string {
	var out []string
	for _, pat := range patterns {
		for l := range strings.FieldsFuncSeq(pat, func(r rune) bool { return r == '\r' || r == '\n' }) {
			disk := diskPattern(l)
			if s := shownPattern(l); s != "" && (disk == "" || strings.HasPrefix(disk, includeLine)) {
				msg := "ignoring #include line in the pool's ignore list"
				if disk == "" && strings.HasPrefix(s, escapeLine) {
					msg = "ignoring #escape line in the pool's ignore list that never had an effect"
				}
				m.warnOnce(p.ID+"\x00include\x00"+l, msg, "pool", p.Name, "line", s)
				continue
			}
			if disk != "" {
				out = append(out, disk)
			}
		}
	}
	return out
}

// warnOnce logs a warning the first time key is seen (per daemon run).
func (m *Manager) warnOnce(key, msg string, args ...any) {
	m.logOnce(slog.LevelWarn, key, msg, args...)
}

// logOnce logs msg at level the first time it is seen for key (per daemon
// run, or since forgetOnce(key)); repeats go to Debug, as spec §12r wants.
// Level and message are part of the identity, so a different problem under
// the same key (e.g. an error after waiting) is still logged.
func (m *Manager) logOnce(level slog.Level, key, msg string, args ...any) {
	id := onceID(key, level, msg)
	if m.warned[id] {
		level = slog.LevelDebug
	}
	m.warned[id] = true
	m.d.Log.Log(context.Background(), level, msg, args...)
}

func onceID(key string, level slog.Level, msg string) string {
	return key + "\x00" + level.String() + "\x00" + msg
}

// forgetOnce lets every message logged under key be logged again.
func (m *Manager) forgetOnce(key string) {
	for id := range m.warned {
		if strings.HasPrefix(id, key+"\x00") {
			delete(m.warned, id)
		}
	}
}

// removalNoticed reports whether a current member offers us the removal
// notice folder for a removal that is still current, i.e. we were removed
// but can no longer receive the control folder, and returns the lamport of
// that removal (carried in the label). A notice is outdated, and dismissed,
// if its removal is not newer than the event that (re-)admitted us (a member
// lagging behind), or if our ledger already has that removal while we are
// still a member (it lost against a concurrent removal); so is one whose
// label cannot be read. Offers from non-members are ignored.
func (m *Manager) removalNoticed(ctx context.Context, pendingFld map[string]syncthing.PendingFolder, p store.Pool, st ledger.PoolState) (uint64, bool) {
	folder := RemovedFolderID(p.ID)
	offers := pendingFld[folder].OfferedBy
	var stale []string
	for _, dev := range slices.Sorted(maps.Keys(offers)) {
		if !st.IsMember(dev) {
			continue
		}
		removedAt, ok := invite.RemovalLamport(offers[dev].Label, m.d.Self)
		if ok && removedAt > st.JoinedLamport[m.d.Self] && !slices.Contains(st.RemovalEvents[m.d.Self], removedAt) {
			return removedAt, true
		}
		stale = append(stale, dev)
	}
	if len(stale) > 0 {
		m.d.Log.Info("dismissing outdated removal notice", "pool", p.Name, "from", stale)
		m.dismissOffers(ctx, pendingFld, folder, stale)
	}
	return 0, false
}

// dismissOffers dismisses the pending offers of folder by devs (all offers
// if devs is nil). Failures are only logged: the next Tick tries again.
func (m *Manager) dismissOffers(ctx context.Context, pendingFld map[string]syncthing.PendingFolder, folder string, devs []string) {
	if devs == nil {
		devs = slices.Sorted(maps.Keys(pendingFld[folder].OfferedBy))
	}
	for _, dev := range devs {
		if err := m.d.API.DismissPendingFolder(ctx, folder, dev); err != nil {
			m.d.Log.Debug("cannot dismiss pending folder", "folder", folder, "device", dev, "err", err)
		}
	}
}

// leaveDone: nobody is left to notify, a remaining member has our "left"
// event (its completion of the control folder is 100 %; Syncthing keeps that
// figure after the member drops us), or the notify timeout passed.
func (m *Manager) leaveDone(ctx context.Context, p store.Pool, st ledger.PoolState) bool {
	peers := memberPeers(st, m.d.Self)
	if len(peers) == 0 {
		return true
	}
	elapsed := m.d.Now().Sub(m.waitingSince(p.LeftAt))
	if elapsed >= m.cfg.LeaveNotifyTimeout() {
		return true
	}
	if elapsed < leaveSettle {
		return false
	}
	for _, peer := range peers {
		c, err := m.d.API.Completion(ctx, CtlFolderID(p.ID), peer)
		if err == nil && c.Completion >= 100 {
			return true
		}
	}
	return false
}

// pathConflict re-checks a pool folder at runtime (symlinks may have
// changed) and returns why the pool must be paused, or nil. Only overlaps
// with other pools matter here, not the system or home rules, hence the
// empty pathguard.Rules.
func (m *Manager) pathConflict(p store.Pool) error {
	norm, err := pathguard.Normalize(p.Path)
	if err != nil {
		return nil // missing folder: Reconcile's vanished-folder protection applies
	}
	if norm != p.Path {
		return fmt.Errorf("pool folder %s now resolves to %s", p.Path, norm)
	}
	var others []pathguard.Existing
	for _, o := range m.d.Store.Pools() {
		if o.ID != p.ID && o.Status != store.StatusRemoved {
			others = append(others, pathguard.Existing{PoolName: o.Name, Path: o.Path})
		}
	}
	var ce *pathguard.ConflictError
	if err := (pathguard.Rules{}).Check(norm, others); errors.As(err, &ce) {
		return fmt.Errorf("pool folder overlaps another pool: %w", err)
	}
	return nil
}

// guardStep lets the join guard judge pending devices and join offers. It
// reports whether a new member was recorded. An acceptance whose `joined`
// event cannot be written yet (own-log gate) keeps the candidate, so the
// next Tick retries.
func (m *Manager) guardStep(ctx context.Context, views []PoolView, pendingDev map[string]syncthing.PendingDevice, pendingFld map[string]syncthing.PendingFolder) bool {
	m.guard.Consider(pendingDev)
	targets := map[string]JoinTarget{}
	for _, v := range views {
		if v.Local.Status == store.StatusMember && v.State.Exists {
			st := v.State
			targets[v.Local.ID] = JoinTarget{PoolID: v.Local.ID, Secret: st.Secret, Open: st.Open, IsMember: st.IsMember}
		}
	}
	cands := m.guard.Candidates()
	// A device already connected to us (a member of another pool) is
	// configured, so it is never pending and Syncthing reports no name for
	// it; take the name another pool's ledger records for it, preferably
	// one it set itself (Syncthing's device name is derived from those
	// ledgers, so asking Syncthing would add nothing).
	var known map[string]string
	nameOf := func(dev string) string {
		if n := cmp.Or(cands[dev], pendingDev[dev].Name); n != "" {
			return n
		}
		if known == nil {
			known = m.deviceNames()
		}
		return known[dev]
	}
	verdict := m.guard.Evaluate(pendingFld, targets, nameOf)
	accepted := false
	for _, a := range verdict.Accept {
		_, err := m.appendOwn(ctx, a.PoolID, ledger.TypeJoined, ledger.JoinedData{Device: a.Device, Name: a.Name})
		once := a.PoolID + "\x00accept\x00" + a.Device
		switch {
		case errors.Is(err, errNotSynced):
			m.logOnce(slog.LevelInfo, once, "new member must wait until the control folder is in sync", "pool", a.PoolID, "device", a.Device)
			continue
		case err != nil:
			m.logOnce(slog.LevelError, once, "cannot record new member", "pool", a.PoolID, "device", a.Device, "err", err)
			continue
		}
		m.forgetOnce(once)
		m.guard.Forget(a.Device)
		accepted = true
		m.d.Log.Info("accepted new pool member", "pool", a.PoolID, "device", a.Device, "name", a.Name)
	}
	for _, dev := range verdict.Ban {
		m.d.Log.Warn("rejected device with invalid join proof (wrong or old invite, or pool closed); banned",
			"device", dev, "for", m.cfg.JoinBan())
		m.dismiss(ctx, dev, pendingFld)
	}
	for _, dev := range verdict.Drop {
		m.d.Log.Info("dropped unknown device: no join offer for our pools within the probe time (not banned)", "device", dev)
		m.dismiss(ctx, dev, pendingFld)
	}
	return accepted
}

// dismiss clears a dropped device's pending entries in Syncthing. The device
// itself leaves the configuration through Reconcile, unless a pool needs it.
func (m *Manager) dismiss(ctx context.Context, dev string, pendingFld map[string]syncthing.PendingFolder) {
	if err := m.d.API.DismissPendingDevice(ctx, dev); err != nil {
		m.d.Log.Debug("cannot dismiss pending device", "device", dev, "err", err)
	}
	for _, folder := range slices.Sorted(maps.Keys(pendingFld)) {
		if _, ok := pendingFld[folder].OfferedBy[dev]; ok {
			m.dismissOffers(ctx, pendingFld, folder, []string{dev})
		}
	}
}

// recordOwnName heals a member pool whose ledger has no name for this
// device (it was accepted while already connected to the accepting member,
// before that member fell back to a name its ledgers knew; finding G6): it
// writes a `renamed` event with the configured device name, so every member
// shows it. A pool that cannot take the event right now (own-log gate,
// limits) is retried on the next Tick; the problem is logged once. The
// caller holds m.mu.
func (m *Manager) recordOwnName(ctx context.Context, views []PoolView) {
	name := m.cfg.DeviceName
	if name == "" {
		return
	}
	for _, v := range views {
		if v.Local.Status != store.StatusMember || !v.State.IsMember(m.d.Self) || v.State.Members[m.d.Self].Name != "" {
			continue
		}
		key := v.Local.ID + "\x00own-name"
		_, err := m.appendOwn(ctx, v.Local.ID, ledger.TypeRenamed, ledger.RenamedData{Name: name})
		switch {
		case errors.Is(err, errNotSynced):
			m.logOnce(slog.LevelInfo, key, "recording this device's name waits until the control folder is in sync", "pool", v.Local.Name)
		case err != nil:
			m.logOnce(slog.LevelWarn, key, "cannot record this device's name", "pool", v.Local.Name, "err", err)
		default:
			m.forgetOnce(key)
			m.d.Log.Info("recorded this device's name, the pool had none for it", "pool", v.Local.Name, "name", name)
		}
	}
}
