package versions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// copyEnv is a client whose hub is the service of an env, which has two
// archives and one kept version.
type copyEnv struct {
	hub    *env
	deps   Deps
	s      *Service
	pool   model.BackupPool // on the client
	now    time.Time
	mu     sync.Mutex // protects calls and answer: fetches run on their own
	calls  []model.RemoteRequest
	answer func(ctx context.Context, req model.RemoteRequest, w io.Writer) error // nil: the hub's own
}

// A restore by a version's ID does not ask for a list, however the path is
// written.
func TestRestoreByVersionAsksForNoList(t *testing.T) {
	e := newCopyEnv(t)
	nfd, nfc := "Mu\u0308ller.txt", "M\u00fcller.txt"
	write(t, e.hub.pool, nfd, "m", e.hub.clock)
	e.addArchive()
	e.ask(t)
	e.calls = nil
	e.answer = func(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
		if req.Op != "export" {
			t.Errorf("asked for %+v", req)
		}
		return e.hub.s.ServeExport(ctx, req.Pool, req.Version, req.Paths, w)
	}
	for _, name := range []string{nfc, nfd} {
		to := filepath.Join(t.TempDir(), "out")
		sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{name}, Version: "backup:a3", To: to})
		if err != nil || sum.Files != 1 || read(t, filepath.Join(to, nfd)) != "m" {
			t.Fatalf("%q: %+v %v", name, sum, err)
		}
	}
	if len(e.calls) != 2 {
		t.Fatalf("%+v", e.calls)
	}

	// Without a list here, or with an older hub, the hub is asked as before.
	e = newCopyEnv(t)
	write(t, e.hub.pool, nfd, "m", e.hub.clock)
	e.addArchive()
	e.answer = func(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
		if req.Op == "export" {
			return e.hub.s.ServeExport(ctx, req.Pool, req.Version, req.Paths, w)
		}
		v, err := e.hub.s.ServeVersions(ctx, req.Pool, req.Path)
		if err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(v)
	}
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{nfc}, Version: "backup:a3", To: to})
	if err != nil || sum.Files != 1 || read(t, filepath.Join(to, nfd)) != "m" {
		t.Fatalf("%+v %v", sum, err)
	}
}

func newCopyEnv(t *testing.T) *copyEnv {
	t.Helper()
	e := &copyEnv{hub: newEnv(t), pool: model.BackupPool{ID: pid, Name: "projects", Path: newPool(t), Member: true},
		now: time.Date(2026, 12, 28, 18, 45, 0, 0, time.UTC)}
	state := t.TempDir()
	key := filepath.Join(state, "key")
	os.WriteFile(key, nil, 0o600)
	e.deps = Deps{Pools: pools{e.pool.Path}, RemoteDir: filepath.Join(state, "remote"), CatalogueDir: filepath.Join(state, "catalogue"),
		KeyFile: key, Now: func() time.Time { return e.now }}
	e.restart(t)
	mustSet(t, e.s, "hub")
	return e
}

// restart is a new start of the daemon: only the files are left.
func (e *copyEnv) restart(t *testing.T) {
	t.Helper()
	if e.s != nil {
		e.s.Close()
	}
	e.s = NewService(e.deps)
	t.Cleanup(e.s.Close)
	e.s.hub = func(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
		if e.s.remoteTarget() == "" {
			return ErrNoHub
		}
		e.mu.Lock()
		e.calls = append(e.calls, req)
		answer := e.answer
		e.mu.Unlock()
		if answer != nil {
			return answer(ctx, req, w)
		}
		return e.serve(ctx, req, w)
	}
}

func (e *copyEnv) serve(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
	a, err := e.hub.s.ServeCatalogue(ctx, req.Pool, req.Revision)
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(a)
}

// says makes the hub answer req with edit's changes to the true answer.
func (e *copyEnv) says(edit func(a *model.CatalogueAnswer)) {
	e.answer = func(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
		a, err := e.hub.s.ServeCatalogue(ctx, req.Pool, req.Revision)
		if err != nil {
			return err
		}
		edit(&a)
		return json.NewEncoder(w).Encode(a)
	}
}

func (e *copyEnv) fails(err error) {
	e.answer = func(context.Context, model.RemoteRequest, io.Writer) error { return err }
}

func (e *copyEnv) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.calls)
}

func (e *copyEnv) last() model.RemoteRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls[len(e.calls)-1]
}

func (e *copyEnv) file(id string) string { return filepath.Join(e.deps.CatalogueDir, id+".json") }

// know is what the device knows without asking.
func (e *copyEnv) know(t *testing.T) listing {
	t.Helper()
	n := e.count()
	l, err := e.s.listing(context.Background(), e.pool, false)
	if err != nil {
		t.Fatal(err)
	}
	if e.count() != n {
		t.Fatal("asked the hub without a refresh")
	}
	return l
}

