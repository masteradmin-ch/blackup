package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
)

type fake struct {
	git            model.GitSettingsView
	update         model.UpdateView
	calls          []string
	err            error
	resolveFailAt  int // the n-th ResolveConflicts call (1-based) fails
	ignores        []string
	pools          []model.PoolSummary // replaces the default pool list if set
	nilLists       bool                // Status/ListPools/ShowPool return nil slices
	leaveNote      string
	apiLevel       int      // Status' API level if set (default model.APILevel)
	keepS          int      // SetPoolSettings reports this as the previous value
	runState       string   // BackupRun's state (default PENDING)
	versionNotes   []string // Versions' notes
	eventDeviceRaw string   // PoolEvents' first entry's DeviceName, if set
	// notify
	noAlarms        bool                   // NotifyStatus has no unresolved alarm
	noChannels      bool                   // NotifyStatus lists no channel
	notifyStatusErr error                  // NotifyStatus fails (e.g. an older daemon)
	configError     string                 // NotifyStatus' ConfigError
	lastSet         model.NotifySetRequest // the last NotifySet request
	testResults     []model.ChannelTestResult
	hubAlarm        bool   // NotifyStatus/NotifyHistory list an alarm of the hub
	hubError        string // NotifyStatus' HubError
	note            string // NotifyHistory adds this note
	// pause
	pause       model.PauseView  // Status' and Pause's answer
	pauseUntil  *time.Time       // the last Pause request
	pauseAnswer *model.PauseView // of Pause and Resume; nil: done
	// remote settings
	remoteSettings     model.RemoteSettingsView // RemoteSettingsStatus' answer
	lastRemoteSettings model.RemoteSettingsRequest
	hubBackup          model.HubBackupView
	lastHubSet         model.HubBackupSetRequest
	// remote
	remote      model.RemoteView
	serveOut    string // RemoteServe writes this
	lastRequest model.RemoteRequest
	// conflicts
	conflicts    model.ConflictsView
	diff         model.ConflictDiffView
	resolveReqs  []model.ResolveRequest
	resolveReply map[string]model.ResolveItemResult // by copy path; default "resolved"
}

func (f *fake) rec(s string) error { f.calls = append(f.calls, s); return f.err }

func (f *fake) Status(context.Context) (model.StatusView, error) {
	pools := f.pools
	if pools == nil && !f.nilLists {
		pools = []model.PoolSummary{{Name: "projects", Status: "member", State: "idle", Members: 3, Online: 2, Completion: 99.7,
			MembersSynced: 1, OtherMembers: 2, Path: "/home/u/p"}}
	}
	level := model.APILevel
	if f.apiLevel != 0 {
		level = f.apiLevel
	}
	return model.StatusView{PauseView: f.pause, APILevel: level, Version: "blackup t", DeviceID: "AAAAAAA-B", DeviceName: "desktop",
		Syncthing: model.SyncthingView{Running: true, PID: 42, Version: "v2.1.3"},
		Pools:     pools}, f.rec("Status")
}
func (f *fake) Pause(_ context.Context, until *time.Time) (model.PauseView, error) {
	f.pauseUntil = until
	if f.pauseAnswer != nil {
		return *f.pauseAnswer, f.rec("Pause")
	}
	return model.PauseView{Paused: true, Until: until}, f.rec("Pause")
}
func (f *fake) Resume(context.Context) (model.PauseView, error) {
	if f.pauseAnswer != nil {
		return *f.pauseAnswer, f.rec("Resume")
	}
	return model.PauseView{}, f.rec("Resume")
}
func (f *fake) UpdateInfo(context.Context) (model.UpdateView, error) {
	return f.update, f.rec("UpdateInfo")
}
func (f *fake) UpdateCheck(context.Context) (model.UpdateView, error) {
	return f.update, f.rec("UpdateCheck")
}
func (f *fake) UpdateSettings(_ context.Context, r model.UpdateSettingsRequest) (model.UpdateView, error) {
	f.update.Enabled = r.Enabled
	return f.update, f.rec(fmt.Sprintf("UpdateSettings:%v", r.Enabled))
}
func (f *fake) ListPools(ctx context.Context) ([]model.PoolSummary, error) {
	s, _ := f.Status(ctx)
	return s.Pools, f.rec("ListPools")
}
func (f *fake) CreatePool(_ context.Context, name, path string, software bool) (model.CreateResult, error) {
	call := "CreatePool:" + name + ":" + path
	if software {
		call += ":software"
	}
	return model.CreateResult{Pool: model.PoolSummary{Name: name, Path: path}, Code: "BLK1-CODE"}, f.rec(call)
}
func (f *fake) JoinPool(_ context.Context, code, path, name string) (model.PoolSummary, error) {
	return model.PoolSummary{Name: "projects", Path: path}, f.rec("JoinPool:" + code + ":" + path + ":" + name)
}
func (f *fake) ShowPool(_ context.Context, ref string) (model.PoolDetail, error) {
	if f.nilLists {
		return model.PoolDetail{PoolSummary: model.PoolSummary{Name: ref, Status: "joining"}}, f.rec("ShowPool:" + ref)
	}
	return model.PoolDetail{
		PoolSummary: model.PoolSummary{ID: "abcd", Name: ref, Path: "/p", Status: "member", State: "idle", Completion: 100, Open: true, Members: 2, Online: 1, MemberList: []model.MemberView{
			{Device: "AAAAAAA-XYZ", Name: "desktop", Self: true},
			{Device: "BBBBBBB-XYZ", Name: "lap", Online: true, Completion: ptr(100.0), LastSynced: ptr(time.Date(2026, 9, 28, 13, 1, 0, 0, time.Local))},
			{Device: "CCCCCCC-XYZ", Name: "hub", LastSeen: ptr(time.Date(2026, 9, 28, 14, 2, 0, 0, time.Local)),
				Completion: ptr(97.5), NeedFiles: 3, NeedBytes: 12000, Addresses: []string{"tcp://hub:1"}},
			{Device: "DDDDDDD-XYZ", Name: "old"},
		}, Ignores: []string{"a"}},
		Conflicts: 1,
	}, f.rec("ShowPool:" + ref)
}
func ptr[T any](v T) *T { return &v }

