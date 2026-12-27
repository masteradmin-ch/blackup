package backup

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// Task 103 (security review I2): every duration and count has an upper
// bound, so the conversion to time.Duration can never overflow and drop
// --keep-within from the prune.
func TestSettingsValidateUpperBounds(t *testing.T) {
	ok := DefaultSettings
	ok.QuietS, ok.MaxIntervalS, ok.KeepWithinS = MaxSettingSeconds, MaxSettingSeconds, MaxSettingSeconds
	ok.KeepDaily, ok.KeepWeekly, ok.KeepMonthly = MaxKeepCount, MaxKeepCount, MaxKeepCount
	if err := ok.Validate(); err != nil {
		t.Fatalf("the caps themselves must be valid: %v", err)
	}
	for name, mut := range map[string]func(*Settings){
		"quiet":          func(s *Settings) { s.QuietS = MaxSettingSeconds + 1 },
		"max interval":   func(s *Settings) { s.MaxIntervalS = MaxSettingSeconds + 1 },
		"keep within":    func(s *Settings) { s.KeepWithinS = MaxSettingSeconds + 1 },
		"overflow":       func(s *Settings) { s.KeepWithinS = 9223372037 },
		"overflow twice": func(s *Settings) { s.KeepWithinS = 18446744074 },
		"keep daily":     func(s *Settings) { s.KeepDaily = MaxKeepCount + 1 },
		"keep weekly":    func(s *Settings) { s.KeepWeekly = MaxKeepCount + 1 },
		"keep monthly":   func(s *Settings) { s.KeepMonthly = MaxKeepCount + 1 },
	} {
		s := DefaultSettings
		mut(&s)
		if err := s.Validate(); err == nil {
			t.Errorf("%s: %+v accepted", name, s)
		}
	}
	if MaxSettingSeconds != 315360000 || MaxKeepCount != 10000 {
		t.Fatalf("caps changed: %d %d", MaxSettingSeconds, MaxKeepCount)
	}
}

func TestCheckRemotePatchRefusesOverflow(t *testing.T) {
	lim := defaultLimits(DefaultSettings)
	for _, v := range []int{9223372037, 18446744074} {
		err := CheckRemotePatch(lim, toModel(DefaultSettings), model.BackupSettingsPatch{KeepWithinS: ip(v)})
		if model.KindOf(err) != model.KindUsage {
			t.Errorf("keep_within_s %d: %v", v, err)
		}
	}
	err := CheckRemotePatch(lim, toModel(DefaultSettings), model.BackupSettingsPatch{KeepDaily: ip(MaxKeepCount + 1)})
	if model.KindOf(err) != model.KindUsage {
		t.Errorf("keep_daily: %v", err)
	}
}

// The hub's limits themselves are capped too (an admin typo must not
// make every member request fail or overflow).
func TestValidateLimitsUpperBounds(t *testing.T) {
	l := defaultLimits(DefaultSettings)
	l.MinKeepWithinS = 9223372037
	if validateLimits(l) == nil {
		t.Error("min_keep_within_s overflow accepted")
	}
	l = defaultLimits(DefaultSettings)
	l.MaxQuietS = MaxSettingSeconds + 1
	if validateLimits(l) == nil {
		t.Error("max_quiet_s above the cap accepted")
	}
}

// Security review M2: members cannot make the hub back up continuously.
func TestCheckRemotePatchTimingFloors(t *testing.T) {
	lim := defaultLimits(DefaultSettings)
	eff := toModel(DefaultSettings)
	for _, c := range []struct {
		p    model.BackupSettingsPatch
		good bool
	}{
		{model.BackupSettingsPatch{QuietS: ip(59)}, false},
		{model.BackupSettingsPatch{QuietS: ip(0)}, false},
		{model.BackupSettingsPatch{QuietS: ip(60)}, true},
		{model.BackupSettingsPatch{MaxIntervalS: ip(3599)}, false},
		{model.BackupSettingsPatch{MaxIntervalS: ip(1)}, false},
		{model.BackupSettingsPatch{MaxIntervalS: ip(3600)}, true},
	} {
		err := CheckRemotePatch(lim, eff, c.p)
		if (err == nil) != c.good {
			t.Errorf("%+v: %v", c.p, err)
		}
		if err != nil && model.KindOf(err) != model.KindUsage {
			t.Errorf("%+v: kind %v", c.p, model.KindOf(err))
		}
	}
	err := CheckRemotePatch(lim, eff, model.BackupSettingsPatch{QuietS: ip(10)})
	if err == nil || !strings.Contains(err.Error(), "quiet_s 10 is below the hub's minimum 60") {
		t.Fatalf("%v", err)
	}
}

