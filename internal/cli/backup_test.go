package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestParseDur(t *testing.T) {
	for in, want := range map[string]time.Duration{"0": 0, "90s": 90 * time.Second, "1m": time.Minute, "6h": 6 * time.Hour, "2d": 48 * time.Hour} {
		if got, err := parseDur(in); err != nil || got != want {
			t.Errorf("parseDur(%q) = %v, %v", in, got, err)
		}
	}
	if got, err := parseDur("106751d"); err != nil || got != 106751*24*time.Hour {
		t.Errorf("largest day value: %v %v", got, err)
	}
	for _, bad := range []string{"", "-1m", "1.5d", "x", "1ms", "106752d", "200000d", "99999999999999999999d"} {
		if _, err := parseDur(bad); err == nil {
			t.Errorf("parseDur(%q) accepted", bad)
		}
	}
}

func TestBackupInitPrintsPassphraseOnce(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "backup", "init", "--target", "ssh://u@h.example.org:23/./blackup", "--ssh-key", "/k")
	if code != 0 || f.calls[0] != "BackupInit:ssh://u@h.example.org:23/./blackup:/k" {
		t.Fatalf("%d %v", code, f.calls)
	}
	for _, want := range []string{"PASS-43", "password manager", "shown only once"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "PASS-43"); n != 1 {
		t.Errorf("passphrase printed %d times:\n%s", n, out)
	}
	if code, _, _ := run(t, &fake{}, "backup", "init"); code != 2 {
		t.Fatal("--target is required")
	}
}

func TestBackupEnablePrintsPaperKey(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "backup", "enable", "projects")
	if code != 0 || !strings.Contains(out, "BORG PAPER KEY v1") || !strings.Contains(out, "/t/abcd") {
		t.Fatalf("%d %s", code, out)
	}
	if n := strings.Count(out, "BORG PAPER KEY v1"); n != 1 {
		t.Errorf("paper key printed %d times:\n%s", n, out)
	}
	// an existing repository: no key, but how to get it again
	code, out, _ = run(t, &fake{}, "backup", "enable", "existing")
	if code != 0 || !strings.Contains(out, "already existed") || strings.Contains(out, "Store this key") || !strings.Contains(out, "borg key export --paper") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestBackupDisable(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "backup", "disable", "projects")
	if code != 0 || f.calls[0] != "BackupDisable:projects" || !strings.Contains(out, "repository is kept") {
		t.Fatalf("%d %v %s", code, f.calls, out)
	}
}

func TestBackupSetMapsFlags(t *testing.T) {
	f := &fake{}
	code, _, _ := run(t, f, "backup", "set", "projects", "--quiet", "0", "--keep-daily", "30", "--reset")
	if code != 0 || f.calls[0] != "BackupSet:projects:0:true" {
		t.Fatalf("%d %v", code, f.calls)
	}
	if code, _, _ := run(t, &fake{}, "backup", "set"); code != 2 {
		t.Fatal("set without flags must be a usage error")
	}
	if code, _, _ := run(t, &fake{}, "backup", "set", "--quiet", "-5m"); code != 2 {
		t.Fatal("negative duration")
	}
	if code, _, _ := run(t, &fake{}, "backup", "set", "--reset"); code != 2 {
		t.Fatal("--reset without a pool")
	}
}

func TestBackupSetDefaultsPrintsEffective(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "backup", "set", "--max-interval", "2d")
	if code != 0 || f.calls[0] != "BackupSet::-1:false" || !strings.Contains(out, "Defaults: quiet 1m0s") {
		t.Fatalf("%d %v\n%s", code, f.calls, out)
	}
}

