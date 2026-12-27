package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

type recorder struct {
	mu   sync.Mutex
	hits []string
}

func (r *recorder) add(s string) { r.mu.Lock(); r.hits = append(r.hits, s); r.mu.Unlock() }
func (r *recorder) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.hits...)
}

// prefixed lists the hits starting with p ("ntfy:" or "kuma:").
func (r *recorder) prefixed(p string) []string {
	var out []string
	for _, h := range r.all() {
		if strings.HasPrefix(h, p) {
			out = append(out, h)
		}
	}
	return out
}

// testServer answers ntfy (POST /) and Kuma (GET /api/push/T) and records both.
func testServer(t *testing.T) (*httptest.Server, *recorder) {
	srv, rec, _ := failingServer(t)
	return srv, rec
}

// failingServer is testServer whose answers fail (500, not recorded) while
// the returned flag is set.
func failingServer(t *testing.T) (*httptest.Server, *recorder, *atomic.Bool) {
	rec, fail := &recorder{}, &atomic.Bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		if r.Method == http.MethodPost {
			var v map[string]any
			json.NewDecoder(r.Body).Decode(&v)
			rec.add("ntfy:" + v["title"].(string))
			return
		}
		rec.add("kuma:" + r.URL.Query().Get("status") + ":" + r.URL.Query().Get("msg"))
		w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv, rec, fail
}

type devs struct {
	list []model.SeenDevice
	err  error
}

func (d *devs) DevicesSeen(context.Context) ([]model.SeenDevice, error) { return d.list, d.err }

func newTestService(t *testing.T, srvURL string, free *uint64, d *devs) (*Service, *clock) {
	t.Helper()
	c := newClock()
	return serviceAt(t, t.TempDir(), srvURL, free, d, c), c
}