func (f *fake) Invite(_ context.Context, ref string) (string, error) {
	return "BLK1-INV", f.rec("Invite:" + ref)
}
func (f *fake) OpenPool(_ context.Context, ref string) error  { return f.rec("OpenPool:" + ref) }
func (f *fake) ClosePool(_ context.Context, ref string) error { return f.rec("ClosePool:" + ref) }
func (f *fake) LeavePool(_ context.Context, ref string) (model.LeaveResult, error) {
	return model.LeaveResult{Note: f.leaveNote}, f.rec("LeavePool:" + ref)
}
func (f *fake) RemoveMember(_ context.Context, ref, d string) error {
	return f.rec("RemoveMember:" + ref + ":" + d)
}
func (f *fake) SetPoolSettings(_ context.Context, ref string, p model.PoolSettingsPatch) (model.PoolSettings, error) {
	prev := f.keepS
	return model.PoolSettings{KeepVersionsS: *p.KeepVersionsS, PreviousKeepVersionsS: &prev}, f.rec("SetPoolSettings:" + ref + ":" + strconv.Itoa(*p.KeepVersionsS))
}
func (f *fake) Ignores(context.Context, string) ([]string, error) { return f.ignores, f.rec("Ignores") }
func (f *fake) SetIgnores(_ context.Context, _ string, p []string) ([]string, error) {
	f.ignores = p
	return p, f.rec("SetIgnores:" + strings.Join(p, ","))
}
func (f *fake) AddIgnores(_ context.Context, _ string, p []string) ([]string, error) {
	return p, f.rec("AddIgnores:" + strings.Join(p, ","))
}
func (f *fake) RemoveIgnores(_ context.Context, _ string, p []string) ([]string, error) {
	return nil, f.rec("RemoveIgnores:" + strings.Join(p, ","))
}
func (f *fake) Conflicts(context.Context, string) (model.ConflictsView, error) {
	return f.conflicts, f.rec("Conflicts")
}
func (f *fake) ConflictDiff(_ context.Context, _, path string) (model.ConflictDiffView, error) {
	return f.diff, f.rec("ConflictDiff:" + path)
}
func (f *fake) ResolveConflicts(_ context.Context, _ string, req model.ResolveRequest) (model.ResolveResult, error) {
	f.resolveReqs = append(f.resolveReqs, req)
	if f.resolveFailAt == len(f.resolveReqs) {
		return model.ResolveResult{}, model.Errorf(model.KindInternal, "daemon went away")
	}
	var res model.ResolveResult
	for _, it := range req.Items {
		r, ok := f.resolveReply[it.Path]
		if !ok {
			r = model.ResolveItemResult{Path: it.Path, Result: "resolved"}
		}
		res.Items = append(res.Items, r)
	}
	return res, f.rec("ResolveConflicts:" + req.Keep)
}
func (f *fake) SetDeviceName(_ context.Context, n string) error { return f.rec("SetDeviceName:" + n) }
func (f *fake) GitSettings(context.Context) (model.GitSettingsView, error) {
	return f.git, f.rec("GitSettings")
}

func (f *fake) ApplyGitSettings(context.Context) (model.GitSettingsView, error) {
	return f.git, f.rec("ApplyGitSettings")
}

func (f *fake) DeviceAddresses(context.Context) (model.AddressesView, error) {
	return model.AddressesView{Addresses: []string{"tcp://h:1"}, Pools: []model.AddressPool{{Pool: "p", Announced: true}}}, f.rec("DeviceAddresses")
}
func (f *fake) Pending(_ context.Context, ref, device string, limit int) (model.PendingView, error) {
	err := f.rec(fmt.Sprintf("Pending:%s:%s:%d", ref, device, limit))
	if f.nilLists {
		return model.PendingView{Pool: ref, Device: device, DeviceName: device}, err
	}
	return model.PendingView{Pool: ref, Device: device, DeviceName: device, TotalItems: 2, TotalBytes: 3400000, Files: []model.PendingFile{
		{Path: "a.txt", Size: 3400000, Action: "change", Group: "queued"},
		{Path: "old", Action: "delete", Group: "rest"},
	}, Truncated: true}, err
}
func (f *fake) History(_ context.Context, ref string, q model.HistoryQuery) ([]model.HistoryEntry, error) {
	err := f.rec("History:" + ref + ":" + q.Device + ":" + q.Path + ":" + strconv.Itoa(q.Limit) + ":" + q.Since.UTC().Format(time.RFC3339))
	if f.nilLists {
		return nil, err
	}
	at := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	return []model.HistoryEntry{
		{At: at, Action: "modified", Kind: "file", Path: "src/a.txt", Device: "CCCCCCC-X", DeviceName: "hub", Origin: "remote"},
		{At: at.Add(-time.Hour), Action: "gap", Note: "Syncthing restarted"},
	}, err
}
func (f *fake) Stats(context.Context) (model.StatsView, error) {
	err := f.rec("Stats")
	if f.nilLists {
		return model.StatsView{Note: "per connection"}, err
	}
	return model.StatsView{Devices: []model.DeviceTraffic{
		{Device: "CCCCCCC-XYZ", Name: "hub", Today: model.Traffic{In: 1_200_000}, Week: model.Traffic{In: 1_200_000, Out: 5}, Total: model.Traffic{In: 9_000_000, Out: 5}},
		{Device: "EEEEEEE-XYZ", Total: model.Traffic{Out: 1}},
	}, Note: "Syncthing counts bytes per connection to a device, not per pool."}, err
}
func (f *fake) PoolStats(_ context.Context, ref string) (model.PoolStatsView, error) {
	err := f.rec("PoolStats:" + ref)
	if f.nilLists {
		return model.PoolStatsView{Pool: ref}, err
	}
	v := model.PoolStatsView{Pool: ref, Members: []model.MemberView{
		{Device: "AAAAAAA-XYZ", Name: "desktop", Self: true},
		{Device: "CCCCCCC-XYZ", Name: "hub", Online: true, Completion: ptr(100.0), LastSynced: ptr(time.Date(2026, 9, 28, 14, 3, 0, 0, time.Local))},
	}}
	for i := range 7 {
		v.Days = append(v.Days, model.DayCount{Day: fmt.Sprintf("2026-09-%02d", 22+i), Local: i, Remote: 2 * i})
	}
	return v, err
}
func (f *fake) SetDeviceAddresses(_ context.Context, a []string) (model.AddressesView, error) {
	return model.AddressesView{Addresses: a, Pools: []model.AddressPool{}}, f.rec("SetDeviceAddresses:" + strings.Join(a, ","))
}
func (f *fake) PoolEvents(_ context.Context, ref string, limit int) ([]model.PoolEvent, error) {
	err := f.rec(fmt.Sprintf("PoolEvents:%s:%d", ref, limit))
	if f.nilLists {
		return nil, err
	}
	at := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	first := model.PoolEvent{At: at, Lamport: 2, Device: "EEEEEEE-XYZ", Type: "closed", Text: "closed", Applied: false, Reason: "author was not a member at that time"}
	if f.eventDeviceRaw != "" {
		first.DeviceName = f.eventDeviceRaw
		first.Text = "joined " + f.eventDeviceRaw
	}
	return []model.PoolEvent{
		first,
		{At: at.Add(-time.Hour), Lamport: 1, Device: "AAAAAAA-XYZ", DeviceName: "desktop", Type: "created", Text: "created", Applied: true},
	}, err
}

