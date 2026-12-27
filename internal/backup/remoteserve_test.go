package backup

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

type notices struct{ got []string }

func (n *notices) add(title, text string) { n.got = append(n.got, title+" | "+text) }

func allowRemote(t *testing.T, e *mgrEnv) {
	t.Helper()
	if _, err := e.m.SetRemoteSettings(context.Background(), model.RemoteSettingsRequest{Allow: true}); err != nil {
		t.Fatal(err)
	}
}

func TestServeBackupInfoOnlyAskedPools(t *testing.T) {
	e := newMgrEnv(t)
	e.pools.replace(
		model.BackupPool{ID: pid, Name: "projects", Path: e.dir, Member: true, Complete: true},
		model.BackupPool{ID: "zzzz2345zzzz2345", Name: "other", Path: e.dir, Member: true, Complete: true})
	e.setup(t)
	ctx := context.Background()
	v, err := e.m.ServeBackupInfo(ctx, []string{pid, "nope2345nope2345"})
	if err != nil || len(v.Pools) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	p := v.Pools[0]
	if p.PoolID != pid || p.Pool != "projects" || !p.Enabled || p.Status == nil || p.Status.State != model.BackupPending ||
		p.Settings.Effective.KeepDaily != 7 || v.RemoteSettings.Allowed {
		t.Fatalf("%+v", p)
	}
	// a member pool without backup: listed, without status
	v, _ = e.m.ServeBackupInfo(ctx, []string{"zzzz2345zzzz2345"})
	if len(v.Pools) != 1 || v.Pools[0].Enabled || v.Pools[0].Status != nil {
		t.Fatalf("%+v", v.Pools)
	}
	if v, _ = e.m.ServeBackupInfo(ctx, nil); v.Pools == nil || len(v.Pools) != 0 {
		t.Fatalf("empty list must be [], got %#v", v.Pools)
	}
}

// The status may carry borg's errors, which name the Storage Box; a member
// must not learn where the backups go (Phase-3 security review M5).
func TestServeBackupInfoRedactsTheTarget(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	cfg, _ := e.m.snapshot()
	if _, err := e.m.updateStatus(pid, func(st *Status) bool {
		st.LastError = "Repository " + cfg.Target + "/abcd2345abcd2345 does not exist"
		st.LastWarning = "warn about " + cfg.Target
		return true
	}); err != nil {
		t.Fatal(err)
	}
	v, _ := e.m.ServeBackupInfo(ctx, []string{pid})
	st := v.Pools[0].Status
	if strings.Contains(st.LastError, cfg.Target) || strings.Contains(st.LastWarning, cfg.Target) || !strings.Contains(st.LastError, "<backup target>") {
		t.Fatalf("%+v", st)
	}
	if got := redactTarget("ssh://u000000-sub0@u000000-sub0.your-storagebox.de:23/./blackup/x failed at u000000-sub0.your-storagebox.de",
		"ssh://u000000-sub0@u000000-sub0.your-storagebox.de:23/./blackup"); strings.Contains(got, "storagebox") || strings.Contains(got, "u000000") {
		t.Fatal(got)
	}
}

