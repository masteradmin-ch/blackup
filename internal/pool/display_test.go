package pool

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/syncthing/stfake"
)

// stallingAPI is a Syncthing that hangs: the selected calls block until
// their context is done (like an HTTP request to a stuck Syncthing would).
type stallingAPI struct {
	*stfake.Fake
	data        string // the data folder whose Completion calls stall
	conns       bool   // Connections stalls too
	deviceStats bool   // DeviceStats stalls too
}

func (s stallingAPI) Completion(ctx context.Context, folder, device string) (syncthing.Completion, error) {
	if folder == s.data {
		<-ctx.Done()
		return syncthing.Completion{}, ctx.Err()
	}
	return s.Fake.Completion(ctx, folder, device)
}

func (s stallingAPI) Connections(ctx context.Context) (map[string]syncthing.Connection, error) {
	if s.conns {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return s.Fake.Connections(ctx)
}

func (s stallingAPI) DeviceStats(ctx context.Context) (map[string]syncthing.DeviceStat, error) {
	if s.deviceStats {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return s.Fake.DeviceStats(ctx)
}

func shortDisplayTimeout(t *testing.T) time.Duration {
	t.Helper()
	old := displayTimeout
	displayTimeout = 50 * time.Millisecond
	t.Cleanup(func() { displayTimeout = old })
	return displayTimeout
}

// extraMembers is how many members addMembers adds: enough stalled calls
// that per-call deadlines (extraMembers × timeout) would clearly exceed the
// generous bound (boundFactor × timeout) a loaded CI runner needs.
const (
	extraMembers = 40
	boundFactor  = 20
)

// addMembers lets extraMembers more devices join pool id; with them the
// pool has extraMembers+2 other members.
func addMembers(t *testing.T, e *env, id string) []string {
	t.Helper()
	var out []string
	for i := range extraMembers {
		dev := testDevice(byte(10 + i))
		appendAs(t, e, id, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: dev, Name: fmt.Sprintf("m%d", i)})
		out = append(out, dev)
	}
	return out
}

// within runs f and fails if it does not return in time; the whole batch of
// display calls shares one deadline, so it must end after about one timeout
// (plus scheduling slack), far below one timeout per stalled call.
func within(t *testing.T, limit time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	start := time.Now()
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("display call still blocked after 10s")
	}
	if d := time.Since(start); d > limit {
		t.Fatalf("took %v, want < %v (one shared deadline)", d, limit)
	}
}

func TestShowPoolSharesOneDeadlineForDisplayCalls(t *testing.T) {
	timeout := shortDisplayTimeout(t)
	e, id, _, _ := syncEnv(t)
	addMembers(t, e, id)
	e.m.d.API = stallingAPI{Fake: e.fake, data: DataFolderID(id), conns: true, deviceStats: true}
	within(t, boundFactor*timeout, func() {
		d, err := e.m.ShowPool(context.Background(), "p")
		noErr(t, err)
		if d.MembersSynced != 0 || d.OtherMembers != extraMembers+2 {
			t.Errorf("summary = %+v", d.PoolSummary)
		}
		for _, mv := range d.MemberList {
			if mv.Completion != nil || mv.LastSeen != nil || mv.Online {
				t.Errorf("member %s = %+v", mv.Device, mv)
			}
		}
	})
	// The manager lock is free again.
	within(t, boundFactor*timeout, func() {
		if _, err := e.m.ListPools(context.Background()); err != nil {
			t.Error(err)
		}
	})
}

func TestListPoolsSharesOneDeadlineAcrossPools(t *testing.T) {
	timeout := shortDisplayTimeout(t)
	e, id, _, _ := syncEnv(t)
	addMembers(t, e, id)
	e.m.d.API = stallingAPI{Fake: e.fake, data: DataFolderID(id), conns: true}
	within(t, boundFactor*timeout, func() {
		ps, err := e.m.ListPools(context.Background())
		noErr(t, err)
		if len(ps) != 1 || ps[0].MembersSynced != 0 || ps[0].OtherMembers != extraMembers+2 {
			t.Errorf("pools = %+v", ps)
		}
	})
}

func TestSampleStatsDoesNotStallOnCompletion(t *testing.T) {
	timeout := shortDisplayTimeout(t)
	e, id, x, y := syncEnv(t)
	e.fake.Conns[x] = syncthing.Connection{Connected: true}
	e.fake.Conns[y] = syncthing.Connection{Connected: true}
	for _, dev := range addMembers(t, e, id) {
		e.fake.Conns[dev] = syncthing.Connection{Connected: true}
	}
	e.m.d.API = stallingAPI{Fake: e.fake, data: DataFolderID(id)}
	within(t, boundFactor*timeout, func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		e.m.mu.Lock()
		defer e.m.mu.Unlock()
		views, _, err := e.m.views(ctx, nil)
		noErr(t, err)
		e.m.sampleStats(ctx, views)
	})
	if _, ok := e.m.d.Stats.LastSynced(id, x); ok {
		t.Fatal("marked synced without an answer")
	}
}

func TestCreatePoolResultDoesNotStallOnConnections(t *testing.T) {
	timeout := shortDisplayTimeout(t)
	e := newEnv(t, testDevice(1))
	e.m.d.API = stallingAPI{Fake: e.fake, conns: true}
	within(t, boundFactor*timeout, func() {
		res, err := e.m.CreatePool(context.Background(), "p", filepath.Join(e.home, "p"), false)
		noErr(t, err)
		if res.Pool.Name != "p" {
			t.Errorf("%+v", res.Pool)
		}
	})
}
