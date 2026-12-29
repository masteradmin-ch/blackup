package daemon

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/watch"
)

func statusWith(pools ...model.PoolSummary) func(context.Context) (model.StatusView, error) {
	return func(context.Context) (model.StatusView, error) {
		return model.StatusView{Version: "v", DeviceID: "D", Pools: pools}, nil
	}
}

func noAlarms() []model.AlarmView { return []model.AlarmView{} }

// TestWatchEvaluationDoesNotWalk: while a conflict walk hangs (a huge pool),
// every evaluation still returns at once from the cached counts (Review
// Focus 2, P-I7).
func TestWatchEvaluationDoesNotWalk(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	var walks atomic.Int32
	counts := newConflictCounts(func(ctx context.Context) (map[string]model.ConflictCount, error) {
		if walks.Add(1) == 1 {
			close(started)
		}
		select { // a walk that never ends while the test runs
		case <-release:
		case <-ctx.Done():
		}
		return map[string]model.ConflictCount{"p1": {Copies: 3, Files: 3}}, nil
	}, func() {})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go counts.Run(ctx)
	counts.Poke()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the background walk did not start")
	}
	src := watchSource(watchDeps{
		Status:    statusWith(model.PoolSummary{ID: "p1", Name: "a", Status: "member", State: "idle", Completion: 100}),
		Conflicts: counts.Value,
		Alarms:    noAlarms,
	})
	for i := range 5 {
		type result struct {
			snap watch.Snapshot
			err  error
		}
		done := make(chan result, 1)
		go func() { s, err := src(context.Background()); done <- result{s, err} }()
		select {
		case r := <-done:
			if r.err != nil {
				t.Fatal(r.err)
			}
			if r.snap.Summary.Overall != model.OverallOK {
				t.Fatalf("summary = %+v", r.snap.Summary)
			}
		case <-time.After(time.Second):
			t.Fatalf("evaluation %d waited for the running walk", i+1)
		}
	}
	if n := walks.Load(); n != 1 {
		t.Fatalf("%d walks, want only the background one", n)
	}
}