// ask is a refresh a minute later.
func (e *copyEnv) ask(t *testing.T) listing {
	t.Helper()
	e.now = e.now.Add(time.Minute)
	l, err := e.s.listing(context.Background(), e.pool, true)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// check compares l with the hub's catalogue as it was with that many archives.
func check(t *testing.T, l listing, states, hubKept int, want model.ListInfo) {
	t.Helper()
	n := 0
	if l.cat != nil {
		n = len(l.cat.States)
	}
	if n != states || len(l.hub) != hubKept || l.hub == nil || l.info != want {
		t.Fatalf("%d states, %d kept on the hub, %+v; want %d, %d, %+v", n, len(l.hub), l.info, states, hubKept, want)
	}
}

// The archives a1 and a2 of newEnv, and a3 of addArchive.
var (
	atA2 = time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	atA3 = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
)

func (e *copyEnv) addArchive() {
	e.hub.fake.Create(context.Background(), repo, "a3", e.hub.pool)
}

func fromHub(asOf time.Time, problem string) model.ListInfo {
	return model.ListInfo{Origin: model.OriginHub, AsOf: asOf, Reachable: problem != model.ListUnreachable && problem != model.ListSlow, Problem: problem}
}

func TestHubCopy(t *testing.T) {
	e := newCopyEnv(t)
	check(t, e.know(t), 0, 0, model.ListInfo{Origin: model.OriginNone})

	l := e.ask(t)
	check(t, l, 2, 1, fromHub(atA2, ""))
	if l.hub[0].ID != "hub:a~20261009-100000.txt" {
		t.Fatalf("%+v", l.hub)
	}
	if r := e.last(); r.Op != "catalogue" || r.Pool != pid || r.Revision != "" {
		t.Fatalf("%+v", r)
	}
	fi, err := os.Stat(e.file(pid))
	di, derr := os.Stat(e.deps.CatalogueDir)
	if err != nil || derr != nil || fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Fatalf("%v %v %v %v", fi, err, di, derr)
	}

	// unchanged: the same catalogue, but the kept versions of now
	write(t, e.hub.pool, ".stversions/sub/x~20261009-110000", "x3", e.hub.clock)
	same := e.ask(t)
	check(t, same, 2, 2, fromHub(atA2, ""))
	if same.cat != l.cat || e.last().Revision != l.cat.Revision() {
		t.Fatalf("not kept in memory, or asked with %q", e.last().Revision)
	}
	if e.know(t).cat != same.cat {
		t.Fatal("not kept in memory")
	}

	e.addArchive()
	check(t, e.ask(t), 3, 2, fromHub(atA3, ""))

	// gone: what is known stays, also over a restart
	e.fails(fmt.Errorf("%w: timed out", model.ErrHubUnreachable))
	check(t, e.ask(t), 3, 2, fromHub(atA3, model.ListUnreachable))
	check(t, e.know(t), 3, 2, fromHub(atA3, model.ListUnreachable))
	e.restart(t)
	want := fromHub(atA3, "")
	want.Reachable = false // not asked yet
	check(t, e.know(t), 3, 2, want)
	check(t, e.ask(t), 3, 2, fromHub(atA3, model.ListUnreachable))

	e.answer = nil
	check(t, e.ask(t), 3, 2, fromHub(atA3, ""))
	if e.last().Revision == "" {
		t.Error("the copy from the disk was fetched again")
	}
}

// Only the kept versions changed: they too must survive a restart.
func TestHubCopyStoresKeptVersions(t *testing.T) {
	e := newCopyEnv(t)
	e.ask(t)
	write(t, e.hub.pool, ".stversions/sub/x~20261009-110000", "x3", e.hub.clock)
	e.ask(t)
	e.restart(t)
	if l := e.know(t); len(l.hub) != 2 || l.cat == nil {
		t.Fatalf("%+v", l.hub)
	}
	before, err := os.Stat(e.file(pid))
	if err != nil {
		t.Fatal(err)
	}
	e.ask(t)
	if after, err := os.Stat(e.file(pid)); err != nil || !os.SameFile(before, after) {
		t.Errorf("written again although nothing changed (%v)", err)
	}
}

