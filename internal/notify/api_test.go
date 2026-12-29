package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func ptr[T any](v T) *T { return &v }

func plainService(t *testing.T, d Devices) *Service {
	t.Helper()
	s, err := NewService(Deps{Dir: filepath.Join(t.TempDir(), "n"), Devices: d, Now: newClock().Now, Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestNotifySetNtfyGeneratesTopicOnce(t *testing.T) {
	s := plainService(t, nil)
	ctx := context.Background()
	r, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "ntfy", GenerateTopic: true, Enabled: ptr(true), Events: []string{"alarm", "recovery"}})
	if err != nil || !strings.HasPrefix(r.Topic, "blackup-") || len(r.Topic) != len("blackup-")+24 {
		t.Fatalf("%+v %v", r, err)
	}
	if strings.ToLower(r.Topic) != r.Topic {
		t.Fatalf("topic must be lower case: %q", r.Topic)
	}
	p := filepath.Join(s.d.Dir, "ntfy-topic")
	b, _ := os.ReadFile(p)
	if strings.TrimSpace(string(b)) != r.Topic {
		t.Fatal("topic file")
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("topic file mode: %v %v", fi.Mode(), err)
	}
	st, _ := s.NotifyStatus(ctx)
	if c := st.Channels[0]; c.Name != "ntfy" || !c.Enabled || strings.Contains(c.Target, r.Topic) || len(c.Events) != 2 {
		t.Fatalf("%+v", c)
	}
	j, _ := json.Marshal(st)
	if strings.Contains(string(j), r.Topic) {
		t.Fatalf("status JSON must not hold the topic: %s", j)
	}
	r2, _ := s.NotifySet(ctx, model.NotifySetRequest{Channel: "ntfy", Events: []string{"alarm"}})
	if r2.Topic != "" {
		t.Fatal("topic must only be shown when generated")
	}
}

func TestNotifySetRejectsBadInput(t *testing.T) {
	s := plainService(t, nil)
	ctx := context.Background()
	open := filepath.Join(t.TempDir(), "pw")
	os.WriteFile(open, []byte("x"), 0o644)
	for name, req := range map[string]model.NotifySetRequest{
		"unknown channel":        {Channel: "pigeon"},
		"bad event":              {Channel: "ntfy", Events: []string{"party"}},
		"relative file":          {Channel: "mail", PasswordFile: ptr("pw")},
		"open secret":            {Channel: "mail", PasswordFile: ptr(open)},
		"enable mail incomplete": {Channel: "mail", Enabled: ptr(true)},
		"disk 100":               {DiskMinFreePct: ptr(100)},
		"mail flag for ntfy":     {Channel: "ntfy", Host: ptr("smtp.example.org")},
		"ntfy flag without chan": {URL: ptr("https://ntfy.sh")},
		"stale without device":   {Channel: "stale", StaleS: ptr(86400)},
		"general flag for kuma":  {Channel: "kuma", AlarmAfterS: ptr(3600)},
	} {
		if _, err := s.NotifySet(ctx, req); model.KindOf(err) != model.KindUsage {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(s.configPath()); err == nil {
		t.Fatal("a rejected change must not be saved")
	}
}

// A topic is only written once the whole change is valid: a rejected change
// must not replace the topic the running channel uses.
func TestNotifySetGenerateTopicNotWrittenWhenRejected(t *testing.T) {
	s := plainService(t, nil)
	ctx := context.Background()
	r, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "ntfy", GenerateTopic: true, Enabled: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "ntfy", GenerateTopic: true, URL: ptr("ftp://x")}); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(s.d.Dir, "ntfy-topic"))
	if strings.TrimSpace(string(b)) != r.Topic {
		t.Fatal("rejected change replaced the topic")
	}
}

func TestNotifySetGeneralAndKuma(t *testing.T) {
	s := plainService(t, nil)
	ctx := context.Background()
	push := filepath.Join(t.TempDir(), "push")
	os.WriteFile(push, []byte("https://kuma.example.org/api/push/TOKEN"), 0o600)
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{AlarmAfterS: ptr(7200), DiskMinFreePct: ptr(15), RemindS: ptr(3600)}); err != nil {
		t.Fatal(err)
	}
	r, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "kuma", PushURLFile: &push, IntervalS: ptr(300), Enabled: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	st := r.Status
	if st.AlarmAfterS != 7200 || st.DiskMinFreePct != 15 || st.RemindS != 3600 || s.AlarmAfter() != 2*time.Hour {
		t.Fatalf("%+v", st)
	}
	k := st.Channels[2]
	if k.Name != "kuma" || !k.Enabled || k.Target != "push URL in "+push || strings.Contains(k.Target, "TOKEN") {
		t.Fatalf("%+v", k)
	}
	cfg, err := LoadConfig(s.configPath())
	if err != nil || cfg.Kuma.IntervalS != 300 || cfg.Kuma.PushURLFile != push || cfg.RemindS != 3600 {
		t.Fatalf("%+v %v", cfg, err)
	}
	b, _ := os.ReadFile(s.configPath())
	if strings.Contains(string(b), "TOKEN") {
		t.Fatal("notify.json must hold the file name, not the secret")
	}
}

