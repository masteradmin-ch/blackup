package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// explorerFake is fake with answers for browse, the preview and the version
// list, and it records the whole requests.
type explorerFake struct {
	*fake
	level   int // 0: this daemon's
	states  model.StatesView
	pages   []model.BrowseView // by call
	browsed []model.BrowseRequest
	preview model.RestorePreview
	// previewErr fails the preview only, not the restore.
	previewErr error
	previews   []model.RestoreRequest
	restores   []model.RestoreRequest
	sum        model.RestoreSummary
	versions   model.VersionsView
}

func (e *explorerFake) Status(ctx context.Context) (model.StatusView, error) {
	s, err := e.fake.Status(ctx)
	if e.level != 0 {
		s.APILevel = e.level
	}
	return s, err
}
func (e *explorerFake) States(_ context.Context, r model.StatesRequest) (model.StatesView, error) {
	return e.states, e.rec(fmt.Sprintf("States:%s:%v", r.Pool, r.Refresh))
}
func (e *explorerFake) Browse(_ context.Context, r model.BrowseRequest) (model.BrowseView, error) {
	err := e.rec("Browse")
	e.browsed = append(e.browsed, r)
	var v model.BrowseView
	if len(e.pages) >= len(e.browsed) {
		v = e.pages[len(e.browsed)-1]
	}
	v.Dir, v.At = r.Dir, r.At
	return v, err
}
func (e *explorerFake) RestorePreview(_ context.Context, r model.RestoreRequest) (model.RestorePreview, error) {
	e.previews = append(e.previews, r)
	if err := e.rec("RestorePreview"); err != nil {
		return e.preview, err
	}
	return e.preview, e.previewErr
}
func (e *explorerFake) Restore(_ context.Context, r model.RestoreRequest) (model.RestoreSummary, error) {
	e.restores = append(e.restores, r)
	return e.sum, e.rec("Restore")
}
func (e *explorerFake) Versions(_ context.Context, r model.VersionsRequest) (model.VersionsView, error) {
	return e.versions, e.rec("Versions:" + r.Path)
}

// explore runs the CLI; answer is what is typed, terminal whether there is one.
func explore(e *explorerFake, terminal bool, answer string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Stdin: strings.NewReader(answer), IsTerminal: func() bool { return terminal },
		Connect: func() (api.Full, error) { return e, nil }}
	code := a.Run(args)
	return code, out.String(), errb.String()
}

func dec(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, time.Local)
}

func explorerStates() model.StatesView {
	return model.StatesView{States: []model.PoolState{
		{ID: "backup:p-3", Time: dec(20, 11, 5)},
		{ID: "backup:p-2", Time: dec(12, 3, 0)},
		{ID: "backup:p-1", Time: dec(5, 3, 0)},
	}, List: model.ListInfo{Origin: model.OriginOwn, Reachable: true}}
}

func TestBrowseNow(t *testing.T) {
	when := dec(19, 8, 0)
	e := &explorerFake{fake: &fake{}, states: explorerStates(), pages: []model.BrowseView{{More: true, Total: 6, Entries: []model.BrowseEntry{
		{Name: "docs", Path: "a/docs", Kind: model.KindDir, Files: 1, Mtime: dec(18, 9, 30), Status: model.StatusHere},
		{Name: "gone", Path: "a/gone", Kind: model.KindDir, Files: 3, Status: model.StatusDeleted},
		{Name: "a.txt", Path: "a/a.txt", Kind: model.KindFile, Size: 1024, Mtime: dec(18, 9, 30), Status: model.StatusDeleted, DeletedAt: &when},
	}}, {Total: 6, Entries: []model.BrowseEntry{
		{Name: "b.txt", Path: "a/b.txt", Kind: model.KindFile, Size: 5, Status: model.StatusDeleted, DeletedBefore: &when},
		{Name: "c\x1b.txt", Path: "a/c\x1b.txt", Kind: model.KindFile, Size: 5, Status: model.StatusMissing},
		{Name: "link", Path: "a/link", Kind: model.KindLink, Size: 4, Status: model.StatusHere},
	}}}}
	code, out, errs := explore(e, false, "", "pool", "browse", "projects", "a")
	if code != 0 || errs != "" {
		t.Fatalf("%d %q\n%s", code, errs, out)
	}
	if !slices.Equal(e.calls, []string{"Status", "States:projects:true", "Browse", "Browse"}) {
		t.Fatalf("the list is refreshed before it is looked into: %v", e.calls)
	}
	want := []model.BrowseRequest{{Pool: "projects", Dir: "a", Deleted: true}, {Pool: "projects", Dir: "a", Deleted: true, Offset: 3}}
	if !slices.Equal(e.browsed, want) {
		t.Fatalf("%+v", e.browsed)
	}
	var got []string
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		got = append(got, strings.Join(strings.Fields(l), " "))
	}
	lines := []string{"Now",
		"NAME CHANGED SIZE NOTE",
		"docs/ 2026-12-18 09:30 1 file",
		"gone/ - 3 files Deleted",
		"a.txt 2026-12-18 09:30 1.0 kB Deleted 2026-12-19 08:00",
		"b.txt - 5 B Deleted before 2026-12-19 08:00",
		`"c\x1b.txt" - 5 B Not on this device yet`,
		"link - link",
	}
	if !slices.Equal(got, lines) {
		t.Fatalf("%q", got)
	}
}

