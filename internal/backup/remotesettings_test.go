package backup

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// ip is the helper of config_test.go (func ip(n int) *int).

var defaultEff = model.BackupSettings{QuietS: 60, MaxIntervalS: 21600, KeepWithinS: 172800, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 12, ShrinkGuardPct: 50}

func testLimits() model.RemoteSettingsLimits {
	l := model.DefaultRemoteSettingsLimits()
	l.MinShrinkGuardPct = 50
	return l
}

// Review Focus 4: a member must not postpone the backups for good.
func TestCheckRemotePatchUpperLimits(t *testing.T) {
	lim := testLimits()
	for name, p := range map[string]model.BackupSettingsPatch{
		"quiet 10 years":        {QuietS: ip(10 * 365 * 86400)},
		"quiet one over":        {QuietS: ip(3601)},
		"max interval 2 days":   {MaxIntervalS: ip(2 * 86400)},
		"max interval one over": {MaxIntervalS: ip(86401)},
	} {
		err := CheckRemotePatch(lim, defaultEff, p)
		if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "above the hub's maximum") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, p := range map[string]model.BackupSettingsPatch{
		"quiet at max":        {QuietS: ip(3600)},
		"quiet at the floor":  {QuietS: ip(60)},
		"max interval at max": {MaxIntervalS: ip(86400)},
	} {
		if err := CheckRemotePatch(lim, defaultEff, p); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCheckRemotePatchLowerLimitsAndShrinkGuard(t *testing.T) {
	lim := testLimits()
	for name, p := range map[string]model.BackupSettingsPatch{
		"keep within 1h": {KeepWithinS: ip(3600)},
		"daily 6":        {KeepDaily: ip(6)},
		"weekly 3":       {KeepWeekly: ip(3)},
		"shrink 49":      {ShrinkGuardPct: ip(49)},
		"shrink off":     {ShrinkGuardPct: ip(0)},
	} {
		err := CheckRemotePatch(lim, defaultEff, p)
		if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "below the hub's minimum") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a minimum of 0 for the shrink guard still means 1: off is never allowed
	lim.MinShrinkGuardPct = 0
	if err := CheckRemotePatch(lim, defaultEff, model.BackupSettingsPatch{ShrinkGuardPct: ip(0)}); err == nil {
		t.Fatal("shrink guard switched off")
	}
	if err := CheckRemotePatch(testLimits(), defaultEff, model.BackupSettingsPatch{KeepMonthly: ip(0), KeepDaily: ip(30)}); err != nil {
		t.Fatal(err)
	}
}

// Every violation is named in one error; nothing is half accepted.
func TestCheckRemotePatchReportsAllViolations(t *testing.T) {
	err := CheckRemotePatch(testLimits(), defaultEff, model.BackupSettingsPatch{KeepDaily: ip(1), QuietS: ip(99999)})
	if err == nil || !strings.Contains(err.Error(), "keep_daily 1") || !strings.Contains(err.Error(), "quiet_s 99999") {
		t.Fatal(err)
	}
	if err := CheckRemotePatch(testLimits(), defaultEff, model.BackupSettingsPatch{}); model.KindOf(err) != model.KindUsage {
		t.Fatalf("empty patch: %v", err)
	}
}

// Only the patched fields are held against the limits: a value the hub's
// admin set below a minimum does not block an unrelated change.
func TestCheckRemotePatchOnlyPatchedFields(t *testing.T) {
	eff := defaultEff
	eff.KeepDaily = 2 // set by the hub's admin, below the members' minimum 7
	if err := CheckRemotePatch(testLimits(), eff, model.BackupSettingsPatch{QuietS: ip(300)}); err != nil {
		t.Fatal(err)
	}
	// the patched result must still be valid settings
	lim := testLimits()
	lim.MinKeepWithinS, lim.MinKeepDaily, lim.MinKeepWeekly = 0, 0, 0
	allZero := model.BackupSettingsPatch{KeepWithinS: ip(0), KeepDaily: ip(0), KeepWeekly: ip(0), KeepMonthly: ip(0)}
	if err := CheckRemotePatch(lim, defaultEff, allZero); model.KindOf(err) != model.KindUsage {
		t.Fatalf("all keep rules zero: %v", err)
	}
	if err := CheckRemotePatch(lim, defaultEff, model.BackupSettingsPatch{KeepDaily: ip(-1)}); err == nil {
		t.Fatal("negative value accepted")
	}
}

func TestRemoteSettingsDefaultDenyAllowDenyPersist(t *testing.T) {
	e := newMgrEnv(t)
	ctx := context.Background()
	v, err := e.m.RemoteSettingsStatus(ctx)
	want := model.DefaultRemoteSettingsLimits()
	want.MinShrinkGuardPct = 50 // the global default
	if err != nil || v.Allowed || v.Limits != want {
		t.Fatalf("%+v %v", v, err)
	}
	// allow without limits: the defaults
	if v, err = e.m.SetRemoteSettings(ctx, model.RemoteSettingsRequest{Allow: true}); err != nil || !v.Allowed || v.Limits != want {
		t.Fatalf("%+v %v", v, err)
	}
	fi, err := os.Stat(e.deps.Files.RemoteSettings())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
	// allow with limits; MinShrinkGuardPct 0 is filled from the global value
	lim := model.RemoteSettingsLimits{MinKeepDaily: 14, MinKeepWeekly: 8, MaxQuietS: 600, MaxMaxIntervalS: 3600}
	v, err = e.m.SetRemoteSettings(ctx, model.RemoteSettingsRequest{Allow: true, Limits: &lim})
	lim.MinShrinkGuardPct = 50
	if err != nil || v.Limits != lim {
		t.Fatalf("%+v %v", v, err)
	}
	// deny keeps the limits for display; a restart reads the same
	if v, err = e.m.SetRemoteSettings(ctx, model.RemoteSettingsRequest{}); err != nil || v.Allowed || v.Limits != lim {
		t.Fatalf("%+v %v", v, err)
	}
	m2 := e.newManager(t)
	if v, err = m2.RemoteSettingsStatus(ctx); err != nil || v.Allowed || v.Limits != lim {
		t.Fatalf("after restart: %+v %v", v, err)
	}
}

func TestSetRemoteSettingsRejectsBadLimits(t *testing.T) {
	e := newMgrEnv(t)
	ctx := context.Background()
	for name, l := range map[string]model.RemoteSettingsLimits{
		"negative daily":   {MinKeepDaily: -1, MinShrinkGuardPct: 50, MaxQuietS: 3600, MaxMaxIntervalS: 86400},
		"shrink over 100":  {MinShrinkGuardPct: 101, MaxQuietS: 3600, MaxMaxIntervalS: 86400},
		"negative quiet":   {MinShrinkGuardPct: 50, MaxQuietS: -1, MaxMaxIntervalS: 86400},
		"max interval 0":   {MinShrinkGuardPct: 50, MaxQuietS: 3600, MaxMaxIntervalS: 0},
		"negative monthly": {MinKeepMonthly: -3, MinShrinkGuardPct: 50, MaxQuietS: 3600, MaxMaxIntervalS: 86400},
	} {
		if _, err := e.m.SetRemoteSettings(ctx, model.RemoteSettingsRequest{Allow: true, Limits: &l}); model.KindOf(err) != model.KindUsage {
			t.Errorf("%s: %v", name, err)
		}
	}
	l := testLimits()
	if _, err := e.m.SetRemoteSettings(ctx, model.RemoteSettingsRequest{Limits: &l}); model.KindOf(err) != model.KindUsage {
		t.Fatalf("limits without allow: %v", err)
	}
	if v, _ := e.m.RemoteSettingsStatus(ctx); v.Allowed {
		t.Fatal("a refused request must not allow anything")
	}
}

func TestRemoteSettingsBrokenFileIsDenyAndReplaceable(t *testing.T) {
	e := newMgrEnv(t)
	ctx := context.Background()
	if err := os.WriteFile(e.deps.Files.RemoteSettings(), []byte(`{"allowed": tru`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.RemoteSettingsStatus(ctx); model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "remote-settings.json") {
		t.Fatalf("%v", err)
	}
	if err := os.WriteFile(e.deps.Files.RemoteSettings(), []byte(`{"allowed": true, "typo": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.RemoteSettingsStatus(ctx); model.KindOf(err) != model.KindConflict {
		t.Fatalf("unknown field must not count as allow: %v", err)
	}
	if v, err := e.m.SetRemoteSettings(ctx, model.RemoteSettingsRequest{}); err != nil || v.Allowed {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := e.m.RemoteSettingsStatus(ctx); err != nil {
		t.Fatal(err)
	}
}

// P4-RR1: a maximum below the members' fixed floor (quiet at least 60 s,
// max interval at least 1 h) would leave no value a member could set; the
// hub's admin is told so at allow time.
func TestSetRemoteSettingsRefusesMaximaBelowTheFloors(t *testing.T) {
	e := newMgrEnv(t)
	ctx := context.Background()
	for name, l := range map[string]model.RemoteSettingsLimits{
		"max quiet 30s":        {MinShrinkGuardPct: 50, MaxQuietS: 30, MaxMaxIntervalS: 86400},
		"max quiet 0":          {MinShrinkGuardPct: 50, MaxQuietS: 0, MaxMaxIntervalS: 86400},
		"max max interval 30m": {MinShrinkGuardPct: 50, MaxQuietS: 3600, MaxMaxIntervalS: 1800},
	} {
		_, err := e.m.SetRemoteSettings(ctx, model.RemoteSettingsRequest{Allow: true, Limits: &l})
		if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "at least") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if v, _ := e.m.RemoteSettingsStatus(ctx); v.Allowed {
		t.Fatal("a refused request must not allow anything")
	}
	atFloor := model.RemoteSettingsLimits{MinShrinkGuardPct: 50, MaxQuietS: MinRemoteQuietS, MaxMaxIntervalS: MinRemoteMaxIntervalS}
	if v, err := e.m.SetRemoteSettings(ctx, model.RemoteSettingsRequest{Allow: true, Limits: &atFloor}); err != nil || v.Limits != atFloor {
		t.Fatalf("%+v %v", v, err)
	}
}

// P4-RR1: a file written before the floors were enforced at allow time
// still loads, and deny keeps its limits.
func TestRemoteSettingsOldFileBelowTheFloorsStillLoads(t *testing.T) {
	e := newMgrEnv(t)
	ctx := context.Background()
	old := `{"allowed": true, "limits": {"min_keep_within_s": 86400, "min_keep_daily": 7, "min_keep_weekly": 4, "min_keep_monthly": 0,
"min_shrink_guard_pct": 50, "max_quiet_s": 30, "max_max_interval_s": 1800}}`
	if err := os.WriteFile(e.deps.Files.RemoteSettings(), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	want := model.RemoteSettingsLimits{MinKeepWithinS: 86400, MinKeepDaily: 7, MinKeepWeekly: 4, MinShrinkGuardPct: 50, MaxQuietS: 30, MaxMaxIntervalS: 1800}
	if v, err := e.m.RemoteSettingsStatus(ctx); err != nil || !v.Allowed || v.Limits != want {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := e.m.SetRemoteSettings(ctx, model.RemoteSettingsRequest{}); err != nil || v.Allowed || v.Limits != want {
		t.Fatalf("deny: %+v %v", v, err)
	}
}

// logEnv is newMgrEnv with the manager's log in a buffer.
func logEnv(t *testing.T) (*mgrEnv, *bytes.Buffer) {
	t.Helper()
	e := newMgrEnv(t)
	var buf bytes.Buffer
	e.deps.Log = slog.New(slog.NewTextHandler(&buf, nil))
	e.m = e.newManager(t)
	return e, &buf
}

// P4-81c: a refused request leaves a broken file as it is and logs no
// "replacing" warning; only a request that is then saved replaces it.
func TestSetRemoteSettingsRefusesBeforeReplacingABrokenFile(t *testing.T) {
	e, logs := logEnv(t)
	ctx := context.Background()
	path := e.deps.Files.RemoteSettings()
	if err := os.WriteFile(path, []byte(`{"allowed": tru`), 0o600); err != nil {
		t.Fatal(err)
	}
	l := testLimits()
	low := model.RemoteSettingsLimits{MinShrinkGuardPct: 50, MaxQuietS: 30, MaxMaxIntervalS: 86400}
	for name, req := range map[string]model.RemoteSettingsRequest{
		"limits without allow":  {Limits: &l},
		"allow with bad limits": {Allow: true, Limits: &low},
	} {
		if _, err := e.m.SetRemoteSettings(ctx, req); model.KindOf(err) != model.KindUsage {
			t.Errorf("%s: %v", name, err)
		}
	}
	if b, _ := os.ReadFile(path); string(b) != `{"allowed": tru` || strings.Contains(logs.String(), "replacing") {
		t.Fatalf("file %q, log %q", b, logs.String())
	}
	if _, err := e.m.SetRemoteSettings(ctx, model.RemoteSettingsRequest{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "replacing the unreadable remote-settings.json") {
		t.Fatalf("log %q", logs.String())
	}
	if v, err := e.m.RemoteSettingsStatus(ctx); err != nil || v.Allowed {
		t.Fatalf("%+v %v", v, err)
	}
}

// P4-81d: valid JSON with limits that could not have been allowed, and a
// file that cannot be read, count as broken: members are refused.
func TestRemoteSettingsInvalidLimitsOrUnreadableFile(t *testing.T) {
	for name, content := range map[string]string{
		"shrink guard off":    `{"allowed": true, "limits": {"min_shrink_guard_pct": 0, "max_quiet_s": 3600, "max_max_interval_s": 86400}}`,
		"max interval 0":      `{"allowed": true, "limits": {"min_shrink_guard_pct": 50, "max_quiet_s": 3600, "max_max_interval_s": 0}}`,
		"negative daily":      `{"allowed": true, "limits": {"min_keep_daily": -1, "min_shrink_guard_pct": 50, "max_quiet_s": 3600, "max_max_interval_s": 86400}}`,
		"quiet over 10 years": `{"allowed": true, "limits": {"min_shrink_guard_pct": 50, "max_quiet_s": 999999999, "max_max_interval_s": 86400}}`,
		"trailing data":       `{"allowed": true} {}`,
		"unreadable":          "",
	} {
		t.Run(name, func(t *testing.T) {
			e, logs := logEnv(t)
			e.setup(t)
			ctx := context.Background()
			path := e.deps.Files.RemoteSettings()
			var err error
			if content == "" {
				err = os.Mkdir(path, 0o700) // reading a directory fails
			} else {
				err = os.WriteFile(path, []byte(content), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.m.RemoteSettingsStatus(ctx); model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "remote-settings.json is invalid") {
				t.Fatalf("status: %v", err)
			}
			err = e.m.ServeBackupSet(ctx, "DEVX", "x", model.HubBackupSetRequest{PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: ip(10)}})
			if model.KindOf(err) != model.KindConflict || !strings.Contains(logs.String(), "level=WARN") {
				t.Fatalf("backup-set: %v, log %q", err, logs.String())
			}
			if cfg, _ := e.m.snapshot(); cfg.Effective(pid).KeepDaily != 7 {
				t.Fatal("change applied with a broken switch file")
			}
		})
	}
}