func TestNotifySetRefusesPlainHTTPKuma(t *testing.T) {
	s := plainService(t, nil)
	push := filepath.Join(t.TempDir(), "push")
	os.WriteFile(push, []byte("http://kuma.example.org/api/push/TOKEN"), 0o600)
	_, err := s.NotifySet(context.Background(), model.NotifySetRequest{Channel: "kuma", PushURLFile: &push, Enabled: ptr(true)})
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "https") || strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("%v", err)
	}
	if _, err := s.NotifySet(context.Background(), model.NotifySetRequest{Channel: "ntfy", URL: ptr("http://ntfy.example.org")}); model.KindOf(err) != model.KindUsage {
		t.Fatalf("ntfy over plain http: %v", err)
	}
}

func TestNotifySetMailTarget(t *testing.T) {
	s := plainService(t, nil)
	pw := filepath.Join(t.TempDir(), "pw")
	os.WriteFile(pw, []byte("hunter2"), 0o600)
	r, err := s.NotifySet(context.Background(), model.NotifySetRequest{Channel: "mail", Host: ptr("smtp.example.org"), Port: ptr(465),
		TLS: ptr("tls"), User: ptr("blackup@example.org"), PasswordFile: &pw, From: ptr("blackup@example.org"),
		To: []string{"alerts@example.org"}, Enabled: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	m := r.Status.Channels[1]
	if m.Target != "blackup@example.org@smtp.example.org:465 (tls) → alerts@example.org" || strings.Contains(m.Target, "hunter2") {
		t.Fatalf("%q", m.Target)
	}
}

func TestNotifyStaleResolvesDevice(t *testing.T) {
	d := &devs{list: []model.SeenDevice{{Device: "LAPXXXX-1", Name: "lap"}}}
	s := plainService(t, d)
	ctx := context.Background()
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "lap", StaleS: ptr(14 * 86400)}); err != nil {
		t.Fatal(err)
	}
	st, _ := s.NotifyStatus(ctx)
	if len(st.Stale) != 1 || st.Stale[0].Device != "LAPXXXX-1" || st.Stale[0].Name != "lap" || st.Stale[0].AfterS != 14*86400 {
		t.Fatalf("%+v", st.Stale)
	}
	s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "LAPX", StaleS: ptr(0)})
	if st, _ := s.NotifyStatus(ctx); len(st.Stale) != 0 {
		t.Fatal("off")
	}
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "ghost", StaleS: ptr(86400)}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	d.list = append(d.list, model.SeenDevice{Device: "LAPYYYY-2", Name: "lap"})
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "lap", StaleS: ptr(86400)}); model.KindOf(err) != model.KindUsage {
		t.Fatal("two devices named lap are ambiguous", err)
	}
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "LAPY", StaleS: ptr(86400)}); err != nil {
		t.Fatal(err)
	}
	s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "LAPYYYY-2", StaleS: ptr(0)})
	d.list = d.list[:1]
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "lap", StaleS: ptr(60)}); model.KindOf(err) != model.KindUsage {
		t.Fatal("under 1h must be refused", err)
	}
	// a device that left every pool can still be switched off by its ID
	s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "lap", StaleS: ptr(86400)})
	d.list = nil
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "LAPXXXX-1", StaleS: ptr(0)}); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.NotifyStatus(ctx); len(st.Stale) != 0 {
		t.Fatalf("%+v", st.Stale)
	}
}

