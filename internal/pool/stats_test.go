package pool

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/stats"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

func TestTickSamplesTrafficAndLastSynced(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	e.fake.Conns[x] = syncthing.Connection{Connected: true, InBytesTotal: 1000, OutBytesTotal: 2000}
	e.fake.CompletionM[DataFolderID(res.Pool.ID)+"/"+x] = syncthing.Completion{Completion: 100}
	tick(t, e)
	if at, ok := e.m.d.Stats.LastSynced(res.Pool.ID, x); !ok || !at.Equal(e.clock.Now()) {
		t.Fatalf("last synced %v %v", at, ok)
	}
	e.fake.Conns[x] = syncthing.Connection{Connected: true, InBytesTotal: 1500, OutBytesTotal: 2000}
	tick(t, e) // within the interval: no new sample
	if got := e.m.d.Stats.Traffic(x).Total.In; got != 1000 {
		t.Fatalf("sampled inside the interval: %d", got)
	}
	e.clock.Advance(time.Minute)
	tick(t, e)
	if got := e.m.d.Stats.Traffic(x).Total.In; got != 1500 {
		t.Fatalf("in = %d", got)
	}
	d, err := e.m.ShowPool(context.Background(), "p")
	noErr(t, err)
	for _, mv := range d.MemberList {
		if mv.Device == x && (mv.LastSynced == nil || !mv.LastSynced.Equal(e.clock.Now())) {
			t.Fatalf("member view %+v", mv)
		}
	}
}

func TestSampleSkipsDisconnectedForLastSynced(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	e.fake.CompletionM[DataFolderID(res.Pool.ID)+"/"+x] = syncthing.Completion{Completion: 100}
	tick(t, e)
	if _, ok := e.m.d.Stats.LastSynced(res.Pool.ID, x); ok {
		t.Fatal("disconnected member marked as synced")
	}
}

// TestSampleAsksCompletionOnlyForConnectedMembers checks the cost bound of
// spec §5a.3: one Completion call per connected member and stats interval,
// none for disconnected members and none on Ticks inside the interval.
func TestSampleAsksCompletionOnlyForConnectedMembers(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x, y := testDevice(2), testDevice(3)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: y, Name: "lap"})
	e.fake.Conns[x] = syncthing.Connection{Connected: true}
	completions := func() int {
		return len(slices.DeleteFunc(slices.Clone(e.fake.Calls), func(c string) bool { return c != "Completion" }))
	}
	before := completions()
	tick(t, e)
	if n := completions() - before; n != 1 {
		t.Fatalf("Completion calls in a sampling Tick = %d, want 1", n)
	}
	before = completions()
	e.clock.Advance(30 * time.Second)
	tick(t, e)
	if n := completions() - before; n != 0 {
		t.Fatalf("Completion calls inside the interval = %d, want 0", n)
	}
}

func TestStatsAndPoolStats(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	e.fake.Conns[x] = syncthing.Connection{Connected: true, InBytesTotal: 10, OutBytesTotal: 20}
	tick(t, e)
	e.m.RecordChanges([]syncthing.Event{change("LocalChangeDetected", DataFolderID(res.Pool.ID), "a", "added", "", e.clock.Now())})
	sv, err := e.m.Stats(context.Background())
	noErr(t, err)
	if len(sv.Devices) != 1 || sv.Devices[0].Name != "hub" || sv.Devices[0].Total.Out != 20 || sv.Note == "" {
		t.Fatalf("%+v", sv)
	}
	ps, err := e.m.PoolStats(context.Background(), "p")
	noErr(t, err)
	if len(ps.Days) != 7 || ps.Days[6].Local != 1 || len(ps.Members) != 2 {
		t.Fatalf("%+v", ps)
	}
}

func TestStatsEmptyIsArray(t *testing.T) {
	e := newEnv(t, testDevice(1))
	sv, err := e.m.Stats(context.Background())
	noErr(t, err)
	if sv.Devices == nil || len(sv.Devices) != 0 {
		t.Fatalf("%+v", sv)
	}
	if _, err := e.m.PoolStats(context.Background(), "nope"); err == nil {
		t.Fatal("unknown pool accepted")
	}
}

