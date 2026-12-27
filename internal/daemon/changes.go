package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// ChangeEventTypes are the Syncthing events the change history records.
//
// This must stay exactly this pair (Phase-2 spec §9.1, F19): it equals
// Syncthing's DiskEventMask, whose subscription Syncthing creates at startup,
// so the first poll also gets the changes from the scan/pull right after a
// (re)start. Any other combination (a third type, or only one of the two)
// makes Syncthing create a new, empty subscription on the first request and
// lose everything before it.
var ChangeEventTypes = []string{"LocalChangeDetected", "RemoteChangeDetected"}

// gapBatchSize is the size of Syncthing's event buffer for these events
// (measured in the spike, Phase-2 spec §9): a poll returning that many
// events may have missed older ones.
var gapBatchSize = 1000

// Recorder stores change events (implemented by pool.Manager).
type Recorder interface {
	RecordChanges(evs []syncthing.Event)
	RecordGap(reason string)
}

// WatchChanges long-polls change events with its own cursor until ctx ends.
// Unlike WatchEvents it keeps the cursor after a request error, so no event
// is recorded twice. It only resets the cursor when Syncthing restarted
// unexpectedly (restarts, the supervisor's restart count, changed; event IDs
// start over) and records that as a gap, since changes shortly before the
// crash may be lost. The count at the start is the baseline: a normal start
// is no gap. restarts may be nil.
func WatchChanges(ctx context.Context, api syncthing.API, rec Recorder, restarts func() int, log *slog.Logger) {
	generation := func() int {
		if restarts == nil {
			return 0
		}
		return restarts()
	}
	gen, since := generation(), 0
	for ctx.Err() == nil {
		evs, err := api.Events(ctx, since, ChangeEventTypes, eventPollTimeout)
		if g := generation(); g != gen {
			// evs may come from either process: drop them and re-read the
			// new one from the start.
			log.Info("syncthing restarted, change history may be incomplete")
			gen, since = g, 0
			rec.RecordGap("Syncthing restarted unexpectedly; changes shortly before may be missing")
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Debug("waiting for change events failed", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		if len(evs) == 0 {
			continue
		}
		since = evs[len(evs)-1].ID
		if len(evs) >= gapBatchSize {
			rec.RecordGap("many changes at once; older ones may be missing")
		}
		rec.RecordChanges(evs)
	}
}