func (f *fake) BackupInit(_ context.Context, r model.BackupInitRequest) (model.BackupInitResult, error) {
	return model.BackupInitResult{Target: r.Target, Passphrase: "PASS-43", PassphraseFile: "/s/backup/passphrase"},
		f.rec("BackupInit:" + r.Target + ":" + r.SSHKey)
}
func (f *fake) BackupEnable(_ context.Context, ref string) (model.BackupEnableResult, error) {
	if ref == "existing" {
		return model.BackupEnableResult{Pool: ref, PoolID: "abcd", Repo: "/t/abcd", Existed: true}, f.rec("BackupEnable:" + ref)
	}
	return model.BackupEnableResult{Pool: ref, PoolID: "abcd", Repo: "/t/abcd", PaperKey: "BORG PAPER KEY v1\nid: 1 / abcd / 0123 - 4f"},
		f.rec("BackupEnable:" + ref)
}
func (f *fake) BackupDisable(_ context.Context, ref string) error {
	return f.rec("BackupDisable:" + ref)
}
func (f *fake) BackupSet(_ context.Context, r model.BackupSetRequest) (model.BackupSettingsView, error) {
	q := -1
	if r.Patch.QuietS != nil {
		q = *r.Patch.QuietS
	}
	return model.BackupSettingsView{Pool: r.Pool, Effective: model.BackupSettings{QuietS: 60, MaxIntervalS: 21600, KeepWithinS: 172800,
		KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 12, ShrinkGuardPct: 50}}, f.rec(fmt.Sprintf("BackupSet:%s:%d:%v", r.Pool, q, r.Reset))
}
func (f *fake) BackupStatus(_ context.Context, ref string) ([]model.BackupStatusView, error) {
	err := f.rec("BackupStatus:" + ref)
	if f.nilLists {
		return nil, err
	}
	t1 := time.Date(2026, 10, 9, 14, 2, 0, 0, time.Local)
	t2 := time.Now().Add(12 * time.Minute)
	t3 := time.Date(2026, 10, 7, 3, 10, 0, 0, time.Local)
	return []model.BackupStatusView{
		{Pool: "projects", State: "OK", LastSuccess: &t1, OnChange: true, Archives: 38, DedupBytes: 1_200_000_000},
		{Pool: "notes", State: "FAILING", Next: &t2, FailingSince: &t3, LastError: "ssh: connect to host … timed out", Archives: 12, DedupBytes: 80_000_000},
	}, err
}
func (f *fake) BackupRun(_ context.Context, r model.BackupRunRequest) (model.BackupStatusView, error) {
	st := model.BackupPending
	if f.runState != "" {
		st = f.runState
	}
	return model.BackupStatusView{Pool: r.Pool, State: st}, f.rec(fmt.Sprintf("BackupRun:%s:%v:%v", r.Pool, r.AcceptShrink, r.NoWait))
}
func (f *fake) BackupLog(_ context.Context, ref string, q model.BackupLogQuery) ([]model.BackupRunView, error) {
	err := f.rec(fmt.Sprintf("BackupLog:%s:%s:%v:%d", ref, q.Since.UTC().Format(time.RFC3339), q.FailedOnly, q.Limit))
	if f.nilLists {
		return nil, err
	}
	return []model.BackupRunView{{Start: time.Date(2026, 10, 9, 3, 0, 0, 0, time.UTC), Result: "failed", Message: "boom"}}, err
}
func (f *fake) BackupEnv(_ context.Context, ref string) (model.BackupEnvView, error) {
	err := f.rec("BackupEnv:" + ref)
	if f.nilLists {
		return model.BackupEnvView{Pool: ref}, err
	}
	return model.BackupEnvView{Pool: ref, Lines: []string{"export BORG_REPO='/t/abcd'", "export BORG_PASSCOMMAND='cat /s/backup/passphrase'"}}, err
}
func (f *fake) BackupReindex(_ context.Context, ref string) (model.BackupStatusView, error) {
	return model.BackupStatusView{Pool: ref, Archives: 38}, f.rec("BackupReindex:" + ref)
}
func (f *fake) RemoteSettingsStatus(context.Context) (model.RemoteSettingsView, error) {
	return f.remoteSettings, f.rec("RemoteSettingsStatus")
}
func (f *fake) SetRemoteSettings(_ context.Context, r model.RemoteSettingsRequest) (model.RemoteSettingsView, error) {
	f.lastRemoteSettings = r
	v := model.RemoteSettingsView{Allowed: r.Allow, Limits: model.DefaultRemoteSettingsLimits()}
	if r.Limits != nil {
		v.Limits = *r.Limits
	}
	return v, f.rec(fmt.Sprintf("SetRemoteSettings:%v", r.Allow))
}

func (f *fake) notifyStatus() model.NotifyStatusView {
	if f.nilLists {
		return model.NotifyStatusView{}
	}
	raised := time.Date(2026, 10, 9, 3, 10, 0, 0, time.Local)
	checked := time.Date(2026, 10, 9, 12, 5, 0, 0, time.Local)
	v := model.NotifyStatusView{AlarmAfterS: 21600, DiskMinFreePct: 10, Alarms: []model.AlarmView{}, Stale: []model.StaleView{{Device: "LAPXXXX-1", Name: "lap", AfterS: 14 * 86400}},
		ConfigError: f.configError}
	if !f.noChannels {
		v.Channels = []model.ChannelView{
			{Name: "ntfy", Enabled: true, Events: []string{"alarm", "recovery", "hint"}, Target: "https://ntfy.sh (topic in /s/notify/ntfy-topic)", LastOK: &checked},
			{Name: "mail", Events: []string{"alarm"}, Target: "not set up"},
			{Name: "kuma", Enabled: true, Events: []string{"state"}, Target: "push URL in /s/kuma", LastError: "502 Bad Gateway"},
		}
	}
	if !f.noAlarms {
		v.Alarms = append(v.Alarms, model.AlarmView{ID: "a1b2c3d4", Key: "backup:p:failing", Severity: model.SeverityAlarm,
			Title: "Backup of projects is failing", Text: "ssh: connect to host timed out", Raised: raised, LastCheck: &checked})
	}
	if f.hubAlarm {
		v.Alarms = append(v.Alarms, model.AlarmView{ID: "beef0001", Key: "disk:/", Severity: model.SeverityAlarm,
			Title: "Disk of the hub is full", Raised: raised, OnHub: true})
	}
	v.HubError = f.hubError
	return v
}
func (f *fake) NotifyStatus(context.Context) (model.NotifyStatusView, error) {
	if f.notifyStatusErr != nil {
		return model.NotifyStatusView{}, f.notifyStatusErr
	}
	return f.notifyStatus(), nil
}
func (f *fake) NotifyHistory(ctx context.Context, since time.Time) ([]model.AlarmView, error) {
	err := f.rec("NotifyHistory:" + since.UTC().Format(time.RFC3339))
	if f.note != "" {
		model.AddNote(ctx, f.note)
	}
	if f.nilLists {
		return nil, err
	}
	res := time.Date(2026, 10, 9, 4, 0, 0, 0, time.Local)
	as := []model.AlarmView{{ID: "a1b2c3d4", Title: "Backup of projects is failing", Raised: time.Date(2026, 10, 9, 3, 10, 0, 0, time.Local), Resolved: &res}}
	if f.hubAlarm {
		as = append(as, model.AlarmView{ID: "beef0001", Title: "Disk of the hub is full", Raised: time.Date(2026, 10, 8, 3, 10, 0, 0, time.Local), OnHub: true})
	}
	return as, err
}
func (f *fake) NotifyAck(_ context.Context, r model.NotifyAckRequest) (model.NotifyAckResult, error) {
	n := 1
	if r.All {
		n = 2
	}
	return model.NotifyAckResult{Acked: n, OnHub: f.hubAlarm}, f.rec("NotifyAck:" + r.ID + ":" + strconv.FormatBool(r.All))
}
func (f *fake) NotifySet(_ context.Context, r model.NotifySetRequest) (model.NotifySetResult, error) {
	f.lastSet = r
	res := model.NotifySetResult{Status: f.notifyStatus()}
	if r.GenerateTopic {
		res.Topic = "blackup-xyz"
	}
	return res, f.rec("NotifySet:" + r.Channel)
}
func (f *fake) NotifyTest(_ context.Context, ch string) ([]model.ChannelTestResult, error) {
	err := f.rec("NotifyTest:" + ch)
	if f.nilLists {
		return nil, err
	}
	if f.testResults != nil {
		return f.testResults, err
	}
	return []model.ChannelTestResult{{Channel: "ntfy", OK: true}, {Channel: "mail", Error: "dial tcp: timeout"}}, err
}

func run(t *testing.T, f *fake, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Connect: func() (api.Full, error) { return f, nil },
		RunDaemon: func(context.Context) error { f.rec("daemon"); return nil },
		Editor: func(path string) error {
			return os.WriteFile(path, []byte("# comment\n(?d)node_modules\n\n  new  \n"), 0o600)
		}}
	code := a.Run(args)
	return code, out.String(), errb.String()
}