func TestHubCopyDamaged(t *testing.T) {
	e := newCopyEnv(t)
	e.ask(t)
	good, err := os.ReadFile(e.file(pid))
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(good, &stored); err != nil {
		t.Fatal(err)
	}
	edited := func(edit func(a map[string]any)) []byte {
		var c map[string]any
		json.Unmarshal(good, &c)
		edit(c["answer"].(map[string]any))
		b, _ := json.Marshal(c)
		return b
	}
	for name, b := range map[string][]byte{
		"empty":          {},
		"cut off":        good[:len(good)/2],
		"other JSON":     []byte(`[1]`),
		"null":           []byte(`null`),
		"no answer":      []byte(`{"hub":"hub"}`),
		"without data":   edited(func(a map[string]any) { delete(a, "data") }),
		"broken data":    edited(func(a map[string]any) { a["data"] = "AAAA" }),
		"unclean path":   edited(func(a map[string]any) { a["kept"].([]any)[0].(map[string]any)["path"] = "../a.txt" }),
		"says unchanged": edited(func(a map[string]any) { a["unchanged"] = true; delete(a, "data") }),
		"of another hub": []byte(strings.Replace(string(good), `"hub":"hub"`, `"hub":"other"`, 1)),
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(e.file(pid), b, 0o600); err != nil {
				t.Fatal(err)
			}
			e.restart(t)
			check(t, e.know(t), 0, 0, model.ListInfo{Origin: model.OriginNone})
			check(t, e.ask(t), 2, 1, fromHub(atA2, ""))
			if e.last().Revision != "" {
				t.Error("asked with the revision of a damaged copy")
			}
			e.restart(t)
			if e.know(t).cat == nil {
				t.Error("not replaced")
			}
		})
	}
	t.Run("too large", func(t *testing.T) {
		old := maxCopyFile
		maxCopyFile = int64(len(good)) - 1
		t.Cleanup(func() { maxCopyFile = old })
		os.WriteFile(e.file(pid), good, 0o600)
		e.restart(t)
		check(t, e.know(t), 0, 0, model.ListInfo{Origin: model.OriginNone})
	})
	t.Run("a folder", func(t *testing.T) {
		os.Remove(e.file(pid))
		os.Mkdir(e.file(pid), 0o700)
		e.restart(t)
		check(t, e.know(t), 0, 0, model.ListInfo{Origin: model.OriginNone})
		check(t, e.ask(t), 2, 1, fromHub(atA2, "")) // cannot be stored, but serves
	})
}

