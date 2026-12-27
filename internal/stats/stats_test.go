package stats

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newStats(t *testing.T) (*Store, *clock, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "state", "stats.json")
	c := &clock{t: time.Date(2026, 9, 28, 12, 0, 0, 0, time.Local)}
	s, err := Load(p, c.now)
	if err != nil {
		t.Fatal(err)
	}
	return s, c, p
}

func TestObserveAddsDeltasAndHandlesReset(t *testing.T) {
	s, c, _ := newStats(t)
	s.Observe(map[string]Counter{"D": {In: 100, Out: 10}})
	s.Observe(map[string]Counter{"D": {In: 150, Out: 10}})
	s.Observe(map[string]Counter{"D": {In: 20, Out: 5}}) // Syncthing restarted
	sum := s.Traffic("D")
	if sum.Total != (Traffic{In: 170, Out: 15}) || sum.Today != sum.Total || sum.Week != sum.Total {
		t.Fatalf("%+v", sum)
	}
	c.t = c.t.AddDate(0, 0, 1)
	s.Observe(map[string]Counter{"D": {In: 30, Out: 5}})
	sum = s.Traffic("D")
	if sum.Today != (Traffic{In: 10}) || sum.Week.In != 180 || sum.Total.In != 180 {
		t.Fatalf("next day: %+v", sum)
	}
	c.t = c.t.AddDate(0, 0, 7)
	if sum := s.Traffic("D"); sum.Week != (Traffic{}) || sum.Total.In != 180 {
		t.Fatalf("a week later: %+v", sum)
	}
}

// TestObserveTreatsDisconnectResetAsRestart covers the spike finding (spec
// §9.1): Syncthing resets a device's per-connection inBytesTotal/
// outBytesTotal to 0 on a real disconnect (process gone / network gone or
// pause), not only when Syncthing itself restarts. The spec rule "counter
// goes down => treat as restart, the new value counts fully" must also
// cover a reset to exactly 0 and a reset to any lower value.
func TestObserveTreatsDisconnectResetAsRestart(t *testing.T) {
	s, _, _ := newStats(t)

	// Disconnect drops the counter to 0, then it climbs again: 500 -> 0 -> 120.
	s.Observe(map[string]Counter{"ZERO": {In: 500}})
	s.Observe(map[string]Counter{"ZERO": {In: 0}}) // disconnected: counter reset to 0
	s.Observe(map[string]Counter{"ZERO": {In: 120}})
	if got := s.Traffic("ZERO").Total.In; got != 500+120 {
		t.Fatalf("reset via 0: want %d, got %d", 500+120, got)
	}

	// Disconnect drops the counter straight to a lower, non-zero value: 500 -> 80.
	s.Observe(map[string]Counter{"PARTIAL": {In: 500}})
	s.Observe(map[string]Counter{"PARTIAL": {In: 80}}) // disconnected + reconnected below the old value
	if got := s.Traffic("PARTIAL").Total.In; got != 500+80 {
		t.Fatalf("reset via lower value: want %d, got %d", 500+80, got)
	}
}

func TestSaveLoadRoundTripAndPerms(t *testing.T) {
	s, c, p := newStats(t)
	s.Observe(map[string]Counter{"D": {In: 5, Out: 6}})
	s.MarkSynced("pool1", "D", c.t)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm %v", fi.Mode().Perm())
	}
	s2, err := Load(p, c.now)
	if err != nil {
		t.Fatal(err)
	}
	if at, ok := s2.LastSynced("pool1", "D"); !ok || !at.Equal(c.t) {
		t.Fatalf("last synced %v %v", at, ok)
	}
	s2.Observe(map[string]Counter{"D": {In: 7, Out: 6}}) // raw counter persisted: +2
	if got := s2.Traffic("D").Total; got != (Traffic{In: 7, Out: 6}) {
		t.Fatalf("%+v", got)
	}
}

func TestSaveOnlyWhenDirty(t *testing.T) {
	s, _, p := newStats(t)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("clean store wrote a file")
	}
}