func TestBrowseAt(t *testing.T) {
	for _, c := range []struct{ at, id, head string }{
		{"2026-12-20 11:05", "backup:p-3", "State of 2026-12-20 11:05 (backup:p-3)"}, // at that time counts
		{"2026-12-20 11:04", "backup:p-2", "State of 2026-12-12 03:00 (backup:p-2)"},
	} {
		e := &explorerFake{fake: &fake{}, states: explorerStates()}
		code, out, errs := explore(e, false, "", "pool", "browse", "projects", "--at", c.at)
		if code != 0 || errs != "" || !strings.HasPrefix(out, c.head+"\n") || e.browsed[0].At != c.id || e.browsed[0].Dir != "" {
			t.Errorf("%s: %d %q %q %+v", c.at, code, out, errs, e.browsed)
		}
	}
	e := &explorerFake{fake: &fake{}, states: explorerStates()}
	code, _, errs := explore(e, false, "", "pool", "browse", "projects", "--at", "2026-12-01")
	if code != 2 || len(e.browsed) != 0 || !strings.Contains(errs, "the oldest is of 2026-12-05 03:00 (backup:p-1)") {
		t.Fatalf("%d %q", code, errs)
	}
	e = &explorerFake{fake: &fake{}, states: model.StatesView{List: model.ListInfo{Origin: model.OriginNone, Problem: model.ListNoHub}}}
	code, _, errs = explore(e, false, "", "pool", "browse", "projects", "--at", "2h")
	if code != 2 || len(e.browsed) != 0 || !strings.Contains(errs, "blackup backup remote set <hub>") || !strings.Contains(errs, "there is no state") {
		t.Fatalf("%d %q", code, errs)
	}
	e = &explorerFake{fake: &fake{}}
	if code, _, _ := explore(e, false, "", "pool", "browse", "projects", "--at", "soon"); code != 2 || len(e.calls) != 0 {
		t.Fatalf("%d %v", code, e.calls)
	}
}

// The time of a state is shown to the minute: typed like that, it means the
// whole minute.
func TestBrowseAtTheShownMinute(t *testing.T) {
	sec := func(s int) time.Time { return dec(20, 11, 5).Add(time.Duration(s) * time.Second) }
	states := model.StatesView{States: []model.PoolState{
		{ID: "backup:next", Time: sec(60)},
		{ID: "backup:later", Time: sec(50)},
		{ID: "backup:sooner", Time: sec(33)},
		{ID: "backup:old", Time: dec(12, 3, 0).Add(41 * time.Second)},
	}}
	for _, c := range []struct{ at, id string }{
		{"2026-12-20 11:05", "backup:later"},
		{"2026-12-20T11:05", "backup:later"},
		{"2026-12-12 03:00", "backup:old"},
		{sec(33).Format(time.RFC3339), "backup:sooner"}, // seconds are exact
		{sec(32).Format(time.RFC3339), "backup:old"},
		{"2026-12-20", "backup:old"}, // a date is its first moment
	} {
		e := &explorerFake{fake: &fake{}, states: states}
		if code, _, errs := explore(e, false, "", "pool", "browse", "projects", "--at", c.at); code != 0 || e.browsed[0].At != c.id {
			t.Errorf("%s: %d %q %+v", c.at, code, errs, e.browsed)
		}
	}
}

// restore --at reads a time the same way: it includes the whole minute, so what
// is shown as 11:05 is picked by "11:05", a file as a state.
func TestRestoreAtTheShownMinute(t *testing.T) {
	sec := func(s int) time.Time { return dec(20, 11, 5).Add(time.Duration(s) * time.Second) }
	end := dec(20, 11, 6).Add(-time.Nanosecond)
	const at = "2026-12-20 11:05"
	file := model.VersionsView{Kind: model.KindFile, Path: "a", Files: []model.FileVersion{
		{ID: "local:next", Source: model.SourceLocal, Mtime: sec(60)},
		{ID: "local:new", Source: model.SourceLocal, Mtime: sec(30)},
		{ID: "local:old", Source: model.SourceLocal, Mtime: dec(10, 0, 0)},
	}}
	restore := func(v model.VersionsView, at string, extra ...string) *explorerFake {
		t.Helper()
		e := &explorerFake{fake: &fake{}, versions: v, preview: model.RestorePreview{Fits: true, Reachable: true}}
		if code, _, errs := explore(e, false, "", append([]string{"pool", "restore", "projects", "a", "--at", at}, extra...)...); code != 0 {
			t.Fatalf("%v: %d %q", extra, code, errs)
		}
		return e
	}
	// every target: the daemon gets the end of the minute, or the version there
	for _, target := range [][]string{nil, {"--to", "/r"}, {"--in-place"}} {
		if r := restore(file, at, target...).restores[0]; r.At == nil || !r.At.Equal(end) {
			t.Errorf("%v: %v", target, r.At)
		}
	}
	if r := restore(file, at, "--beside", "--yes").restores[0]; r.Version != "local:new" {
		t.Errorf("beside: %+v", r)
	}
	if r := restore(file, at, "--dry-run").previews[0]; r.Version != "local:new" {
		t.Errorf("dry run: %+v", r)
	}
	// several paths: the daemon chooses, by the same time
	e := &explorerFake{fake: &fake{}}
	if code, _, _ := explore(e, false, "", "pool", "restore", "projects", "a", "b", "--at", at); code != 0 || !e.restores[0].At.Equal(end) {
		t.Errorf("several: %d %+v", code, e.restores)
	}
	// seconds are exact
	if r := restore(file, sec(29).Format(time.RFC3339)).restores[0]; !r.At.Equal(sec(29)) {
		t.Errorf("seconds: %v", r.At)
	}
	// a folder: browse and restore take the same state
	folder := model.VersionsView{Kind: model.KindDir, Path: "a", Points: []model.FolderPoint{
		{ID: "backup:shown", Source: model.SourceBackup, Time: sec(20)},
		{ID: "backup:old", Source: model.SourceBackup, Time: dec(12, 3, 0)},
	}}
	b := &explorerFake{fake: &fake{}, states: model.StatesView{States: []model.PoolState{{ID: "backup:shown", Time: sec(20)}, {ID: "backup:old", Time: dec(12, 3, 0)}}},
		pages: []model.BrowseView{{Entries: []model.BrowseEntry{{Name: "x", Path: "a/x"}}}}}
	if code, _, errs := explore(b, false, "", "pool", "browse", "projects", "a", "--at", at); code != 0 || b.browsed[0].At != "backup:shown" {
		t.Errorf("browse: %d %q %+v", code, errs, b.browsed)
	}
	if r := restore(folder, at, "--beside", "--yes").restores[0]; r.Version != "backup:shown" {
		t.Errorf("restore: %+v", r)
	}
}