func TestHubCopyBadAnswer(t *testing.T) {
	kept := func(edit func(v *model.KeptVersion)) func(a *model.CatalogueAnswer) {
		return func(a *model.CatalogueAnswer) { edit(&a.Kept[0]) }
	}
	raw := func(s string) func(e *copyEnv) {
		return func(e *copyEnv) {
			e.answer = func(_ context.Context, _ model.RemoteRequest, w io.Writer) error {
				_, err := io.WriteString(w, s)
				return err
			}
		}
	}
	const one = `{"id":"hub:a~20261009-100000.txt","path":"a.txt","stored":"2026-10-09T10:00:00Z","mtime":"2026-10-09T10:00:00Z","size":1,"exists":true}`
	for name, tc := range map[string]struct {
		edit func(a *model.CatalogueAnswer)
		set  func(e *copyEnv)
		want string
	}{
		"broken data":         {edit: func(a *model.CatalogueAnswer) { a.Data = slices.Clone(a.Data); a.Data[len(a.Data)/2] ^= 0xff }},
		"no data":             {edit: func(a *model.CatalogueAnswer) { a.Data = nil }},
		"other revision":      {edit: func(a *model.CatalogueAnswer) { a.Revision = "0123456789abcdef" }},
		"data, no revision":   {edit: func(a *model.CatalogueAnswer) { a.Revision = "" }},
		"unchanged, but not":  {edit: func(a *model.CatalogueAnswer) { a.Unchanged, a.Data = true, nil }},
		"unchanged with data": {edit: func(a *model.CatalogueAnswer) { a.Unchanged = true }},
		"path leaves":         {edit: kept(func(v *model.KeptVersion) { v.Path = "../a.txt" })},
		"path not clean":      {edit: kept(func(v *model.KeptVersion) { v.Path = "./a.txt" })},
		"absolute path":       {edit: kept(func(v *model.KeptVersion) { v.Path = "/a.txt" })},
		"no path":             {edit: kept(func(v *model.KeptVersion) { v.Path = "" })},
		"internal path": {edit: kept(func(v *model.KeptVersion) {
			v.Path, v.ID = ".stversions/a.txt", "hub:.stversions/a~20261009-100000.txt"
		})},
		"NUL":            {edit: kept(func(v *model.KeptVersion) { v.Path, v.ID = "a\x00.txt", "hub:a\x00~20261009-100000.txt" })},
		"local ID":       {edit: kept(func(v *model.KeptVersion) { v.ID = "local:a~20261009-100000.txt" })},
		"no ID":          {edit: kept(func(v *model.KeptVersion) { v.ID = "" })},
		"ID not clean":   {edit: kept(func(v *model.KeptVersion) { v.ID = "hub:./a~20261009-100000.txt" })},
		"no time in ID":  {edit: kept(func(v *model.KeptVersion) { v.ID = "hub:a.txt" })},
		"ID of another":  {edit: kept(func(v *model.KeptVersion) { v.ID = "hub:b~20261009-100000.txt" })},
		"ID elsewhere":   {edit: kept(func(v *model.KeptVersion) { v.ID = "hub:sub/a~20261009-100000.txt" })},
		"name of a copy": {edit: kept(func(v *model.KeptVersion) { v.Name = "../../x" })},
		"negative size":  {edit: kept(func(v *model.KeptVersion) { v.Size = -1 })},
		"year 10000":     {set: raw(`{"revision":"","unchanged":false,"kept":[` + strings.Replace(one, `"mtime":"2026-10-09T10:00:00Z"`, `"mtime":"9999-12-31T23:00:00-05:00"`, 1) + `]}`)},
		"second is bad":  {set: raw(`{"revision":"","unchanged":false,"kept":[` + one + `,{}]}`)},
		"kept no list":   {set: raw(`{"revision":"","unchanged":false,"kept":{}}`)},
		"no JSON":        {set: raw(`TAR…`)},
		"empty":          {set: raw(``)},
		"null":           {set: raw(`null`)},
		"more after it":  {set: raw(`{"revision":"","unchanged":false,"kept":[]} x`)},
		"too long": {want: model.ListTooLarge, set: func(e *copyEnv) {
			e.answer = func(_ context.Context, _ model.RemoteRequest, w io.Writer) error {
				_, err := w.Write(make([]byte, MaxHubAnswer+1))
				return fmt.Errorf("receiving from the hub: %w", err)
			}
		}},
		"hub says too large": {want: model.ListTooLarge, set: func(e *copyEnv) {
			e.fails(model.ErrorWithCode(model.KindUsage, model.CodeTooLarge, "hub: the list of this pool's versions is too large"))
		}},
		"too many folders": {want: model.ListTooLarge, set: func(e *copyEnv) {
			e.says(func(a *model.CatalogueAnswer) {
				old := maxServedFolders
				t.Cleanup(func() { maxServedFolders = old })
				maxServedFolders = 1
				a.Kept = []model.KeptVersion{keptOn("a/b/c", 1, 0, 1, true)}
			})
		}},
		"too many": {want: model.ListTooLarge, set: func(e *copyEnv) {
			e.says(func(a *model.CatalogueAnswer) { a.Kept = slices.Repeat(a.Kept, maxServedKept+1) })
		}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			e.ask(t)
			before := read(t, e.file(pid))
			e.addArchive() // so that data comes
			if tc.edit != nil {
				e.says(tc.edit)
			} else {
				tc.set(e)
			}
			want := fromHub(atA2, model.ListBadAnswer)
			if tc.want != "" {
				want.Problem = tc.want
			}
			check(t, e.ask(t), 2, 1, want)
			if read(t, e.file(pid)) != before {
				t.Error("the copy on disk changed")
			}
			e.answer = nil
			check(t, e.ask(t), 3, 1, fromHub(atA3, ""))
		})
	}
}

// Whatever Kept lists passes the check.
func TestHubCopyTakesAllThatIsKept(t *testing.T) {
	e := newCopyEnv(t)
	for _, name := range []string{"a.sync-conflict-20261008-100000-ABCDEFG~20261009-090000.txt", "~20261009-090000.txt", "noext~20261009-090000",
		"sub/deep/a~20261001-000000~20261009-090000.txt", "new\nline~20261009-090000", "Ä~20261009-090000", ".stignore~20261009-090000", "bad\xff~20261009-090000"} {
		write(t, e.hub.pool, ".stversions/"+name, "x", e.hub.clock)
	}
	want := mustKept(t, e.hub.pool, model.SourceHub)
	e.says(func(a *model.CatalogueAnswer) { slices.Reverse(a.Kept) }) // the order is not trusted either
	l := e.ask(t)
	check(t, l, 2, 9, fromHub(atA2, ""))
	for i := range want {
		want[i].ID, want[i].Path = strings.ToValidUTF8(want[i].ID, "\ufffd"), strings.ToValidUTF8(want[i].Path, "\ufffd")
	}
	if !slices.Equal(byID(slices.Clone(l.hub)), byID(want)) {
		t.Fatalf("got  %+v\nwant %+v", l.hub, want)
	}
	if !slices.IsSortedFunc(l.hub, func(a, b model.KeptVersion) int { return strings.Compare(a.Path, b.Path) }) {
		t.Errorf("not in order: %+v", l.hub)
	}
	if !slices.ContainsFunc(l.hub, func(v model.KeptVersion) bool { return v.Name != "" && v.Path == "a.txt" }) {
		t.Error("no version of a conflict copy")
	}
}