// A broken remote-settings.json must not take backup-info down: members
// see deny with the default limits; backup-set keeps refusing (P-M17).
func TestServeBackupInfoWithBrokenSwitchFile(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	allowRemote(t, e)
	if err := os.WriteFile(e.deps.Files.RemoteSettings(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	v, err := e.m.ServeBackupInfo(ctx, []string{pid})
	cfg, _ := e.m.snapshot()
	if err != nil || len(v.Pools) != 1 || v.RemoteSettings.Allowed || v.RemoteSettings.Limits != defaultLimits(cfg.Defaults) {
		t.Fatalf("%+v %v", v, err)
	}
	err = e.m.ServeBackupSet(ctx, "DEVX", "x", model.HubBackupSetRequest{PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: ip(10)}})
	if err == nil || strings.Contains(err.Error(), e.target) {
		t.Fatalf("%v", err)
	}
	if cfg, _ := e.m.snapshot(); cfg.Effective(pid).KeepDaily != 7 {
		t.Fatal("change applied with a broken switch file")
	}
}

func TestServeBackupSetDeniedByDefault(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	err := e.m.ServeBackupSet(context.Background(), "DEVX", "laptop (LAPAAAA)", model.HubBackupSetRequest{PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: ip(10)}})
	if model.CodeOf(err) != model.CodeRemoteSettingsDenied || model.KindOf(err) != model.KindUsage {
		t.Fatalf("%v", err)
	}
	cfg, _ := e.m.snapshot()
	if cfg.Effective(pid).KeepDaily != 7 {
		t.Fatal("denied change applied")
	}
}

func TestServeBackupSetAppliesLogsAndNotifies(t *testing.T) {
	e := newMgrEnv(t)
	n := &notices{}
	e.deps.Notice = n.add
	e.m = e.newManager(t)
	e.setup(t)
	allowRemote(t, e)
	ctx := context.Background()
	by := "laptop (LAPAAAA)"
	if err := e.m.ServeBackupSet(ctx, "DEVX", by, model.HubBackupSetRequest{PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: ip(14), QuietS: ip(300)}}); err != nil {
		t.Fatal(err)
	}
	cfg, _ := e.m.snapshot()
	if eff := cfg.Effective(pid); eff.KeepDaily != 14 || eff.QuietS != 300 || cfg.Defaults.KeepDaily != 7 {
		t.Fatalf("%+v", cfg)
	}
	runs, err := e.m.BackupLog(ctx, "projects", model.BackupLogQuery{})
	if err != nil || len(runs) == 0 || runs[0].Result != ResultSettings ||
		runs[0].Message != "laptop (LAPAAAA) changed the settings: quiet_s 60 → 300, keep_daily 7 → 14" {
		t.Fatalf("%+v %v", runs, err)
	}
	if len(n.got) != 1 || !strings.Contains(n.got[0], "Backup settings of projects changed") || !strings.Contains(n.got[0], "keep_daily 7 → 14") ||
		!strings.Contains(n.got[0], by) {
		t.Fatalf("%v", n.got)
	}
	// "failed only" never lists a settings change
	if runs, _ := e.m.BackupLog(ctx, "projects", model.BackupLogQuery{FailedOnly: true}); len(runs) != 0 {
		t.Fatalf("%+v", runs)
	}
	// setting the same value again: accepted, but nothing to log or announce
	if err := e.m.ServeBackupSet(ctx, "DEVX", by, model.HubBackupSetRequest{PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: ip(14)}}); err != nil {
		t.Fatal(err)
	}
	if len(n.got) != 1 {
		t.Fatalf("%v", n.got)
	}
	if again, _ := e.m.BackupLog(ctx, "projects", model.BackupLogQuery{}); len(again) != len(runs) {
		t.Fatalf("%+v", again)
	}
}