func TestNotifyAckAndHistory(t *testing.T) {
	s := plainService(t, nil)
	ctx := context.Background()
	newID = seqIDs()
	defer func() { newID = randomID }()
	s.Center().Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "x")})
	r, err := s.NotifyAck(ctx, model.NotifyAckRequest{ID: "aaaa0001"})
	if err != nil || r.Acked != 1 {
		t.Fatal(r, err)
	}
	if _, err := s.NotifyAck(ctx, model.NotifyAckRequest{ID: "zzzz9999"}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	st, _ := s.NotifyStatus(ctx)
	if len(st.Alarms) != 1 || st.Alarms[0].Acked == nil || st.Alarms[0].Text != "x" {
		t.Fatalf("%+v", st.Alarms)
	}
	if lc := st.Alarms[0].LastCheck; lc == nil || !lc.Equal(newClock().Now()) {
		t.Fatalf("last check: %v", lc)
	}
	h, _ := s.NotifyHistory(ctx, time.Time{})
	if len(h) != 1 || h[0].Title != "A" {
		t.Fatalf("%+v", h)
	}
	s.Center().Sync("backup:", map[string]model.AlarmCondition{"backup:q:failing": alarm("B", "y"), "backup:r:failing": alarm("C", "z")})
	if r, err := s.NotifyAck(ctx, model.NotifyAckRequest{All: true}); err != nil || r.Acked != 2 {
		t.Fatal(r, err)
	}
	if h, _ := s.NotifyHistory(ctx, time.Time{}); len(h) != 3 || h[2].Resolved == nil {
		t.Fatalf("history keeps resolved alarms: %+v", h)
	}
}

func TestNotifyListsAreNeverNil(t *testing.T) {
	s := plainService(t, nil)
	st, _ := s.NotifyStatus(context.Background())
	h, _ := s.NotifyHistory(context.Background(), time.Time{})
	j, _ := json.Marshal(struct {
		S model.NotifyStatusView
		H []model.AlarmView
	}{st, h})
	if strings.Contains(string(j), "null") {
		t.Fatal(string(j))
	}
}

func TestNotifyTestChannels(t *testing.T) {
	srv, rec := testServer(t)
	free := uint64(50)
	s, _ := newTestService(t, srv.URL, &free, &devs{})
	res, err := s.NotifyTest(context.Background(), "")
	if err != nil || len(res) != 2 || !res[0].OK || !res[1].OK {
		t.Fatalf("%+v %v", res, err)
	}
	if got := strings.Join(rec.all(), "|"); !strings.Contains(got, "ntfy:blackup test message") || !strings.Contains(got, "kuma:up:OK") {
		t.Fatal(got)
	}
	if r, _ := s.NotifyTest(context.Background(), "mail"); len(r) != 1 || r[0].OK || r[0].Error != "disabled" {
		t.Fatalf("%+v", r)
	}
	if _, err := s.NotifyTest(context.Background(), "fax"); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
}

func TestNotifyTestReportsFailure(t *testing.T) {
	srv, _, fail := failingServer(t)
	free := uint64(50)
	s, _ := newTestService(t, srv.URL, &free, &devs{})
	fail.Store(true)
	res, err := s.NotifyTest(context.Background(), "ntfy")
	if err != nil || len(res) != 1 || res[0].OK || res[0].Error == "" {
		t.Fatalf("%+v %v", res, err)
	}
	if st, _ := s.NotifyStatus(context.Background()); st.Channels[0].Pending != 0 {
		t.Fatal("a test message never goes through the outbox")
	}
}

// With a broken notify.json every change is refused (the file is kept for
// the user to fix); reading and acknowledging still work.
func TestNotifyConfigErrBlocksSettings(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "n")
	os.MkdirAll(dir, 0o700)
	broken := []byte("{ not json")
	os.WriteFile(filepath.Join(dir, "notify.json"), broken, 0o600)
	s, err := NewService(Deps{Dir: dir, Now: newClock().Now, Log: quiet()})
	if err != nil || s.ConfigErr() == nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, req := range map[string]model.NotifySetRequest{
		"set ntfy": {Channel: "ntfy", GenerateTopic: true},
		"enable":   {Channel: "mail", Enabled: ptr(true)},
		"general":  {RemindS: ptr(0)},
		"stale":    {Channel: "stale", Device: "x", StaleS: ptr(0)},
	} {
		if _, err := s.NotifySet(ctx, req); err == nil || err.Error() != s.ConfigErr().Error() {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.NotifyTest(ctx, ""); err == nil || err.Error() != s.ConfigErr().Error() {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "notify.json")); string(b) != string(broken) {
		t.Fatal("the broken file must not be overwritten")
	}
	if _, err := os.Stat(filepath.Join(dir, "ntfy-topic")); err == nil {
		t.Fatal("no topic file while the settings are broken")
	}
	st, err := s.NotifyStatus(ctx)
	if err != nil || st.ConfigError != s.ConfigErr().Error() {
		t.Fatalf("%+v %v", st, err)
	}
	s.Tick(ctx)
	if st, _ := s.NotifyStatus(ctx); len(st.Alarms) != 1 {
		t.Fatalf("the config alarm is shown: %+v", st.Alarms)
	}
	if r, err := s.NotifyAck(ctx, model.NotifyAckRequest{All: true}); err != nil || r.Acked != 1 {
		t.Fatal(r, err)
	}
	if _, err := s.NotifyHistory(ctx, time.Time{}); err != nil {
		t.Fatal(err)
	}
}

