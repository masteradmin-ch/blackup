package pool

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
)

// paused reports whether this device is paused now.
func (m *Manager) paused() bool { return m.d.Paused != nil && m.d.Paused() }

// ready is nil when Syncthing can be asked, else what to answer to an action
// that needs it.
func (m *Manager) ready() error {
	if m.paused() {
		return model.ErrPaused
	}
	if m.d.Ready != nil {
		return m.d.Ready()
	}
	return nil
}

// waitingSince is since when the others can have answered something that
// began at t: neither a pause nor the start of Syncthing after it was their
// silence.
func (m *Manager) waitingSince(t time.Time) time.Time {
	ends := []time.Time{m.syncthingSince}
	if m.d.ResumedAt != nil { // also from before the daemon started
		ends = append(ends, m.d.ResumedAt())
	}
	for _, at := range ends {
		if at.After(t) && !at.After(m.d.Now()) { // later: the clock was set back
			t = at
		}
	}
	return t
}

// SyncthingStarted is called when Syncthing runs again after a pause, before
// anything else asks it. What was concluded from watching the others starts
// over, as it does when the daemon starts, and so does the time they have.
func (m *Manager) SyncthingStarted() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.syncthingSince = m.d.Now()
	m.started = m.syncthingSince // counts as a change, see BackupPools
	clear(m.firstContact)
	for id := range m.joinNudges {
		m.endJoinNudge(id)
	}
	clear(m.markerSeen)
	for _, w := range m.contentWait {
		clear(w.looks)
	}
	m.guard.Restart()
}

// WriteIgnores is called before every start of Syncthing, which scans before
// the first tick: what was excluded shortly before it stopped may not have
// reached it, and after an update the file may still have the lines of the older
// version. A failure shows at the pool until a tick has set the ignores.
func (m *Manager) WriteIgnores() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.d.Store.Pools() {
		st, err := m.ledger(p.ID).State()
		switch {
		case p.Status != store.StatusMember:
			continue
		case err != nil || !st.Exists: // the tick reports it and leaves the folder as it is
			err = m.renewIgnoreFile(p)
		case !st.IsMember(m.d.Self):
			continue
		default:
			err = m.writeIgnores(p, st.Ignores, st.Ignores)
		}
		if err != nil {
			text := "the exclude list may not hold yet: " + err.Error()
			if !slices.Contains(m.issues[p.ID], text) {
				m.issues[p.ID] = append(m.issues[p.ID], text)
				m.d.Log.Error("cannot write the ignores before Syncthing starts", "pool", p.Name, "err", err)
			}
		}
	}
}

// ignoresInUse reports whether Syncthing will read the pool folder's ignore
// file. Without the marker the folder's disk may not be there, and Syncthing
// does not scan either.
func (m *Manager) ignoresInUse(p store.Pool) bool {
	_, err := os.Stat(filepath.Join(p.Path, ".stfolder"))
	return err == nil && m.pathConflict(p) == nil
}

// renewIgnoreFile brings the ignore file of a pool whose list is not known into
// the form of today, so that not even then Syncthing deletes ignored files.
func (m *Manager) renewIgnoreFile(p store.Pool) error {
	if !m.ignoresInUse(p) {
		return nil
	}
	file := filepath.Join(p.Path, ".stignore")
	have, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if now := diskContent(string(have)); err == nil && now != string(have) {
		err = fsutil.WriteFileAtomic(file, []byte(now), 0o644)
	}
	if err != nil {
		return fmt.Errorf("cannot renew %s: %w", file, err)
	}
	return nil
}

// writeIgnores puts lines into the pool folder's ignore file while Syncthing
// is not ready. It scans as soon as it starts, before a tick could give it
// the new ignores, and would send what they leave out. A file that is not
// blackup's own list, old, also in the form of v0.8.0, is kept as for a new
// folder. The caller holds m.mu. After a failure the tick still sets the
// ignores.
func (m *Manager) writeIgnores(p store.Pool, old, lines []string) error {
	if !m.ignoresInUse(p) {
		return nil
	}
	file, content := filepath.Join(p.Path, ".stignore"), ignoreFile(m.safeIgnores(p, lines))
	have, err := os.ReadFile(file)
	missing := errors.Is(err, fs.ErrNotExist)
	if string(have) == content && (err == nil || missing) {
		return nil
	}
	if err == nil && diskContent(string(have)) != ignoreFile(m.safeIgnores(p, old)) {
		var bak string
		if bak, err = backupIgnoreFile(file, content, filepath.Join(m.settings().IgnoreBackupDir, p.ID+".stignore")); bak != "" && err == nil {
			m.d.Log.Info("kept the folder's own ignore file", "pool", p.Name, "copy", bak)
		}
	}
	if err == nil || missing {
		err = fsutil.WriteFileAtomic(file, []byte(content), 0o644)
	}
	if err != nil {
		return fmt.Errorf("cannot write %s: %w", file, err)
	}
	return nil
}
