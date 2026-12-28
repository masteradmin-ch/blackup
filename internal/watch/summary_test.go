package watch

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func pool(id, name, status, state string, completion float64) model.PoolSummary {
	return model.PoolSummary{ID: id, Name: name, Status: status, State: state, Completion: completion}
}

func TestSummarizeEmptyIsOK(t *testing.T) {
	s := Summarize(nil, nil, nil)
	if s.Overall != model.OverallOK || s.Pools != 0 || s.Problems == nil || len(s.Problems) != 0 {
		t.Fatalf("summary = %+v", s)
	}
	b, _ := json.Marshal(s)
	if string(b) != `{"overall":"ok","pools":0,"syncing_pools":0,"conflicts":0,"conflict_files":0,"alarms_unacked":0,"problems":[]}` {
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
		s := Summarize([]model.PoolSummary{c.p}, nil, nil)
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
	s := Summarize(pools, conflicts, alarms)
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
	s := Summarize(nil, nil, []model.AlarmView{{ID: "a", Severity: model.SeverityAlarm, PoolID: "old"}})
	if len(s.Problems) != 1 || s.Problems[0] != (model.WatchProblem{Kind: model.ProblemAlarm, PoolID: "old", Count: 1}) {
		t.Fatalf("problems = %+v", s.Problems)
	}
}
