package pool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/pathguard"
	"github.com/masteradmin-ch/blackup/internal/store"
)

// OpenPool lets new devices join the pool ref again.
func (m *Manager) OpenPool(ctx context.Context, ref string) error { return m.setOpen(ctx, ref, true) }

// ClosePool stops new devices from joining the pool ref.
func (m *Manager) ClosePool(ctx context.Context, ref string) error {
	return m.setOpen(ctx, ref, false)
}

func (m *Manager) setOpen(ctx context.Context, ref string, open bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ready(); err != nil {
		return err
	}
	p, _, st, err := m.memberPool(ref)
	if err != nil {
		return err
	}
	if st.Open == open {
		return nil
	}
	typ := ledger.TypeClosed
	if open {
		typ = ledger.TypeOpened
	}
	if _, err := m.appendOwn(ctx, p.ID, typ, nil); err != nil {
		return err
	}
	m.d.Kick()
	return nil
}

// LeavePool leaves a pool. Files in the pool folder always stay.
//
// A member writes `left` and goes to status leaving; Tick drops the data
// folder right away and forgets the pool once a remaining member has the
// event. Any other status has nothing to announce and is forgotten at once;
// that includes leaving: a second `leave` is the user's explicit wish not
// to wait for the other members (e.g. all offline) any longer.
//
// Leaving must always work (spec §12e). A member that cannot write `left`
// safely or at all, because its own log is missing or behind
// (ledger.ErrOwnLogBehind) or the pool log reached a limit
// (ledger.ErrLogLimit), is forgotten at once without announcing it; the
// result's Note tells the user why.
func (m *Manager) LeavePool(ctx context.Context, ref string) (model.LeaveResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ready(); err != nil {
		return model.LeaveResult{}, err
	}
	var res model.LeaveResult
	p, err := m.resolve(ref)
	if err != nil {
		return res, err
	}
	switch p.Status {
	case store.StatusMember:
		_, err := m.appendOwn(ctx, p.ID, ledger.TypeLeft, nil)
		if reason := unannounceable(err); reason != nil {
			// Announcing would restart the own log and replace the full one
			// on every member (see appendOwn), or cannot be written at all.
			if err := m.forget(p); err != nil {
				return res, err
			}
			m.d.Log.Warn("cannot write `left` to the pool log; left the pool without announcing it (the other members keep listing this device until one removes it)",
				"pool", p.Name, "id", p.ID, "err", err)
			res.Note = fmt.Sprintf("the other members were not told (%v); they keep listing this device until one of them removes it", reason)
			break
		}
		if err != nil {
			return res, err
		}
		p.Status, p.LeftAt = store.StatusLeaving, m.d.Now()
		if err := m.d.Store.Put(p); err != nil {
			return res, err
		}
		m.d.Log.Info("leaving pool", "pool", p.Name, "id", p.ID)
		// Best effort: publish "left" quickly; the watcher picks it up anyway.
		if err := m.d.API.Scan(ctx, CtlFolderID(p.ID)); err != nil {
			m.d.Log.Debug("scan after leave failed", "pool", p.ID, "err", err)
		}
	default: // joining, rejected, removed, leaving: nothing (more) to announce
		if err := m.forget(p); err != nil {
			return res, err
		}
		m.d.Log.Info("forgot pool", "pool", p.Name, "id", p.ID, "status", p.Status)
	}
	m.d.Kick()
	return res, nil
}

// unannounceable returns the sentinel of an append error that keeps `left`
// from ever being written (see LeavePool), else nil.
func unannounceable(err error) error {
	for _, s := range []error{ledger.ErrOwnLogBehind, ledger.ErrLogLimit} {
		if errors.Is(err, s) {
			return s
		}
	}
	return nil
}