func TestBackupStatusTable(t *testing.T) {
	code, out, _ := run(t, &fake{}, "backup", "status")
	if code != 0 {
		t.Fatal(code)
	}
	for _, want := range []string{"POOL", "STATE", "LAST SUCCESS", "NEXT", "ARCHIVES", "projects", "OK", "on change", "38", "1.2 GB",
		"notes", "FAILING", "since", "timed out", "in 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
}

func TestBackupStatusEmpty(t *testing.T) {
	f := &fake{nilLists: true}
	code, out, _ := run(t, f, "backup", "status", "projects")
	if code != 0 || f.calls[0] != "BackupStatus:projects" || !strings.Contains(out, "No pool is backed up") {
		t.Fatalf("%d %v %s", code, f.calls, out)
	}
	for _, args := range [][]string{{"backup", "status"}, {"backup", "log", "p"}} {
		code, out, _ := run(t, &fake{nilLists: true}, append([]string{"--json"}, args...)...)
		if code != 0 || strings.TrimSpace(out) != "[]" {
			t.Errorf("%v: %d %q", args, code, out)
		}
	}
	code, out, _ = run(t, &fake{nilLists: true}, "--json", "backup", "env", "p")
	var v model.BackupEnvView
	if code != 0 || json.Unmarshal([]byte(out), &v) != nil || v.Lines == nil {
		t.Fatalf("%d %q", code, out)
	}
}

func TestRelTime(t *testing.T) {
	now := time.Date(2026, 10, 9, 12, 0, 0, 0, time.Local)
	for d, want := range map[time.Duration]string{-time.Minute: "now", 0: "now", 30 * time.Second: "in 1 min", 11*time.Minute + 30*time.Second: "in 12 min",
		12 * time.Minute: "in 12 min", time.Minute: "in 1 min", 59*time.Minute + time.Second: "in 60 min"} {
		if got := relTime(now.Add(d), now); got != want {
			t.Errorf("relTime(%v) = %q, want %q", d, got, want)
		}
	}
	if got := relTime(now.Add(3*time.Hour), now); got != "at 2026-10-09 15:00" {
		t.Errorf("%q", got)
	}
}

// A run that did not succeed exits 1 after printing its status, so that
// scripts notice (final review minor 8); --no-wait only queues.
func TestBackupRunExitCodeFollowsTheResult(t *testing.T) {
	for state, want := range map[string]int{model.BackupOK: 0, model.BackupPending: 0, model.BackupFailing: 1, model.BackupConfigError: 1, model.BackupSuspicious: 1} {
		for _, args := range [][]string{{"backup", "run", "projects"}, {"--json", "backup", "run", "projects"}} {
			code, out, errOut := run(t, &fake{runState: state}, args...)
			if code != want || !strings.Contains(out, state) {
				t.Errorf("%s %v: %d\n%s\n%s", state, args, code, out, errOut)
			}
		}
	}
	if code, _, _ := run(t, &fake{runState: model.BackupFailing}, "backup", "run", "projects", "--no-wait"); code != 0 {
		t.Fatal("--no-wait only queues")
	}
}

func TestBackupRunAndLogAndEnv(t *testing.T) {
	f := &fake{}
	run(t, f, "backup", "run", "projects", "--accept-shrink", "--no-wait")
	_, logOut, _ := run(t, f, "backup", "log", "projects", "--failed", "--limit", "3")
	_, out, _ := run(t, f, "backup", "env", "projects")
	if f.calls[0] != "BackupRun:projects:true:true" || !strings.HasPrefix(f.calls[1], "BackupLog:projects:") || !strings.HasSuffix(f.calls[1], ":true:3") ||
		!strings.Contains(out, "export BORG_REPO=") {
		t.Fatalf("%v\n%s", f.calls, out)
	}
	if !strings.Contains(logOut, "failed") || !strings.Contains(logOut, "boom") {
		t.Fatalf("log:\n%s", logOut)
	}
	if code, _, _ := run(t, &fake{}, "backup", "log", "p", "--since", "nonsense"); code != 2 {
		t.Fatal("bad --since")
	}
}

func TestBackupReindex(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "backup", "reindex", "projects")
	if code != 0 || f.calls[0] != "BackupReindex:projects" || !strings.Contains(out, "38 archives") {
		t.Fatalf("%d %v %s", code, f.calls, out)
	}
}

func TestAgo(t *testing.T) {
	now := time.Date(2026, 10, 9, 12, 0, 0, 0, time.Local)
	for at, want := range map[time.Time]string{
		time.Date(2026, 10, 9, 0, 5, 0, 0, time.Local):   "today 00:05",
		time.Date(2026, 10, 8, 23, 59, 0, 0, time.Local): "yesterday 23:59",
		time.Date(2026, 10, 7, 3, 10, 0, 0, time.Local):  "2 days ago",
		time.Date(2026, 10, 3, 3, 10, 0, 0, time.Local):  "6 days ago",
		time.Date(2026, 10, 2, 3, 10, 0, 0, time.Local):  "2026-10-02 03:10",
		time.Date(2026, 10, 9, 12, 30, 0, 0, time.Local): "today 12:30",
	} {
		if got := ago(at, now); got != want {
			t.Errorf("ago(%v) = %q, want %q", at, got, want)
		}
	}
}