func TestHubCopyIncomplete(t *testing.T) {
	e := newCopyEnv(t)
	incomplete := func(want bool) {
		t.Helper()
		if l := e.ask(t); l.info.Incomplete != want || l.info.Problem != "" {
			t.Fatalf("%+v, want incomplete %v", l.info, want)
		}
	}
	incomplete(false)
	e.says(func(a *model.CatalogueAnswer) { a.KeptIncomplete = true })
	incomplete(true)
	e.restart(t)
	if !e.know(t).info.Incomplete {
		t.Error("forgotten over a restart")
	}
	e.says(func(a *model.CatalogueAnswer) {
		c, err := e.hub.s.d.Backup.Catalogue(pid)
		if err != nil {
			t.Error(err)
			return
		}
		c.Incomplete = true
		data, err := catalogue.Encode(c)
		if err != nil {
			t.Error(err)
		}
		a.Data, a.Revision, a.Unchanged = data, c.Revision(), false
	})
	incomplete(true)
	e.answer = nil
	incomplete(false)
	write(t, e.pool.Path, ".stversions/locked/x~20261009-110000", "x", e.now)
	lock(t, filepath.Join(e.pool.Path, ".stversions", "locked"))
	incomplete(true)
}

func TestHubCopyProblems(t *testing.T) {
	refused := func(msg string) error { return model.Errorf(model.KindUsage, "hub: %s", msg) }
	noField := refused(`malformed request: json: unknown field "revision"`)
	noOp := refused(`operation "catalogue" is not allowed`)
	for name, tc := range map[string]struct {
		err  error
		info string // the hub's version, "" if it does not tell
		want string
	}{
		"old, field":          {noField, "v0.7.0", model.ListHubOld},
		"old, operation":      {noOp, "v0.7.0", model.ListHubOld},
		"version unknown":     {noField, "", model.ListHubOld},
		"development build":   {noOp, "v0.7.0-12-gabcdef0", model.ListHubOld},
		"new, but refuses":    {noOp, "v0.8.0", model.ListRefused},
		"info unreachable":    {noOp, "unreachable", model.ListUnreachable},
		"info fails":          {noOp, "error", model.ListHubOld},
		"not a member":        {refused("this device is not a member of that pool"), "v0.8.0", model.ListRefused},
		"busy":                {errors.New("hub: the hub is busy"), "v0.8.0", model.ListRefused},
		"old, for other ends": {refused("this device is not a member of that pool"), "v0.7.0", model.ListRefused},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			e.answer = func(_ context.Context, req model.RemoteRequest, w io.Writer) error {
				if req.Op != "info" {
					return tc.err
				}
				switch tc.info {
				case "":
					return refused(`operation "info" is not allowed`)
				case "unreachable":
					return fmt.Errorf("%w: timed out", model.ErrHubUnreachable)
				case "error":
					return errors.New("hub: broken")
				}
				return json.NewEncoder(w).Encode(model.HubInfoView{Version: tc.info})
			}
			check(t, e.ask(t), 0, 0, model.ListInfo{Origin: model.OriginNone, Reachable: tc.want != model.ListUnreachable, Problem: tc.want})
		})
	}
	t.Run("no hub", func(t *testing.T) {
		e := newCopyEnv(t)
		if err := e.s.RemoteClear(context.Background()); err != nil {
			t.Fatal(err)
		}
		none := model.ListInfo{Origin: model.OriginNone, Problem: model.ListNoHub}
		check(t, e.ask(t), 0, 0, none)
		check(t, e.know(t), 0, 0, none)
	})
	t.Run("slow", func(t *testing.T) {
		old := hubListTimeout
		hubListTimeout = 20 * time.Millisecond
		t.Cleanup(func() { hubListTimeout = old })
		e := newCopyEnv(t)
		e.answer = func(ctx context.Context, _ model.RemoteRequest, _ io.Writer) error {
			<-ctx.Done()
			return fmt.Errorf("%w: no answer in time (%w)", model.ErrHubUnreachable, ctx.Err())
		}
		check(t, e.ask(t), 0, 0, model.ListInfo{Origin: model.OriginNone, Problem: model.ListSlow})
	})
	t.Run("hub without a backup", func(t *testing.T) {
		e := newCopyEnv(t)
		e.ask(t)
		e.hub.s.d.Backup = nil
		none := model.ListInfo{Origin: model.OriginNone, Reachable: true}
		check(t, e.ask(t), 0, 1, none)
		check(t, e.ask(t), 0, 1, none)
		e.restart(t)
		none.Reachable = false
		check(t, e.know(t), 0, 1, none)
	})
}

