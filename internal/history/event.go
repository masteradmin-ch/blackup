package history

import (
	"encoding/json"
	"path"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// changeData is the payload of Syncthing's LocalChangeDetected and
// RemoteChangeDetected events (Phase-2 spec §9).
type changeData struct {
	Folder     string `json:"folder"`
	Path       string `json:"path"`
	Type       string `json:"type"`
	Action     string `json:"action"`
	ModifiedBy string `json:"modifiedBy"`
}

// FromEvent converts a change event of a pool data folder ("bk-<pool-id>")
// into an entry. Control, join and notice folders and unknown actions are
// skipped. For remote changes Device is Syncthing's short device ID.
//
// Syncthing 2.1.3 only ever sends action "modified" or "deleted" for these
// events (spike, spec §9/§9.1); "added" never occurs, not even for brand
// new files. FromEvent still accepts "added" and maps it to ActionModified,
// purely forward-compat should a future Syncthing version send it. Any
// other action value is ignored (ok=false).
func FromEvent(ev syncthing.Event, self string) (string, Entry, bool) {
	var d changeData
	if json.Unmarshal(ev.Data, &d) != nil {
		return "", Entry{}, false
	}
	pool, ok := strings.CutPrefix(d.Folder, "bk-")
	if !ok || !invite.ValidPoolID(pool) {
		return "", Entry{}, false
	}
	action := d.Action
	switch action {
	case "added":
		action = ActionModified
	case ActionModified, ActionDeleted:
	default:
		return "", Entry{}, false
	}
	e := Entry{At: ev.Time.UTC(), Action: action, Kind: d.Type, Path: d.Path}
	switch ev.Type {
	case "LocalChangeDetected":
		e.Origin, e.Device = OriginLocal, self
	case "RemoteChangeDetected":
		e.Origin, e.Device = OriginRemote, d.ModifiedBy
	default:
		return "", Entry{}, false
	}
	if e.Action != ActionDeleted && strings.Contains(path.Base(d.Path), ".sync-conflict-") {
		e.Action = ActionConflict
	}
	return pool, e, true
}