// serviceAt sets up notify.json in dir (ntfy and Kuma on srvURL) and opens
// the service on dir/notify; opening it again on the same dir is a restart.
func serviceAt(t *testing.T, dir, srvURL string, free *uint64, d *devs, c *clock) *Service {
	t.Helper()
	topic, push := filepath.Join(dir, "topic"), filepath.Join(dir, "push")
	for p, v := range map[string]string{topic: "blackup-t", push: srvURL + "/api/push/T"} {
		if err := os.WriteFile(p, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := DefaultConfig()
	cfg.Ntfy = NtfyConfig{Enabled: true, URL: srvURL, TopicFile: topic}
	cfg.Kuma = KumaConfig{Enabled: true, PushURLFile: push, IntervalS: 600}
	cfg.Stale = map[string]int{"LAP": 14 * 86400}
	if err := cfg.Save(filepath.Join(dir, "notify", "notify.json")); err != nil {
		t.Fatal(err)
	}
	s, err := NewService(Deps{Dir: filepath.Join(dir, "notify"), Devices: d, DeviceName: "hub",
		DiskPaths: func(context.Context) []string { return []string{"/data"} },
		StatDisk:  func(string) (Disk, error) { return Disk{Free: *free, Total: 100, ID: "fs"}, nil },
		Now:       c.Now, Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestServiceDiskAlarmKumaAndRecovery(t *testing.T) {
	srv, rec := testServer(t)
	free := uint64(50)
	s, c := newTestService(t, srv.URL, &free, &devs{})
	ctx := context.Background()
	s.Tick(ctx)
	if got := rec.all(); len(got) != 1 || got[0] != "kuma:up:OK" {
		t.Fatalf("%q", got)
	}
	free = 5
	c.Advance(time.Minute)
	s.Tick(ctx)
	got := rec.all()
	if len(got) != 3 || got[1] != "ntfy:Low disk space on hub" || got[2] != "kuma:down:Low disk space on hub" {
		t.Fatalf("state change must push Kuma at once: %q", got)
	}
	c.Advance(time.Minute)
	s.Tick(ctx)
	if len(rec.all()) != 3 {
		t.Fatal("no push without change before the interval")
	}
	// Kuma stays down although the alarm is acknowledged (spec §6.3,
	// final review minor 7)
	if r, err := s.NotifyAck(ctx, model.NotifyAckRequest{All: true}); err != nil || r.Acked != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	c.Advance(10 * time.Minute)
	s.Tick(ctx)
	if got := rec.all(); len(got) != 4 || got[3] != "kuma:down:Low disk space on hub" {
		t.Fatalf("%q", got)
	}
	free = 50
	s.Tick(ctx)
	if got := rec.all(); len(got) != 6 || got[4] != "ntfy:Resolved: Low disk space on hub" || got[5] != "kuma:up:OK" {
		t.Fatalf("%q", got)
	}
}

func TestServiceStaleHint(t *testing.T) {
	srv, rec := testServer(t)
	free := uint64(50)
	old := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC)
	d := &devs{list: []model.SeenDevice{{Device: "LAP", Name: "lap", LastSeen: &old}}}
	s, _ := newTestService(t, srv.URL, &free, d)
	s.Tick(context.Background())
	if !strings.Contains(strings.Join(rec.all(), "|"), "ntfy:lap has not been seen for over 14 days") {
		t.Fatalf("%q", rec.all())
	}
	if got := rec.all(); got[len(got)-1] != "kuma:up:OK" {
		t.Fatal("hints never turn Kuma down")
	}
	d.list[0].Online = true
	s.Tick(context.Background())
	if len(s.Center().Active()) != 0 {
		t.Fatal("hint must resolve when the device is back")
	}
}

func TestServiceReportsUnreadableSecret(t *testing.T) {
	dir := t.TempDir()
	topic := filepath.Join(dir, "topic")
	os.WriteFile(topic, []byte("x"), 0o644)
	cfg := DefaultConfig()
	cfg.Ntfy = NtfyConfig{Enabled: true, URL: "https://ntfy.sh", TopicFile: topic}
	cfg.Save(filepath.Join(dir, "n", "notify.json"))
	s, err := NewService(Deps{Dir: filepath.Join(dir, "n"), Now: newClock().Now, Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	if p := s.Problems()["ntfy"]; !strings.Contains(p, "readable by others") {
		t.Fatalf("%q", p)
	}
	s.Tick(context.Background())
	if s.AlarmAfter() != 6*time.Hour {
		t.Fatal(s.AlarmAfter())
	}
}

// F4: a restart delivers what was not delivered yet, exactly once, and
// never repeats what a channel already accepted.
func TestServiceRestartResendsUndeliveredOnce(t *testing.T) {
	srv, rec, fail := failingServer(t)
	dir, c, free := t.TempDir(), newClock(), uint64(5)
	fail.Store(true)
	s := serviceAt(t, dir, srv.URL, &free, &devs{}, c)
	s.Tick(context.Background())
	if len(s.Center().Active()) != 1 || len(rec.all()) != 0 {
		t.Fatalf("alarm raised, ntfy down: %v %q", s.Center().Active(), rec.all())
	}

	fail.Store(false)
	c.Advance(10 * time.Second) // before the outbox's own retry time
	s = serviceAt(t, dir, srv.URL, &free, &devs{}, c)
	s.Tick(context.Background())
	if got := rec.prefixed("ntfy:"); len(got) != 1 || got[0] != "ntfy:Low disk space on hub" {
		t.Fatalf("undelivered alarm must be sent once after the restart: %q", got)
	}
	s.Tick(context.Background())

	c.Advance(time.Hour)
	s = serviceAt(t, dir, srv.URL, &free, &devs{}, c)
	s.Tick(context.Background())
	if got := rec.prefixed("ntfy:"); len(got) != 1 {
		t.Fatalf("a delivered alarm is not sent again: %q", got)
	}
	if len(s.Center().Active()) != 1 {
		t.Fatal("the alarm stays the same across restarts")
	}
}

func TestServiceKumaFailureIsRecordedAndRetried(t *testing.T) {
	srv, rec, fail := failingServer(t)
	dir, c, free := t.TempDir(), newClock(), uint64(50)
	fail.Store(true)
	s := serviceAt(t, dir, srv.URL, &free, &devs{}, c)
	s.Tick(context.Background())
	s.mu.Lock()
	st := s.kumaState
	s.mu.Unlock()
	if st.Name != "kuma" || st.LastError == "" || !st.LastErrorAt.Equal(c.Now()) || !st.LastOK.IsZero() {
		t.Fatalf("%+v", st)
	}
	if strings.Contains(st.LastError, srv.URL) || strings.Contains(st.LastError, "/api/push/T") {
		t.Fatalf("push URL leaked: %q", st.LastError)
	}
	fail.Store(false)
	c.Advance(time.Minute)
	s.Tick(context.Background())
	if got := rec.prefixed("kuma:"); len(got) != 1 || got[0] != "kuma:up:OK" {
		t.Fatalf("a failed push is retried on the next tick: %q", got)
	}
	s.mu.Lock()
	ok := s.kumaState.LastOK
	s.mu.Unlock()
	if !ok.Equal(c.Now()) {
		t.Fatal(ok)
	}
}

func TestServiceKumaMessageCountsOnlyAlarms(t *testing.T) {
	srv, rec := testServer(t)
	free := uint64(50)
	s, _ := newTestService(t, srv.URL, &free, &devs{})
	newID = seqIDs()
	defer func() { newID = randomID }()
	s.Center().Sync("backup:", map[string]model.AlarmCondition{
		"backup:a:failing": alarm("Backup of a is failing", "x"),
		"backup:b:failing": alarm("Backup of b is failing", "y"),
	})
	s.Center().Sync("stale:", map[string]model.AlarmCondition{"stale:X": {Severity: model.SeverityHint, Title: "x has not been seen"}})
	s.Center().AckAll()
	s.Tick(context.Background())
	got := rec.prefixed("kuma:")
	if len(got) != 1 || got[0] != "kuma:down:Backup of a is failing (+1 more)" {
		t.Fatalf("acknowledging changes nothing, hints are not counted: %q", got)
	}
}

func TestServiceKeepsStaleHintsWhenDevicesFail(t *testing.T) {
	srv, _ := testServer(t)
	free := uint64(50)
	old := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC)
	d := &devs{list: []model.SeenDevice{{Device: "LAP", Name: "lap", LastSeen: &old}}}
	s, _ := newTestService(t, srv.URL, &free, d)
	s.Tick(context.Background())
	d.list, d.err = nil, errors.New("syncthing is restarting")
	s.Tick(context.Background())
	if len(s.Center().Active()) != 1 {
		t.Fatal("a failed device listing must not resolve the hint")
	}
}

func TestServiceRecordsLastCheck(t *testing.T) {
	srv, _ := testServer(t)
	free := uint64(5)
	s, c := newTestService(t, srv.URL, &free, &devs{})
	s.Tick(context.Background())
	c.Advance(time.Minute)
	s.Tick(context.Background())
	a := s.Center().Active()
	if len(a) != 1 || !s.Center().LastCheck(a[0].Key).Equal(c.Now()) || !a[0].Raised.Equal(c.Now().Add(-time.Minute)) {
		t.Fatalf("%+v %v", a, s.Center().LastCheck(a[0].Key))
	}
}

func TestServiceDirAndFileModes(t *testing.T) {
	srv, _ := testServer(t)
	free := uint64(5)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "notify"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := serviceAt(t, dir, srv.URL, &free, &devs{}, newClock())
	s.Tick(context.Background())
	for p, want := range map[string]os.FileMode{
		filepath.Join(dir, "notify"):                 os.ModeDir | 0o700,
		filepath.Join(dir, "notify", "alarms.jsonl"): 0o600,
		filepath.Join(dir, "notify", "notify.json"):  0o600,
	} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode() != want {
			t.Errorf("%s: %v %v", p, fi.Mode(), err)
		}
	}
}

func TestServiceLoopTicksAtOnceAndStops(t *testing.T) {
	srv, rec := testServer(t)
	free := uint64(50)
	s, _ := newTestService(t, srv.URL, &free, &devs{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Loop(ctx, time.Hour); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for len(rec.prefixed("kuma:")) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(rec.prefixed("kuma:")) != 1 {
		t.Fatal("the loop checks once at start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Loop did not stop")
	}
}

// A broken notify.json must not stop the daemon: the service runs without
// channels, says why, raises an alarm and leaves the file alone.
func TestServiceBrokenConfigRunsDegraded(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "n")
	os.MkdirAll(dir, 0o700)
	bad := []byte(`{"ntfy": {"enabled": tru`)
	os.WriteFile(filepath.Join(dir, "notify.json"), bad, 0o600)
	free := uint64(50)
	s, err := NewService(Deps{Dir: dir, Now: newClock().Now, Log: quiet(),
		DiskPaths: func(context.Context) []string { return []string{"/data"} },
		StatDisk:  func(string) (Disk, error) { return Disk{Free: free, Total: 100, ID: "fs"}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	cerr := s.ConfigErr()
	if model.KindOf(cerr) != model.KindConflict || !strings.Contains(cerr.Error(), "notify.json is invalid") || !strings.Contains(cerr.Error(), "fix or move it") {
		t.Fatalf("%v", cerr)
	}
	if len(s.out.Channels()) != 0 {
		t.Fatal("no channels while degraded")
	}
	s.Tick(context.Background())
	a := s.Center().Active()
	if len(a) != 1 || a[0].Key != "notify:config-file" || a[0].Severity != model.SeverityAlarm || !strings.Contains(a[0].Text, "notify.json is invalid") {
		t.Fatalf("%+v", a)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "notify.json")); string(b) != string(bad) {
		t.Fatal("the broken file must stay as it is")
	}
	if s.AlarmAfter() != 6*time.Hour {
		t.Fatal("defaults while degraded")
	}
}

func TestServiceGoodConfigHasNoConfigErr(t *testing.T) {
	srv, _ := testServer(t)
	free := uint64(50)
	s, _ := newTestService(t, srv.URL, &free, &devs{})
	s.Tick(context.Background())
	if s.ConfigErr() != nil || len(s.Center().Active()) != 0 {
		t.Fatalf("%v %+v", s.ConfigErr(), s.Center().Active())
	}
}

// An unreadable alarms.jsonl must not stop the daemon or lose new alarms:
// it is moved aside and a fresh log is started.
func TestServiceUnreadableAlarmLogStartsFresh(t *testing.T) {
	srv, rec := testServer(t)
	dir, c, free := t.TempDir(), newClock(), uint64(5)
	logPath := filepath.Join(dir, "notify", "alarms.jsonl")
	if err := os.MkdirAll(logPath, 0o700); err != nil { // a directory cannot be read as a file
		t.Fatal(err)
	}
	s := serviceAt(t, dir, srv.URL, &free, &devs{}, c)
	s.Tick(context.Background())
	keys := map[string]string{}
	for _, a := range s.Center().Active() {
		keys[a.Key] = a.Severity
	}
	if keys["disk:fs"] != model.SeverityAlarm || keys["notify:alarm-log"] != model.SeverityHint || len(keys) != 2 {
		t.Fatalf("%v", keys)
	}
	if got := rec.prefixed("ntfy:"); len(got) != 2 {
		t.Fatalf("new alarms are still sent: %q", got)
	}
	aside, _ := filepath.Glob(logPath + ".unreadable-*")
	if len(aside) != 1 {
		t.Fatalf("moved aside: %v", aside)
	}
	b, err := os.ReadFile(logPath)
	if err != nil || !strings.Contains(string(b), `"key":"disk:fs"`) {
		t.Fatalf("new alarms are stored in a fresh log: %v %s", err, b)
	}
	// After a restart the log is fine again: nothing is sent twice and the
	// hint about the old log goes away.
	s = serviceAt(t, dir, srv.URL, &free, &devs{}, c)
	s.Tick(context.Background())
	if got := rec.prefixed("ntfy:"); len(got) != 2 {
		t.Fatalf("%q", got)
	}
	if a := s.Center().Active(); len(a) != 1 || a[0].Key != "disk:fs" {
		t.Fatalf("%+v", a)
	}
}

// A path whose statfs hangs (dead network mount) neither blocks the tick
// nor raises an alarm; while it hangs it is not asked again, and its last
// answer stands, so an alarm on it is not resolved by mistake.
func TestServiceDiskStatTimeout(t *testing.T) {
	srv, rec := testServer(t)
	free := uint64(5)
	s, _ := newTestService(t, srv.URL, &free, &devs{})
	s.statTimeout = 50 * time.Millisecond
	release := make(chan struct{})
	defer close(release)
	var calls atomic.Int32
	hang := false
	s.d.DiskPaths = func(context.Context) []string { return []string{"/data", "/net"} }
	s.d.StatDisk = func(p string) (Disk, error) {
		if p == "/net" {
			calls.Add(1)
			if hang {
				<-release
			}
			return Disk{Free: 1, Total: 100, ID: "net"}, nil
		}
		return Disk{Free: free, Total: 100, ID: "fs"}, nil
	}
	ctx := context.Background()
	s.Tick(ctx) // both low
	if n := len(s.Center().Active()); n != 2 {
		t.Fatalf("%d alarms", n)
	}
	hang = true
	ticks(t, s, 2)
	if n := len(s.Center().Active()); n != 2 {
		t.Fatalf("the alarm on the hung path must stand: %d", n)
	}
	if c := calls.Load(); c != 2 {
		t.Fatalf("a hung path is not asked again while it hangs: %d calls", c)
	}
	if got := rec.prefixed("kuma:"); len(got) != 1 {
		t.Fatalf("%q", got)
	}
}

// ticks runs n ticks and fails if they do not finish within 2 s.
func ticks(t *testing.T, s *Service, n int) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		for range n {
			s.Tick(context.Background())
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a hung statfs blocked the tick")
	}
}

func TestServiceDiskStatTimeoutNeverSeenIsNoAlarm(t *testing.T) {
	srv, _ := testServer(t)
	free := uint64(50)
	s, _ := newTestService(t, srv.URL, &free, &devs{})
	s.statTimeout = 20 * time.Millisecond
	release := make(chan struct{})
	defer close(release)
	s.d.StatDisk = func(string) (Disk, error) { <-release; return Disk{Free: 1, Total: 100, ID: "fs"}, nil }
	ticks(t, s, 1)
	if n := len(s.Center().Active()); n != 0 {
		t.Fatalf("a timed-out path is logged, not alarmed: %d", n)
	}
}

// notify.json with invalid values runs degraded like a parse error.
func TestServiceInvalidConfigValuesRunDegraded(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "n")
	cfg := DefaultConfig()
	cfg.DiskMinFreePct = 150
	if err := cfg.Save(filepath.Join(dir, "notify.json")); err != nil {
		t.Fatal(err)
	}
	s, err := NewService(Deps{Dir: dir, Now: newClock().Now, Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	if e := s.ConfigErr(); model.KindOf(e) != model.KindConflict || !strings.Contains(e.Error(), "notify.json is invalid") || !strings.Contains(e.Error(), "disk-min-free") {
		t.Fatalf("%v", e)
	}
	if s.snapshot().DiskMinFreePct != 10 {
		t.Fatal("the invalid values are not used")
	}
	s.Tick(context.Background())
	if a := s.Center().Active(); len(a) != 1 || a[0].Key != "notify:config-file" {
		t.Fatalf("%+v", a)
	}
}

// apply and Kuma pushes are serialized: a push never overlaps another one or
// a config change (Task 64 calls both from the API).
func TestServiceSerializesKumaAndApply(t *testing.T) {
	var inFlight, overlap atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if inFlight.Add(1) > 1 {
			overlap.Add(1)
		}
		time.Sleep(5 * time.Millisecond)
		inFlight.Add(-1)
		w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	free := uint64(50)
	s, _ := newTestService(t, srv.URL, &free, &devs{})
	cfg := s.snapshot()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { s.pushKuma(context.Background(), true) })
		wg.Go(func() { s.apply(cfg) })
	}
	wg.Wait()
	if overlap.Load() != 0 {
		t.Fatalf("%d overlapping pushes", overlap.Load())
	}
}

// A disk alarm from before a restart stands while its path has not answered
// yet (unknown is not resolved): no false recovery.
func TestServiceHungPathKeepsPersistedDiskAlarm(t *testing.T) {
	srv, rec := testServer(t)
	dir, c, free := t.TempDir(), newClock(), uint64(5)
	s := serviceAt(t, dir, srv.URL, &free, &devs{}, c)
	s.Tick(context.Background())
	if len(s.Center().Active()) != 1 {
		t.Fatal("alarm raised")
	}
	c.Advance(time.Minute)
	s = serviceAt(t, dir, srv.URL, &free, &devs{}, c)
	s.statTimeout = 20 * time.Millisecond
	release := make(chan struct{})
	defer close(release)
	s.d.StatDisk = func(string) (Disk, error) { <-release; return Disk{Free: 50, Total: 100, ID: "fs"}, nil }
	ticks(t, s, 2)
	if a := s.Center().Active(); len(a) != 1 || a[0].Key != "disk:fs" {
		t.Fatalf("the alarm must stand while the path does not answer: %+v", a)
	}
	for _, h := range rec.all() {
		if strings.Contains(h, "Resolved") || h == "kuma:up:OK" {
			t.Fatalf("false recovery: %q", rec.all())
		}
	}
}

// A config change never waits for a Kuma push in flight.
func TestServiceApplyDoesNotWaitForKuma(t *testing.T) {
	got, release := make(chan struct{}, 8), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- struct{}{}
		<-release
		w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	free := uint64(50)
	s, _ := newTestService(t, srv.URL, &free, &devs{})
	go s.pushKuma(context.Background(), true)
	<-got
	done := make(chan struct{})
	go func() { s.apply(s.snapshot()); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("apply waited for the Kuma push")
	}
}

// A notice is a one-off hint through the channels that take hints.
func TestNoticeGoesToHintChannels(t *testing.T) {
	s, err := NewService(Deps{Dir: t.TempDir(), Now: newClock().Now, Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	hints, alarms := &sink{name: "hints"}, &sink{name: "alarms"}
	s.out.SetRoutes([]Route{{Channel: hints, Kinds: []Kind{KindHint}}, {Channel: alarms, Kinds: []Kind{KindAlarm}}})
	s.Notice("Backup settings of p changed", "laptop changed keep_daily 7 → 14")
	s.out.Flush(context.Background())
	if len(hints.msgs) != 1 || hints.msgs[0].Kind != KindHint || hints.msgs[0].Title != "Backup settings of p changed" ||
		hints.msgs[0].Text != "laptop changed keep_daily 7 → 14" || len(alarms.msgs) != 0 {
		t.Fatalf("%+v %+v", hints.msgs, alarms.msgs)
	}
}