// runIn is run with a.Stdin set, for commands that read from standard input
// (e.g. "pool join -").
func runIn(t *testing.T, f *fake, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Stdin: strings.NewReader(stdin), Connect: func() (api.Full, error) { return f, nil },
		RunDaemon: func(context.Context) error { f.rec("daemon"); return nil },
		Editor: func(path string) error {
			return os.WriteFile(path, []byte("# comment\n(?d)node_modules\n\n  new  \n"), 0o600)
		}}
	code := a.Run(args)
	return code, out.String(), errb.String()
}

func TestCreatePrintsCode(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "pool", "create", "projects", "--path", "~/p")
	if code != 0 || !strings.Contains(out, "BLK1-CODE") || !strings.Contains(out, "blackup pool close projects") {
		t.Fatalf("code=%d out=%q", code, out)
	}
	if f.calls[0] != "CreatePool:projects:~/p" {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestJoinPassesNameFlag(t *testing.T) {
	f := &fake{}
	code, _, _ := run(t, f, "pool", "join", "BLK1-X", "--path", "/d", "--name", "p2")
	if code != 0 || f.calls[0] != "JoinPool:BLK1-X:/d:p2" {
		t.Fatalf("code=%d calls=%v", code, f.calls)
	}
}

func TestJoinWithoutPath(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "pool", "join", "BLK1-X")
	if code != 0 || f.calls[0] != "JoinPool:BLK1-X::" || !strings.Contains(out, "Joining pool") {
		t.Fatalf("code=%d calls=%v out=%q", code, f.calls, out)
	}
}

func TestJoinCodeFromStdin(t *testing.T) {
	f := &fake{}
	code, _, _ := runIn(t, f, "BLK1-FROMSTDIN\n", "pool", "join", "-")
	if code != 0 || f.calls[0] != "JoinPool:BLK1-FROMSTDIN::" {
		t.Fatalf("%d %v", code, f.calls)
	}
	if code, _, _ := runIn(t, &fake{}, "", "pool", "join", "-"); code != 2 {
		t.Fatalf("empty stdin: exit %d", code)
	}
}

func TestStatusAndList(t *testing.T) {
	code, out, _ := run(t, &fake{}, "status")
	for _, want := range []string{"desktop", "v2.1.3", "projects", "99%", "/home/u/p"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output lacks %q:\n%s", want, out)
		}
	}
	if code != 0 {
		t.Fatal(code)
	}
	_, out, _ = run(t, &fake{}, "pool", "list", "--json")
	var pools []model.PoolSummary
	if err := json.Unmarshal([]byte(out), &pools); err != nil || pools[0].Name != "projects" {
		t.Fatalf("json: %v %s", err, out)
	}
}

// Nil lists from the service print as [] with --json, never null (E2E finding B2).
func TestJSONEmptyListsAreArrays(t *testing.T) {
	for _, args := range [][]string{{"pool", "list", "--json"}, {"status", "--json"}, {"pool", "show", "p", "--json"}, {"pool", "pending", "p", "--json"}, {"pool", "history", "p", "--json"}, {"stats", "--json"}, {"pool", "stats", "p", "--json"}} {
		code, out, _ := run(t, &fake{nilLists: true}, args...)
		if code != 0 || strings.Contains(out, "null") {
			t.Errorf("%v: exit %d, output has null:\n%s", args, code, out)
		}
	}
}

func TestShow(t *testing.T) {
	_, out, _ := run(t, &fake{}, "pool", "show", "projects")
	for _, want := range []string{"projects", "open", "lap", "this device", "Conflicts: 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("show output lacks %q:\n%s", want, out)
		}
	}
}

func TestShowPrintsMemberSync(t *testing.T) {
	_, out, _ := run(t, &fake{}, "pool", "show", "p")
	for _, want := range []string{"LAST SEEN", "LAST SYNCED", "2026-09-28 13:01", "SYNC", "(this device)", "now", "up to date",
		"2026-09-28 14:02", "missing 3 files (12.0 kB)", "hub address: tcp://hub:1",
		"hub is missing 3 files – see: blackup pool pending p --device CCCCCCC"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	lines := strings.Split(out, "\n")
	for _, l := range lines {
		if strings.HasPrefix(l, "DDDDDDD") && (!strings.Contains(l, "never") || !strings.HasSuffix(strings.TrimSpace(l), "?")) {
			t.Errorf("never-seen member with unknown sync: %q", l)
		}
		if strings.Contains(l, "desktop address") || strings.Contains(l, "old address") || strings.Contains(l, "lap address") {
			t.Errorf("address line for member without addresses: %q", l)
		}
	}
}

func TestShowJSONMemberAddressesNeverNull(t *testing.T) {
	_, out, _ := run(t, &fake{}, "pool", "show", "p", "--json")
	var d model.PoolDetail
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, `"addresses": null`) || !strings.Contains(out, `"members_synced"`) || !strings.Contains(out, `"last_seen": null`) {
		t.Fatalf("json:\n%s", out)
	}
}

func TestListShowsUpToDate(t *testing.T) {
	for _, args := range [][]string{{"pool", "list"}, {"status"}} {
		_, out, _ := run(t, &fake{}, args...)
		if !strings.Contains(out, "UP-TO-DATE") || !strings.Contains(out, "1/2") {
			t.Fatalf("%v output:\n%s", args, out)
		}
	}
}

func TestUpToDate(t *testing.T) {
	for _, tc := range []struct {
		p    model.PoolSummary
		want string
	}{
		{model.PoolSummary{Status: "member", MembersSynced: 1, OtherMembers: 2}, "1/2"},
		{model.PoolSummary{Status: "member", MembersSynced: 0, OtherMembers: 0}, "-"},
		{model.PoolSummary{Status: "joining", MembersSynced: 0, OtherMembers: 2}, "-"},
	} {
		if got := upToDate(tc.p); got != tc.want {
			t.Errorf("upToDate(%+v) = %q, want %q", tc.p, got, tc.want)
		}
	}
}

func TestHumanBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 999: "999 B", 1000: "1.0 kB", 12000: "12.0 kB", 3_400_000: "3.4 MB", 5_000_000_000: "5.0 GB"} {
		if got := humanBytes(n); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestSimpleActions(t *testing.T) {
	f := &fake{}
	for _, args := range [][]string{
		{"pool", "open", "p"}, {"pool", "close", "p"}, {"pool", "leave", "p"}, {"pool", "remove", "p", "lap"},
		{"pool", "invite", "p"}, {"pool", "conflicts", "p"}, {"device", "name", "Neu"},
	} {
		if code, _, errOut := run(t, f, args...); code != 0 {
			t.Errorf("%v: code %d %s", args, code, errOut)
		}
	}
	for _, want := range []string{"OpenPool:p", "ClosePool:p", "LeavePool:p", "RemoveMember:p:lap", "Invite:p", "Conflicts", "SetDeviceName:Neu"} {
		if !slices.Contains(f.calls, want) {
			t.Errorf("missing %s in %v", want, f.calls)
		}
	}
}

func TestIgnores(t *testing.T) {
	f := &fake{ignores: []string{"(?d)node_modules"}}
	if _, out, _ := run(t, f, "pool", "ignores", "p"); out != "(?d)node_modules\n" {
		t.Fatalf("list = %q", out)
	}
	run(t, f, "pool", "ignores", "p", "add", "coverage", "tmp")
	run(t, f, "pool", "ignores", "p", "remove", "tmp")
	run(t, f, "pool", "ignores", "p", "edit")
	for _, want := range []string{"AddIgnores:coverage,tmp", "RemoveIgnores:tmp", "SetIgnores:# comment,(?d)node_modules,new"} {
		if !slices.Contains(f.calls, want) {
			t.Errorf("missing %s in %v", want, f.calls)
		}
	}
	if code, _, _ := run(t, f, "pool", "ignores", "p", "frobnicate"); code != 2 {
		t.Fatalf("unknown ignores action: code %d", code)
	}
	if code, _, _ := run(t, f, "pool", "ignores", "p", "add"); code != 2 {
		t.Fatalf("add without pattern: code %d", code)
	}
}

// A name may begin with "#". Only blackup's own two lines at the top are left
// out of what comes back from the editor.
func TestIgnoresEditKeepsHashNames(t *testing.T) {
	f := &fake{ignores: []string{"#recycle", "tmp"}}
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Connect: func() (api.Full, error) { return f, nil },
		Editor: func(path string) error {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(b), "starting with # are skipped") {
				t.Errorf("the text is not true: %s", b)
			}
			return os.WriteFile(path, append(b, "#snapshot\n"...), 0o600)
		}}
	if code := a.Run([]string{"pool", "ignores", "p", "edit"}); code != 0 || !slices.Contains(f.calls, "SetIgnores:#recycle,tmp,#snapshot") {
		t.Fatalf("code %d %s, calls %v", code, errb.String(), f.calls)
	}
}

