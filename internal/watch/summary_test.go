package watch

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func pool(id, name, status, state string, completion float64) model.PoolSummary {
	return model.PoolSummary{ID: id, Name: name, Status: status, State: state, Completion: completion}
}

func TestSummarizeEmptyIsOK(t *testing.T) {
	s := Summarize(nil, nil, nil, model.PauseView{})
	if s.Overall != model.OverallOK || s.Pools != 0 || s.Problems == nil || len(s.Problems) != 0 {
		t.Fatalf("summary = %+v", s)
	}
	b, _ := json.Marshal(s)
	if string(b) != `{"paused":false,"overall":"ok","pools":0,"syncing_pools":0,"conflicts":0,"conflict_files":0,"alarms_unacked":0,"problems":[]}` {
		t.Fatalf("json %s", b)
	}
}

func TestSummarizeSyncingRules(t *testing.T) {
	for _, c := range []struct {
		p       model.PoolSummary
		syncing bool
	}{
		{pool("a", "a", "member", "idle", 100), false},
		{pool("a", "a", "member", "idle", 99.5), true},
		{pool("a", "a", "member", "syncing", 100), true},
		{pool("a", "a", "member", "sync-preparing", 100), true},
		{pool("a", "a", "member", "scanning", 100), false},
		{pool("a", "a", "member", "unknown", 0), false},
		{pool("a", "a", "joining", "waiting-for-member", 0), true},
		{pool("a", "a", "leaving", "leaving", 0), true},
		{pool("a", "a", "removed", "removed", 0), false},
	} {
		s := Summarize([]model.PoolSummary{c.p}, nil, nil, model.PauseView{})
		if got := s.SyncingPools == 1; got != c.syncing {
			t.Errorf("%+v: syncing = %v, want %v", c.p, got, c.syncing)
		}
		want := model.OverallOK
		if c.syncing {
			want = model.OverallSyncing
		}
		if s.Overall != want {
			t.Errorf("%+v: overall = %s, want %s", c.p, s.Overall, want)
		}
	}
}

func TestSummarizeProblemsOrderAndPrecedence(t *testing.T) {
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	pools := []model.PoolSummary{
		pool("p1", "Ärzte", "member", "syncing", 50), // syncing, but problems win
		{ID: "p2", Name: "docs", Status: "member", State: "error", Completion: 100, Error: "folder path missing"},
		{ID: "p3", Name: "neu", Status: "rejected", State: "rejected", Error: "join not accepted yet: …"},
	}
	conflicts := map[string]model.ConflictCount{"p1": {Copies: 3, Files: 2}, "gone": {Copies: 5, Files: 5}}
	alarms := []model.AlarmView{
		{ID: "a1", Severity: model.SeverityAlarm, PoolID: "p2", Raised: now},
		{ID: "a2", Severity: model.SeverityAlarm, PoolID: "p2", Raised: now},
		{ID: "a3", Severity: model.SeverityAlarm, Raised: now},                  // device-wide
		{ID: "a4", Severity: model.SeverityAlarm, PoolID: "p1", Acked: &now},    // acked
		{ID: "a5", Severity: model.SeverityAlarm, PoolID: "p1", Resolved: &now}, // resolved
		{ID: "a6", Severity: model.SeverityHint, PoolID: "p1"},                  // hint
	}
	s := Summarize(pools, conflicts, alarms, model.PauseView{})
	want := []model.WatchProblem{
		{Kind: model.ProblemRejected, PoolID: "p3", Pool: "neu"},
		{Kind: model.ProblemFolderError, PoolID: "p2", Pool: "docs"},
		{Kind: model.ProblemConflict, PoolID: "p1", Pool: "Ärzte", Count: 3, Files: 2},
		{Kind: model.ProblemAlarm, PoolID: "p2", Pool: "docs", Count: 2},
		{Kind: model.ProblemAlarm, Count: 1},
	}
	if !reflect.DeepEqual(s.Problems, want) {
		t.Fatalf("problems\n got %+v\nwant %+v", s.Problems, want)
	}
	if s.Overall != model.OverallProblem || s.Pools != 3 || s.SyncingPools != 1 || s.Conflicts != 3 || s.ConflictFiles != 2 || s.AlarmsUnacked != 3 {
		t.Fatalf("summary = %+v", s)
	}
}

func TestSummarizeAlarmOfUnknownPoolKeepsID(t *testing.T) {
	s := Summarize(nil, nil, []model.AlarmView{{ID: "a", Severity: model.SeverityAlarm, PoolID: "old"}}, model.PauseView{})
	if len(s.Problems) != 1 || s.Problems[0] != (model.WatchProblem{Kind: model.ProblemAlarm, PoolID: "old", Count: 1}) {
		t.Fatalf("problems = %+v", s.Problems)
	}
}

func TestSummarizePaused(t *testing.T) {
	since := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	pv := model.PauseView{Paused: true, Since: &since}
	pools := []model.PoolSummary{{ID: "p", Name: "a", Status: "member", State: "syncing", Completion: 50, Error: "boom"}}
	s := Summarize(pools, nil, nil, pv)
	if s.Overall != model.OverallPaused || s.SyncingPools != 0 || len(s.Problems) != 1 || s.PauseView != pv || s.Pools != 1 {
		t.Fatalf("summary = %+v", s)
	}
	if s := Summarize(nil, nil, nil, pv); s.Overall != model.OverallPaused {
		t.Fatalf("summary = %+v", s)
	}
}

// While Syncthing is not back after a pause nothing syncs: never "ok".
func TestSummarizeAfterPause(t *testing.T) {
	pools := []model.PoolSummary{{ID: "a", Name: "docs", Status: "member", State: "unknown"}}
	s := Summarize(pools, nil, nil, model.PauseView{Change: model.PauseStarting})
	if s.Overall != model.OverallSyncing || len(s.Problems) != 0 {
		t.Fatalf("starting: %+v", s)
	}
	s = Summarize(pools, nil, nil, model.PauseView{Change: model.PauseFailed, Error: "why"})
	if s.Overall != model.OverallProblem || len(s.Problems) != 1 || s.Problems[0].Kind != model.ProblemSyncthing || s.Error != "why" {
		t.Fatalf("failed: %+v", s)
	}
	// its alarm says the same: not listed twice, but still an open alarm
	stuck := model.AlarmView{ID: "s", Key: "pause:syncthing", Severity: model.SeverityAlarm}
	disk := model.AlarmView{ID: "d", Key: "disk:x", Severity: model.SeverityAlarm}
	for _, c := range []struct {
		change string
		alarms []model.AlarmView
		want   []model.WatchProblem
	}{
		{model.PauseFailed, []model.AlarmView{stuck}, []model.WatchProblem{{Kind: model.ProblemSyncthing}}},
		{model.PauseFailed, []model.AlarmView{stuck, disk}, []model.WatchProblem{{Kind: model.ProblemSyncthing}, {Kind: model.ProblemAlarm, Count: 1}}},
		{model.PauseStarting, []model.AlarmView{stuck}, []model.WatchProblem{{Kind: model.ProblemAlarm, Count: 1}}},
	} {
		s = Summarize(pools, nil, c.alarms, model.PauseView{Change: c.change})
		if !slices.Equal(s.Problems, c.want) || s.AlarmsUnacked != len(c.alarms) {
			t.Fatalf("%s with %d alarms: %+v", c.change, len(c.alarms), s)
		}
	}
	s = Summarize(pools, nil, nil, model.PauseView{Paused: true, Change: model.PauseStopping})
	if s.Overall != model.OverallPaused || len(s.Problems) != 0 {
		t.Fatalf("stopping: %+v", s)
	}
}