func TestListingOfOwnBackup(t *testing.T) {
	e := newCopyEnv(t)
	e.s.d.Backup = archives{e.hub.fake}
	check(t, e.ask(t), 2, 0, model.ListInfo{Origin: model.OriginOwn, AsOf: atA2, Reachable: true})
	if e.count() != 0 {
		t.Error("asked the hub")
	}
	broken := errors.New("broken")
	e.s.d.Backup = failing{archives{e.hub.fake}, broken}
	if _, err := e.s.listing(context.Background(), e.pool, true); !errors.Is(err, broken) {
		t.Fatal(err)
	}
}

func TestHubCopyAfterChangeOfHub(t *testing.T) {
	ctx := context.Background()
	set := func(target string) func(t *testing.T, e *copyEnv) {
		return func(t *testing.T, e *copyEnv) { mustSet(t, e.s, target) }
	}
	files := func(t *testing.T, e *copyEnv) int {
		t.Helper()
		es, err := os.ReadDir(e.deps.CatalogueDir)
		if err != nil {
			t.Fatal(err)
		}
		return len(es)
	}
	t.Run("another", func(t *testing.T) {
		e := newCopyEnv(t)
		e.ask(t)
		set("other")(t, e)
		if n := files(t, e); n != 0 {
			t.Errorf("%d copies left", n)
		}
		check(t, e.know(t), 0, 0, model.ListInfo{Origin: model.OriginNone})
		// not a minute later: the new hub has not been asked yet
		if l, err := e.s.listing(ctx, e.pool, true); err != nil || l.cat == nil || e.last().Revision != "" {
			t.Fatalf("%+v %v", l.info, err)
		}
	})
	t.Run("none", func(t *testing.T) {
		e := newCopyEnv(t)
		e.ask(t)
		if err := e.s.RemoteClear(ctx); err != nil {
			t.Fatal(err)
		}
		if n := files(t, e); n != 0 {
			t.Errorf("%d copies left", n)
		}
		// one that could not be deleted then goes the next time
		os.WriteFile(e.file(pid), nil, 0o600)
		if err := e.s.RemoteClear(ctx); err != nil || files(t, e) != 0 {
			t.Errorf("%d copies left, %v", files(t, e), err)
		}
	})
	t.Run("the same", func(t *testing.T) {
		e := newCopyEnv(t)
		e.ask(t)
		set("hub")(t, e)
		if files(t, e) != 1 || e.know(t).cat == nil {
			t.Error("the copy is gone")
		}
	})
	t.Run("copies cannot be deleted", func(t *testing.T) {
		e := newCopyEnv(t)
		e.ask(t)
		os.Chmod(e.deps.CatalogueDir, 0o500)
		t.Cleanup(func() { os.Chmod(e.deps.CatalogueDir, 0o700) })
		if os.WriteFile(filepath.Join(e.deps.CatalogueDir, "x"), nil, 0o600) == nil {
			t.Skip("runs as root")
		}
		set("other")(t, e)
		check(t, e.know(t), 0, 0, model.ListInfo{Origin: model.OriginNone})
		e.restart(t)
		check(t, e.know(t), 0, 0, model.ListInfo{Origin: model.OriginNone})
	})
	t.Run("remote.json edited by hand", func(t *testing.T) {
		e := newCopyEnv(t)
		e.ask(t)
		os.WriteFile(e.s.remotePath(), []byte(`{"target":"other"}`), 0o600)
		check(t, e.know(t), 0, 0, model.ListInfo{Origin: model.OriginNone})
	})
	for name, change := range map[string]func(t *testing.T, e *copyEnv){
		"while asking": set("other"),
		"by hand while asking": func(_ *testing.T, e *copyEnv) {
			os.WriteFile(e.s.remotePath(), []byte(`{"target":"other"}`), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			e.answer = func(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
				change(t, e)
				return e.serve(ctx, req, w)
			}
			check(t, e.ask(t), 0, 0, model.ListInfo{Origin: model.OriginNone})
			if _, err := os.Stat(e.file(pid)); err == nil {
				t.Error("the old hub's answer was stored")
			}
		})
	}
}