// Times that look the same to the minute are told apart in the error.
func TestBrowseNoStateThatEarly(t *testing.T) {
	states := model.StatesView{States: []model.PoolState{{ID: "backup:p-1", Time: dec(5, 0, 0).Add(41 * time.Second)}}}
	for at, want := range map[string]string{
		"2026-12-05":                      "there is no state at or before 2026-12-05 00:00:00; the oldest is of 2026-12-05 00:00:41 (backup:p-1)",
		dec(5, 0, 0).Format(time.RFC3339): "there is no state at or before 2026-12-05 00:00:00; the oldest is of 2026-12-05 00:00:41 (backup:p-1)",
		"2026-12-04 23:00":                "there is no state at or before 2026-12-04 23:00; the oldest is of 2026-12-05 00:00 (backup:p-1)",
	} {
		e := &explorerFake{fake: &fake{}, states: states}
		if code, _, errs := explore(e, false, "", "pool", "browse", "projects", "--at", at); code != 2 || errs != "error: "+want+"\n" {
			t.Errorf("%s: %d %q", at, code, errs)
		}
	}
}

func TestRestoredNamesNotAllSkipped(t *testing.T) {
	var out strings.Builder
	printRestored(&out, model.RestoreSummary{Skipped: []string{"a: x", "b: y"}, SkippedTotal: 1002}, false)
	if !strings.HasSuffix(out.String(), "skipped: a: x\nskipped: b: y\nskipped: and 1000 more\n") {
		t.Fatal(out.String())
	}
}

func TestBrowseNoStateThatEarlyInTheSecond(t *testing.T) {
	e := &explorerFake{fake: &fake{}, states: model.StatesView{States: []model.PoolState{{ID: "backup:p-1", Time: dec(5, 0, 0).Add(250 * time.Millisecond)}}}}
	want := "error: there is no state at or before 2026-12-05 00:00:00; the oldest is of 2026-12-05 00:00:00.25 (backup:p-1)\n"
	if code, _, errs := explore(e, false, "", "pool", "browse", "projects", "--at", "2026-12-05"); code != 2 || errs != want {
		t.Errorf("%d %q", code, errs)
	}
}

// A folder of which nothing is known must not look like an empty one.
func TestBrowseUnknownFolder(t *testing.T) {
	parent := model.BrowseView{More: true, Entries: []model.BrowseEntry{{Name: "a", Path: "p/a", Kind: model.KindDir}}}
	next := model.BrowseView{Entries: []model.BrowseEntry{{Name: "empty", Path: "p/empty", Kind: model.KindDir}, {Name: "f", Path: "p/f", Kind: model.KindFile}}}
	ask := func(folder string, extra ...string) (*explorerFake, int, string, string) {
		e := &explorerFake{fake: &fake{}, states: explorerStates(), pages: []model.BrowseView{{}, parent, next}}
		code, out, errs := explore(e, false, "", append([]string{"pool", "browse", "projects", folder}, extra...)...)
		return e, code, out, errs
	}
	e, code, out, errs := ask("p/empty")
	if code != 0 || errs != "" || !strings.Contains(out, "Nothing here.") {
		t.Fatalf("empty: %d %q %q", code, out, errs)
	}
	want := []model.BrowseRequest{{Pool: "projects", Dir: "p/empty", Deleted: true}, {Pool: "projects", Dir: "p", Deleted: true}, {Pool: "projects", Dir: "p", Deleted: true, Offset: 1}}
	if !slices.Equal(e.browsed, want) {
		t.Fatalf("%+v", e.browsed)
	}
	if _, code, out, errs = ask("p/no"); code != 2 || out != "" || errs != "error: the folder p/no is not in this list; if it was just made, try again in a moment\n" {
		t.Fatalf("unknown: %d %q %q", code, out, errs)
	}
	if e, code, _, errs = ask("p/no", "--at", "2026-12-12 03:00"); code != 2 || !strings.Contains(errs, "there is no folder p/no in the state of 2026-12-12 03:00") || e.browsed[1].At != "backup:p-2" {
		t.Fatalf("unknown in a state: %d %q %+v", code, errs, e.browsed)
	}
	if _, code, _, errs = ask("p/f"); code != 2 || !strings.Contains(errs, "p/f is a file, not a folder") {
		t.Fatalf("a file: %d %q", code, errs)
	}
	if _, code, _, errs = ask("p/no", "--search", "x"); code != 2 || !strings.Contains(errs, "the folder p/no is not in this list") {
		t.Fatalf("search: %d %q", code, errs)
	}
	if _, code, _, errs = ask("p/no", "--json"); code != 2 {
		t.Fatalf("json: %d %q", code, errs)
	}
}

