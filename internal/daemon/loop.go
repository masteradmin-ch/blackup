package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// EventTypes are the Syncthing events that can change what blackup must do.
var EventTypes = []string{
	"PendingDevicesChanged", "PendingFoldersChanged", "DeviceConnected", "DeviceDisconnected",
	"LocalIndexUpdated", "RemoteIndexUpdated", "ItemFinished", "FolderErrors", "StateChanged",
}

// eventPollTimeout is the server-side long-poll duration for /rest/events.
const eventPollTimeout = 50 * time.Second

// Ticker runs one reconcile cycle.
type Ticker interface {
	Tick(ctx context.Context) error
}

// afterTick runs after every tick, failed or not (a failed tick may still
// have changed something), e.g. to tell watchers to look again.
type afterTick struct {
	Ticker
	after func()
}

func (a afterTick) Tick(ctx context.Context) error {
	err := a.Ticker.Tick(ctx)
	a.after()
	return err
}

// RunLoop ticks once at start, then on every interval and shortly after kicks
// (bursts of kicks within debounce collapse into one tick).
func RunLoop(ctx context.Context, t Ticker, kick <-chan struct{}, interval, debounce time.Duration, log *slog.Logger) {
	run := func() {
		if err := t.Tick(ctx); err != nil && ctx.Err() == nil {
			log.Warn("reconcile failed, will retry", "err", err)
		}
	}
	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var debounced <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-kick:
			if debounced == nil {
				debounced = time.After(debounce)
			}
		case <-debounced:
			debounced = nil
			run()
		case <-ticker.C:
			run()
		}
	}
}

// WatchEvents long-polls Syncthing events and kicks the loop on any of them.
// It returns when ctx ends.
//
// Syncthing numbers events from 1 again after a restart and only returns
// events with an ID above the requested cursor, so a stale cursor would hide
// every event until the new IDs catch up. The cursor is therefore reset after
// any request error and whenever restarts (the supervisor's restart count;
// may be nil) changes. A restart also kicks the loop by itself.
func WatchEvents(ctx context.Context, api syncthing.API, kick chan<- struct{}, restarts func() int, log *slog.Logger) {
	generation := func() int {
		if restarts == nil {
			return 0
		}
		return restarts()
	}
	gen := generation()
	since := 0
	for ctx.Err() == nil {
		evs, err := api.Events(ctx, since, EventTypes, eventPollTimeout)
		if g := generation(); g != gen {
			log.Info("syncthing restarted, resetting event cursor")
			gen, since = g, 0
			nudge(kick)
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Debug("waiting for syncthing events failed", "err", err)
			since = 0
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
		if relevantEvents(evs) {
			nudge(kick)
		}
	}
}

// relevantEvents reports whether any event in evs is worth an immediate
// reconcile Tick, instead of waiting for the periodic one. Without this
// filter, a large data-folder sync fires LocalIndexUpdated/ItemFinished
// (and RemoteIndexUpdated/StateChanged) many times per second, and with the
// debounce that meant a full Tick (several REST calls under the manager's
// lock) roughly 3x/s for the whole sync's duration, blocking CLI calls.
func relevantEvents(evs []syncthing.Event) bool {
	for _, ev := range evs {
		if relevantEvent(ev) {
			return true
		}
	}
	return false
}

// relevantEvent applies the per-event-type filter: PendingDevicesChanged,
// PendingFoldersChanged, DeviceConnected, DeviceDisconnected and
// FolderErrors always matter (they are rare, or a real problem regardless
// of which folder). The four high-volume per-folder events only matter for
// the pool's control-plane folders (bk-<id>-ctl, bk-<id>-join,
// bk-<id>-removed) — never for the plain data folder (bk-<id>) itself, since
// nothing the reconciler does depends on data-folder sync progress and the
// periodic tick still runs. An event whose folder cannot be determined
// (unexpected shape) is treated as relevant, failing open rather than
// silently missing something that does matter.
func relevantEvent(ev syncthing.Event) bool {
	switch ev.Type {
	case "LocalIndexUpdated", "RemoteIndexUpdated", "ItemFinished", "StateChanged":
		folder, ok := eventFolder(ev)
		if !ok {
			return true
		}
		return isControlFolder(folder)
	default:
		return true
	}
}

// eventFolder extracts the "folder" field Syncthing's per-folder events
// carry in their Data payload.
func eventFolder(ev syncthing.Event) (string, bool) {
	var d struct {
		Folder string `json:"folder"`
	}
	if err := json.Unmarshal(ev.Data, &d); err != nil || d.Folder == "" {
		return "", false
	}
	return d.Folder, true
}

// isControlFolder reports whether id is one of a pool's control-plane
// folders (ctl, join offer or removal notice) rather than its data folder.
func isControlFolder(id string) bool {
	return strings.HasSuffix(id, "-ctl") || strings.HasSuffix(id, "-join") || strings.HasSuffix(id, "-removed")
}

// nudge requests a tick without blocking; a pending request is enough.
func nudge(kick chan<- struct{}) {
	select {
	case kick <- struct{}{}:
	default:
	}
}