func TestLoadCorruptStartsFresh(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.json")
	os.WriteFile(p, []byte("{broken"), 0o600)
	s, err := Load(p, time.Now)
	if !errors.Is(err, ErrCorrupt) || s == nil || len(s.Devices()) != 0 {
		t.Fatalf("%v %v", s, err)
	}
	s.Observe(map[string]Counter{"D": {In: 1}})
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
}

func TestPruneAndForgetPool(t *testing.T) {
	s, c, _ := newStats(t)
	s.Observe(map[string]Counter{"OLD": {In: 1}, "KEEP": {In: 1}})
	s.MarkSynced("p", "KEEP", c.t)
	s.ForgetPool("p")
	if _, ok := s.LastSynced("p", "KEEP"); ok {
		t.Fatal("pool not forgotten")
	}
	c.t = c.t.AddDate(0, 0, 91)
	s.Prune(func(dev string) bool { return dev == "KEEP" })
	if devs := s.Devices(); len(devs) != 1 || devs[0] != "KEEP" {
		t.Fatalf("devices %v", devs)
	}
	if s.Traffic("KEEP").Total.In != 1 || s.Traffic("KEEP").Week.In != 0 {
		t.Fatalf("%+v", s.Traffic("KEEP"))
	}
}

func TestLoadDropsNullDeviceEntries(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.json")
	os.WriteFile(p, []byte(`{"devices":{"X":null},"last_synced":{"p":null}}`), 0o600)
	s, err := Load(p, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Devices()) != 0 {
		t.Fatalf("null entry kept: %v", s.Devices())
	}
	s.Observe(map[string]Counter{"X": {In: 5}})
	s.MarkSynced("p", "X", time.Now())
	if s.Traffic("X").Total.In != 5 {
		t.Fatalf("%+v", s.Traffic("X"))
	}
}

// P2-42a: figures that change all the time (traffic of known devices,
// refreshed LastSynced times) are saved at most every 15 minutes and on
// Flush; new devices and first values are saved at once.
func TestSoftChangesAreThrottledAndFlushed(t *testing.T) {
	s, c, p := newStats(t)
	mustSave := func() {
		t.Helper()
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
	}
	exists := func() bool { _, err := os.Stat(p); return err == nil }
	s.MarkSynced("pool", "D", c.t)
	s.Observe(map[string]Counter{"D": {In: 10}})
	mustSave()
	if !exists() {
		t.Fatal("first values not saved")
	}
	os.Remove(p)
	// A connected peer: counters and the sync time move every minute.
	for i := 1; i <= 5; i++ {
		c.t = c.t.Add(time.Minute)
		s.Observe(map[string]Counter{"D": {In: int64(10 + 5*i), Out: int64(i)}})
		s.MarkSynced("pool", "D", c.t)
		mustSave()
		if exists() {
			t.Fatalf("minute %d: file rewritten within 15 minutes", i)
		}
	}
	c.t = c.t.Add(10 * time.Minute)
	s.Observe(map[string]Counter{"D": {In: 100}})
	mustSave()
	if !exists() {
		t.Fatal("not saved after 15 minutes")
	}
	// Flush writes pending soft changes at once.
	os.Remove(p)
	c.t = c.t.Add(time.Minute)
	s.Observe(map[string]Counter{"D": {In: 200}})
	s.MarkSynced("pool", "D", c.t)
	mustSave()
	if exists() {
		t.Fatal("soft change saved too early")
	}
	if err := s.Flush(); err != nil || !exists() {
		t.Fatalf("Flush: %v, exists %v", err, exists())
	}
	s2, err := Load(p, c.now)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s2.LastSynced("pool", "D"); !got.Equal(c.t) {
		t.Fatalf("flushed %v, want %v", got, c.t)
	}
	if s2.Traffic("D").Total.In != 200 {
		t.Fatalf("flushed traffic %+v", s2.Traffic("D"))
	}
	// Nothing pending: Flush does not rewrite.
	os.Remove(p)
	if err := s.Flush(); err != nil || exists() {
		t.Fatalf("clean Flush wrote: %v", err)
	}
	// A new device is saved by the next Save without waiting.
	s.Observe(map[string]Counter{"E": {In: 1}})
	mustSave()
	if !exists() {
		t.Fatal("new device not saved at once")
	}
}
