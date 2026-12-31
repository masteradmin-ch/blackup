package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// Every condition of this package has a code from the list and the arguments
// that the list names. Those of the backup manager are checked in its tests.
func TestEveryConditionHasACode(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	long, short := now.Add(-48*time.Hour), now.Add(-time.Hour)
	all := map[string]model.AlarmCondition{}
	add := func(cs map[string]model.AlarmCondition) {
		if len(cs) != 1 {
			t.Fatalf("one condition expected: %+v", cs)
		}
		for k, c := range cs {
			all[k+" "+c.Title] = c
		}
	}
	add(DiskConditions("desktop", []string{"/"}, 10, nil, func(string) (Disk, error) { return Disk{Free: 1, Total: 100, ID: "fs"}, nil }))
	add(StaleConditions([]model.SeenDevice{{Device: "LAP", Name: "laptop", LastSeen: &long}}, map[string]int{"LAP": 86400}, now))
	add(PauseConditions("desktop", model.PauseView{Paused: true, Since: &long}, time.Time{}, nil, now))
	add(PauseConditions("desktop", model.PauseView{Change: model.PauseStarting}, short, nil, now))
	add(IgnoredConditions([]model.AsideSet{{PoolID: "p1", Pool: "projects", Folder: "/p/.stversions/.blackup-ignored/20261231-115229",
		Paths: []string{"House"}, At: now, Until: now.Add(7 * 24 * time.Hour)}}, now))
	add(newWith(t, func(dir string) { write(t, filepath.Join(dir, "notify.json"), "{broken") }).selfConds)
	add(newWith(t, func(dir string) { // cannot be read: is moved aside
		if err := os.Mkdir(filepath.Join(dir, "alarms.jsonl"), 0o700); err != nil {
			t.Fatal(err)
		}
	}).selfConds)
	// cannot be moved either
	s := newWith(t, func(string) {})
	s.selfConds = map[string]model.AlarmCondition{}
	s.openCenter("/dev/null/alarms.jsonl")
	add(s.selfConds)

	seen := map[string]bool{}
	for k, c := range all {
		want, ok := model.AlarmCodes[c.Code]
		if got := slices.Sorted(maps.Keys(c.Args)); !ok || !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("%s: code %q with %v, want %v", k, c.Code, got, want)
		}
		if seen[c.Code] {
			t.Errorf("%s: code %q is used twice", k, c.Code)
		}
		seen[c.Code] = true
	}
	for code := range model.AlarmCodes {
		if !seen[code] && !strings.HasPrefix(code, "backup-") {
			t.Errorf("nothing here has the code %q", code)
		}
	}
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

