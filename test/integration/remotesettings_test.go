//go:build integration

package integration

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// remoteSettingsSetup: A (client) and H (hub) share pool p, which H backs
// up; H has a pool q of its own; A asks H through a fake ssh (forced
// command remote-serve).
func remoteSettingsSetup(t *testing.T) (A, H *Node, pID, qID string) {
	t.Helper()
	needBorg(t)
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not installed")
	}
	c := NewCluster(t, 2)
	A, H = c.Node(0), c.Node(1)
	H.EditConfig(fastBackup)
	c.StartAll()
	_, code := c.CreatePool(A, "p")
	c.Join(H, code, "p")
	WaitMembers(t, []*Node{A, H}, "p", 2, 90*time.Second)
	setupBackup(t, H, "p")
	c.CreatePool(H, "q")
	pID, qID = H.Pool("p").ID, H.Pool("q").ID
	setSSH(A, fakeSSH(t, H, A.ID))
	A.MustCLI("backup", "remote", "set", "hub")
	return
}

func hubView(t *testing.T, n *Node) model.HubBackupView {
	t.Helper()
	var v model.HubBackupView
	n.JSON(&v, "backup", "status", "--via-hub")
	return v
}

func keepDaily(t *testing.T, n *Node) int {
	t.Helper()
	v := hubView(t, n)
	if len(v.Pools) != 1 {
		t.Fatalf("%+v", v.Pools)
	}
	return v.Pools[0].Settings.Effective.KeepDaily
}

// R1: by default a member sees the hub's backups of its pools but cannot
// change their settings.
func TestR1RemoteSettingsDenied(t *testing.T) {
	A, H, pID, qID := remoteSettingsSetup(t)
	v := hubView(t, A)
	if v.RemoteSettings.Allowed || len(v.Pools) != 1 || v.Pools[0].PoolID != pID || !v.Pools[0].Enabled || v.Pools[0].Status == nil ||
		v.Pools[0].Settings.Effective.KeepDaily != 7 {
		t.Fatalf("%+v", v)
	}
	for _, p := range v.Pools {
		if p.PoolID == qID {
			t.Fatal("the hub listed a pool the member is not in")
		}
	}
	code, msg := cliCode(A, "backup", "set", "p", "--via-hub", "--keep-daily", "10")
	if code != 2 || !strings.Contains(msg, "only be changed on the hub") {
		t.Fatalf("%d %s", code, msg)
	}
	if kd := keepDaily(t, A); kd != 7 {
		t.Fatalf("denied change applied: %d", kd)
	}
	// the hub itself refuses, with the code in front
	code, _, errs := serveDirect(t, H, A.ID, rawRequest(`{"op":"backup-set","pool":"`+pID+`","patch":{"keep_daily":10}}`))
	if code != 2 || !strings.Contains(errs, "[remote_settings_denied]") {
		t.Fatalf("%d %q", code, errs)
	}
}

// R2: with allow and limits a member changes its pool's settings; the hub
// announces it and records it; values beyond the limits and foreign pools
// are refused as a whole; deny ends it again.
func TestR2RemoteSettingsAllowedWithLimits(t *testing.T) {
	A, H, pID, qID := remoteSettingsSetup(t)
	nt := newNtfy(t)
	nt.attach(t, H)
	// a maximum below the members' fixed floor is refused (P4-RR1)
	if code, msg := cliCode(H, "backup", "remote-settings", "allow", "--max-quiet", "30s"); code != 2 || !strings.Contains(msg, "at least 60s") {
		t.Fatalf("--max-quiet 30s: %d %s", code, msg)
	}
	H.MustCLI("backup", "remote-settings", "allow", "--min-keep-daily", "5", "--max-quiet", "10m")
	var rs model.RemoteSettingsView
	H.JSON(&rs, "backup", "remote-settings", "status")
	if !rs.Allowed || rs.Limits.MinKeepDaily != 5 || rs.Limits.MaxQuietS != 600 || rs.Limits.MinKeepWeekly != 4 ||
		rs.Limits.MinShrinkGuardPct != 50 || rs.Limits.MaxMaxIntervalS != 86400 {
		t.Fatalf("%+v", rs)
	}
	A.MustCLI("backup", "set", "p", "--via-hub", "--keep-daily", "6")
	if v := hubView(t, A); !v.RemoteSettings.Allowed || v.Pools[0].Settings.Effective.KeepDaily != 6 {
		t.Fatalf("%+v", v)
	}
	nt.wait(t, "Backup settings of p changed", 30*time.Second)
	var runs []model.BackupRunView
	H.JSON(&runs, "backup", "log", "p")
	if !slices.ContainsFunc(runs, func(r model.BackupRunView) bool {
		return r.Result == "settings" && strings.Contains(r.Message, "node-A") && strings.Contains(r.Message, "keep_daily 7 → 6")
	}) {
		t.Fatalf("no settings entry in the backup log: %+v", runs)
	}
	// below a minimum, above a maximum, guard off, mixed: refused as a whole
	for _, c := range []struct {
		args []string
		why  string
	}{
		{[]string{"--keep-daily", "4"}, "keep_daily 4 is below the hub's minimum 5"},
		{[]string{"--quiet", "1h"}, "quiet_s 3600 is above the hub's maximum 600"},
		{[]string{"--shrink-guard", "0"}, "shrink_guard_pct 0 is below the hub's minimum 50"},
		{[]string{"--keep-daily", "8", "--quiet", "1h"}, "quiet_s 3600 is above the hub's maximum 600"},
	} {
		code, msg := cliCode(A, append([]string{"backup", "set", "p", "--via-hub"}, c.args...)...)
		if code != 2 || !strings.Contains(msg, c.why) {
			t.Errorf("%v: %d %s", c.args, code, msg)
		}
	}
	if kd := keepDaily(t, A); kd != 6 {
		t.Fatalf("a refused request changed something: %d", kd)
	}
	// a pool the member is not in: refused by the hub
	code, _, errs := serveDirect(t, H, A.ID, rawRequest(`{"op":"backup-set","pool":"`+qID+`","patch":{"keep_daily":9}}`))
	if code != 2 || !strings.Contains(errs, "not a member") {
		t.Fatalf("%d %q", code, errs)
	}
	// enable/disable stay hub-only: backup-set takes no such field
	code, _, errs = serveDirect(t, H, A.ID, rawRequest(`{"op":"backup-set","pool":"`+pID+`","patch":{"enabled":false}}`))
	if code != 2 || !strings.Contains(errs, "unknown field") {
		t.Fatalf("%d %q", code, errs)
	}
	H.MustCLI("backup", "remote-settings", "deny")
	if code, msg := cliCode(A, "backup", "set", "p", "--via-hub", "--keep-daily", "9"); code != 2 || !strings.Contains(msg, "only be changed on the hub") {
		t.Fatalf("%d %s", code, msg)
	}
	// the hub itself refuses again, with the code in front
	code, _, errs = serveDirect(t, H, A.ID, rawRequest(`{"op":"backup-set","pool":"`+pID+`","patch":{"keep_daily":9}}`))
	if code != 2 || !strings.Contains(errs, "[remote_settings_denied]") {
		t.Fatalf("after deny: %d %q", code, errs)
	}
	if kd := keepDaily(t, A); kd != 6 {
		t.Fatalf("%d", kd)
	}
}