func TestServeBackupSetLimitsAndPools(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	allowRemote(t, e)
	ctx := context.Background()
	for name, req := range map[string]model.HubBackupSetRequest{
		"below minimum":  {PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: ip(3)}},
		"above maximum":  {PoolID: pid, Patch: model.BackupSettingsPatch{QuietS: ip(86400)}},
		"shrink off":     {PoolID: pid, Patch: model.BackupSettingsPatch{ShrinkGuardPct: ip(0)}},
		"mixed good/bad": {PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: ip(30), QuietS: ip(86400)}},
	} {
		if err := e.m.ServeBackupSet(ctx, "DEVX", "x", req); model.KindOf(err) != model.KindUsage {
			t.Errorf("%s: %v", name, err)
		}
	}
	cfg, _ := e.m.snapshot()
	if eff := cfg.Effective(pid); eff.KeepDaily != 7 || eff.QuietS != 60 {
		t.Fatalf("a refused request changed something: %+v", eff)
	}
	if err := e.m.ServeBackupSet(ctx, "DEVX", "x", model.HubBackupSetRequest{PoolID: "nope2345nope2345", Patch: model.BackupSettingsPatch{KeepDaily: ip(9)}}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	// a pool the hub has but does not back up
	e.pools.replace(model.BackupPool{ID: pid, Name: "projects", Path: e.dir, Member: true, Complete: true},
		model.BackupPool{ID: "zzzz2345zzzz2345", Name: "other", Path: e.dir, Member: true})
	if err := e.m.ServeBackupSet(ctx, "DEVX", "x", model.HubBackupSetRequest{PoolID: "zzzz2345zzzz2345", Patch: model.BackupSettingsPatch{KeepDaily: ip(9)}}); model.KindOf(err) != model.KindUsage ||
		!strings.Contains(err.Error(), "does not back up") {
		t.Fatal(err)
	}
}

// settingNames must name settingFields one to one, by the JSON tags.
func TestSettingNamesMatchSettingFields(t *testing.T) {
	var s Settings
	ptrs := settingFields(&s)
	rv := reflect.ValueOf(&s).Elem()
	if len(ptrs) != len(settingNames) || len(ptrs) != rv.NumField() {
		t.Fatalf("%d fields, %d names, %d struct fields", len(ptrs), len(settingNames), rv.NumField())
	}
	for i, p := range ptrs {
		var tag string
		for j := range rv.NumField() {
			if rv.Field(j).Addr().Interface().(*int) == p {
				tag = strings.Split(rv.Type().Field(j).Tag.Get("json"), ",")[0]
			}
		}
		if tag != settingNames[i] {
			t.Errorf("settingNames[%d] = %q, the field's JSON name is %q", i, settingNames[i], tag)
		}
	}
}

// The hub's broken files are named in its log only, never to a member.
func TestServeBackupErrorsHideTheHubsFiles(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	allowRemote(t, e)
	ctx := context.Background()
	dir := e.deps.Files.Dir
	set := model.HubBackupSetRequest{PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: ip(10)}}
	// a switch file that cannot be read: its error names its path
	rsPath := e.deps.Files.RemoteSettings()
	if err := os.Remove(rsPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(rsPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.RemoteSettingsStatus(ctx); err == nil || !strings.Contains(err.Error(), dir) {
		t.Fatalf("precondition: the local error names the path: %v", err)
	}
	err := e.m.ServeBackupSet(ctx, "DEVX", "x", set)
	if err == nil || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "remote-settings.json") {
		t.Fatalf("%v", err)
	}
	if v, err := e.m.ServeBackupInfo(ctx, []string{pid}); err != nil || v.RemoteSettings.Allowed {
		t.Fatalf("%+v %v", v, err)
	}
	// a broken backup.json: every call fails, without its path
	if err := os.WriteFile(filepath.Join(dir, "backup.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.m = e.newManager(t)
	if e.m.cfgErr == nil || !strings.Contains(e.m.cfgErr.Error(), dir) {
		t.Fatalf("precondition: %v", e.m.cfgErr)
	}
	if _, err := e.m.ServeBackupInfo(ctx, []string{pid}); err == nil || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "backup.json") {
		t.Fatalf("%v", err)
	}
	if err := e.m.ServeBackupSet(ctx, "DEVX", "x", set); err == nil || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "backup.json") {
		t.Fatalf("%v", err)
	}
}

// gatedPools holds BackupPools until released, like a slow Syncthing.
type gatedPools struct {
	PoolSource
	entered, release chan struct{}
}

func (g *gatedPools) BackupPools(ctx context.Context) ([]model.BackupPool, error) {
	g.entered <- struct{}{}
	<-g.release
	return g.PoolSource.BackupPools(ctx)
}

