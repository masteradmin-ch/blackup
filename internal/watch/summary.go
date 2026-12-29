package watch

import (
	"maps"
	"slices"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// Summarize builds the watch summary (Phase-4 spec §4.1) from the pools (as
// ListPools returns them), the cached number of conflicts per pool ID
// and this device's own active alarms. Only unacknowledged, unresolved
// alarms of severity "alarm" count; hints never make the overall state
// "problem". Problems come in a fixed order: Syncthing, rejected, folder errors,
// conflicts, alarms per pool, device-wide alarms. While paused the overall
// state is "paused" and no pool is syncing; the problems stay listed. Until
// Syncthing is back after a pause it is never "ok".
func Summarize(pools []model.PoolSummary, conflicts map[string]model.ConflictCount, alarms []model.AlarmView, pause model.PauseView) model.WatchSummary {
	s := model.WatchSummary{PauseView: pause, Pools: len(pools), Problems: []model.WatchProblem{}}
	names := make(map[string]string, len(pools))
	for _, p := range pools {
		names[p.ID] = p.Name
		if !pause.Paused && syncing(p) {
			s.SyncingPools++
		}
	}
	add := func(kind string, p model.PoolSummary, count int) {
		s.Problems = append(s.Problems, model.WatchProblem{Kind: kind, PoolID: p.ID, Pool: p.Name, Count: count})
	}
	if pause.Change == model.PauseFailed {
		s.Problems = append(s.Problems, model.WatchProblem{Kind: model.ProblemSyncthing})
	}
	for _, p := range pools {
		if p.Status == "rejected" {
			add(model.ProblemRejected, p, 0)
		}
	}
	for _, p := range pools {
		if p.Status != "rejected" && p.Error != "" {
			add(model.ProblemFolderError, p, 0)
		}
	}
	for _, p := range pools {
		if n := conflicts[p.ID]; n.Copies > 0 {
			s.Conflicts += n.Copies
			s.ConflictFiles += n.Files
			add(model.ProblemConflict, p, n.Copies)
			s.Problems[len(s.Problems)-1].Files = n.Files
		}
	}
	perPool, device := map[string]int{}, 0
	for _, a := range alarms {
		if a.Severity != model.SeverityAlarm || a.Acked != nil || a.Resolved != nil {
			continue
		}
		s.AlarmsUnacked++
		switch {
		case a.PoolID != "":
			perPool[a.PoolID]++
		case a.Key == "pause:syncthing" && pause.Change == model.PauseFailed:
			// ProblemSyncthing says the same, with the reason
		default:
			device++
		}
	}
	for _, id := range slices.Sorted(maps.Keys(perPool)) {
		s.Problems = append(s.Problems, model.WatchProblem{Kind: model.ProblemAlarm, PoolID: id, Pool: names[id], Count: perPool[id]})
	}
	if device > 0 {
		s.Problems = append(s.Problems, model.WatchProblem{Kind: model.ProblemAlarm, Count: device})
	}
	switch {
	case pause.Paused:
		s.Overall = model.OverallPaused
	case len(s.Problems) > 0:
		s.Overall = model.OverallProblem
	case s.SyncingPools > 0 || pause.Change == model.PauseStarting:
		s.Overall = model.OverallSyncing
	default:
		s.Overall = model.OverallOK
	}
	return s
}

// syncing: this device is still catching up with the pool (or joining or
// leaving it). Other members being behind is shown in the pool's detail,
// not here, or an offline member would keep the tray "syncing" forever.
func syncing(p model.PoolSummary) bool {
	switch p.Status {
	case "joining", "leaving":
		return true
	case "member":
		if p.State == "unknown" { // folder status query failed: not evidence of syncing
			return false
		}
		return p.Completion < 100 || p.State == "syncing" || p.State == "sync-preparing"
	}
	return false
}