func TestBrowseSearch(t *testing.T) {
	e := &explorerFake{fake: &fake{}, states: explorerStates(), pages: []model.BrowseView{{More: true, Total: 250, Entries: []model.BrowseEntry{
		{Name: "x.txt", Path: "a/deep/x.txt", Kind: model.KindFile, Status: model.StatusHere},
		{Name: "xs", Path: "a/xs", Kind: model.KindDir, Status: model.StatusHere},
	}}}}
	code, out, errs := explore(e, false, "", "pool", "browse", "projects", "a", "--search", "x")
	if code != 0 || len(e.browsed) != 1 || e.browsed[0].Search != "x" || e.browsed[0].Dir != "a" {
		t.Fatalf("a search has no pages: %d %+v", code, e.browsed)
	}
	if !strings.Contains(out, "a/deep/x.txt") || !strings.Contains(out, "a/xs/") {
		t.Fatalf("hits are named by their path:\n%s", out)
	}
	if strings.Count(errs, "\n") != 1 || !strings.Contains(errs, "only the first 2 of 250 hits are shown") {
		t.Fatalf("%q", errs)
	}
	e = &explorerFake{fake: &fake{}}
	if _, out, _ := explore(e, false, "", "pool", "browse", "projects", "--search", "zz"); !strings.Contains(out, "Nothing found.") {
		t.Fatalf("%q", out)
	}
	if _, out, _ := explore(&explorerFake{fake: &fake{}}, false, "", "pool", "browse", "projects"); !strings.Contains(out, "Nothing here.") {
		t.Fatalf("%q", out)
	}
}

func TestBrowseJSON(t *testing.T) {
	e := &explorerFake{fake: &fake{}, states: explorerStates(), pages: []model.BrowseView{
		{More: true, Total: 2, Bytes: 7, Files: 2, Entries: []model.BrowseEntry{{Name: "a\x1b", Path: "a\x1b"}}},
		{Total: 2, Bytes: 7, Files: 2, Entries: []model.BrowseEntry{{Name: "b", Path: "b"}}},
	}}
	code, out, _ := explore(e, false, "", "--json", "pool", "browse", "projects")
	var v model.BrowseView
	if err := json.Unmarshal([]byte(out), &v); err != nil || code != 0 || len(v.Entries) != 2 || v.More || v.Total != 2 || v.Bytes != 7 || v.Entries[0].Name != "a\x1b" {
		t.Fatalf("%d %v\n%s", code, err, out)
	}
	_, out, _ = explore(&explorerFake{fake: &fake{}}, false, "", "--json", "pool", "browse", "projects")
	if !strings.Contains(out, `"entries": []`) {
		t.Fatal(out)
	}
}

func TestBrowseSaysWhatTheListLacks(t *testing.T) {
	asOf := dec(28, 18, 45)
	for _, c := range []struct {
		info model.ListInfo
		want []string
	}{
		{model.ListInfo{Origin: model.OriginNone, Problem: model.ListNoHub}, []string{"no hub is set up", "blackup backup remote set <hub>"}},
		{model.ListInfo{Origin: model.OriginNone, Problem: model.ListHubOld}, []string{"update blackup on the hub"}},
		{model.ListInfo{Origin: model.OriginHub, Problem: model.ListUnreachable, AsOf: asOf}, []string{"does not answer", "the list is from 2026-12-28 18:45"}},
		{model.ListInfo{Origin: model.OriginNone, Problem: model.ListSlow}, []string{"no answer in time", "there is no list of its versions yet"}},
		{model.ListInfo{Origin: model.OriginHub, Problem: model.ListTooLarge, AsOf: asOf}, []string{"too large", "blackup pool versions projects <path>", "2026-12-28 18:45"}},
		{model.ListInfo{Origin: model.OriginNone, Reachable: true, Problem: model.ListRefused}, []string{"refused", "log"}},
		{model.ListInfo{Origin: model.OriginNone, Reachable: true, Problem: model.ListBadAnswer}, []string{"cannot be read", "update blackup"}},
		{model.ListInfo{Origin: model.OriginHub, Reachable: true, Incomplete: true}, []string{"incomplete", "blackup pool versions projects <path>"}},
		{model.ListInfo{Origin: model.OriginOwn, Reachable: true, Incomplete: true}, []string{"incomplete", "blackup backup reindex projects"}},
		{model.ListInfo{Origin: model.OriginHub, Reachable: true}, nil},
		{model.ListInfo{Origin: model.OriginNone}, nil},
	} {
		e := &explorerFake{fake: &fake{}, states: model.StatesView{Pool: "projects", List: c.info}}
		code, _, errs := explore(e, false, "", "pool", "browse", "projects")
		if code != 0 || len(e.browsed) != 1 || strings.Count(errs, "\n") != min(len(c.want), 1) {
			t.Errorf("%+v: %d %q", c.info, code, errs)
		}
		for _, w := range c.want {
			if !strings.Contains(errs, w) {
				t.Errorf("%+v: %q lacks %q", c.info, errs, w)
			}
		}
	}
}