// Security review I3: at most six effective changes per device, pool and
// hour; no-ops and other devices do not count; the hour slides.
func TestServeBackupSetRateLimit(t *testing.T) {
	e := newMgrEnv(t)
	n := &notices{}
	e.deps.Notice = n.add
	e.m = e.newManager(t)
	e.setup(t)
	allowRemote(t, e)
	ctx := context.Background()
	set := func(dev string, daily int) error {
		return e.m.ServeBackupSet(ctx, dev, "x", model.HubBackupSetRequest{PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: ip(daily)}})
	}
	for i := range 6 {
		if err := set("DEVA", 8+i%2); err != nil {
			t.Fatalf("change %d: %v", i+1, err)
		}
	}
	// a no-op (same value) is not refused and does not count
	if err := set("DEVA", 9); err != nil {
		t.Fatalf("no-op: %v", err)
	}
	err := set("DEVA", 10)
	if model.KindOf(err) != model.KindConflict || model.CodeOf(err) != "" || !strings.Contains(err.Error(), "at most 6") {
		t.Fatalf("7th change: %v", err)
	}
	if cfg, _ := e.m.snapshot(); cfg.Effective(pid).KeepDaily != 9 {
		t.Fatal("the refused change was applied")
	}
	if len(n.got) != 6 {
		t.Fatalf("notices: %d", len(n.got))
	}
	// another device has its own budget
	if err := set("DEVB", 10); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(time.Hour + time.Second)
	if err := set("DEVA", 11); err != nil {
		t.Fatalf("after an hour: %v", err)
	}
}

// Security review M1: a value equal to the effective one never pins the
// pool, so a later change of the hub's defaults still reaches it.
func TestServeBackupSetSameValueDoesNotPin(t *testing.T) {
	e := newMgrEnv(t)
	n := &notices{}
	e.deps.Notice = n.add
	e.m = e.newManager(t)
	e.setup(t)
	allowRemote(t, e)
	ctx := context.Background()
	if err := e.m.ServeBackupSet(ctx, "DEVA", "x", model.HubBackupSetRequest{PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: ip(7)}}); err != nil {
		t.Fatal(err)
	}
	cfg, _ := e.m.snapshot()
	if !cfg.Pools[pid].Overrides.Empty() {
		t.Fatalf("pinned: %+v", cfg.Pools[pid].Overrides)
	}
	// mixed: only the real change becomes an override
	if err := e.m.ServeBackupSet(ctx, "DEVA", "x", model.HubBackupSetRequest{PoolID: pid,
		Patch: model.BackupSettingsPatch{KeepDaily: ip(7), QuietS: ip(300)}}); err != nil {
		t.Fatal(err)
	}
	cfg, _ = e.m.snapshot()
	o := cfg.Pools[pid].Overrides
	if o.KeepDaily != nil || o.QuietS == nil || *o.QuietS != 300 {
		t.Fatalf("%+v", o)
	}
	if len(n.got) != 1 {
		t.Fatalf("%v", n.got)
	}
}

// Security review M7: backup-info texts never name the hub's folders or
// the Storage Box's address.
func TestServeBackupInfoRedactsHubPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	key := filepath.Join(e.deps.Files.Dir, "borg", "keys", "x")
	if _, err := e.m.updateStatus(pid, func(st *Status) bool {
		st.LastError = "Connection to 192.0.2.17 port 23 failed; key " + key
		st.Suspicious = "pool folder " + e.dir + " does not exist, but the last archive had 3 files"
		st.LastWarning = "see " + filepath.Join(home, ".ssh", "id")
		return true
	}); err != nil {
		t.Fatal(err)
	}
	v, err := e.m.ServeBackupInfo(ctx, []string{pid})
	if err != nil {
		t.Fatal(err)
	}
	st := v.Pools[0].Status
	all := st.LastError + st.Suspicious + st.LastWarning + st.Reason
	for _, leak := range []string{e.deps.Files.Dir, e.dir, home, "192.0.2.17"} {
		if strings.Contains(all, leak) {
			t.Errorf("%q leaks in %q", leak, all)
		}
	}
	if !strings.Contains(st.Suspicious, "<hub path>") || !strings.Contains(st.LastError, "<backup target>") {
		t.Fatalf("%+v", st)
	}
}