// TestDeviceAddressesCommands covers `blackup device addresses` (show, set,
// clear, --json). The per-pool state label is "announced" / "pending" as
// specified in the Phase-2 spec §3.3 (orchestrator ruling F20), not "yes"/"no".
func TestDeviceAddressesCommands(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "device", "addresses")
	if code != 0 || !strings.Contains(out, "tcp://h:1") || !strings.Contains(out, "announced") {
		t.Fatalf("show: %d %q", code, out)
	}
	code, _, _ = run(t, f, "device", "addresses", "set", "tcp://a:1", "quic://a:1")
	if code != 0 || f.calls[len(f.calls)-1] != "SetDeviceAddresses:tcp://a:1,quic://a:1" {
		t.Fatalf("set: %d %v", code, f.calls)
	}
	code, _, _ = run(t, f, "device", "addresses", "clear")
	if code != 0 || f.calls[len(f.calls)-1] != "SetDeviceAddresses:" {
		t.Fatalf("clear: %d %v", code, f.calls)
	}
	for _, args := range [][]string{{"device", "addresses", "set"}, {"device", "addresses", "clear", "x"}, {"device", "addresses", "bogus"}} {
		if code, _, _ := run(t, &fake{}, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	_, out, _ = run(t, &fake{}, "device", "addresses", "--json")
	var v model.AddressesView
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.Pools == nil {
		t.Fatalf("json %q: %v", out, err)
	}
}

func TestExitCodes(t *testing.T) {
	cases := []struct {
		name string
		f    *fake
		args []string
		want int
	}{
		{"missing path", &fake{}, []string{"pool", "create", "x"}, 2},
		{"wrong arg count", &fake{}, []string{"pool", "open"}, 2},
		{"unknown command", &fake{}, []string{"frobnicate"}, 2},
		{"unknown flag", &fake{}, []string{"status", "--nope"}, 2},
		{"conflict", &fake{err: model.Errorf(model.KindConflict, "x")}, []string{"pool", "open", "p"}, 2},
		{"not found", &fake{err: model.Errorf(model.KindNotFound, "x")}, []string{"pool", "open", "p"}, 2},
		{"internal", &fake{err: errors.New("boom")}, []string{"pool", "open", "p"}, 1},
		{"unreachable", &fake{err: api.ErrUnreachable}, []string{"status"}, 3},
	}
	for _, c := range cases {
		code, _, errOut := run(t, c.f, c.args...)
		if code != c.want {
			t.Errorf("%s: code %d, want %d (%s)", c.name, code, c.want, errOut)
		}
		if c.want == 3 && !strings.Contains(errOut, "systemctl --user start blackup") {
			t.Errorf("unreachable without hint: %s", errOut)
		}
	}
}

func TestDaemonAndVersion(t *testing.T) {
	f := &fake{}
	if code, _, _ := run(t, f, "daemon"); code != 0 || f.calls[0] != "daemon" {
		t.Fatalf("daemon: %d %v", code, f.calls)
	}
	if _, out, _ := run(t, f, "version"); !strings.HasPrefix(out, "blackup ") {
		t.Fatalf("version = %q", out)
	}
}

// --- Controller rulings (R1-R4), added on top of the brief's test suite. ---

// R1: `blackup --version` (the cobra-provided flag, distinct from the
// `version` subcommand above) must keep working after the cobra switch.
func TestVersionFlag(t *testing.T) {
	code, out, _ := run(t, &fake{}, "--version")
	if code != 0 || !strings.HasPrefix(out, "blackup ") {
		t.Fatalf("--version: code=%d out=%q", code, out)
	}
}

// R2: the daemon command wraps daemon.Run's context in
// signal.NotifyContext(ctx, SIGTERM, os.Interrupt) so a normal stop (signal
// delivered) cancels the context instead of killing the process.
func TestDaemonSignalContextCancelsOnSIGTERM(t *testing.T) {
	ctx, stop := daemonSignalContext(context.Background())
	defer stop()
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(done)
	}()
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatalf("kill: %v", err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("context was not cancelled by SIGTERM")
	}
}

// R3: while the daemon is starting, api calls fail with a 503 whose message
// is model.DaemonStartingMessage (kind internal); the CLI should show a
// distinct, friendlier hint instead of the raw message. It compares against
// the shared constant rather than a copy of the text, so this test does the
// same instead of duplicating the literal a second time.
func TestStartingMessage(t *testing.T) {
	f := &fake{err: model.Errorf(model.KindInternal, "%s", model.DaemonStartingMessage)}
	code, _, errOut := run(t, f, "status")
	if code != 1 {
		t.Fatalf("code = %d, errOut = %q", code, errOut)
	}
	if !strings.Contains(errOut, "blackup daemon is still starting, try again in a moment") {
		t.Fatalf("errOut = %q", errOut)
	}
}

// R4: paths and remote device names are not validated server-side, so they
// are escaped when they contain control characters (pool names are
// validated server-side and are printed as-is).
type ctlFake struct{ fake }

func (f *ctlFake) ListPools(context.Context) ([]model.PoolSummary, error) {
	return []model.PoolSummary{{Name: "p", Status: "member", State: "idle", Path: "/tmp/\x1b[31mevil"}}, nil
}

func (f *ctlFake) ShowPool(_ context.Context, ref string) (model.PoolDetail, error) {
	return model.PoolDetail{
		PoolSummary: model.PoolSummary{Name: ref, Path: "/p", Status: "member", State: "idle", Error: "boom\x1bevil",
			MemberList: []model.MemberView{{Device: "AAAAAAA-XYZ", Name: "lap\x07top", Online: true}}},
	}, nil
}

func (f *ctlFake) Conflicts(context.Context, string) (model.ConflictsView, error) {
	return model.ConflictsView{Items: []model.ConflictItem{{Path: "dir/evil\x1bfile.txt", CurrentPath: "dir/evil\x1bfile.txt"}}}, nil
}

func runSvc(t *testing.T, svc api.Full, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Connect: func() (api.Full, error) { return svc, nil },
		RunDaemon: func(context.Context) error { return nil },
		Editor:    func(string) error { return nil }}
	code := a.Run(args)
	return code, out.String(), errb.String()
}