// newWith opens a service on a folder that prepare has filled.
func newWith(t *testing.T, prepare func(dir string)) *Service {
	t.Helper()
	dir := t.TempDir()
	prepare(dir)
	s, err := NewService(Deps{Dir: dir, DeviceName: "desktop", Now: newClock().Now, Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestConditionArgs(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	seen := now.Add(-30 * 24 * time.Hour)
	c := StaleConditions([]model.SeenDevice{{Device: "LAP", Name: "laptop", LastSeen: &seen}}, map[string]int{"LAP": 14 * 86400}, now)["stale:LAP"]
	if c.Args["device"] != "laptop" || c.Args["duration"] != "1209600" {
		t.Fatalf("%+v", c.Args)
	}
	stat := func(string) (Disk, error) { return Disk{Free: 1, Total: 100, ID: "fs"}, nil }
	if c := DiskConditions("", []string{"/"}, 10, nil, stat)["disk:fs"]; c.Code != model.AlarmDiskLow || len(c.Args) != 0 {
		t.Fatalf("without a device name: %+v", c)
	}
}

// An alarm that v0.8.0 raised gets its code from the next check, once, also
// one that only stays because it is there already.
func TestOldLogGetsCodes(t *testing.T) {
	dir := t.TempDir()
	at := `"raised":"2026-10-09T11:00:00Z"`
	old := `{"op":"raise","alarm":{"id":"aaaa0001","key":"pause:device","severity":"alarm","title":"Syncing on hub has been paused for over 24 hours","text":"x",` + at + `}}` + "\n" +
		`{"op":"raise","alarm":{"id":"aaaa0002","key":"disk:gone","severity":"alarm","title":"Low disk space on hub","text":"x",` + at + `}}` + "\n"
	path := filepath.Join(dir, "alarms.jsonl")
	write(t, path, old)
	s, err := NewService(Deps{Dir: dir, DeviceName: "hub", Now: newClock().Now, Log: quiet(),
		Pause:     func() model.PauseView { return model.PauseView{Change: model.PauseStarting} },
		DiskPaths: func(context.Context) []string { return []string{"/data"} },
		StatDisk:  func(string) (Disk, error) { return Disk{}, errNoAnswer }})
	if err != nil {
		t.Fatal(err)
	}
	if as := s.LocalAlarms(); len(as) != 2 || as[0].Code != "" || as[0].Args != nil {
		t.Fatalf("%+v", as)
	}
	s.Tick(context.Background())
	as := s.LocalAlarms()
	if len(as) != 2 || as[0].ID != "aaaa0001" || as[0].Code != model.AlarmPausedLong || as[0].Args["device"] != "hub" ||
		as[1].ID != "aaaa0002" || as[1].Code != model.AlarmDiskLow || as[1].Args["device"] != "hub" {
		t.Fatalf("%+v", as)
	}
	before, _ := os.ReadFile(path)
	s.Tick(context.Background())
	if after, _ := os.ReadFile(path); len(after) != len(before) {
		t.Fatalf("the second check wrote %q", after[len(before):])
	}
}

// oldAlarm and oldRecord are what v0.8.0 knows of a line of the alarm log.
type oldAlarm struct {
	ID       string    `json:"id"`
	Key      string    `json:"key"`
	Severity string    `json:"severity"`
	Title    string    `json:"title"`
	Text     string    `json:"text,omitempty"`
	PoolID   string    `json:"pool_id,omitempty"`
	Raised   time.Time `json:"raised"`
}

type oldRecord struct {
	Op    string    `json:"op"`
	Alarm *oldAlarm `json:"alarm,omitempty"`
	ID    string    `json:"id,omitempty"`
	At    time.Time `json:"at,omitzero"`
	Text  string    `json:"text,omitempty"`
}

// ignoredEnv is a service whose moved aside sets the test sets.
type ignoredEnv struct {
	dir, url string
	c        *clock
	sets     []model.AsideSet
	unknown  []string
	s        *Service
}

func (e *ignoredEnv) restart(t *testing.T) {
	t.Helper()
	free := uint64(50)
	e.s = serviceAt(t, e.dir, e.url, &free, &devs{}, e.c)
	e.s.d.Aside = func(context.Context) ([]model.AsideSet, []string) { return e.sets, e.unknown }
}

func (e *ignoredEnv) tick() {
	e.c.Advance(time.Minute)
	e.s.Tick(context.Background())
}

func (e *ignoredEnv) set(stamp string, paths ...string) model.AsideSet {
	at, _ := time.Parse("20060102-150405", stamp)
	return model.AsideSet{PoolID: "p1", Pool: "projects", Folder: "/home/u/projects/.stversions/.blackup-ignored/" + stamp,
		Paths: paths, At: at, Until: at.Add(7 * 24 * time.Hour)}
}

func TestIgnoredHint(t *testing.T) {
	srv, rec := testServer(t)
	e := &ignoredEnv{dir: t.TempDir(), url: srv.URL, c: newClock()}
	e.restart(t)
	one := func(what string) model.AlarmView {
		t.Helper()
		as := e.s.LocalAlarms()
		if len(as) != 1 {
			t.Fatalf("%s: %+v", what, as)
		}
		return as[0]
	}
	e.tick()
	if as := e.s.LocalAlarms(); len(as) != 0 {
		t.Fatalf("without a set: %+v", as)
	}

	first := e.set("20261008-120000", "House")
	e.sets = []model.AsideSet{first}
	e.tick()
	a := one("first set")
	until := first.Until.Local().Format("2006-01-02")
	if a.Key != "ignored:p1" || a.PoolID != "p1" || a.Severity != model.SeverityHint || a.Code != model.AlarmIgnoredKept ||
		a.Text != `"House" was deleted or renamed on another device. Files that are not synced were in it. They are kept here until `+until+`: `+first.Folder+`.` {
		t.Fatalf("%+v", a)
	}
	if want := map[string]string{"pool": "projects", "path": "House", "more": "0", "until": "2026-10-15T12:00:00Z", "folder": first.Folder}; !maps.Equal(a.Args, want) {
		t.Fatalf("args %v, want %v", a.Args, want)
	}
	// goes out like every hint; ntfy gets no path (security review L3)
	if got := rec.prefixed("ntfy:"); len(got) != 1 || !strings.Contains(got[0], "projects") || strings.Contains(got[0], "House") {
		t.Fatalf("%q", got)
	}

	if ok, err := e.s.Center().Ack(a.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	e.restart(t)
	e.tick()
	if b := one("restart"); b.ID != a.ID || b.Acked == nil || b.Code != a.Code || !maps.Equal(a.Args, b.Args) {
		t.Fatalf("%+v", b)
	}
	// more folders in the same set: the same hint
	e.sets[0].Paths = []string{"House", "Shed"}
	e.tick()
	if b := one("same set"); b.ID != a.ID || b.Acked == nil || b.Args["more"] != "1" || !strings.HasPrefix(b.Text, `"House" and 1 more were deleted`) {
		t.Fatalf("%+v", b)
	}
	// the days of the pool changed, but not the day in the text
	e.sets[0].Until = first.Until.Add(time.Second)
	e.tick()
	if b := one("other end"); b.ID != a.ID || b.Args["until"] != "2026-10-15T12:00:01Z" {
		t.Fatalf("%+v", b)
	}

	second := e.set("20261009-120000", "Garden")
	e.sets = []model.AsideSet{second, first}
	e.tick()
	b := one("second set")
	if b.ID == a.ID || b.Acked != nil || b.Args["path"] != "Garden" || len(rec.prefixed("ntfy:")) != 2 {
		t.Fatalf("%+v, sent %q", b, rec.all())
	}
	e.tick()
	if c := one("second set again"); c.ID != b.ID {
		t.Fatalf("%+v", c)
	}
	// the newer one is gone: the older one is no news
	if _, err := e.s.Center().Ack(b.ID); err != nil {
		t.Fatal(err)
	}
	e.sets = []model.AsideSet{first}
	e.tick()
	if c := one("older set"); c.ID != b.ID || c.Acked == nil || c.Args["path"] != "House" {
		t.Fatalf("%+v", c)
	}

	e.sets = nil
	e.tick()
	if as := e.s.LocalAlarms(); len(as) != 0 {
		t.Fatalf("after the sweep: %+v", as)
	}
	if got := rec.prefixed("ntfy:"); len(got) != 2 {
		t.Fatalf("a hint that goes is not sent: %q", got)
	}

	// v0.8.0 reads the log line by line
	raw, err := os.ReadFile(filepath.Join(e.dir, "notify", "alarms.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	ops := map[string]int{}
	for line := range strings.Lines(string(raw)) {
		var r oldRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		ops[r.Op]++
	}
	if ops["raise"] != 2 || ops["resolve"] != 2 || ops["ack"] != 2 {
		t.Fatalf("%v", ops)
	}
}

// The newest set of each pool, whatever the order, and names that anybody in
// the pool may have chosen.
func TestIgnoredConditions(t *testing.T) {
	e := &ignoredEnv{}
	old, evil := e.set("20261008-120000", "Old"), e.set("20261009-120000", "a\r\nb\x1b[31m\u202e\u2028\u2029"+strings.Repeat("ä", 2000), "c", "d")
	evil.More = 4
	evil.Folder = "/home/u/x\ny/" + strings.Repeat("漢", 1000) + "/20261009-120000"
	other := e.set("20261001-120000")
	other.PoolID = "p2"
	got := IgnoredConditions([]model.AsideSet{old, evil, other}, evil.At)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	c := got["ignored:p1"]
	if !strings.HasPrefix(c.Args["path"], "a??b?[31m???ä") || !strings.HasSuffix(c.Args["path"], "ä…") || c.Args["more"] != "6" {
		t.Fatalf("%q", c.Args)
	}
	if strings.ContainsAny(c.Title+c.Text, "\r\n\x1b\u202e\u2028\u2029") || !strings.Contains(c.Text, "and 6 more were") {
		t.Fatalf("%q", c.Text)
	}
	// a line of a mail holds at most 998 bytes, and no character is cut in two
	if text := IgnoredOnHub(c.Text); len(text) >= 998 || !utf8.ValidString(text) || strings.Contains(text, "\ufffd") {
		t.Fatalf("%d bytes: %q", len(text), text)
	}
	if c.Args["folder"] != evil.Folder { // it is opened, so it stays exact
		t.Fatalf("%q", c.Args["folder"])
	}
	// A path that has room is shown whole: people copy it from the terminal.
	long := e.set("20261009-120000", "House")
	long.Folder = "/home/u/" + strings.Repeat("long folder/", 50) + "20261009-120000"
	c = IgnoredConditions([]model.AsideSet{long}, long.At)["ignored:p1"]
	if text := IgnoredOnHub(c.Text); !strings.Contains(text, ": "+long.Folder+".") || len(text) >= 998 {
		t.Fatalf("%d bytes: %q", len(text), text)
	}
	if c := got["ignored:p2"]; !strings.HasPrefix(c.Text, "Something was deleted") || c.Args["path"] != "" || c.Args["more"] != "0" {
		t.Fatalf("no names known: %+v", c)
	}
}

// A look at the sets that does not end stops neither the other checks nor
// the hints.
func TestIgnoredHintWhileTheDiskHangs(t *testing.T) {
	srv, rec := testServer(t)
	e := &ignoredEnv{dir: t.TempDir(), url: srv.URL, c: newClock()}
	e.sets = []model.AsideSet{e.set("20261008-120000", "House")}
	e.restart(t)
	e.tick()
	hang, calls := make(chan struct{}), atomic.Int32{}
	defer close(hang)
	e.s.d.Aside = func(context.Context) ([]model.AsideSet, []string) { calls.Add(1); <-hang; return nil, nil }
	e.s.statTimeout = 10 * time.Millisecond
	e.tick()
	e.tick()
	if as := e.s.LocalAlarms(); len(as) != 1 || calls.Load() != 1 {
		t.Fatalf("%d calls, %+v", calls.Load(), as)
	}
	if len(rec.prefixed("kuma:")) == 0 {
		t.Fatal("no push")
	}
}

func TestTargetCodes(t *testing.T) {
	s := newWith(t, func(string) {})
	st, err := s.NotifyStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"ntfy": model.TargetNoTopic, "mail": model.TargetNotSetUp, "kuma": model.TargetNotSetUp}; !maps.Equal(st.TargetCodes, want) {
		t.Fatalf("%v, want %v", st.TargetCodes, want)
	}
	cfg := DefaultConfig()
	// the window takes the server from before " (", see targetText in gui/src/lib/alarmText.ts
	cfg.Ntfy.URL = "https://ntfy.example.org"
	if got, want := targets(cfg)["ntfy"], "https://ntfy.example.org (no topic yet)"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
	cfg.Ntfy.TopicFile, cfg.Mail.Host, cfg.Kuma.PushURLFile = "/t", "mail.example.org", "/p"
	if got := targetCodes(cfg); len(got) != 0 {
		t.Fatalf("all set up: %v", got)
	}
}

// Alarms of a hub with and without codes; the older one lists the same alarm.
func TestHubAlarmsWithAndWithoutCodes(t *testing.T) {
	alarm := model.AlarmView{ID: "aaaa0001", Key: "backup:p1:failing", Severity: model.SeverityAlarm, Title: "Backup of projects is failing", Text: "x", PoolID: "p1",
		Code: model.AlarmBackupFailing, Args: map[string]string{"pool": "projects"}}
	b, _ := json.Marshal(model.NotifyStatusView{Alarms: []model.AlarmView{alarm}})
	var old struct {
		Alarms []oldAlarm `json:"alarms"`
	}
	if err := json.Unmarshal(b, &old); err != nil || len(old.Alarms) != 1 || old.Alarms[0].Title != alarm.Title || old.Alarms[0].Text != "x" {
		t.Fatalf("v0.8.0 reads %+v, %v", old, err)
	}
	fromOld, _ := json.Marshal(old)
	for name, c := range map[string]struct {
		answer []byte
		code   string
	}{"v0.8.1": {b, model.AlarmBackupFailing}, "v0.8.0": {fromOld, ""}} {
		var v model.NotifyStatusView
		if err := json.Unmarshal(c.answer, &v); err != nil {
			t.Fatal(name, err)
		}
		if as := onHub(v.Alarms); len(as) != 1 || as[0].Code != c.code || as[0].Title != alarm.Title || !as[0].OnHub {
			t.Fatalf("%s: %+v", name, as)
		}
	}
}

// hintEnv has one acknowledged hint, about the set of 20261008.
func hintEnv(t *testing.T) (e *ignoredEnv, rec *recorder, hint func() model.AlarmView) {
	t.Helper()
	srv, rec := testServer(t)
	e = &ignoredEnv{dir: t.TempDir(), url: srv.URL, c: newClock()}
	e.sets = []model.AsideSet{e.set("20261008-120000", "House")}
	e.restart(t)
	e.tick()
	hint = func() model.AlarmView {
		t.Helper()
		as := e.s.LocalAlarms()
		if len(as) != 1 {
			t.Fatalf("%+v", as)
		}
		return as[0]
	}
	if ok, err := e.s.Center().Ack(hint().ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	return e, rec, hint
}

// A program goes on writing into a deleted folder: a new set every few minutes, but
// one message a day.
func TestIgnoredHintSameFolderAgain(t *testing.T) {
	e, rec, hint := hintEnv(t)
	first := hint()
	sent := func() int { return len(rec.prefixed("ntfy:")) }
	add := func(paths ...string) model.AsideSet {
		t.Helper()
		e.c.Advance(10 * time.Minute)
		s := e.set(e.c.Now().UTC().Format("20060102-150405"), paths...)
		e.sets = append([]model.AsideSet{s}, e.sets...)
		e.tick()
		return s
	}
	for range 20 {
		s := add("House")
		if b := hint(); b.ID != first.ID || b.Acked == nil || b.Args["folder"] != s.Folder || b.Args["until"] != s.Until.UTC().Format(time.RFC3339) ||
			!strings.Contains(b.Text, s.Folder) || sent() != 1 {
			t.Fatalf("%+v, %d sent", b, sent())
		}
	}
	e.restart(t)
	add("House")
	if b := hint(); b.ID != first.ID || b.Acked == nil {
		t.Fatalf("after a restart: %+v", b)
	}
	// the newest one is deleted by hand
	e.sets = e.sets[1:]
	e.tick()
	if b := hint(); b.ID != first.ID || b.Acked == nil {
		t.Fatalf("an older one: %+v", b)
	}

	// another folder is news, but not again when the two take turns
	add("Garden")
	garden := hint()
	if garden.ID == first.ID || garden.Acked != nil || garden.Args["path"] != "Garden" || sent() != 2 {
		t.Fatalf("%+v, %d sent", garden, sent())
	}
	for _, paths := range [][]string{{"House"}, {"Garden", "House"}, {"Garden"}} {
		add(paths...)
		if b := hint(); b.ID != garden.ID || b.Args["path"] != paths[0] || sent() != 2 {
			t.Fatalf("%q: %+v, %d sent", paths, b, sent())
		}
	}
	add("Garden", "Shed")
	if b := hint(); b.ID == garden.ID || sent() != 3 {
		t.Fatalf("a new one beside a known one: %+v", b)
	}

	// a day after the last message
	last := hint()
	e.c.Advance(23 * time.Hour)
	add("Shed")
	if b := hint(); b.ID != last.ID {
		t.Fatalf("within a day: %+v", b)
	}
	e.c.Advance(time.Hour)
	e.tick()
	if b := hint(); b.ID != last.ID {
		t.Fatalf("nothing new: %+v", b)
	}
	add("Shed")
	if b := hint(); b.ID == last.ID || b.Acked != nil || sent() != 4 {
		t.Fatalf("a day later: %+v, %d sent", b, sent())
	}

	// v0.8.0 reads every line
	raw, err := os.ReadFile(filepath.Join(e.dir, "notify", "alarms.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(raw)) {
		var r oldRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil || !slices.Contains([]string{"raise", "update", "resolve", "ack", "notified"}, r.Op) {
			t.Fatalf("%q: %v", line, err)
		}
	}
}

// While the folder of a pool is away its hint stays, read or not.
func TestIgnoredHintWhileThePoolIsAway(t *testing.T) {
	e, rec, hint := hintEnv(t)
	a, sets := hint(), e.sets
	e.sets, e.unknown = nil, []string{"p1", "p2"}
	e.tick()
	if b := hint(); b.ID != a.ID || b.Acked == nil || b.Text != a.Text || !maps.Equal(b.Args, a.Args) {
		t.Fatalf("away: %+v", b)
	}
	e.sets, e.unknown = sets, nil
	e.tick()
	if b := hint(); b.ID != a.ID || b.Acked == nil || len(rec.prefixed("ntfy:")) != 1 {
		t.Fatalf("back: %+v", b)
	}
	// only a part could be read, but that has news
	e.sets, e.unknown = []model.AsideSet{e.set("20261009-110000", "Garden")}, []string{"p1"}
	e.tick()
	if b := hint(); b.ID == a.ID || b.Args["path"] != "Garden" {
		t.Fatalf("news: %+v", b)
	}
	// and only the older one, which is none
	b := hint()
	e.sets = sets
	e.tick()
	if c := hint(); c.ID != b.ID || c.Args["path"] != "Garden" {
		t.Fatalf("a part: %+v", c)
	}
	e.sets, e.unknown = nil, nil
	e.tick()
	if as := e.s.LocalAlarms(); len(as) != 0 {
		t.Fatalf("%+v", as)
	}
}

// v0.8.0 rewrites its log now and then, without what it does not know.
func TestIgnoredHintFromARewrittenLog(t *testing.T) {
	e, rec, hint := hintEnv(t)
	a := hint()
	line := `{"op":"snapshot","alarm":{"id":"` + a.ID + `","key":"ignored:p1","severity":"hint","title":"t","text":"x","pool_id":"p1","raised":"2026-10-09T12:01:00Z","acked":"2026-10-09T12:01:00Z"}}`
	write(t, filepath.Join(e.dir, "notify", "alarms.jsonl"), line+"\n")
	e.restart(t)
	if b := hint(); b.Args != nil || b.Text != "x" {
		t.Fatalf("%+v", b)
	}
	sent := len(rec.prefixed("ntfy:")) // the rewritten log no longer says what was sent
	e.tick()
	if b := hint(); b.ID != a.ID || b.Acked == nil || b.Code != a.Code || b.Text != a.Text || !maps.Equal(b.Args, a.Args) || len(rec.prefixed("ntfy:")) > sent+1 {
		t.Fatalf("%+v", b)
	}
}

// A set made while the clock was ahead does not hide the later ones.
func TestIgnoredHintWithASetFromTheFuture(t *testing.T) {
	e, rec, hint := hintEnv(t)
	first := e.sets[0]
	right := e.c.Now()
	e.c.t = right.Add(90 * 24 * time.Hour)
	future := e.set(e.c.Now().Format("20060102-150405"), "Future")
	e.sets = []model.AsideSet{future, first}
	e.tick()
	f := hint()
	if f.Args["path"] != "Future" {
		t.Fatalf("%+v", f)
	}
	if _, err := e.s.Center().Ack(f.ID); err != nil {
		t.Fatal(err)
	}
	e.c.t = right
	e.tick()
	if b := hint(); b.ID != f.ID || b.Acked == nil || b.Args["path"] != "House" { // was told before
		t.Fatalf("clock right again: %+v", b)
	}
	next := e.set(e.c.Now().Format("20060102-150405"), "Garden")
	e.sets = []model.AsideSet{future, next, first}
	e.tick()
	b := hint()
	if b.ID == f.ID || b.Acked != nil || b.Args["path"] != "Garden" || len(rec.prefixed("ntfy:")) != 3 {
		t.Fatalf("a new set: %+v", b)
	}
	if got := IgnoredConditions([]model.AsideSet{future}, right)["ignored:p1"]; got.Args["path"] != "Future" {
		t.Fatalf("the only one: %+v", got)
	}
}

// A daemon that stops says nothing about a disk.
func TestAsideSetsLog(t *testing.T) {
	for name, stop := range map[string]bool{"stops": true, "hangs": false} {
		var log bytes.Buffer
		s := newWith(t, func(string) {})
		s.d.Log, s.statTimeout = slog.New(slog.NewTextHandler(&log, nil)), 10*time.Millisecond
		hang := make(chan struct{})
		s.d.Aside = func(context.Context) ([]model.AsideSet, []string) { <-hang; return nil, nil }
		ctx, cancel := context.WithCancel(context.Background())
		if stop {
			cancel()
		}
		s.syncIgnored(ctx)
		cancel()
		close(hang)
		if got := strings.Contains(log.String(), "hanging"); got == stop {
			t.Errorf("%s: %q", name, log.String())
		}
	}
}
