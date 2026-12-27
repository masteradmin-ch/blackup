package history

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

func sev(typ, folder, path, action, by string) syncthing.Event {
	d, _ := json.Marshal(map[string]string{"folder": folder, "path": path, "type": "file", "action": action, "modifiedBy": by})
	return syncthing.Event{ID: 1, Type: typ, Time: time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC), Data: d}
}

func TestFromEvent(t *testing.T) {
	pool, e, ok := FromEvent(sev("LocalChangeDetected", "bk-"+pid, "a/b.txt", "modified", "SELFSHO"), "SELF-FULL")
	if !ok || pool != pid || e.Origin != OriginLocal || e.Device != "SELF-FULL" || e.Action != ActionModified || e.Path != "a/b.txt" || e.Kind != "file" {
		t.Fatalf("%v %s %+v", ok, pool, e)
	}
	_, e, ok = FromEvent(sev("RemoteChangeDetected", "bk-"+pid, "x", "deleted", "ABCDEFG"), "SELF")
	if !ok || e.Origin != OriginRemote || e.Device != "ABCDEFG" || e.Action != ActionDeleted {
		t.Fatalf("%+v", e)
	}
	// Conflict copy: Syncthing 2.1.3 only ever sends "modified" or "deleted"
	// (never "added", spike §9); a conflict copy therefore arrives as
	// "modified" with a .sync-conflict- path.
	_, e, _ = FromEvent(sev("RemoteChangeDetected", "bk-"+pid, "d/f.sync-conflict-20260928-120000-ABCDEFG.txt", "modified", "ABCDEFG"), "SELF")
	if e.Action != ActionConflict {
		t.Fatalf("conflict copy: %+v", e)
	}
	// Forward compat: should Syncthing ever send "added", it maps to modified.
	_, e, ok = FromEvent(sev("LocalChangeDetected", "bk-"+pid, "new.txt", "added", "SELF"), "SELF")
	if !ok || e.Action != ActionModified {
		t.Fatalf("added forward-compat: %v %+v", ok, e)
	}
	for _, ev := range []syncthing.Event{
		sev("LocalChangeDetected", "bk-"+pid+"-ctl", "log/x.jsonl", "modified", "S"),
		sev("LocalChangeDetected", "other", "x", "modified", "S"),
		sev("StateChanged", "bk-"+pid, "x", "modified", "S"),
		sev("LocalChangeDetected", "bk-"+pid, "x", "exploded", "S"), // unknown action -> ignored
		{Type: "LocalChangeDetected", Data: []byte("{bad")},
	} {
		if _, _, ok := FromEvent(ev, "SELF"); ok {
			t.Errorf("accepted %s %s", ev.Type, ev.Data)
		}
	}
}