func TestRefreshOnceAMinute(t *testing.T) {
	for name, err := range map[string]error{"answered": nil, "failed": fmt.Errorf("%w: timed out", model.ErrHubUnreachable)} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			if err != nil {
				e.fails(err)
			}
			refresh := func(p model.BackupPool, want int) {
				t.Helper()
				l, lerr := e.s.listing(context.Background(), p, true)
				if lerr != nil || (l.info.Problem == "") != (err == nil) || e.count() != want {
					t.Fatalf("%+v %v, %d calls, want %d", l.info, lerr, e.count(), want)
				}
			}
			refresh(e.pool, 1)
			refresh(e.pool, 1)
			e.now = e.now.Add(time.Minute - time.Second)
			refresh(e.pool, 1)
			e.now = e.now.Add(time.Second)
			refresh(e.pool, 2)
			e.now = e.now.Add(-time.Hour) // the clock was set back
			refresh(e.pool, 3)
			if err != nil { // the env's hub knows one pool only
				other := e.pool
				other.ID = "bcdefgh234567777"
				refresh(other, 4)
			}
		})
	}
}

func TestConcurrentRefresh(t *testing.T) {
	e := newCopyEnv(t)
	asked, release := make(chan struct{}), make(chan struct{})
	e.answer = func(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
		close(asked) // a second call would panic
		<-release
		if err := ctx.Err(); err != nil {
			return err
		}
		return e.serve(ctx, req, w)
	}
	type result struct {
		l   listing
		err error
	}
	call := func(ctx context.Context) chan result {
		c := make(chan result, 1)
		go func() {
			l, err := e.s.listing(ctx, e.pool, true)
			c <- result{l, err}
		}()
		return c
	}
	ctx, cancel := context.WithCancel(context.Background())
	first := call(ctx)
	<-asked
	var others []chan result
	for range 5 {
		others = append(others, call(context.Background()))
	}
	// what is known comes at once meanwhile
	check(t, e.know(t), 0, 0, model.ListInfo{Origin: model.OriginNone})
	cancel()
	if r := <-first; !errors.Is(r.err, context.Canceled) {
		t.Fatalf("%+v", r)
	}
	close(release)
	for _, c := range others {
		r := <-c
		if r.err != nil {
			t.Fatal(r.err)
		}
		check(t, r.l, 2, 1, fromHub(atA2, ""))
	}
	if e.count() != 1 {
		t.Fatalf("%d calls", e.count())
	}
}

// Closing ends a request to the hub and lets nobody wait; it leaves no result.
func TestCloseEndsRefresh(t *testing.T) {
	e := newCopyEnv(t)
	asked := make(chan struct{})
	e.answer = func(ctx context.Context, _ model.RemoteRequest, _ io.Writer) error {
		close(asked)
		<-ctx.Done()
		return fmt.Errorf("%w: %w", model.ErrHubUnreachable, ctx.Err())
	}
	done := make(chan listing, 1)
	go func() { l, _ := e.s.listing(context.Background(), e.pool, true); done <- l }()
	<-asked
	e.s.Close()
	check(t, <-done, 0, 0, model.ListInfo{Origin: model.OriginNone})
	e.ask(t)
	if e.count() != 1 {
		t.Error("asked after Close")
	}
}

func TestSweep(t *testing.T) {
	const other, joined = "bcdefgh234567777", "cdefgh2345677772"
	e := newCopyEnv(t)
	e.ask(t)
	b, err := os.ReadFile(e.file(pid))
	if err != nil {
		t.Fatal(err)
	}
	stay := []string{e.file(joined), filepath.Join(e.deps.CatalogueDir, "notes.txt")}
	temp := filepath.Join(e.deps.CatalogueDir, "."+pid+".json.tmp-123")
	for _, p := range append([]string{e.file(other), temp}, stay...) {
		os.WriteFile(p, b, 0o600)
	}
	there := func(p string) bool { _, err := os.Stat(p); return err == nil }

	e.s.SweepCopies([]string{joined})
	if there(e.file(pid)) || there(e.file(other)) || there(temp) || !there(stay[0]) || !there(stay[1]) {
		es, _ := os.ReadDir(e.deps.CatalogueDir)
		t.Fatalf("%v", es)
	}
	check(t, e.know(t), 0, 0, model.ListInfo{Origin: model.OriginNone})
}

// The answer arrives when the pool has just been left.
func TestSweepWhileAsking(t *testing.T) {
	e := newCopyEnv(t)
	e.answer = func(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
		e.s.SweepCopies(nil)
		return e.serve(ctx, req, w)
	}
	e.ask(t)
	if _, err := os.Stat(e.file(pid)); err == nil {
		t.Error("stored for a pool this device has left")
	}
}