func TestOlderDaemonIsToldToRestart(t *testing.T) {
	for _, args := range [][]string{
		{"pool", "browse", "projects"},
		{"pool", "restore", "projects", "a.txt", "--version", "current", "--beside"},
		{"pool", "restore", "projects", "a.txt", "--at", "2h", "--beside", "--yes"},
		{"pool", "restore", "projects", "a.txt", "--version", "current", "--dry-run"},
	} {
		e := &explorerFake{fake: &fake{}, level: 5}
		code, _, errs := explore(e, false, "", args...)
		if code != 1 || errs != "error: the running daemon is older; restart it\n" || !slices.Equal(e.calls, []string{"Status"}) {
			t.Errorf("%v: %d %q %v", args, code, errs, e.calls)
		}
	}
	// what an older daemon can do is not asked about
	e := &explorerFake{fake: &fake{}, level: 5}
	if code, _, _ := explore(e, false, "", "pool", "restore", "projects", "a.txt", "--version", "current"); code != 0 || !slices.Equal(e.calls, []string{"Restore"}) {
		t.Fatalf("%d %v", code, e.calls)
	}
}

const copyPath = "/p/a_2026-12-20_10-41.txt"

func TestRestoreBeside(t *testing.T) {
	e := &explorerFake{fake: &fake{}, preview: model.RestorePreview{Bytes: 999_999_999},
		sum: model.RestoreSummary{Files: 1, Source: "backup:p-1", Target: copyPath}}
	code, out, errs := explore(e, false, "", "pool", "restore", "projects", "a.txt", "--version", "backup:p-1", "--beside")
	if code != 0 || errs != "" || !strings.Contains(out, "Copied next to the original: "+copyPath+"\n1 file, 0 folders, 0 links (0 B) from backup:p-1\n") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if r := e.restores[0]; !r.Beside || r.Version != "backup:p-1" || r.At != nil || r.InPlace || r.To != "" {
		t.Fatalf("%+v", r)
	}
	// a name with control characters, and nothing to copy
	e.sum = model.RestoreSummary{Target: "/p/a\x1b_1.txt"}
	if _, out, _ = explore(e, false, "", "pool", "restore", "projects", "a.txt", "--version", "backup:p-1", "--beside"); !strings.Contains(out, `"/p/a\x1b_1.txt"`) {
		t.Fatalf("%q", out)
	}
	e.sum = model.RestoreSummary{Skipped: []string{"a.txt: not in backup:p-1"}}
	if _, out, _ = explore(e, false, "", "pool", "restore", "projects", "a.txt", "--version", "backup:p-1", "--beside"); out != "No copy was made.\nskipped: a.txt: not in backup:p-1\n" {
		t.Fatalf("%q", out)
	}
}

func TestRestoreBesideRefusals(t *testing.T) {
	for _, args := range [][]string{
		{"a.txt", "--version", "current", "--beside", "--to", "/r"},
		{"a.txt", "--version", "current", "--beside", "--in-place"},
		{"a.txt", "b.txt", "--version", "current", "--beside"},
		{"a.txt", "--beside"},
	} {
		e := &explorerFake{fake: &fake{}}
		if code, _, _ := explore(e, true, "y\n", append([]string{"pool", "restore", "projects"}, args...)...); code != 2 || len(e.calls) != 0 {
			t.Errorf("%v: %d %v", args, code, e.calls)
		}
	}
}

func TestRestoreBesideAsksFromOneGigabyte(t *testing.T) {
	args := []string{"pool", "restore", "projects", "big", "--version", "backup:p-1", "--beside"}
	env := func() *explorerFake {
		return &explorerFake{fake: &fake{}, preview: model.RestorePreview{Bytes: 1_000_000_000, Fits: true, Reachable: true}, sum: model.RestoreSummary{Target: copyPath}}
	}
	e := env()
	code, _, errs := explore(e, false, "y\n", args...)
	if code != 2 || len(e.restores) != 0 || !strings.Contains(errs, "1.0 GB") || !strings.Contains(errs, "--yes") {
		t.Fatalf("no terminal: %d %q", code, errs)
	}
	for _, answer := range []string{"\n", "n\n", ""} {
		e = env()
		code, out, errs := explore(e, true, answer, args...)
		if code != 1 || len(e.restores) != 0 || out != "" || !strings.Contains(errs, "Copy 1.0 GB to every device of the pool? [y/N] ") || !strings.Contains(errs, "Aborted.") {
			t.Fatalf("%q: %d %q %q", answer, code, out, errs)
		}
	}
	e = env()
	if code, _, _ := explore(e, true, "y\n", args...); code != 0 || len(e.restores) != 1 || len(e.previews) != 1 || !e.previews[0].Beside {
		t.Fatalf("yes: %d %v", code, e.calls)
	}
	for _, terminal := range []bool{true, false} {
		e = env()
		if code, _, errs := explore(e, terminal, "", append(args, "--yes")...); code != 0 || errs != "" || len(e.restores) != 1 {
			t.Fatalf("--yes: %d %q", code, errs)
		}
	}
	// no question for other targets
	e = env()
	if code, _, errs := explore(e, false, "", "pool", "restore", "projects", "big", "--version", "backup:p-1", "--in-place", "--yes"); code != 0 || errs != "" || len(e.previews) != 0 {
		t.Fatalf("%d %q %v", code, errs, e.calls)
	}
}