func TestConflictCountsThrottled(t *testing.T) {
	old := conflictMinInterval
	conflictMinInterval = 100 * time.Millisecond
	t.Cleanup(func() { conflictMinInterval = old })
	var mu sync.Mutex
	var starts []time.Time
	changed := make(chan struct{}, 16)
	counts := newConflictCounts(func(context.Context) (map[string]model.ConflictCount, error) {
		mu.Lock()
		starts = append(starts, time.Now())
		mu.Unlock()
		return map[string]model.ConflictCount{"p1": {Copies: 1, Files: 1}}, nil
	}, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go counts.Run(ctx)
	// Poke at every "reconcile tick" until three walks happened (polling, not
	// a fixed window). Only lower bounds are asserted, so a slow machine
	// cannot break the test: pokes must not make walks come closer together
	// than the minimum interval, and far fewer walks than pokes must happen.
	start := time.Now()
	pokes := 0
	for {
		mu.Lock()
		n := len(starts)
		mu.Unlock()
		if n >= 3 {
			break
		}
		if time.Since(start) > 10*time.Second {
			t.Fatalf("only %d walks within 10s", n)
		}
		counts.Poke()
		pokes++
		time.Sleep(2 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	for i := 1; i < len(starts); i++ {
		if gap := starts[i].Sub(starts[i-1]); gap < 90*time.Millisecond {
			t.Fatalf("walks %d and %d only %v apart, minimum interval is 100ms", i, i+1, gap)
		}
	}
	if pokes < 2*len(starts) {
		t.Fatalf("%d pokes led to %d walks: not throttled", pokes, len(starts))
	}
	select {
	case <-changed:
	default:
		t.Fatal("a finished walk must trigger an evaluation")
	}
	if v, ok := counts.Value(); !ok || v["p1"] != (model.ConflictCount{Copies: 1, Files: 1}) {
		t.Fatalf("cached counts = %v %v", v, ok)
	}
}

func TestWatchSourceTopics(t *testing.T) {
	p := model.PoolSummary{ID: "p1", Name: "a", Status: "member", State: "idle", Completion: 100}
	conflicts := map[string]model.ConflictCount{}
	base := watchDeps{Status: statusWith(p), Conflicts: func() (map[string]model.ConflictCount, bool) { return conflicts, true }, Alarms: noAlarms}
	a, _ := watchSource(base)(context.Background())

	p.Completion = 50
	changedPools := base
	changedPools.Status = statusWith(p)
	b, _ := watchSource(changedPools)(context.Background())
	if a.Fingerprints[model.TopicPools] == b.Fingerprints[model.TopicPools] {
		t.Fatal("pool change not in the pools fingerprint")
	}
	if a.Fingerprints[model.TopicStatus] != b.Fingerprints[model.TopicStatus] {
		t.Fatal("pool change leaked into the status fingerprint")
	}
	if b.Summary.Overall != model.OverallSyncing {
		t.Fatalf("summary = %+v", b.Summary)
	}

	withBackup := base
	withBackup.Backup = func(context.Context) ([]model.BackupStatusView, error) { return nil, errors.New("backup.json broken") }
	c, err := watchSource(withBackup)(context.Background())
	if err != nil || c.Fingerprints[model.TopicBackup] == a.Fingerprints[model.TopicBackup] {
		t.Fatalf("a backup error must change the backup fingerprint, not fail the evaluation: %v", err)
	}
	for _, topic := range model.AllTopics {
		if a.Fingerprints[topic] == "" {
			t.Fatalf("missing fingerprint for %s", topic)
		}
	}
}

func TestWatchSourceFailsWhenStatusFails(t *testing.T) {
	src := watchSource(watchDeps{
		Status: func(context.Context) (model.StatusView, error) {
			return model.StatusView{}, errors.New("syncthing away")
		},
		Conflicts: func() (map[string]model.ConflictCount, bool) { return nil, false },
		Alarms:    noAlarms,
	})
	if _, err := src(context.Background()); err == nil {
		t.Fatal("expected the status error")
	}
}

// A due or running backup reports Next = now on every query; that must not
// make every evaluation a backup change.
func TestWatchSourceBackupDueNowIsStable(t *testing.T) {
	later := time.Now().Add(time.Hour)
	var calls atomic.Int32
	src := watchSource(watchDeps{Status: statusWith(), Conflicts: func() (map[string]model.ConflictCount, bool) { return nil, false }, Alarms: noAlarms,
		Backup: func(context.Context) ([]model.BackupStatusView, error) {
			calls.Add(1)
			now := time.Now()
			return []model.BackupStatusView{{PoolID: "p1", State: "running", Next: &now}, {PoolID: "p2", Next: &later}}, nil
		}})
	a, _ := src(context.Background())
	time.Sleep(2 * time.Millisecond)
	b, _ := src(context.Background())
	if calls.Load() != 2 || a.Fingerprints[model.TopicBackup] != b.Fingerprints[model.TopicBackup] {
		t.Fatal("a due-now Next changed the backup fingerprint")
	}
	if got := stableBackup([]model.BackupStatusView{{Next: &later}}, time.Now()); got[0].Next == nil {
		t.Fatal("a future Next must stay in the fingerprint")
	}
}

// Before the first conflict walk the summary says that the numbers are not
// known; the end of the walk is a change, also when it finds none.
func TestWatchSourceConflictsBeforeFirstWalk(t *testing.T) {
	deps := watchDeps{Status: statusWith(), Alarms: noAlarms}
	deps.Conflicts = func() (map[string]model.ConflictCount, bool) { return nil, false }
	a, _ := watchSource(deps)(context.Background())
	deps.Conflicts = func() (map[string]model.ConflictCount, bool) { return map[string]model.ConflictCount{}, true }
	b, _ := watchSource(deps)(context.Background())
	if a.Fingerprints[model.TopicConflicts] == b.Fingerprints[model.TopicConflicts] {
		t.Fatal("the end of the first walk is no change")
	}
	if !a.Summary.ConflictsPending || b.Summary.ConflictsPending {
		t.Fatalf("pending %v, then %v", a.Summary.ConflictsPending, b.Summary.ConflictsPending)
	}
}

func TestWatchStatusTopicFollowsNewVersion(t *testing.T) {
	var u model.UpdateView
	src := watchSource(watchDeps{Status: statusWith(), Conflicts: func() (map[string]model.ConflictCount, bool) { return nil, true }, Alarms: noAlarms,
		Update: func() model.UpdateView { return u }})
	print := func() string {
		s, err := src(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return s.Fingerprints[model.TopicStatus]
	}
	none := print()
	at := time.Now()
	u = model.UpdateView{Latest: "v0.6.0", CheckedAt: &at}
	if print() != none {
		t.Fatal("a check without a new version is no change")
	}
	u.Available = true
	first := print()
	u.Latest = "v0.6.1"
	if first == none || print() == first {
		t.Fatal("a new version is not in the status fingerprint")
	}
}

// Settings changed by another device or on the command line reach an open
// window.
func TestPoolsFingerprintSettings(t *testing.T) {
	print := func(ignores []string, keep int) string {
		p := model.PoolSummary{ID: "p1", Name: "a", Status: "member", Ignores: ignores, KeepVersionsS: keep}
		s, err := watchSource(watchDeps{Status: statusWith(p), Conflicts: func() (map[string]model.ConflictCount, bool) { return nil, true }, Alarms: noAlarms})(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return s.Fingerprints[model.TopicPools]
	}
	base := print([]string{"*.tmp"}, 86400)
	if print([]string{"*.tmp"}, 86400) != base {
		t.Error("the fingerprint changes by itself")
	}
	if print([]string{"*.tmp", "build"}, 86400) == base || print([]string{"*.tmp"}, 3600) == base {
		t.Error("a changed setting is not in the pools fingerprint")
	}
}

// The pools topic follows what the device board shows of another device, not
// the values that move all the time (spec §5.3).
func TestPoolsFingerprint(t *testing.T) {
	at := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	pct := 64.2
	other := model.MemberView{Device: "B", Name: "laptop", Online: true, LastSeen: &at, LastSynced: &at, Completion: &pct, NeedFiles: 3, NeedBytes: 100}
	print := func(change func(*model.MemberView)) string {
		m := other
		change(&m)
		p := model.PoolSummary{ID: "p1", Name: "a", Status: "member", State: "idle", Completion: 100, MemberList: []model.MemberView{m}}
		src := watchSource(watchDeps{Status: statusWith(p), Conflicts: func() (map[string]model.ConflictCount, bool) { return nil, true }, Alarms: noAlarms})
		s, err := src(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(p.MemberList[0], m) {
			t.Fatal("the evaluation changed the status it was given")
		}
		return s.Fingerprints[model.TopicPools]
	}
	base := print(func(*model.MemberView) {})
	later := at.Add(time.Minute)
	for name, change := range map[string]func(*model.MemberView){
		"last_seen":   func(m *model.MemberView) { m.LastSeen = &later },
		"last_synced": func(m *model.MemberView) { m.LastSynced = &later },
		"never_seen":  func(m *model.MemberView) { m.NeverSeen = true },
		"need_bytes":  func(m *model.MemberView) { m.NeedBytes = 99 },
		"fraction":    func(m *model.MemberView) { v := 64.9; m.Completion = &v },
	} {
		if print(change) != base {
			t.Errorf("%s changed the pools fingerprint", name)
		}
	}
	for name, change := range map[string]func(*model.MemberView){
		"offline":       func(m *model.MemberView) { m.Online = false },
		"whole percent": func(m *model.MemberView) { v := 65.0; m.Completion = &v },
		"unknown":       func(m *model.MemberView) { m.Completion = nil },
		"missing files": func(m *model.MemberView) { m.NeedFiles = 2 },
	} {
		if print(change) == base {
			t.Errorf("%s did not change the pools fingerprint", name)
		}
	}
}