// Copies of an earlier hub that could not be deleted when it was changed, or
// remote.json was edited by hand.
func TestSweepAfterChangeOfHub(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(e *copyEnv) error
		stays  bool
	}{
		"same":    {func(*copyEnv) error { return nil }, true},
		"another": {func(e *copyEnv) error { return os.WriteFile(e.s.remotePath(), []byte(`{"target":"other"}`), 0o600) }, false},
		"none":    {func(e *copyEnv) error { return os.Remove(e.s.remotePath()) }, false},
		"unknown": {func(e *copyEnv) error { // for the moment: it cannot be read
			if err := os.Remove(e.s.remotePath()); err != nil {
				return err
			}
			return os.Mkdir(e.s.remotePath(), 0o700)
		}, true},
		"damaged": {func(e *copyEnv) error { return os.WriteFile(e.file(pid), []byte(`{"hub":`), 0o600) }, false},
	} {
		for _, when := range []string{"running", "after a restart"} {
			t.Run(name+", "+when, func(t *testing.T) {
				e := newCopyEnv(t)
				e.ask(t)
				if err := tc.change(e); err != nil {
					t.Fatal(err)
				}
				if when != "running" {
					e.restart(t)
				}
				e.s.SweepCopies([]string{pid})
				if _, err := os.Stat(e.file(pid)); (err == nil) != tc.stays {
					t.Errorf("%v, want it to stay: %v", err, tc.stays)
				}
				if name == "damaged" {
					e.ask(t)
					if _, err := os.Stat(e.file(pid)); err != nil {
						t.Errorf("not written again: %v", err)
					}
				}
			})
		}
	}
}

// Sweeping happens every few seconds: what cannot be deleted is logged once.
func TestSweepLogsOnce(t *testing.T) {
	var logs strings.Builder
	e := newCopyEnv(t)
	e.ask(t)
	e.deps.Log = slog.New(slog.NewTextHandler(&logs, nil))
	e.restart(t)
	os.Chmod(e.deps.CatalogueDir, 0o500)
	t.Cleanup(func() { os.Chmod(e.deps.CatalogueDir, 0o700) })
	if os.WriteFile(filepath.Join(e.deps.CatalogueDir, "x"), nil, 0o600) == nil {
		t.Skip("runs as root")
	}
	for range 3 {
		e.s.SweepCopies(nil)
	}
	if n := strings.Count(logs.String(), "cannot delete"); n != 1 {
		t.Fatalf("%d times: %s", n, logs.String())
	}
}

// The question for the version has a short limit of its own.
func TestHubVersionLimit(t *testing.T) {
	old := hubVersionTimeout
	hubVersionTimeout = 20 * time.Millisecond
	t.Cleanup(func() { hubVersionTimeout = old })
	e := newCopyEnv(t)
	e.answer = func(ctx context.Context, req model.RemoteRequest, _ io.Writer) error {
		if req.Op != "info" {
			return model.Errorf(model.KindUsage, `hub: operation "catalogue" is not allowed`)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: no answer in time (%w)", model.ErrHubUnreachable, ctx.Err())
		case <-time.After(5 * time.Second):
			return errors.New("no limit")
		}
	}
	check(t, e.ask(t), 0, 0, model.ListInfo{Origin: model.OriginNone, Problem: model.ListUnreachable})
}

// The first listing after a start, from the file, and the memory it keeps.
func BenchmarkFirstListing(b *testing.B) {
	l := cataloguetest.Reference()
	c := catalogue.Build(l.Archives, l.Read)
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	list := hubList{cat: c, revision: c.Revision()}
	for i := range 12_000 {
		p := fmt.Sprintf("d%d/sub/dir%d/file%d.txt", i%20, i%400, i/3)
		stored := at.Add(time.Duration(i%3) * time.Hour)
		list.kept = append(list.kept, model.KeptVersion{ID: "hub:" + VersionName(p, stored), Path: p, Stored: stored, Mtime: at, Size: 1})
	}
	dir := b.TempDir()
	d := Deps{Pools: pools{b.TempDir()}, RemoteDir: dir, CatalogueDir: filepath.Join(dir, "catalogue")}
	if err := os.WriteFile(filepath.Join(dir, "remote.json"), []byte(`{"target":"hub"}`), 0o600); err != nil {
		b.Fatal(err)
	}
	if err := NewService(d).writeCopy(pid, "hub", list); err != nil {
		b.Fatal(err)
	}
	p := model.BackupPool{ID: pid, Path: b.TempDir(), Member: true}
	l, c, list = nil, nil, hubList{}
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	before := heap()
	var s *Service
	for b.Loop() {
		s = NewService(d)
		if got, err := s.listing(context.Background(), p, false); err != nil || got.cat == nil || len(got.hub) != 12_000 {
			b.Fatal(got.info, err)
		}
	}
	b.ReportMetric(float64(heap()-before)/(1<<20), "MiB-kept")
	runtime.KeepAlive(s)
}