// The size cannot always be told although the copy can be made, e.g. with a hub
// that does not list its versions.
func TestRestoreBesideOfUnknownSize(t *testing.T) {
	args := []string{"pool", "restore", "projects", "a", "--version", "backup:p-1", "--beside"}
	e := &explorerFake{fake: &fake{}, previewErr: model.Errorf(model.KindConflict, "no list"), sum: model.RestoreSummary{Target: copyPath}}
	code, _, errs := explore(e, true, "y\n", args...)
	if code != 2 || len(e.restores) != 0 || !strings.Contains(errs, "cannot tell how large the copy is (no list)") || !strings.Contains(errs, "--yes") {
		t.Fatalf("%d %q", code, errs)
	}
	if code, _, errs = explore(e, false, "", append(args, "--yes")...); code != 0 || len(e.restores) != 1 {
		t.Fatalf("%d %q", code, errs)
	}
	e.previewErr = model.Errorf(model.KindNotFound, "gone")
	if _, _, errs = explore(e, true, "", args...); errs != "error: gone\n" {
		t.Fatalf("%q", errs)
	}
}

func TestRestoreBesideThatCannotWork(t *testing.T) {
	args := []string{"pool", "restore", "projects", "big", "--version", "backup:p-1", "--beside"}
	for _, c := range []struct {
		v    model.RestorePreview
		want string
	}{
		{model.RestorePreview{Bytes: 2e9, FreeBytes: 1e9, Reachable: true}, "not enough free space for the copy: it has 2.0 GB, free are 1.0 GB"},
		{model.RestorePreview{Bytes: 2e9, FreeBytes: -1, Fits: true}, "the hub does not answer: the version cannot be fetched now"},
	} {
		for _, terminal := range []bool{true, false} {
			e := &explorerFake{fake: &fake{}, preview: c.v}
			code, _, errs := explore(e, terminal, "y\n", args...)
			if code != 2 || len(e.restores) != 0 || strings.Contains(errs, "[y/N]") || !strings.Contains(errs, c.want) {
				t.Errorf("%+v: %d %q", c.v, code, errs)
			}
		}
	}
}

// A dry run by time shows what the restore would take, so it asks like it.
func TestRestoreDryRunAt(t *testing.T) {
	env := func() *explorerFake {
		return &explorerFake{fake: &fake{}, preview: model.RestorePreview{Back: 1, Fits: true, Reachable: true},
			versions: model.VersionsView{Kind: model.KindFile, Path: "a", Files: []model.FileVersion{
				{ID: "current", Source: model.SourceCurrent, Mtime: dec(20, 0, 0)},
				{ID: "local:a~x", Source: model.SourceLocal, Mtime: dec(10, 0, 0)},
			}}}
	}
	args := func(at string, extra ...string) []string {
		return append([]string{"pool", "restore", "projects", "a", "--at", at, "--dry-run"}, extra...)
	}
	e := env()
	code, out, errs := explore(e, false, "", args("2026-12-12", "--in-place")...)
	if code != 0 || errs != "" || !strings.HasPrefix(out, "--at chooses local:a~x\n") || e.previews[0].Version != "local:a~x" || e.previews[0].At != nil {
		t.Fatalf("%d %q %q %+v", code, out, errs, e.previews)
	}
	e = env()
	code, out, errs = explore(e, false, "", append([]string{"--json"}, args("2026-12-12")...)...)
	var v model.RestorePreview
	if err := json.Unmarshal([]byte(out), &v); err != nil || code != 0 || errs != "--at chooses local:a~x\n" {
		t.Fatalf("%d %v %q %q", code, err, out, errs)
	}
	// the current file in place is no version that can be asked for: the daemon
	// gets the time and says what the restore would
	e = env()
	if code, out, _ = explore(e, false, "", args("2026-12-21", "--in-place")...); code != 0 || !strings.HasPrefix(out, "--at chooses current\n") || e.previews[0].At == nil || e.previews[0].Version != "" {
		t.Fatalf("%d %q %+v", code, out, e.previews)
	}
	// refused where the restore would be
	e = env()
	e.versions.HubUnknown = "the hub is not reachable"
	if code, _, errs = explore(e, false, "", args("2026-12-12")...); code != 2 || len(e.previews) != 0 || !strings.Contains(errs, "the hub is not reachable") {
		t.Fatalf("%d %q", code, errs)
	}
	// several paths: the daemon chooses, from this device's list
	e = env()
	code, out, errs = explore(e, false, "", "pool", "restore", "projects", "a", "b", "--at", "2026-12-12", "--dry-run")
	if code != 0 || errs != "" || !strings.HasPrefix(out, "For several paths, what --at chooses comes from the list on this device; the restore may choose differently.\n") ||
		e.previews[0].At == nil || slices.Contains(e.calls, "Versions:a") {
		t.Fatalf("%d %q %q %v", code, out, errs, e.calls)
	}
}