// A topic is committed only after notify.json is saved: if saving fails the
// old topic file stays (the old config may point at it) and no staging file
// is left behind.
func TestNotifySetTopicKeptWhenSaveFails(t *testing.T) {
	s := plainService(t, nil)
	ctx := context.Background()
	r, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "ntfy", GenerateTopic: true, Enabled: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(s.configPath())
	if err := os.Mkdir(s.configPath(), 0o700); err != nil { // the rename onto it fails
		t.Fatal(err)
	}
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "ntfy", GenerateTopic: true}); err == nil {
		t.Fatal("save must fail")
	}
	if b, _ := os.ReadFile(s.topicPath()); strings.TrimSpace(string(b)) != r.Topic {
		t.Fatal("old topic file replaced")
	}
	if _, err := os.Stat(s.topicPath() + ".new"); err == nil {
		t.Fatal("staging file left behind")
	}
}

func TestNotifySetErrorsNameRealFlags(t *testing.T) {
	s := plainService(t, nil)
	for req, want := range map[*model.NotifySetRequest]string{
		{Channel: "stale", Device: "x", Enabled: ptr(true)}: "only ntfy, mail and kuma can be enabled or disabled",
		{Channel: "ntfy", Device: "x"}:                      "a device only applies to notify stale",
		{Channel: "ntfy", StaleS: ptr(0)}:                   "a device only applies to notify stale",
		{Channel: "", Host: ptr("h")}:                       "--host does not apply to the general settings",
		{Channel: "stale", Device: "x"}:                     "give how long (0 switches the hint off)",
	} {
		_, err := s.NotifySet(context.Background(), *req)
		if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v", *req, err)
		}
		for _, bad := range []string{"--enabled", "--stale", "--device"} {
			if err != nil && strings.Contains(err.Error(), bad) {
				t.Errorf("%+v names a flag the CLI lacks: %v", *req, err)
			}
		}
	}
}

// A hint that is already set can be switched off by its exact device ID even
// when the device list cannot be read.
func TestNotifyStaleOffWithoutDeviceList(t *testing.T) {
	d := &devs{list: []model.SeenDevice{{Device: "LAPXXXX-1", Name: "lap"}}}
	s := plainService(t, d)
	ctx := context.Background()
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "lap", StaleS: ptr(86400)}); err != nil {
		t.Fatal(err)
	}
	d.err = errors.New("pool store broken")
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "LAPXXXX-1", StaleS: ptr(0)}); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.NotifyStatus(ctx); len(st.Stale) != 0 {
		t.Fatalf("%+v", st.Stale)
	}
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "lap", StaleS: ptr(0)}); err == nil {
		t.Fatal("a name still needs the device list")
	}
}

// hubService is a client's notify service whose hub answers through a fake.
func hubService(t *testing.T, hub func(req model.RemoteRequest, w io.Writer) (bool, error)) (*Service, *[]string) {
	t.Helper()
	var ops []string
	s, err := NewService(Deps{Dir: filepath.Join(t.TempDir(), "n"), Now: newClock().Now, Log: quiet(),
		Hub: func(_ context.Context, req model.RemoteRequest, w io.Writer) (bool, error) {
			ops = append(ops, req.Op+":"+req.AlarmID)
			return hub(req, w)
		}})
	if err != nil {
		t.Fatal(err)
	}
	return s, &ops
}

func hubUp(req model.RemoteRequest, w io.Writer) (bool, error) {
	raised := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	switch req.Op {
	case "alarms":
		return true, json.NewEncoder(w).Encode(model.NotifyStatusView{Alarms: []model.AlarmView{{ID: "hub00001", Title: "Backup of projects is failing", Raised: raised}}})
	case "alarm-history":
		return true, json.NewEncoder(w).Encode([]model.AlarmView{{ID: "hub00001", Title: "Backup of projects is failing", Raised: raised}})
	}
	n := 1
	if req.All {
		n = 2
	}
	return true, json.NewEncoder(w).Encode(model.NotifyAckResult{Acked: n, OnHub: true})
}