func TestControlCharsEscaped(t *testing.T) {
	f := &ctlFake{}
	_, out, _ := runSvc(t, f, "pool", "list")
	if !strings.Contains(out, `\x1b`) {
		t.Fatalf("path with control char not escaped: %q", out)
	}
	_, out, _ = runSvc(t, f, "pool", "show", "p")
	if !strings.Contains(out, `\a`) {
		t.Fatalf("remote device name with control char not escaped: %q", out)
	}
	if !strings.Contains(out, `\x1b`) {
		t.Fatalf("pool error with control char not escaped: %q", out)
	}
	_, out, _ = runSvc(t, f, "pool", "conflicts", "p")
	if !strings.Contains(out, `\x1b`) {
		t.Fatalf("conflict path with control char not escaped: %q", out)
	}
}

// Fix round 1, finding 1: ignore patterns are set by any pool member (only
// "\r\n" and "#include" are rejected server-side), so a control-char
// pattern from another device must be escaped in text output too.
func TestIgnoresEscapesControlChars(t *testing.T) {
	f := &fake{ignores: []string{"\x1b]0;x\x07y"}}
	_, out, _ := run(t, f, "pool", "ignores", "p")
	if !strings.Contains(out, `\x1b`) || !strings.Contains(out, `\a`) {
		t.Fatalf("ignore pattern with control chars not escaped: %q", out)
	}
}

// Fix round 1, finding 4: an empty ignore list prints a friendly message
// instead of nothing, mirroring "No conflicts."/"No pools yet.".
func TestIgnoresEmptyListFriendlyMessage(t *testing.T) {
	_, out, _ := run(t, &fake{}, "pool", "ignores", "p")
	if out != "No ignore patterns.\n" {
		t.Fatalf("empty ignores text = %q", out)
	}
}

// Fix round 1, finding 3: JSON output for empty ignores/conflicts lists must
// be [] (an empty array), not null - the fake's nil slices exercise the
// worst case.
func TestJSONEmptyListsAreArraysNotNull(t *testing.T) {
	f := &fake{}
	_, out, _ := run(t, f, "pool", "ignores", "p", "--json")
	if strings.Contains(out, "null") || !strings.Contains(out, `"patterns": []`) {
		t.Fatalf("ignores --json = %q", out)
	}
	_, out, _ = run(t, f, "pool", "conflicts", "p", "--json")
	if strings.Contains(out, "null") || !strings.Contains(out, `"files": []`) {
		t.Fatalf("conflicts --json = %q", out)
	}
}

// TestEscapeControlCoversC1AndFormatChars covers minor finding 13:
// escapeControl only checked C0 controls (<0x20) and DEL, missing C1
// controls (e.g. U+009B, CSI on some terminals) and Unicode format
// characters (category Cf, e.g. U+202E right-to-left override), both of
// which a remote pool member can put in its display name.
func TestEscapeControlCoversC1AndFormatChars(t *testing.T) {
	tests := []struct {
		name string
		s    string
	}{
		{"C1 control (CSI)", "evil" + string(rune(0x009B)) + "name"},
		{"RTL override (Cf)", "evil" + string(rune(0x202E)) + "name"},
		{"zero-width space (Cf)", "evil" + string(rune(0x200B)) + "name"},
	}
	for _, tc := range tests {
		if got := escapeControl(tc.s); got == tc.s {
			t.Errorf("%s: escapeControl(%q) = %q, want it quoted", tc.name, tc.s, got)
		}
	}
	// A plain name must still pass through unescaped.
	if got := escapeControl("normal-name"); got != "normal-name" {
		t.Errorf("plain name altered: %q", got)
	}
}

// Spec §12e/§12r: pool problems are visible in the plain-text status and
// pool list, one line per pool with an error.
func TestStatusAndListShowPoolErrors(t *testing.T) {
	f := &fake{pools: []model.PoolSummary{
		{Name: "projects", Status: "member", State: "idle", Path: "/p", Error: "pool paused: overlaps\x1b[2J"},
		{Name: "docs", Status: "member", State: "idle", Path: "/d"},
	}}
	for _, args := range [][]string{{"status"}, {"pool", "list"}} {
		_, out, _ := run(t, f, args...)
		if !strings.Contains(out, "projects: \"pool paused: overlaps\\x1b[2J\"\n") {
			t.Errorf("%v: error line missing or not escaped:\n%s", args, out)
		}
		if strings.Contains(out, "docs:") {
			t.Errorf("%v: error line for a pool without error:\n%s", args, out)
		}
	}
	_, out, _ := run(t, &fake{}, "status")
	if strings.Contains(out, "Problems") {
		t.Errorf("problems section without problems:\n%s", out)
	}
}

func TestLeavePrintsNote(t *testing.T) {
	f := &fake{leaveNote: "the other members were not told (limit)"}
	_, out, _ := run(t, f, "pool", "leave", "p")
	if !strings.Contains(out, `Left pool "p"`) || !strings.Contains(out, "Note: the other members were not told (limit)") {
		t.Fatalf("out = %q", out)
	}
	_, out, _ = run(t, f, "pool", "leave", "p", "--json")
	if !strings.Contains(out, `"note": "the other members were not told (limit)"`) {
		t.Fatalf("json = %q", out)
	}
	_, out, _ = run(t, &fake{}, "pool", "leave", "p")
	if strings.Contains(out, "Note") {
		t.Fatalf("note without reason: %q", out)
	}
}

func runWithEditor(t *testing.T, f *fake, content string, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Connect: func() (api.Full, error) { return f, nil },
		Editor: func(path string) error { return os.WriteFile(path, []byte(content), 0o600) }}
	return a.Run(args), errb.String()
}

// Review 3, finding 5: long patterns survive the editor; a line longer than
// the pool log accepts fails clearly instead of dropping the rest.
func TestIgnoresEditLongLines(t *testing.T) {
	long := strings.Repeat("x", 200<<10)
	f := &fake{}
	if code, errOut := runWithEditor(t, f, long+"\nafter\n", "pool", "ignores", "p", "edit"); code != 0 {
		t.Fatalf("code %d: %s", code, errOut)
	}
	if !slices.Contains(f.calls, "SetIgnores:"+long+",after") {
		t.Fatal("long pattern or the lines after it lost")
	}
	f = &fake{}
	code, errOut := runWithEditor(t, f, "a\n"+strings.Repeat("y", 2<<20)+"\nb\n", "pool", "ignores", "p", "edit")
	if code == 0 || !strings.Contains(errOut, "too long") {
		t.Fatalf("code %d, err %q; want a clear failure", code, errOut)
	}
	if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "SetIgnores") }) {
		t.Fatal("ignore list replaced after a read error")
	}
}

func TestPendingCommand(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "pool", "pending", "p", "--device", "hub")
	if code != 0 || f.calls[0] != "Pending:p:hub:100" {
		t.Fatalf("%d %v", code, f.calls)
	}
	for _, want := range []string{"2 items", "3.4 MB", "a.txt", "delete", "--all"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	run(t, f, "pool", "pending", "p", "--all")
	if f.calls[len(f.calls)-1] != "Pending:p::0" {
		t.Fatalf("--all: %v", f.calls)
	}
	if code, _, _ := run(t, &fake{}, "pool", "pending", "p", "--limit", "-1"); code != 2 {
		t.Fatalf("negative limit: exit %d", code)
	}
}