func TestRestoreDryRunFolders(t *testing.T) {
	args := []string{"pool", "restore", "projects", "d", "--version", "backup:p-1", "--dry-run", "--in-place"}
	for n, want := range map[int]string{1: "  1 folder comes back\n", 2: "  2 folders come back\n"} {
		e := &explorerFake{fake: &fake{}, preview: model.RestorePreview{Dirs: n, Fits: true, Reachable: true, InSync: true}}
		if _, out, _ := explore(e, false, "", args...); strings.Contains(out, "Nothing to do") || !strings.Contains(out, want) {
			t.Errorf("%d: %q", n, out)
		}
	}
	e := &explorerFake{fake: &fake{}, preview: model.RestorePreview{Dirs: 2, Fits: true, Reachable: true}}
	if _, out, _ := explore(e, false, "", "pool", "restore", "projects", "d", "--version", "backup:p-1", "--dry-run"); !strings.Contains(out, "  2 folders are created\n") {
		t.Fatalf("%q", out)
	}
}

func TestRestoreBesideAt(t *testing.T) {
	at := func(extra ...string) []string {
		return append([]string{"pool", "restore", "projects", "a.txt", "--at", "2026-12-12 12:00", "--beside"}, extra...)
	}
	e := &explorerFake{fake: &fake{}, sum: model.RestoreSummary{Target: copyPath}, versions: model.VersionsView{Kind: model.KindFile, Path: "a.txt", Files: []model.FileVersion{
		{ID: "current", Source: model.SourceCurrent, Mtime: dec(20, 0, 0)},
		{ID: "local:a~x.txt", Source: model.SourceLocal, Mtime: dec(10, 0, 0)},
	}}}
	code, _, errs := explore(e, false, "", at()...)
	if code != 0 || len(e.restores) != 1 || e.restores[0].Version != "local:a~x.txt" || e.restores[0].At != nil || !slices.Contains(e.calls, "Versions:a.txt") {
		t.Fatalf("%d %q %+v", code, errs, e.restores)
	}
	// also for the preview
	e.restores, e.previews = nil, nil
	if code, _, _ := explore(e, false, "", at("--dry-run")...); code != 0 || len(e.restores) != 0 || e.previews[0].Version != "local:a~x.txt" || e.previews[0].At != nil {
		t.Fatalf("%d %+v", code, e.previews)
	}
	e.versions.Files = e.versions.Files[:1]
	e.restores, e.previews = nil, nil
	code, _, errs = explore(e, false, "", at()...)
	if code != 2 || len(e.restores)+len(e.previews) != 0 || !strings.Contains(errs, "no version of a.txt at or before 2026-12-12 12:00\n") {
		t.Fatalf("%d %q", code, errs)
	}
	e.versions.HubUnknown = "the hub is not reachable, so \x1b"
	code, _, errs = explore(e, false, "", at()...)
	if code != 2 || len(e.restores) != 0 || !strings.Contains(errs, `"the hub is not reachable, so \x1b"`) {
		t.Fatalf("%d %q", code, errs)
	}
}

func TestRestoreDryRun(t *testing.T) {
	base := []string{"pool", "restore", "projects", "a", "--version", "backup:p-1", "--dry-run"}
	full := model.RestorePreview{Back: 2, Changed: 1, Unchanged: 4, Stay: 3, NewerKept: 5, Refused: 52, Reasons: []string{"a/l: leaves the pool", "a/\x1b: x"},
		Bytes: 2000, FreeBytes: 1000, Fits: false, Reachable: false, KeepVersionsS: 7 * 86400, Paused: true, Conflicts: 1}
	e := &explorerFake{fake: &fake{}, preview: full}
	code, out, errs := explore(e, false, "", append(base, "--in-place")...)
	want := `Nothing is written now. A restore would do this:
  2 files come back
  1 file gets its old content
  4 files are already the same
  3 files stay, although they did not exist then
  5 files have a newer kept version than the backup's (see their history)
  52 files cannot be restored:
    a/l: leaves the pool
    "a/\x1b: x"
    … and 50 more
Size: 2.0 kB (free: 1.0 kB)
There is not enough free space: the restore would be refused.
The hub does not answer: the version cannot be fetched now.
It applies on all devices. The current state is kept as an earlier version on this device for up to 7 days, shorter if the file changes often.
Syncing is paused: the other devices get the change when it is resumed.
This device is not in sync with the pool: another device may have newer files.
The pool has 1 conflict copy (blackup pool conflicts projects).
`
	if code != 0 || errs != "" || out != want {
		t.Fatalf("%d %q\n%s", code, errs, out)
	}
	if r := e.previews[0]; !r.InPlace || r.Beside || r.Version != "backup:p-1" || len(e.restores) != 0 {
		t.Fatalf("%+v %v", r, e.calls)
	}
	// kept versions that nothing cleans up: no time is named
	e.preview = model.RestorePreview{Changed: 1, Fits: true, Reachable: true, InSync: true, FreeBytes: -1}
	_, out, _ = explore(e, false, "", append(base, "--in-place")...)
	want = `Nothing is written now. A restore would do this:
  1 file gets its old content
Size: 0 B
It applies on all devices. The current state is kept as an earlier version on this device.
`
	if out != want {
		t.Fatal(out)
	}
	// nothing to do
	e.preview = model.RestorePreview{Unchanged: 1, Fits: true, Reachable: true, FreeBytes: 5, Paused: true}
	_, out, _ = explore(e, false, "", append(base, "--in-place")...)
	if out != "Nothing to do.\n  1 file is already the same\n" {
		t.Fatalf("%q", out)
	}
	// beside: the name; nothing about replacing, and no question whatever the size
	e.preview = model.RestorePreview{Back: 2, Bytes: 5_000_000_000, FreeBytes: -1, Fits: true, Reachable: true, Name: "a_\x1b", Paused: true}
	code, out, errs = explore(e, false, "", append(base, "--beside")...)
	want = `Nothing is written now. A restore would do this:
  2 files are written
Size: 5.0 GB
The copy would be called "a_\x1b".
`
	if code != 0 || errs != "" || out != want {
		t.Fatalf("%d %q\n%s", code, errs, out)
	}
	e.preview = model.RestorePreview{Refused: 1, Reasons: []string{"a: no"}, Fits: true, Reachable: true}
	if _, out, _ = explore(e, false, "", append(base, "--beside")...); !strings.Contains(out, "There would be no copy.") || !strings.Contains(out, "1 file cannot be restored:") {
		t.Fatalf("%q", out)
	}
	// an empty folder is still a copy
	e.preview = model.RestorePreview{Fits: true, Reachable: true, FreeBytes: -1, Name: "d_1"}
	if _, out, _ = explore(e, false, "", append(base, "--beside")...); strings.Contains(out, "Nothing to do") || !strings.Contains(out, "The copy would be called d_1.") {
		t.Fatalf("%q", out)
	}
	// the other targets
	e.preview, e.previews = model.RestorePreview{Back: 1, Fits: true, Reachable: true}, nil
	if code, out, _ = explore(e, false, "", append(base, "--to", "/r")...); code != 0 || !strings.Contains(out, "1 file is written") || e.previews[0].To != "/r" {
		t.Fatalf("%d %q", code, out)
	}
}