// forget deletes all local traces of a pool except the pool folder itself.
// The pool ID becomes part of the paths removed here, so it is validated
// first; on a bad ID nothing is deleted.
//
// The Syncthing folders of the pool may still be configured (Reconcile
// drops them later), so each folder's .stfolder marker goes first: without
// it Syncthing stops the folder and never commits the deletion of the logs
// that follows, even from a scan already running. If a marker cannot be
// removed, nothing else is deleted and the pool stays in the store.
func (m *Manager) forget(p store.Pool) error {
	dirs := []string{JoinDir(m.d.Paths.PoolsDir, p.ID), RemovedDir(m.d.Paths.PoolsDir, p.ID), CtlDir(m.d.Paths.PoolsDir, p.ID)}
	if !validPoolID(p.ID) {
		return model.Errorf(model.KindInternal, "refusing to delete files of pool with invalid ID %q", p.ID)
	}
	for _, dir := range dirs {
		if !pathguard.Within(m.d.Paths.PoolsDir, dir) {
			return model.Errorf(model.KindInternal, "refusing to delete %s: outside %s", dir, m.d.Paths.PoolsDir)
		}
	}
	for _, dir := range dirs {
		if err := os.RemoveAll(filepath.Join(dir, ".stfolder")); err != nil {
			return err
		}
	}
	if err := m.d.Store.Delete(p.ID); err != nil {
		return err
	}
	delete(m.firstContact, p.ID)
	m.endJoinNudge(p.ID)
	delete(m.historyFailed, p.ID)
	delete(m.contentWait, p.ID)
	if err := m.d.History.Remove(p.ID); err != nil {
		m.d.Log.Warn("cannot delete change history", "pool", p.Name, "err", err)
	}
	m.d.Stats.ForgetPool(p.ID)
	if err := m.d.Stats.Save(); err != nil {
		m.d.Log.Warn("cannot save statistics", "pool", p.Name, "err", err)
	}
	var errs []error
	for _, dir := range dirs {
		errs = append(errs, os.RemoveAll(dir))
	}
	return errors.Join(errs...)
}

// RemoveMember removes device (member name or device ID prefix) from the pool
// ref and rotates the pool secret, so the removed device cannot rejoin with
// an invite code it already has.
//
// `removed` is written before `secret_rotated`: if two members remove each
// other while partitioned, the removal that sorts first in the ledger wins,
// and a rotation by the loser then no longer counts (it is not a member any
// more when its rotation is applied). The other order would let the removed
// device's secret win.
//
// If rotating fails after the removal was written, calling RemoveMember again
// with the device ID (prefix) retries only the rotation.
func (m *Manager) RemoveMember(ctx context.Context, ref, device string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ready(); err != nil {
		return err
	}
	p, l, st, err := m.memberPool(ref)
	if err != nil {
		return err
	}
	dev, err := resolveMember(st, device)
	if model.KindOf(err) == model.KindNotFound {
		pending, perr := m.unrotatedRemoval(l, device)
		if perr != nil {
			return perr
		}
		if pending == "" {
			return err
		}
		return m.rotateAfterRemoval(ctx, p.ID, pending)
	}
	if err != nil {
		return err
	}
	if dev == m.d.Self {
		return model.Errorf(model.KindUsage, "use 'blackup pool leave %s' to leave a pool yourself", p.Name)
	}
	if _, err := m.appendOwn(ctx, p.ID, ledger.TypeRemoved, ledger.RemovedData{Device: dev}); err != nil {
		return err
	}
	return m.rotateAfterRemoval(ctx, p.ID, dev)
}

// rotateAfterRemoval records a fresh pool secret after dev was removed.
// The own log exists by now, so the append is never gated.
func (m *Manager) rotateAfterRemoval(ctx context.Context, id, dev string) error {
	m.d.Kick() // the removal is recorded either way
	secret, err := invite.NewSecret()
	if err == nil {
		_, err = m.appendOwn(ctx, id, ledger.TypeSecretRotated, ledger.SecretData{Secret: secret})
	}
	if err != nil {
		return fmt.Errorf("device %s removed, but rotating the pool secret failed; retry 'blackup pool remove' with that device ID: %w", dev, err)
	}
	return nil
}

// unrotatedRemoval returns the device this device removed last, if its ID
// starts with ref (>= 5 chars) and no own secret rotation followed the
// removal; else "".
func (m *Manager) unrotatedRemoval(l *ledger.Ledger, ref string) (string, error) {
	up := strings.ToUpper(strings.TrimSpace(ref))
	if len(up) < 5 {
		return "", nil
	}
	logs, err := ledger.LoadDir(l.Dir())
	if err != nil {
		return "", err
	}
	var dev string
	var removedSeq, rotatedSeq uint64
	for _, e := range logs[m.d.Self] {
		switch e.Type {
		case ledger.TypeRemoved:
			var d ledger.RemovedData
			if json.Unmarshal(e.Data, &d) == nil && e.Seq > removedSeq {
				dev, removedSeq = d.Device, e.Seq
			}
		case ledger.TypeSecretRotated:
			rotatedSeq = max(rotatedSeq, e.Seq)
		}
	}
	if removedSeq == 0 || rotatedSeq > removedSeq || !strings.HasPrefix(dev, up) {
		return "", nil
	}
	return dev, nil
}