func TestNotifyStatusAndAckReachTheHub(t *testing.T) {
	s, ops := hubService(t, hubUp)
	ctx := context.Background()
	s.center.Sync("disk:", map[string]model.AlarmCondition{"disk:/x": {Severity: model.SeverityAlarm, Title: "local disk"}})
	st, err := s.NotifyStatus(ctx)
	if err != nil || len(st.Alarms) != 2 || st.Alarms[0].OnHub || !st.Alarms[1].OnHub || st.Alarms[1].ID != "hub00001" || st.HubError != "" {
		t.Fatalf("%+v", st)
	}
	r, err := s.NotifyAck(ctx, model.NotifyAckRequest{ID: "hub00001"})
	if err != nil || !r.OnHub || r.Acked != 1 || (*ops)[len(*ops)-1] != "ack:hub00001" {
		t.Fatal(r, err, *ops)
	}
	// a hub serving its clients acks only its own alarms; it never asks
	// its own hub (spec §12am, security review Info I1)
	n0 := len(*ops)
	if _, err := s.NotifyAck(ctx, model.NotifyAckRequest{ID: "hub00001", Local: true}); model.KindOf(err) != model.KindNotFound || len(*ops) != n0 {
		t.Fatal(err, *ops)
	}
	// a local alarm is acked here, the hub is not asked
	n := len(*ops)
	if r, err = s.NotifyAck(ctx, model.NotifyAckRequest{ID: st.Alarms[0].ID}); err != nil || r.OnHub || len(*ops) != n {
		t.Fatal(r, err, *ops)
	}
	// F16: --all acks here and on the hub
	s.center.Sync("disk:", map[string]model.AlarmCondition{"disk:/x": {Severity: model.SeverityAlarm, Title: "local disk"}, "disk:/y": {Severity: model.SeverityAlarm, Title: "y"}})
	if r, err = s.NotifyAck(ctx, model.NotifyAckRequest{All: true}); err != nil || r.Acked != 3 || !r.OnHub || (*ops)[len(*ops)-1] != "ack:" {
		t.Fatal(r, err, *ops)
	}
	// F16: the history lists the hub's alarms too
	h, err := s.NotifyHistory(ctx, time.Time{})
	if err != nil || len(h) != 3 || !h[len(h)-1].OnHub {
		t.Fatalf("%+v %v", h, err)
	}
}

// The hub's answer is not trusted: alarms without a usable ID, or listed
// twice, are left out of the list and of the history.
func TestNotifyDropsOddAndRepeatedHubAlarms(t *testing.T) {
	as := []model.AlarmView{{ID: "hub00001", Title: "a"}, {ID: "", Title: "none"}, {ID: "hub00001", Title: "again"},
		{ID: "x y\n", Title: "odd"}, {ID: strings.Repeat("a", 65), Title: "long"}, {ID: "hub00002", Title: "b"}}
	s, _ := hubService(t, func(req model.RemoteRequest, w io.Writer) (bool, error) {
		if req.Op == "alarms" {
			return true, json.NewEncoder(w).Encode(model.NotifyStatusView{Alarms: as})
		}
		return true, json.NewEncoder(w).Encode(as)
	})
	check := func(got []model.AlarmView) {
		t.Helper()
		if len(got) != 2 || got[0].Title != "a" || got[1].Title != "b" {
			t.Fatalf("%+v", got)
		}
	}
	st, err := s.NotifyStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	check(st.Alarms)
	h, err := s.NotifyHistory(context.Background(), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	check(h)
}

func TestNotifyHubDown(t *testing.T) {
	s, _ := hubService(t, func(model.RemoteRequest, io.Writer) (bool, error) {
		return true, errors.New("hub not reachable: ssh: connect to host docker: timed out")
	})
	ctx, notes := model.WithNotes(context.Background())
	s.center.Sync("disk:", map[string]model.AlarmCondition{"disk:/x": {Severity: model.SeverityAlarm, Title: "local disk"}})
	st, err := s.NotifyStatus(ctx)
	if err != nil || len(st.Alarms) != 1 || !strings.Contains(st.HubError, "timed out") {
		t.Fatalf("%+v %v", st, err)
	}
	h, err := s.NotifyHistory(ctx, time.Time{})
	if err != nil || len(h) != 1 || len(notes.List()) != 1 || !strings.Contains(notes.List()[0], "timed out") {
		t.Fatalf("%+v %v %q", h, err, notes.List())
	}
	r, err := s.NotifyAck(ctx, model.NotifyAckRequest{All: true})
	if err != nil || r.Acked != 1 || r.OnHub || len(notes.List()) != 2 {
		t.Fatal(r, err, notes.List())
	}
	if _, err := s.NotifyAck(ctx, model.NotifyAckRequest{ID: "beef0001"}); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatal(err)
	}
}