func TestRestoreDryRunJSON(t *testing.T) {
	e := &explorerFake{fake: &fake{}, preview: model.RestorePreview{Back: 1}}
	code, out, _ := explore(e, false, "", "--json", "pool", "restore", "projects", "a", "--version", "current", "--dry-run")
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil || code != 0 || v["back"] != 1.0 || v["reasons"] == nil || len(e.restores) != 0 {
		t.Fatalf("%d %v\n%s", code, err, out)
	}
}

func TestRestoreSaysWhatWasTheSame(t *testing.T) {
	e := &explorerFake{fake: &fake{}, sum: model.RestoreSummary{Unchanged: 2, Source: "current", Target: "/p"}}
	_, out, _ := explore(e, false, "", "pool", "restore", "projects", "a", "--version", "backup:p-1", "--in-place")
	if !strings.Contains(out, "2 files were already the same\n") {
		t.Fatal(out)
	}
	e.sum.Unchanged = 0
	if _, out, _ = explore(e, false, "", "pool", "restore", "projects", "a", "--version", "backup:p-1", "--in-place"); strings.Contains(out, "same") {
		t.Fatal(out)
	}
}

func TestExplorerHelp(t *testing.T) {
	_, out, _ := run(t, &fake{}, "pool", "browse", "--help")
	if !strings.Contains(out, "--at picks a backup") || !strings.Contains(out, "in names or paths") {
		t.Fatal(out)
	}
	if !strings.Contains(out, "counts that whole") {
		t.Fatal(out)
	}
	_, out, _ = run(t, &fake{}, "pool", "restore", "--help")
	if !strings.Contains(out, "counts that whole") {
		t.Error(out)
	}
	for _, w := range []string{"--beside", "--dry-run", "--yes", "changed time of each file"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in\n%s", w, out)
		}
	}
}

// A pool whose folder is not there: the reason, and no advice that does not help.
func TestPoolFolderMissing(t *testing.T) {
	missing := model.ErrorWithCode(model.KindConflict, model.CodePoolFolderMissing, "the pool folder /mnt/disk/docs is not there (disk not connected?)")
	for _, args := range [][]string{
		{"pool", "browse", "docs"},
		{"pool", "restore", "docs", "a", "--version", "backup:x", "--in-place", "--yes"},
		{"pool", "restore", "docs", "a", "--version", "backup:x", "--in-place", "--dry-run"},
		{"pool", "restore", "docs", "a", "--version", "backup:x", "--beside"},
	} {
		e := &explorerFake{fake: &fake{err: missing}, previewErr: missing}
		code, out, errOut := explore(e, true, "", args...)
		if code != 2 || out != "" || errOut != "error: "+missing.Error()+"\n" {
			t.Errorf("%q: %d %q %q", args, code, out, errOut)
		}
	}
}

// What was left out for its length has its own words, with no advice that
// cannot help; other gaps keep theirs.
func TestListProblemLeftOut(t *testing.T) {
	const long = "some paths are too long to be listed; the backup has them"
	for _, origin := range []string{model.OriginOwn, model.OriginHub} {
		l := model.ListInfo{Origin: origin, Incomplete: true, LeftOut: true}
		if got := listProblem("projects", l); got != long {
			t.Errorf("%s: %q", origin, got)
		}
		l.OtherGaps = true
		other := listProblem("projects", model.ListInfo{Origin: origin, Incomplete: true})
		if got := listProblem("projects", l); got != other+"; "+long {
			t.Errorf("%s, both: %q", origin, got)
		}
	}
	l := model.ListInfo{Origin: model.OriginHub, Problem: model.ListUnreachable, Incomplete: true, LeftOut: true}
	without := l
	without.LeftOut = false
	if got := listProblem("projects", l); got != listProblem("projects", without)+"; "+long {
		t.Errorf("%q", got)
	}
}