func TestStatsSavedToDisk(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	e.fake.Conns[x] = syncthing.Connection{Connected: true, InBytesTotal: 7}
	tick(t, e)
	m2 := NewManager(Deps{Self: e.m.d.Self, Config: e.m.cfg, Paths: e.paths, Store: e.store, API: e.fake, Now: e.clock.Now, Log: e.m.d.Log})
	if got := m2.d.Stats.Traffic(x).Total.In; got != 7 {
		t.Fatalf("reloaded in = %d", got)
	}
}

func TestForgetPoolDropsStats(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	e.m.d.Stats.MarkSynced(res.Pool.ID, testDevice(2), e.clock.Now())
	_, err := e.m.LeavePool(context.Background(), "p")
	noErr(t, err)
	tick(t, e) // leave only marks the pool; the next Tick forgets it
	if _, ok := e.m.d.Stats.LastSynced(res.Pool.ID, testDevice(2)); ok {
		t.Fatal("stats kept after leave")
	}
}

func TestNewManagerWarnsOnCorruptStats(t *testing.T) {
	e := newEnv(t, testDevice(1))
	noErr(t, os.MkdirAll(e.paths.StateDir(), 0o700))
	noErr(t, os.WriteFile(e.paths.StatsFile(), []byte("{broken"), 0o600))
	var buf bytes.Buffer
	m := NewManager(Deps{Self: e.m.d.Self, Config: e.m.cfg, Paths: e.paths, Store: e.store, API: e.fake, Now: e.clock.Now,
		Log: slog.New(slog.NewTextHandler(&buf, nil))})
	if m.d.Stats == nil || !strings.Contains(buf.String(), "level=WARN") || !strings.Contains(buf.String(), "statistics") {
		t.Fatalf("stats %v, log:\n%s", m.d.Stats, buf.String())
	}
}

func TestSampleWarnsOnceWhenSaveFails(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	log := captureLog(e)
	noErr(t, os.MkdirAll(filepath.Join(e.paths.StatsFile(), "x"), 0o700)) // a directory cannot be replaced by the file
	for i := range 2 {
		e.fake.Conns[x] = syncthing.Connection{Connected: true, InBytesTotal: int64(10 * (i + 1))}
		tick(t, e)
		e.clock.Advance(16 * time.Minute) // soft changes are saved every 15 minutes
	}
	warnings := func() int { return strings.Count(log.String(), "level=WARN msg=\"cannot save statistics\"") }
	if n := warnings(); n != 1 {
		t.Fatalf("%d warnings:\n%s", n, log.String())
	}
	noErr(t, os.RemoveAll(e.paths.StatsFile()))
	tick(t, e)                        // saved: the next failure warns again
	e.clock.Advance(16 * time.Minute) // soft changes are saved every 15 minutes
	noErr(t, os.Remove(e.paths.StatsFile()))
	noErr(t, os.Mkdir(e.paths.StatsFile(), 0o700))
	e.fake.Conns[x] = syncthing.Connection{Connected: true, InBytesTotal: 99}
	tick(t, e)
	if n := warnings(); n != 2 {
		t.Fatalf("%d warnings after recovery:\n%s", n, log.String())
	}
}

func TestFlushStatsSavesPendingSoftChanges(t *testing.T) {
	e := newEnv(t, testDevice(1))
	e.m.d.Stats.Observe(map[string]stats.Counter{"D": {In: 1}})
	noErr(t, e.m.d.Stats.Save()) // new device: saved at once
	e.m.d.Stats.Observe(map[string]stats.Counter{"D": {In: 50}})
	noErr(t, e.m.d.Stats.Save()) // soft: waits
	e.m.FlushStats()
	st, err := stats.Load(e.paths.StatsFile(), e.clock.Now)
	noErr(t, err)
	if st.Traffic("D").Total.In != 50 {
		t.Fatalf("%+v", st.Traffic("D"))
	}
}