// The notes of a pool are continuation lines right under its row, indented
// to the STATE column (spec §7.4).
func TestBackupStatusNotesUnderTheirRow(t *testing.T) {
	now := time.Date(2026, 10, 9, 12, 0, 0, 0, time.Local)
	t1 := now.Add(-2 * time.Hour)
	t3 := time.Date(2026, 10, 7, 3, 10, 0, 0, time.Local)
	var b strings.Builder
	printBackupStatus(&b, []model.BackupStatusView{
		{Pool: "notes", State: "FAILING", FailingSince: &t3, LastError: "ssh: timed out", LastSuccess: &t3},
		{Pool: "projects", State: "OK", LastSuccess: &t1, OnChange: true, PartialSync: true},
	}, now)
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("%q", lines)
	}
	indent := strings.Index(lines[0], "STATE")
	want := []string{"notes", "since 2026-10-07 03:10: ssh: timed out", "projects", "the last archive was taken while the pool was still syncing"}
	for i, w := range want {
		l := lines[i+1]
		if i%2 == 0 {
			if !strings.HasPrefix(l, w) {
				t.Errorf("line %d = %q", i+1, l)
			}
			continue
		}
		if l != strings.Repeat(" ", indent)+w {
			t.Errorf("line %d = %q, want %q indented by %d", i+1, l, w, indent)
		}
	}
	if !strings.Contains(lines[1], "2 days ago") || !strings.Contains(lines[3], "today 10:00") {
		t.Errorf("last success:\n%s", b.String())
	}
}