// P2-38b: control characters in file paths are escaped in the pending table.
func TestPrintPendingEscapesControlCharacters(t *testing.T) {
	var b bytes.Buffer
	printPending(&b, model.PendingView{Pool: "p", TotalItems: 1, Files: []model.PendingFile{
		{Path: "evil\x1b[31m\nname\r.txt", Size: 1, Action: "change"},
	}})
	if strings.ContainsAny(b.String(), "\x1b\r") || strings.Count(b.String(), "\n") != 4 {
		t.Fatalf("raw control characters in output: %q", b.String())
	}
}

func TestPendingNothingMissingAndJSON(t *testing.T) {
	_, out, _ := run(t, &fake{nilLists: true}, "pool", "pending", "p")
	if strings.TrimSpace(out) != "Nothing missing." {
		t.Fatalf("output:\n%s", out)
	}
	// P2-38a: for another device the text names it.
	_, out, _ = run(t, &fake{nilLists: true}, "pool", "pending", "p", "--device", "hub")
	if strings.TrimSpace(out) != "hub is missing nothing (as far as this device knows)" {
		t.Fatalf("output:\n%s", out)
	}
	_, out, _ = run(t, &fake{}, "pool", "pending", "p", "--json")
	var v model.PendingView
	if err := json.Unmarshal([]byte(out), &v); err != nil || len(v.Files) != 2 || !v.Truncated || v.Files[1].Action != "delete" {
		t.Fatalf("json: %v\n%s", err, out)
	}
}

// A member below 100% that misses no files (only deletions or directories)
// gets no "missing 0 files" hint.
func TestShowHintOnlyForMissingFiles(t *testing.T) {
	var b bytes.Buffer
	printDetail(&b, model.PoolDetail{PoolSummary: model.PoolSummary{Name: "p", MemberList: []model.MemberView{
		{Device: "EEEEEEE-XYZ", Name: "gone", Completion: ptr(99.0), NeedFiles: 0},
		{Device: "FFFFFFF-XYZ", Name: "lag", Completion: ptr(90.0), NeedFiles: 4},
	}}})
	out := b.String()
	if strings.Contains(out, "gone is missing") || !strings.Contains(out, "lag is missing 4 files – see: blackup pool pending p --device FFFFFFF") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Time{
		"24h": now.Add(-24 * time.Hour), "7d": now.AddDate(0, 0, -7), "90m": now.Add(-90 * time.Minute),
		"2026-09-01T00:00:00Z": time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
	} {
		got, err := parseSince(in, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("parseSince(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"yesterday", "-1d", "d", "1.5d", "-2h", "0s", ""} {
		if _, err := parseSince(bad, now); err == nil {
			t.Errorf("parseSince(%q) accepted", bad)
		}
	}
}

func TestHistoryCommand(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "pool", "history", "p", "--device", "hub", "--path", "src/", "--limit", "5")
	if code != 0 || !strings.HasPrefix(f.calls[0], "History:p:hub:src/:5:") {
		t.Fatalf("%d %v", code, f.calls)
	}
	for _, want := range []string{"a.txt", "modified", "hub", "history may be incomplete: Syncthing restarted"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	run(t, f, "pool", "history", "p", "--since", "2026-09-01T00:00:00Z")
	if f.calls[1] != "History:p:::50:2026-09-01T00:00:00Z" {
		t.Fatalf("default limit / since: %v", f.calls)
	}
	if code, _, _ := run(t, &fake{}, "pool", "history", "p", "--since", "bogus"); code != 2 {
		t.Fatalf("bad --since: exit %d", code)
	}
	if code, _, _ := run(t, &fake{}, "pool", "history", "p", "--limit", "-1"); code != 2 {
		t.Fatalf("negative limit: exit %d", code)
	}
	_, out, _ = run(t, &fake{nilLists: true}, "pool", "history", "p")
	if !strings.Contains(out, "No changes recorded") {
		t.Fatalf("empty:\n%s", out)
	}
	_, out, _ = run(t, &fake{}, "pool", "history", "p", "--json")
	var es []model.HistoryEntry
	if err := json.Unmarshal([]byte(out), &es); err != nil || len(es) != 2 || es[1].Action != "gap" || es[0].DeviceName != "hub" {
		t.Fatalf("json: %v\n%s", err, out)
	}
}

func TestEventsCommand(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "pool", "events", "p", "--limit", "10")
	if code != 0 || f.calls[0] != "PoolEvents:p:10" || !strings.Contains(out, "not applied: author was not a member") {
		t.Fatalf("%d %v:\n%s", code, f.calls, out)
	}
	for _, want := range []string{"closed", "created", "desktop"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	run(t, f, "pool", "events", "p")
	if f.calls[len(f.calls)-1] != "PoolEvents:p:50" {
		t.Fatalf("default limit: %v", f.calls)
	}
	if code, _, _ := run(t, &fake{}, "pool", "events", "p", "--limit", "-1"); code != 2 {
		t.Fatalf("negative limit: exit %d", code)
	}
	_, out, _ = run(t, &fake{nilLists: true}, "pool", "events", "p")
	if !strings.Contains(out, "No events recorded") {
		t.Fatalf("empty:\n%s", out)
	}
	_, out, _ = run(t, &fake{}, "pool", "events", "p", "--json")
	var evs []model.PoolEvent
	if err := json.Unmarshal([]byte(out), &evs); err != nil || len(evs) != 2 || evs[0].Applied || evs[1].DeviceName != "desktop" {
		t.Fatalf("json: %v\n%s", err, out)
	}
}

// TestEventsCommandEscapesControlChars checks that a device name with a
// control character does not reach the terminal unescaped, even though
// describeEvent/eventNames (internal/pool) do not escape it themselves.
func TestEventsCommandEscapesControlChars(t *testing.T) {
	f := &fake{eventDeviceRaw: "bad\x00name"}
	_, out, _ := run(t, f, "pool", "events", "p")
	if strings.ContainsRune(out, 0) {
		t.Fatalf("raw control character reached the output:\n%q", out)
	}
	if !strings.Contains(out, `bad\x00name`) {
		t.Fatalf("expected the escaped (quoted) form in output:\n%q", out)
	}
}

func TestStatsCommands(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "stats")
	if code != 0 || !strings.Contains(out, "hub") || !strings.Contains(out, "1.2 MB") || !strings.Contains(out, "per connection") {
		t.Fatalf("%d:\n%s", code, out)
	}
	if !strings.Contains(out, "EEEEEEE") { // no name: short device ID
		t.Errorf("unnamed device not shown by short ID:\n%s", out)
	}
	code, out, _ = run(t, f, "pool", "stats", "p")
	if code != 0 || !strings.Contains(out, "LAST SYNCED") || !strings.Contains(out, "2026-09-2") {
		t.Fatalf("%d:\n%s", code, out)
	}
	if !strings.HasPrefix(out, "Pool p\n\nChanges per day") {
		t.Errorf("pool stats lacks the pool header:\n%s", out)
	}
	for _, want := range []string{"2026-09-28  6 / 12", "2026-09-28 14:03", "(this device)"} {
		if !strings.Contains(out, want) {
			t.Errorf("pool stats lacks %q:\n%s", want, out)
		}
	}
	if !slices.Equal(f.calls, []string{"Stats", "PoolStats:p"}) {
		t.Errorf("calls = %q", f.calls)
	}
	_, out, _ = run(t, &fake{}, "stats", "--json")
	var sv model.StatsView
	if err := json.Unmarshal([]byte(out), &sv); err != nil || sv.Devices == nil {
		t.Fatalf("%q %v", out, err)
	}
	_, out, _ = run(t, &fake{nilLists: true}, "stats")
	if !strings.Contains(out, "No transfers recorded yet.") {
		t.Errorf("empty stats:\n%s", out)
	}
}

func TestShowNeverSynced(t *testing.T) {
	_, out, _ := run(t, &fake{}, "pool", "show", "p")
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "CCCCCCC") && (strings.Count(l, "never") != 1 || !strings.Contains(l, "2026-09-28 14:02")) {
			t.Errorf("hub line: %q", l)
		}
		if strings.HasPrefix(l, "DDDDDDD") && strings.Count(l, "never") != 2 {
			t.Errorf("never-seen, never-synced member: %q", l)
		}
	}
}