func TestNotifyWithoutHub(t *testing.T) {
	s, ops := hubService(t, func(model.RemoteRequest, io.Writer) (bool, error) { return false, nil })
	ctx := context.Background()
	st, err := s.NotifyStatus(ctx)
	if err != nil || st.HubError != "" || len(st.Alarms) != 0 {
		t.Fatalf("%+v", st)
	}
	if _, err := s.NotifyAck(ctx, model.NotifyAckRequest{ID: "beef0001"}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	if r, err := s.NotifyAck(ctx, model.NotifyAckRequest{All: true}); err != nil || r.OnHub {
		t.Fatal(r, err)
	}
	if len(*ops) != 3 {
		t.Fatal(*ops)
	}
}

// Whatever the hub answers is data: nonsense is an error note, not a crash.
func TestNotifyHubNonsense(t *testing.T) {
	s, _ := hubService(t, func(_ model.RemoteRequest, w io.Writer) (bool, error) {
		_, err := io.WriteString(w, "TAR…")
		return true, err
	})
	st, err := s.NotifyStatus(context.Background())
	if err != nil || !strings.Contains(st.HubError, "nonsense") {
		t.Fatalf("%+v", st)
	}
}

// I3: alarm calls to the hub are bounded (15 s); M6: changing settings does
// not ask the hub.
func TestNotifyHubDeadlineAndSetWithoutHub(t *testing.T) {
	var deadlines []time.Duration
	var ops []string
	s, err := NewService(Deps{Dir: filepath.Join(t.TempDir(), "n"), Now: newClock().Now, Log: quiet(),
		Hub: func(ctx context.Context, req model.RemoteRequest, w io.Writer) (bool, error) {
			ops = append(ops, req.Op)
			dl, ok := ctx.Deadline()
			if !ok {
				deadlines = append(deadlines, -1)
			} else {
				deadlines = append(deadlines, time.Until(dl))
			}
			return hubUp(req, w)
		}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.NotifyStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NotifyHistory(ctx, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NotifyAck(ctx, model.NotifyAckRequest{All: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NotifyAck(ctx, model.NotifyAckRequest{ID: "hub00001"}); err != nil {
		t.Fatal(err)
	}
	for i, d := range deadlines {
		if d <= 0 || d > 15*time.Second {
			t.Fatalf("%s: deadline %v", ops[i], d)
		}
	}
	n := len(ops)
	if _, err := s.NotifySet(ctx, model.NotifySetRequest{RemindS: ptr(3600)}); err != nil {
		t.Fatal(err)
	}
	if len(ops) != n {
		t.Fatalf("NotifySet asked the hub: %v", ops[n:])
	}
}

// G13: the API carries the start of a problem as its own field (absent when
// unknown), for local alarms and for the hub's.
func TestNotifyShowsSince(t *testing.T) {
	since := time.Date(2026, 10, 9, 10, 30, 0, 0, time.UTC)
	s, _ := hubService(t, func(req model.RemoteRequest, w io.Writer) (bool, error) {
		return true, json.NewEncoder(w).Encode(model.NotifyStatusView{Alarms: []model.AlarmView{{ID: "hub00001", Title: "Backup of projects is failing", Since: &since}}})
	})
	ctx := context.Background()
	cond := alarm("Backup of p is failing", "borg: connection closed")
	cond.Since = since
	s.center.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": cond, "backup:q:failing": alarm("B", "y")})
	st, err := s.NotifyStatus(ctx)
	if err != nil || len(st.Alarms) != 3 {
		t.Fatalf("%+v %v", st, err)
	}
	for _, a := range st.Alarms {
		want := a.Title != "B"
		if (a.Since != nil) != want || (want && !a.Since.Equal(since)) {
			t.Fatalf("%s: since %v", a.Title, a.Since)
		}
	}
	j, _ := json.Marshal(st.Alarms)
	if strings.Count(string(j), `"since":`) != 2 {
		t.Fatal(string(j))
	}
}