func TestBackupRemoteSettingsAllowMapsFlags(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "backup", "remote-settings", "allow", "--min-keep-within", "2d", "--min-keep-daily", "14",
		"--min-shrink-guard", "60", "--max-quiet", "10m", "--max-max-interval", "12h")
	if code != 0 || f.calls[0] != "SetRemoteSettings:true" {
		t.Fatalf("%d %v", code, f.calls)
	}
	l := f.lastRemoteSettings.Limits
	want := model.RemoteSettingsLimits{MinKeepWithinS: 172800, MinKeepDaily: 14, MinKeepWeekly: 4, MinKeepMonthly: 0,
		MinShrinkGuardPct: 60, MaxQuietS: 600, MaxMaxIntervalS: 43200}
	if l == nil || *l != want {
		t.Fatalf("%+v", l)
	}
	if !strings.Contains(out, "Members may change backup settings: yes") || !strings.Contains(out, "daily ≥ 14") || !strings.Contains(out, "quiet ≤ 10m0s") {
		t.Fatal(out)
	}
	// without flags: the defaults, the shrink guard minimum from the hub
	f = &fake{}
	if code, _, _ := run(t, f, "backup", "remote-settings", "allow"); code != 0 || f.lastRemoteSettings.Limits == nil ||
		*f.lastRemoteSettings.Limits != model.DefaultRemoteSettingsLimits() {
		t.Fatalf("%d %+v", code, f.lastRemoteSettings)
	}
	for _, bad := range [][]string{{"--min-shrink-guard", "0"}, {"--min-shrink-guard", "101"}, {"--max-quiet", "-1m"}, {"--min-keep-daily", "-1"}} {
		if code, _, _ := run(t, &fake{}, append([]string{"backup", "remote-settings", "allow"}, bad...)...); code != 2 {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestBackupRemoteSettingsDenyAndStatus(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "backup", "remote-settings", "deny")
	if code != 0 || f.calls[0] != "SetRemoteSettings:false" || f.lastRemoteSettings.Limits != nil ||
		!strings.Contains(out, "Members may change backup settings: no") {
		t.Fatalf("%d %v %s", code, f.calls, out)
	}
	f = &fake{remoteSettings: model.RemoteSettingsView{Allowed: true, Limits: model.DefaultRemoteSettingsLimits()}}
	code, out, _ = run(t, f, "backup", "remote-settings", "status", "--json")
	var v model.RemoteSettingsView
	if code != 0 || json.Unmarshal([]byte(out), &v) != nil || !v.Allowed || v.Limits.MaxQuietS != 3600 {
		t.Fatalf("%d %s", code, out)
	}
}

func hubView() model.HubBackupView {
	t1 := time.Date(2026, 10, 9, 14, 2, 0, 0, time.Local)
	return model.HubBackupView{RemoteSettings: model.RemoteSettingsView{Allowed: false, Limits: model.DefaultRemoteSettingsLimits()},
		Pools: []model.HubBackupPool{
			{PoolID: "abcd2345abcd2345", Pool: "projects", Enabled: true,
				Status:   &model.BackupStatusView{Pool: "projects", State: "OK", LastSuccess: &t1, OnChange: true, Archives: 38},
				Settings: model.BackupSettingsView{Pool: "projects", Effective: model.BackupSettings{QuietS: 60, MaxIntervalS: 21600, KeepWithinS: 172800, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 12, ShrinkGuardPct: 50}}},
			{PoolID: "zzzz2345zzzz2345", Pool: "notes", Settings: model.BackupSettingsView{Pool: "notes"}},
		}}
}

func TestBackupStatusViaHub(t *testing.T) {
	f := &fake{hubBackup: hubView()}
	code, out, _ := run(t, f, "backup", "status", "--via-hub")
	if code != 0 || f.calls[0] != "HubBackupInfo" {
		t.Fatalf("%d %v", code, f.calls)
	}
	for _, want := range []string{"projects", "OK", "keep within 48h0m0s", "notes: not backed up on the hub", "only on the hub"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	// one pool, by name or ID prefix; JSON is the hub's view of it
	code, out, _ = run(t, &fake{hubBackup: hubView()}, "backup", "status", "--via-hub", "zzzz", "--json")
	var v model.HubBackupView
	if code != 0 || json.Unmarshal([]byte(out), &v) != nil || len(v.Pools) != 1 || v.Pools[0].Pool != "notes" {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, _ := run(t, &fake{hubBackup: hubView()}, "backup", "status", "--via-hub", "nope"); code != 2 {
		t.Fatal("unknown pool must be an error")
	}
}

// As in store.Resolve: a pool named like the ID of another one must not take
// its place, nor be shown beside it.
func TestBackupViaHubExactIDFirst(t *testing.T) {
	view := func() model.HubBackupView {
		v := hubView()
		v.Pools = append(v.Pools, model.HubBackupPool{PoolID: "qqqq2345qqqq2345", Pool: "abcd2345abcd2345", Settings: model.BackupSettingsView{Pool: "impostor"}},
			model.HubBackupPool{PoolID: "note2345note2345", Pool: "other", Settings: model.BackupSettingsView{Pool: "other"}})
		return v
	}
	for ref, want := range map[string]string{"abcd2345abcd2345": "abcd2345abcd2345", "notes": "zzzz2345zzzz2345", "note": "note2345note2345", "abcd": "abcd2345abcd2345"} {
		code, out, _ := run(t, &fake{hubBackup: view()}, "backup", "status", "--via-hub", ref, "--json")
		var v model.HubBackupView
		if code != 0 || json.Unmarshal([]byte(out), &v) != nil || len(v.Pools) != 1 || v.Pools[0].PoolID != want {
			t.Errorf("%s: %d %+v", ref, code, v.Pools)
		}
	}
	_, out, _ := run(t, &fake{hubBackup: view()}, "backup", "set", "abcd2345abcd2345", "--via-hub", "--keep-daily", "14")
	if !strings.Contains(out, "Pool projects:") || strings.Contains(out, "impostor") {
		t.Errorf("set: %s", out)
	}
}

func TestBackupSetViaHub(t *testing.T) {
	f := &fake{hubBackup: hubView()}
	code, out, _ := run(t, f, "backup", "set", "projects", "--via-hub", "--keep-daily", "14", "--quiet", "5m")
	if code != 0 || f.calls[0] != "HubBackupSet:projects" || *f.lastHubSet.Patch.KeepDaily != 14 || *f.lastHubSet.Patch.QuietS != 300 {
		t.Fatalf("%d %v %+v", code, f.calls, f.lastHubSet)
	}
	if !strings.Contains(out, "Pool projects:") {
		t.Fatal(out)
	}
	for _, bad := range [][]string{
		{"backup", "set", "--via-hub", "--keep-daily", "3"},   // no pool
		{"backup", "set", "projects", "--via-hub", "--reset"}, // reset is hub-only
		{"backup", "set", "projects", "--via-hub"},            // nothing to set
	} {
		if code, _, _ := run(t, &fake{}, bad...); code != 2 {
			t.Errorf("%v accepted", bad)
		}
	}
	f = &fake{err: model.ErrorWithCode(model.KindUsage, model.CodeRemoteSettingsDenied, "hub: the backup settings can only be changed on the hub")}
	if code, _, errs := run(t, f, "backup", "set", "projects", "--via-hub", "--keep-daily", "14"); code != 2 || !strings.Contains(errs, "only be changed on the hub") {
		t.Fatalf("%d %s", code, errs)
	}
}