// A slow pool list never keeps `remote-settings deny` waiting, and a deny
// that has returned is never followed by the member's change.
func TestServeBackupSetDenyIsNotBlockedAndWins(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	allowRemote(t, e)
	g := &gatedPools{PoolSource: e.pools, entered: make(chan struct{}), release: make(chan struct{})}
	e.deps.Pools = g
	e.m = e.newManager(t)
	ctx := context.Background()
	done := make(chan error, 1)
	go func() {
		done <- e.m.ServeBackupSet(ctx, "DEVX", "x", model.HubBackupSetRequest{PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: ip(10)}})
	}()
	<-g.entered // the member's request is listing the pools
	denied := make(chan error, 1)
	go func() {
		_, err := e.m.SetRemoteSettings(ctx, model.RemoteSettingsRequest{Allow: false})
		denied <- err
	}()
	select {
	case err := <-denied:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		close(g.release)
		t.Fatal("deny waited for the pool list")
	}
	close(g.release)
	if err := <-done; model.CodeOf(err) != model.CodeRemoteSettingsDenied {
		t.Fatalf("%v", err)
	}
	if cfg, _ := e.m.snapshot(); cfg.Effective(pid).KeepDaily != 7 {
		t.Fatal("a change after deny was applied")
	}
}

// P4-RR2: fields equal to their effective value are dropped before the
// limits are checked, so a value the hub's admin set below a member's
// floor neither fails a request that only repeats it nor blocks a change
// of another field sent along with it (the GUI sends the whole form).
func TestServeBackupSetDropsNoOpsBeforeTheLimits(t *testing.T) {
	e := newMgrEnv(t)
	n := &notices{}
	e.deps.Notice = n.add
	e.m = e.newManager(t)
	e.setup(t)
	allowRemote(t, e)
	ctx := context.Background()
	if _, err := e.m.BackupSet(ctx, model.BackupSetRequest{Pool: "projects", Patch: model.BackupSettingsPatch{QuietS: ip(30), MaxIntervalS: ip(600)}}); err != nil {
		t.Fatal(err)
	}
	same := model.BackupSettingsPatch{QuietS: ip(30), MaxIntervalS: ip(600)}
	if err := e.m.ServeBackupSet(ctx, "DEVX", "x", model.HubBackupSetRequest{PoolID: pid, Patch: same}); err != nil {
		t.Fatalf("only no-ops: %v", err)
	}
	if len(n.got) != 0 {
		t.Fatalf("a no-op announced: %v", n.got)
	}
	withChange := same
	withChange.KeepDaily = ip(14)
	if err := e.m.ServeBackupSet(ctx, "DEVX", "x", model.HubBackupSetRequest{PoolID: pid, Patch: withChange}); err != nil {
		t.Fatalf("no-ops plus a change: %v", err)
	}
	cfg, _ := e.m.snapshot()
	if eff := cfg.Effective(pid); eff.QuietS != 30 || eff.MaxIntervalS != 600 || eff.KeepDaily != 14 {
		t.Fatalf("%+v", eff)
	}
	if len(n.got) != 1 || !strings.Contains(n.got[0], "keep_daily 7 → 14") || strings.Contains(n.got[0], "quiet_s") {
		t.Fatalf("%v", n.got)
	}
	// changing the field itself is still held against the floor
	if err := e.m.ServeBackupSet(ctx, "DEVX", "x", model.HubBackupSetRequest{PoolID: pid, Patch: model.BackupSettingsPatch{QuietS: ip(40)}}); model.KindOf(err) != model.KindUsage ||
		!strings.Contains(err.Error(), "below the hub's minimum 60") {
		t.Fatalf("%v", err)
	}
	// an empty request is still a usage error
	if err := e.m.ServeBackupSet(ctx, "DEVX", "x", model.HubBackupSetRequest{PoolID: pid}); model.KindOf(err) != model.KindUsage {
		t.Fatalf("empty patch: %v", err)
	}
}