// resolveMember accepts a unique member name or a device ID prefix (>= 5 chars).
// An exact name match wins over an ID prefix match.
func resolveMember(st ledger.PoolState, ref string) (string, error) {
	var byName, byID []string
	ref = strings.TrimSpace(ref)
	up := strings.ToUpper(ref)
	for _, mem := range st.SortedMembers() {
		if mem.Name == ref {
			byName = append(byName, mem.Device)
		}
		if len(up) >= 5 && strings.HasPrefix(mem.Device, up) {
			byID = append(byID, mem.Device)
		}
	}
	for _, hits := range [][]string{byName, byID} {
		switch len(hits) {
		case 0:
			continue
		case 1:
			return hits[0], nil
		default:
			return "", model.Errorf(model.KindUsage, "%q matches several members, use a longer device ID", ref)
		}
	}
	return "", model.Errorf(model.KindNotFound, "no member %q in this pool", ref)
}

// Ignores returns the ignore patterns of the pool ref as the user sees them
// (see shownPattern), as the other methods here do.
func (m *Manager) Ignores(ctx context.Context, ref string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, _, st, err := m.memberPool(ref)
	if err != nil {
		return nil, err
	}
	return shownList(st.Ignores), nil
}

// SetIgnores replaces the ignore patterns (trimmed, blanks and duplicates
// dropped) and returns the new list. Lines that are there already stay as they
// are stored.
func (m *Manager) SetIgnores(ctx context.Context, ref string, patterns []string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, _, st, err := m.memberPool(ref)
	if err != nil {
		return nil, err
	}
	if err := checkPatterns(patterns, shownList(st.Ignores)); err != nil {
		return nil, err
	}
	next := mergePatterns(st.Ignores, patterns)
	if !slices.Equal(next, st.Ignores) {
		if err := checkEscape(next); err != nil {
			return nil, err
		}
	}
	return m.setIgnores(ctx, p, st, next)
}

// AddIgnores appends patterns that are not in the list yet, without "(?d)", and
// returns the new list.
func (m *Manager) AddIgnores(ctx context.Context, ref string, patterns []string) ([]string, error) {
	if err := checkPatterns(patterns, nil); err != nil {
		return nil, err
	}
	for _, pat := range patterns {
		if s := shownPattern(pat); setsEscape(s) { // added at the end it can never hold
			return nil, model.Errorf(model.KindUsage, "%q must stand before all patterns; put it at the top of the whole list instead", s)
		}
	}
	if err := checkEscape(shownList(patterns)); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, _, st, err := m.memberPool(ref)
	if err != nil {
		return nil, err
	}
	next, have := slices.Clone(st.Ignores), shownList(st.Ignores)
	for _, pat := range shownList(patterns) {
		if !slices.Contains(have, pat) {
			next = append(next, pat)
		}
	}
	return m.setIgnores(ctx, p, st, next)
}

// RemoveIgnores drops every line that shows the same as one of patterns, which
// may have "(?d)" or not. Unknown patterns are a usage error and change nothing.
func (m *Manager) RemoveIgnores(ctx context.Context, ref string, patterns []string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, _, st, err := m.memberPool(ref)
	if err != nil {
		return nil, err
	}
	// Match against the current list, so naming a pattern twice (or in both
	// its short and stored form) is fine.
	have, drop := shownList(st.Ignores), map[string]bool{}
	var unknown []string
	for _, pat := range patterns {
		s := shownPattern(pat)
		if !slices.Contains(have, s) {
			unknown = append(unknown, pat)
			continue
		}
		drop[s] = true
	}
	if len(unknown) > 0 {
		return nil, model.Errorf(model.KindUsage, "not in the ignore list: %s", strings.Join(unknown, ", "))
	}
	next := slices.DeleteFunc(slices.Clone(st.Ignores), func(x string) bool { return drop[shownPattern(x)] })
	return m.setIgnores(ctx, p, st, next)
}

