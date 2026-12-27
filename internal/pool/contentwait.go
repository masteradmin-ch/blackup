package pool

import (
	"time"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// emptyPoolAfter is how long another member must be connected and sharing
// the data folder, with no content known, before a pool admitted in this
// run counts as empty rather than waiting for its index.
var emptyPoolAfter = 20 * time.Second

// contentWait is a pool admitted in this run that waits for its first
// content (see awaitingContent).
type contentWait struct {
	admitted time.Time
	looks    map[string]memberLook // other member -> what the looks saw
}

// memberLook is what the looks at a waiting pool saw of one other member:
// notValid if the last telling look saw it not connected or not sharing,
// else validFrom, the first valid look after such a look (or after a look
// over a connection of unknown start; zero if neither happened).
type memberLook struct {
	notValid  bool
	validFrom time.Time
}

func newContentWait(admitted time.Time) *contentWait {
	return &contentWait{admitted: admitted, looks: map[string]memberLook{}}
}

// awaitingContent reports whether pool id still waits for its first
// content. Right after admission the pool log has arrived but the other
// members' index of the data folder may not have: Syncthing then reports the
// folder idle with an empty global state, which must not read as in sync.
//
// Only pools admitted in this daemon run wait (Manager.contentWait). The
// wait ends for good once fs shows any content, once st (the pool's ledger
// state) lists no other member, or once some other member has been
// connected and sharing the folder (remote state "valid" in sync, peerSync's
// result) for emptyPoolAfter: that member had the time to send its index,
// so the pool is empty. It counts as valid since the latest of the
// admission, its current connection's start (conns) and the first look that
// saw it valid after one that saw it not connected or not sharing; with a
// connection of unknown start, at the earliest since the first valid look.
// A look that cannot tell (failed query, empty remote state, member not in
// conns) changes nothing. The caller must hold m.mu.
func (m *Manager) awaitingContent(id string, fs syncthing.FolderStatus, st ledger.PoolState, sync map[string]*syncthing.Completion, conns map[string]syncthing.Connection) bool {
	w, ok := m.contentWait[id]
	if !ok {
		return false
	}
	if fs.GlobalFiles > 0 || fs.GlobalDirectories > 0 || fs.GlobalSymlinks > 0 || fs.GlobalBytes > 0 ||
		st.Exists && len(memberPeers(st, m.d.Self)) == 0 {
		delete(m.contentWait, id)
		return false
	}
	now := m.d.Now()
	for dev, c := range sync {
		conn, known := conns[dev] // Syncthing lists every configured device
		switch {
		case c != nil && c.RemoteState != "" && c.RemoteState != syncthing.RemoteStateValid, known && !conn.Connected:
			w.looks[dev] = memberLook{notValid: true}
		case c == nil || c.RemoteState == "" || !known:
			// cannot tell
		default:
			l := w.looks[dev]
			if l.notValid || conn.StartedAt.IsZero() && l.validFrom.IsZero() {
				l = memberLook{validFrom: now}
				w.looks[dev] = l
			}
			if now.Sub(latest(w.admitted, conn.StartedAt, l.validFrom)) >= emptyPoolAfter {
				delete(m.contentWait, id)
				return false
			}
		}
	}
	return true
}

func latest(ts ...time.Time) time.Time {
	var out time.Time
	for _, t := range ts {
		if t.After(out) {
			out = t
		}
	}
	return out
}
