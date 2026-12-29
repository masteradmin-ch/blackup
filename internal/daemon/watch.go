package daemon

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/watch"
)

// conflictMinInterval: the conflict copies are counted by walking every
// pool folder, at most this often (Phase-4 spec §4.1, Review Focus 2).
var conflictMinInterval = 60 * time.Second

func newConflictCounts(count func(context.Context) (map[string]model.ConflictCount, error), changed func()) *watch.Throttled[map[string]model.ConflictCount] {
	return watch.NewThrottled(count, conflictMinInterval, changed)
}

// pokeConflicts asks for a fresh count after a tick, but while paused only
// for the first one: walking every file each minute would cost what the
// pause is meant to save. The tick after the resume counts again.
func pokeConflicts(c *watch.Throttled[map[string]model.ConflictCount], paused func() bool) {
	if _, counted := c.Value(); !counted || !paused() {
		c.Poke()
	}
}

// watchDeps are the cheap reads one watch evaluation is made of. None of
// them walks the file system or asks the hub.
type watchDeps struct {
	Status    func(context.Context) (model.StatusView, error)
	Conflicts func() (map[string]model.ConflictCount, bool)           // cached; see newConflictCounts
	Alarms    func() []model.AlarmView                                // this device's own, never the hub's
	Backup    func(context.Context) ([]model.BackupStatusView, error) // nil: no backup manager
	Update    func() model.UpdateView                                 // nil: no look for new releases
}

// watchSource evaluates the summary and one fingerprint per topic. Every
// evaluation builds a fresh summary. Only a failing Status fails the
// evaluation; a backup error is part of the backup fingerprint.
func watchSource(d watchDeps) watch.Source {
	return func(ctx context.Context) (watch.Snapshot, error) {
		sv, err := d.Status(ctx)
		if err != nil {
			return watch.Snapshot{}, err
		}
		pools := sv.Pools
		sv.Pools = nil
		conflicts, ok := d.Conflicts()
		conflictsPrint := watch.Fingerprint(conflicts)
		if !ok { // before the first walk; its end is a change, also without conflicts
			conflictsPrint = "pending"
		}
		alarms := d.Alarms()
		var bk any = []model.BackupStatusView{}
		if d.Backup != nil {
			if b, err := d.Backup(ctx); err != nil {
				bk = "error: " + err.Error()
			} else {
				bk = stableBackup(b, time.Now())
			}
		}
		status := struct {
			model.StatusView
			NewVersion string
		}{StatusView: sv}
		if d.Update != nil {
			if u := d.Update(); u.Available {
				status.NewVersion = u.Latest
			}
		}
		sum := watch.Summarize(pools, conflicts, alarms, sv.PauseView)
		sum.ConflictsPending = !ok
		return watch.Snapshot{
			Summary: sum,
			Fingerprints: map[string]string{
				model.TopicStatus:    watch.Fingerprint(status),
				model.TopicPools:     watch.Fingerprint(stablePools(pools)),
				model.TopicConflicts: conflictsPrint,
				model.TopicAlarms:    watch.Fingerprint(alarms),
				model.TopicBackup:    watch.Fingerprint(bk),
			},
		}, nil
	}
}

// stablePools drops of each member what moves all the time (when it was seen
// or in sync, bytes, fractions of a percent), so that an idle connected pool
// causes no events. A new whole percent or missing file count stays one.
func stablePools(pools []model.PoolSummary) []model.PoolSummary {
	out := slices.Clone(pools)
	for i := range out {
		out[i].MemberList = slices.Clone(out[i].MemberList)
		for j := range out[i].MemberList {
			mv := &out[i].MemberList[j]
			mv.LastSeen, mv.NeverSeen, mv.LastSynced, mv.NeedBytes = nil, false, nil, 0
			if mv.Completion != nil {
				pct := math.Floor(*mv.Completion)
				mv.Completion = &pct
			}
		}
	}
	return out
}

// stableBackup drops Next where it is not after now: a due or running backup
// reports Next = the time of the query, which would change the fingerprint
// on every evaluation; "due now" says nothing beyond State and Reason.
func stableBackup(views []model.BackupStatusView, now time.Time) []model.BackupStatusView {
	out := slices.Clone(views)
	for i := range out {
		if out[i].Next != nil && !out[i].Next.After(now) {
			out[i].Next = nil
		}
	}
	return out
}