// checkPatterns rejects user-supplied ignore patterns that must not reach
// the shared ignore list:
//   - multi-line patterns (each entry becomes one line of .stignore),
//   - "#include" directives: any member could make every device read an
//     arbitrary local file into its ignore list. Also behind a "(?d)", which
//     is taken away. One of the shown lines may come back: it stays as it is
//     stored, where it does nothing or is the name of a file.
//
// checkEscape is for "#escape"; any other line that begins with "#" is a pattern.
func checkPatterns(patterns, shown []string) error {
	for _, p := range patterns {
		if strings.ContainsAny(p, "\r\n") {
			return model.Errorf(model.KindUsage, "ignore pattern must be a single line: %q", p)
		}
		if s := shownPattern(p); strings.HasPrefix(s, includeLine) && !slices.Contains(shown, s) {
			return model.Errorf(model.KindUsage, "#include is not allowed in pool ignore patterns: %q", p)
		}
	}
	return nil
}

// setIgnores cleans patterns, in stored form, records them if they differ from
// the current list and returns them as shown. The caller must hold m.mu.
func (m *Manager) setIgnores(ctx context.Context, p store.Pool, st ledger.PoolState, patterns []string) ([]string, error) {
	clean := []string{}
	for _, pat := range patterns {
		pat = strings.TrimSpace(pat)
		if pat != "" && !slices.Contains(clean, pat) {
			clean = append(clean, pat)
		}
	}
	write := func() error { // while Syncthing cannot be given the list
		if err := m.writeIgnores(p, st.Ignores, clean); err != nil {
			return model.Errorf(model.KindConflict, "the exclude list is saved but does not hold yet: %v; repair that before Syncthing starts again, or what it leaves out may be synced", err)
		}
		return nil
	}
	if slices.Equal(clean, st.Ignores) {
		if m.ready() != nil { // it may be here because writing it failed
			if err := write(); err != nil {
				return nil, err
			}
		}
		return shownList(clean), nil
	}
	_, err := m.appendOwn(ctx, p.ID, ledger.TypeIgnoresSet, ledger.IgnoresData{Patterns: clean})
	if errors.Is(err, ledger.ErrLineTooLong) {
		return nil, model.Errorf(model.KindUsage, "ignore list too large: %d patterns do not fit into one pool log line (limit %d bytes); use fewer or shorter patterns", len(clean), ledger.MaxLineBytes)
	}
	if stopped := m.ready(); stopped != nil {
		if errors.Is(err, errNotSynced) { // only the others can help
			return nil, stopped
		}
		if err == nil {
			if werr := write(); werr != nil {
				m.d.Kick()
				return nil, werr
			}
		}
	}
	if err != nil {
		return nil, err
	}
	m.d.Kick()
	return shownList(clean), nil
}

// SetDeviceName stores the device name and announces it in every pool this
// device is a member of. Either all pools can take the rename or nothing
// changes (KindConflict while a control folder is not yet synced or a pool
// log reached a limit).
// A disk I/O error while writing may still leave the config saved and only
// some pools renamed (accepted: calling it again completes the rename).
func (m *Manager) SetDeviceName(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ready(); err != nil {
		return err
	}
	name, err := validateName(name)
	if err != nil {
		return err
	}
	var todo []string
	for _, p := range m.d.Store.Pools() {
		if p.Status != store.StatusMember {
			continue
		}
		l := m.ledger(p.ID)
		l.OwnSeqMark = p.OwnSeq
		st, err := l.State()
		if err != nil {
			return err
		}
		if st.Members[m.d.Self].Name == name {
			continue
		}
		if err := ledger.CheckOwnSeq(st.LastSeq[m.d.Self], p.OwnSeq); err != nil {
			return fmt.Errorf("pool %q: %w", p.Name, m.ownLogBehind(p.ID, p.OwnSeq, err))
		}
		if err := l.CheckLimits(st); err != nil {
			return fmt.Errorf("pool %q: %w", p.Name, logLimit(p.Name, err))
		}
		if err := m.ownLogSafe(ctx, p.ID, l); err != nil {
			return err
		}
		todo = append(todo, p.ID)
	}
	cfg := m.cfg
	cfg.DeviceName = name
	if err := cfg.Save(m.d.ConfigPath); err != nil {
		return err
	}
	m.cfg = cfg
	for _, id := range todo {
		if _, err := m.appendOwn(ctx, id, ledger.TypeRenamed, ledger.RenamedData{Name: name}); err != nil {
			return err
		}
	}
	m.d.Kick()
	return nil
}