func TestParseKeep(t *testing.T) {
	for in, want := range map[string]int{"off": 0, "7d": 604800, "36h": 129600, "90m": 5400} {
		if got, err := parseKeep(in); err != nil || got != want {
			t.Errorf("parseKeep(%q) = %d, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "5m", "0d", "-1d", "4000d", "213505d", "99999999999999999999d", "x"} {
		if _, err := parseKeep(bad); err == nil {
			t.Errorf("parseKeep(%q) accepted", bad)
		}
	}
}

// TestKeepTextSingular: one hour or one day reads in the singular (G14);
// the same text serves retention, alarm-after, reminders and stale hints.
func TestKeepTextSingular(t *testing.T) {
	for in, want := range map[int]string{
		0: "off (no versions)", 3600: "1 hour", 7200: "2 hours", 86400: "1 day",
		172800: "2 days", 1209600: "14 days", 5400: "1h30m0s",
	} {
		if got := keepText(in); got != want {
			t.Errorf("keepText(%d) = %q, want %q", in, got, want)
		}
	}
	if got := remindText(86400); got != "every 1 day" {
		t.Errorf("remindText(86400) = %q", got)
	}
}

func TestDeletesVersions(t *testing.T) {
	d := func(v int) *int { return &v }
	for _, c := range []struct {
		newS int
		prev *int
		want bool
	}{{86400, nil, true}, {0, nil, false}, {0, d(86400), false}, {86400, d(0), false}, {86400, d(172800), true}, {172800, d(86400), false}} {
		if got := deletesVersions(c.newS, c.prev); got != c.want {
			t.Errorf("deletesVersions(%d, %v) = %v", c.newS, c.prev, got)
		}
	}
}

func TestPoolSetCommand(t *testing.T) {
	f := &fake{keepS: 7 * 86400}
	code, out, _ := run(t, f, "pool", "set", "p", "--keep-versions", "14d")
	if code != 0 || f.calls[len(f.calls)-1] != "SetPoolSettings:p:1209600" || !strings.Contains(out, "14 days") {
		t.Fatalf("%d %v %q", code, f.calls, out)
	}
	// P3-57: the deletion note only when the period gets shorter.
	if strings.Contains(out, "within the hour") {
		t.Fatalf("note on an extension: %q", out)
	}
	for _, c := range []struct {
		old  int
		arg  string
		note bool
	}{
		{30 * 86400, "7d", true}, {7 * 86400, "off", false}, {0, "7d", false},
		{0, "off", false}, {7 * 86400, "7d", false}, {7 * 86400, "8d", false},
	} {
		f := &fake{keepS: c.old}
		_, out, _ := run(t, f, "pool", "set", "p", "--keep-versions", c.arg)
		if got := strings.Contains(out, "within the hour"); got != c.note {
			t.Errorf("old %d -> %s: note = %v, want %v:\n%s", c.old, c.arg, got, c.note, out)
		}
	}
	f = &fake{}
	_, out, _ = run(t, f, "pool", "set", "p", "--keep-versions", "off", "--json")
	var got model.PoolSettings
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.KeepVersionsS != 0 || f.calls[len(f.calls)-1] != "SetPoolSettings:p:0" {
		t.Fatalf("json: %v %q %v", err, out, f.calls)
	}
	if code, _, _ := run(t, &fake{}, "pool", "set", "p", "--keep-versions", "213505d"); code != 2 {
		t.Fatal("overflowing duration must be a usage error")
	}
	if code, _, _ := run(t, &fake{}, "pool", "set", "p"); code != 2 {
		t.Fatal("pool set without a setting must be a usage error")
	}
}

func (f *fake) Versions(_ context.Context, req model.VersionsRequest) (model.VersionsView, error) {
	err := f.rec("Versions:" + req.Pool + ":" + req.Path)
	if f.nilLists {
		return model.VersionsView{Pool: req.Pool, Path: req.Path, Kind: model.KindMissing}, err
	}
	first, last := time.Date(2026, 10, 1, 3, 0, 0, 0, time.Local), time.Date(2026, 10, 8, 3, 0, 0, 0, time.Local)
	return model.VersionsView{Pool: req.Pool, PoolID: "abcd", Path: req.Path, Kind: model.KindFile, Files: []model.FileVersion{
		{ID: model.SourceCurrent, Source: model.SourceCurrent, Mtime: last.Add(time.Hour), Size: 2048},
		{ID: "backup:a2", Source: model.SourceBackup, Mtime: first.Add(-time.Hour), Size: 1024, First: first, Last: last, Archives: 2},
	}, Points: []model.FolderPoint{}, Notes: append([]string{}, f.versionNotes...)}, err
}
func (f *fake) States(context.Context, model.StatesRequest) (model.StatesView, error) {
	return model.StatesView{}, f.rec("States")
}
func (f *fake) Browse(context.Context, model.BrowseRequest) (model.BrowseView, error) {
	return model.BrowseView{}, f.rec("Browse")
}
func (f *fake) PathHistory(context.Context, model.PathHistoryRequest) (model.PathHistoryView, error) {
	return model.PathHistoryView{}, f.rec("PathHistory")
}
func (f *fake) RestorePreview(context.Context, model.RestoreRequest) (model.RestorePreview, error) {
	return model.RestorePreview{}, f.rec("RestorePreview")
}
func (f *fake) RestoreStart(context.Context, model.RestoreRequest) (model.RestoreJob, error) {
	return model.RestoreJob{}, f.rec("RestoreStart")
}
func (f *fake) RestoreJob(context.Context, string) (model.RestoreJob, error) {
	return model.RestoreJob{}, f.rec("RestoreJob")
}
func (f *fake) RestoreCancel(context.Context, string) (model.RestoreJob, error) {
	return model.RestoreJob{}, f.rec("RestoreCancel")
}
func (f *fake) Restore(_ context.Context, r model.RestoreRequest) (model.RestoreSummary, error) {
	at := ""
	if r.At != nil {
		at = r.At.UTC().Format(time.RFC3339)
	}
	err := f.rec(fmt.Sprintf("Restore:%s:%s:%s:%s:%s:%v", r.Pool, strings.Join(r.Paths, ","), r.Version, at, r.To, r.InPlace))
	s := model.RestoreSummary{Files: 3, Dirs: 1, Target: r.To, Source: r.Version, Skipped: []string{}}
	if f.nilLists {
		s.Skipped = nil
	}
	return s, err
}

func (f *fake) HubInfo(context.Context) (model.HubInfoView, error) {
	return model.HubInfoView{}, f.rec("HubInfo")
}

func (f *fake) HubBackupInfo(context.Context) (model.HubBackupView, error) {
	return f.hubBackup, f.rec("HubBackupInfo")
}
func (f *fake) HubBackupSet(_ context.Context, r model.HubBackupSetRequest) (model.HubBackupView, error) {
	f.lastHubSet = r
	return f.hubBackup, f.rec("HubBackupSet:" + r.PoolID)
}
