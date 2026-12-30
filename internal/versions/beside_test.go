package versions

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/fsmove"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

func TestBesideName(t *testing.T) {
	file := time.Date(2026, 12, 20, 10, 41, 59, 0, time.Local)
	state := time.Date(2026, 12, 20, 11, 5, 0, 0, time.Local)
	for _, c := range []struct {
		name string
		at   time.Time
		dir  bool
		n    int
		want string
	}{
		{"budget-2026.ods", file, false, 1, "budget-2026_2026-12-20_10-41.ods"},
		{"budget-2026.ods", file.UTC(), false, 1, "budget-2026_2026-12-20_10-41.ods"},
		{"LICENSE", file, false, 1, "LICENSE_2026-12-20_10-41"},
		{".env", file, false, 1, ".env_2026-12-20_10-41"},
		{".env.local", file, false, 1, ".env_2026-12-20_10-41.local"},
		{"a.tar.gz", file, false, 1, "a.tar_2026-12-20_10-41.gz"},
		{"v1.2", state, true, 1, "v1.2_2026-12-20_11-05"},
		{"budget-2026.ods", file, false, 2, "budget-2026_2026-12-20_10-41_2.ods"},
		{"v1.2", state, true, 100, "v1.2_2026-12-20_11-05_100"},
		// Only a file can be a conflict copy, and the copy of one is none.
		{"budget.sync-conflict-20261220-104100-ABCDEFG.ods", file, false, 1, "budget_2026-12-20_10-41.ods"},
		{"LICENSE.sync-conflict-20261220-104100-ABCDEFG", file, false, 2, "LICENSE_2026-12-20_10-41_2"},
		{"a.sync-conflict-20261220-104100-ABCDEFG.sync-conflict-20261221-104100-HIJKLMN.txt", file, false, 1, "a_2026-12-20_10-41.txt"},
		{".sync-conflict-20261220-104100-ABCDEFG", file, false, 1, "_2026-12-20_10-41"},
		{"d.sync-conflict-20261220-104100-ABCDEFG", state, true, 1, "d.sync-conflict-20261220-104100-ABCDEFG_2026-12-20_11-05"},
		{strings.Repeat("a", 251) + ".txt", file, false, 1, strings.Repeat("a", 234) + "_2026-12-20_10-41.txt"},
		{"x." + strings.Repeat("e", 253), file, false, 1, "x." + strings.Repeat("e", 236) + "_2026-12-20_10-41"},
		{strings.Repeat("\x80", 255), file, false, 1, strings.Repeat("\x80", 238) + "_2026-12-20_10-41"},
	} {
		if got := BesideName(c.name, c.at, c.dir, c.n); got != c.want {
			t.Errorf("%q: %q, want %q", c.name, got, c.want)
		} else if _, _, conflict := syncname.Conflict(got); conflict && !c.dir {
			t.Errorf("%q counts as a conflict", got)
		}
	}
	// Shortening leaves whole characters, wherever the limit falls.
	for _, char := range []string{"ü", "€", "😀"} {
		for shift := range 4 {
			for n := 1; n <= 100; n += 99 {
				name := strings.Repeat("a", shift) + strings.Repeat(char, (255-shift)/len(char))
				got := BesideName(name, file, false, n)
				if !utf8.ValidString(got) || len(got) > 255 || len(got) <= 255-len(char) || !strings.Contains(got, "_2026-12-20_10-41") {
					t.Errorf("%d %d %q: %d bytes, %q", shift, n, char, len(got), got)
				}
			}
		}
	}
}

// snapshot describes everything below dir: type, permissions, content, times of
// files and links.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		s := fi.Mode().String()
		switch {
		case fi.Mode().IsRegular():
			s += fmt.Sprintf(" %d %q", fi.ModTime().UnixNano(), read(t, p))
		case fi.Mode()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			s += fmt.Sprintf(" %d -> %s", fi.ModTime().UnixNano(), l)
		}
		rel, _ := filepath.Rel(dir, p)
		out[rel] = s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// added checks that nothing in before changed, and returns the paths that are
// new.
func added(t *testing.T, before map[string]string, dir string) []string {
	t.Helper()
	out := []string{}
	now := snapshot(t, dir)
	for p, s := range now {
		if old, ok := before[p]; !ok {
			out = append(out, p)
		} else if s != old {
			t.Errorf("%s changed:\n%s\n%s", p, old, s)
		}
	}
	for p := range before {
		if _, ok := now[p]; !ok {
			t.Errorf("%s is gone", p)
		}
	}
	slices.Sort(out)
	return out
}

func wantAdded(t *testing.T, before map[string]string, dir string, want ...string) {
	t.Helper()
	if got := added(t, before, dir); !slices.Equal(got, want) {
		t.Fatalf("new in the pool: %q, want %q", got, want)
	}
}

// besideEnv is a client without a backup; its hub is the device of newEnv.
type besideEnv struct {
	hub  *env
	pool string
	s    *Service
}

func newBesideEnv(t *testing.T) *besideEnv {
	t.Helper()
	e := &besideEnv{hub: newEnv(t), pool: newPool(t)}
	e.s = NewService(Deps{Pools: pools{e.pool}, RestoreDir: t.TempDir(), RemoteDir: filepath.Join(t.TempDir(), "remote"), KeyFile: filepath.Join(t.TempDir(), "key"),
		Now:    func() time.Time { return e.hub.clock },
		KeyGen: func(_ context.Context, key, _ string) error { return os.WriteFile(key, []byte("k"), 0o600) }})
	mustSet(t, e.s, "hub")
	e.s.hub = func(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
		if req.Op != "export" {
			return errors.New("not expected: " + req.Op)
		}
		return e.hub.s.ServeExport(ctx, req.Pool, req.Version, req.Paths, w)
	}
	return e
}

func beside(t *testing.T, s *Service, rel, version string) model.RestoreSummary {
	t.Helper()
	sum, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{rel}, Version: version, Beside: true})
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

func stamp(at time.Time) string { return at.Local().Format("_2006-01-02_15-04") }

func TestBesideOwnDevice(t *testing.T) {
	e := newEnv(t)
	v2 := e.clock.Add(-47 * time.Hour) // when a.txt "v2" was written
	a2 := e.clock.Add(-24 * time.Hour)
	before := snapshot(t, e.pool)

	sum := beside(t, e.s, "a.txt", "backup:a2")
	name := "a" + stamp(v2) + ".txt"
	wantAdded(t, before, e.pool, name)
	if read(t, filepath.Join(e.pool, name)) != "v2" || sum.Files != 1 || sum.Bytes != 2 || sum.Target != filepath.Join(e.pool, name) || sum.Source != "backup:a2" || len(sum.Skipped) != 0 {
		t.Fatalf("%+v", sum)
	}
	if fi, _ := os.Stat(filepath.Join(e.pool, name)); !fi.ModTime().Equal(v2) {
		t.Fatalf("changed %v, want %v", fi.ModTime(), v2)
	}
	beside(t, e.s, "a.txt", "backup:a2")
	second := "a" + stamp(v2) + "_2.txt"
	wantAdded(t, before, e.pool, name, second)

	before = snapshot(t, e.pool)
	kept := "a" + stamp(e.clock.Add(-2*time.Hour)) + ".txt"
	beside(t, e.s, "a.txt", "local:a~20261009-100000.txt")
	wantAdded(t, before, e.pool, kept)
	if read(t, filepath.Join(e.pool, kept)) != "v2b" {
		t.Fatal("content")
	}

	before = snapshot(t, e.pool)
	sum = beside(t, e.s, "sub", "backup:a2")
	dir := "sub" + stamp(a2)
	wantAdded(t, before, e.pool, dir, dir+"/x", dir+"/y")
	if read(t, filepath.Join(e.pool, dir, "x")) != "x2" || sum.Files != 2 || sum.Dirs != 1 || sum.Target != filepath.Join(e.pool, dir) {
		t.Fatalf("%+v", sum)
	}

	before = snapshot(t, e.pool)
	beside(t, e.s, "sub", "current")
	dir = "sub" + stamp(e.clock)
	wantAdded(t, before, e.pool, dir, dir+"/x", dir+"/y")

	for id := range e.s.copied.pools { // the explorer lists them before Syncthing knows them
		if got := e.s.copied.waiting(id, &content{}, 0); len(got) != 5 || got[dir].last != dir || got[name].last != name {
			t.Fatalf("%v", got)
		}
	}
	if len(e.s.copied.pools) != 1 {
		t.Fatal(e.s.copied.pools)
	}
}

func TestBesideFromHub(t *testing.T) {
	e := newBesideEnv(t)
	const archive = "projects-2026-12-20T10:05:06Z"
	e.hub.clock = time.Date(2026, 12, 20, 10, 5, 6, 0, time.UTC)
	if _, err := e.hub.fake.Create(context.Background(), repo, archive, e.hub.pool); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(e.hub.pool, ".stversions/a~20261009-100000.txt"))
	if err != nil {
		t.Fatal(err)
	}
	start := snapshot(t, e.pool)
	beside(t, e.s, "a.txt", "hub:a~20261009-100000.txt")
	file := "a" + stamp(fi.ModTime()) + ".txt"
	wantAdded(t, start, e.pool, file) // .stversions was not there before
	if read(t, filepath.Join(e.pool, file)) != "v2b" {
		t.Fatal("content")
	}

	// The time is in the archive's name, unless the hub's list says better.
	for _, at := range []time.Time{e.hub.clock, e.hub.clock.Add(-time.Minute)} {
		if at != e.hub.clock {
			c, err := archives{e.hub.fake}.Catalogue(pid)
			if err != nil {
				t.Fatal(err)
			}
			c.States[len(c.States)-1].Time = at
			e.s.copies.pools[pid] = &hubCopy{target: "hub", list: hubList{cat: c}}
		}
		before := snapshot(t, e.pool)
		beside(t, e.s, "sub", "backup:"+archive)
		dir := "sub" + stamp(at)
		wantAdded(t, before, e.pool, dir, dir+"/x", dir+"/y")
	}
}

// The folder of the original is made again if it is gone, also from a file that
// is kept.
func TestBesideFolderGone(t *testing.T) {
	e := newEnv(t)
	write(t, e.pool, ".stversions/old/deep/f~20261009-100000.txt", "kept", e.clock)
	os.RemoveAll(filepath.Join(e.pool, "sub"))
	before := snapshot(t, e.pool)
	beside(t, e.s, "old/deep/f.txt", "local:old/deep/f~20261009-100000.txt")
	wantAdded(t, before, e.pool, "old", "old/deep", "old/deep/f"+stamp(e.clock)+".txt")
	before = snapshot(t, e.pool)
	beside(t, e.s, "sub/y", "backup:a2")
	wantAdded(t, before, e.pool, "sub", "sub/y"+stamp(e.clock.Add(-47*time.Hour)))
	os.RemoveAll(filepath.Join(e.pool, "sub"))
	before = snapshot(t, e.pool)
	beside(t, e.s, "sub", "backup:a1")
	dir := "sub" + stamp(e.clock.Add(-48*time.Hour))
	wantAdded(t, before, e.pool, dir, dir+"/x")
}

func TestBesideKeptConflictCopy(t *testing.T) {
	e := newEnv(t)
	const cpy = "a.sync-conflict-20261008-100000-ABCDEFG"
	write(t, e.pool, ".stversions/"+cpy+"~20261009-110000.txt", "copy", e.clock)
	before := snapshot(t, e.pool)
	beside(t, e.s, "a.txt", "local:"+cpy+"~20261009-110000.txt")
	wantAdded(t, before, e.pool, "a"+stamp(e.clock)+".txt")
	if read(t, filepath.Join(e.pool, "a"+stamp(e.clock)+".txt")) != "copy" {
		t.Fatal("content")
	}
	// What is in a folder keeps its name.
	write(t, e.pool, "sub/"+cpy+".txt", "copy", e.clock)
	before = snapshot(t, e.pool)
	beside(t, e.s, "sub", "current")
	dir := "sub" + stamp(e.clock)
	wantAdded(t, before, e.pool, dir, dir+"/"+cpy+".txt", dir+"/x", dir+"/y")
}

// Lists in answers are never null.
func TestSkippedIsAList(t *testing.T) {
	b := newBesideEnv(t)
	const kept = "a~20261009-100000.txt"
	for _, c := range []struct {
		s             *Service
		path, version string
	}{
		{b.hub.s, "a.txt", "local:" + kept}, {b.hub.s, "a.txt", "backup:a2"}, {b.hub.s, "sub", "backup:a2"},
		{b.hub.s, "a.txt", "current"}, {b.hub.s, "sub", "current"},
		{b.s, "a.txt", "hub:" + kept}, {b.s, "a.txt", "backup:a2"}, {b.s, "sub", "backup:a2"},
	} {
		for name, req := range map[string]model.RestoreRequest{"beside": {Beside: true}, "in place": {InPlace: true}, "to": {To: filepath.Join(t.TempDir(), "to")},
			"default": {}, "refused": {Beside: true, InPlace: true}} {
			if name == "in place" && c.version == "current" {
				continue
			}
			req.Pool, req.Paths, req.Version = "projects", []string{c.path}, c.version
			sum, err := c.s.Restore(context.Background(), req)
			if (err != nil) != (name == "refused") {
				t.Errorf("%s %s %s: %v", c.path, c.version, name, err)
			}
			if j, err := json.Marshal(sum); err != nil || !strings.Contains(string(j), `"skipped":[]`) {
				t.Errorf("%s %s %s: %s %v", c.path, c.version, name, j, err)
			}
		}
	}
}

// What Syncthing's cleanup deletes at the last moment is named.
func TestBesideCleanedAtTheMove(t *testing.T) {
	e := newEnv(t)
	before := snapshot(t, e.pool)
	setMoveTo(t, func(from *os.Root, src string, to *os.Root, dst string) error {
		for _, n := range []string{"empty", "f~20200101-000000.txt", "l~20200101-000000"} {
			if err := from.Remove(src + "/" + n); err != nil {
				t.Error(err)
			}
		}
		return fsmove.NoReplaceTo(from, src, to, dst)
	})
	sum, err := besideTar(t, e, "sub", entry{name: "sub/", typ: tar.TypeDir}, entry{name: "sub/empty/", typ: tar.TypeDir}, entry{name: "sub/stays/", typ: tar.TypeDir},
		entry{name: "sub/f~20200101-000000.txt", body: "abc", typ: tar.TypeReg}, entry{name: "sub/g~20200101-000000.txt", body: "12", typ: tar.TypeReg},
		entry{name: "sub/l~20200101-000000", link: "x", typ: tar.TypeSymlink}, entry{name: "sub/x", body: "x", typ: tar.TypeReg})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Base(sum.Target)
	wantAdded(t, before, e.pool, dir, dir+"/g~20200101-000000.txt", dir+"/stays", dir+"/x")
	var named []string
	for _, s := range sum.Skipped {
		name, _, _ := strings.Cut(s, ":")
		named = append(named, name)
	}
	if !slices.Equal(named, []string{"sub/empty", "sub/f~20200101-000000.txt", "sub/l~20200101-000000"}) || sum.Files != 2 || sum.Bytes != 3 || sum.Links != 0 || sum.Dirs != 2 {
		t.Fatalf("%+v", sum)
	}
}

// The simple move does not go through a link that replaced the folder either.
func TestBesideSimpleMoveParentReplaced(t *testing.T) {
	for _, c := range []struct {
		links         bool
		path, version string
	}{{true, "sub/y", "backup:a2"}, {false, "sub/y", "backup:a2"}, {true, "sub/in", "current"}} {
		e := newEnv(t)
		write(t, e.pool, "sub/in/f", "f", e.clock)
		if !c.links {
			noLinks(t)
		}
		noRenameat2(t)
		os.Mkdir(filepath.Join(e.pool, "other"), 0o755)
		setMoveTo(t, func(*os.Root, string, *os.Root, string) error {
			sub := filepath.Join(e.pool, "sub")
			if err := errors.Join(os.Rename(sub, sub+"-old"), os.Symlink("other", sub)); err != nil {
				t.Error(err)
			}
			return fsmove.ErrUnsupported
		})
		_, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{c.path}, Version: c.version, Beside: true})
		if model.KindOf(err) != model.KindConflict {
			t.Errorf("%+v: %v", c, err)
		}
		if es, _ := os.ReadDir(filepath.Join(e.pool, "other")); len(es) != 0 {
			t.Errorf("%+v: written through the link", c)
		}
	}
}

// A file of a copy whose time cannot be set is there, and named.
func TestBesideTimeNotSet(t *testing.T) {
	e := newEnv(t)
	orig := chtimes
	t.Cleanup(func() { chtimes = orig })
	chtimes = func(*os.Root, string, time.Time, time.Time) error { return syscall.EPERM }
	sum := beside(t, e.s, "sub", "backup:a1")
	if sum.Files != 1 || len(sum.Skipped) != 1 || !strings.HasPrefix(sum.Skipped[0], "sub/x: the changed time") || read(t, filepath.Join(sum.Target, "x")) != "x1" {
		t.Fatalf("%+v", sum)
	}
}

func setMoveTo(t *testing.T, f func(from *os.Root, src string, to *os.Root, dst string) error) {
	t.Helper()
	orig := moveTo
	t.Cleanup(func() { moveTo = orig })
	moveTo = f
}

func TestBesideNameTakenInBetween(t *testing.T) {
	for _, rel := range []string{"a.txt", "sub"} {
		for _, supported := range []bool{true, false} {
			e := newEnv(t)
			before := snapshot(t, e.pool)
			first := ""
			setMoveTo(t, func(from *os.Root, src string, to *os.Root, dst string) error {
				if first == "" {
					first = dst
					write(t, e.pool, dst, "somebody else's", e.clock)
				}
				if !supported {
					return fsmove.ErrUnsupported
				}
				return fsmove.NoReplaceTo(from, src, to, dst)
			})
			if !supported {
				noRenameat2(t)
			}
			sum := beside(t, e.s, rel, "backup:a2")
			got := filepath.Base(sum.Target)
			if got == first || !strings.Contains(got, "_2") || read(t, filepath.Join(e.pool, first)) != "somebody else's" {
				t.Fatalf("%s %v: %q after %q", rel, supported, got, first)
			}
			want := []string{first, got}
			if rel == "sub" {
				want = append(want, got+"/x", got+"/y")
			}
			slices.Sort(want)
			wantAdded(t, before, e.pool, want...)
		}
	}
}

// Without hard links either, the copy is moved.
func TestBesideWithoutHardLinks(t *testing.T) {
	e := newEnv(t)
	noRenameat2(t)
	noLinks(t)
	setMoveTo(t, func(*os.Root, string, *os.Root, string) error { return fsmove.ErrUnsupported })
	before := snapshot(t, e.pool)
	for _, want := range []string{"", "_2"} {
		if sum := beside(t, e.s, "a.txt", "backup:a2"); !strings.HasSuffix(sum.Target, stamp(e.clock.Add(-47*time.Hour))+want+".txt") {
			t.Fatal(sum.Target)
		}
	}
	if got := added(t, before, e.pool); len(got) != 2 {
		t.Fatalf("%q", got)
	}
}

func TestBesideAllNamesTaken(t *testing.T) {
	e := newEnv(t)
	for n := 1; n <= 100; n++ {
		write(t, e.pool, BesideName("a.txt", e.clock.Add(-47*time.Hour), false, n), "x", e.clock)
	}
	before := snapshot(t, e.pool)
	_, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a2", Beside: true})
	if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "100 copies") {
		t.Fatal(err)
	}
	wantAdded(t, before, e.pool)
}

// Whatever goes wrong, the pool is as before.
func TestBesideFails(t *testing.T) {
	whole := func(e *env, w io.Writer) error {
		return e.fake.ExportTar(context.Background(), repo, "a2", []string{"sub"}, w)
	}
	boom := errors.New("boom")
	for name, c := range map[string]struct {
		prepare func(t *testing.T, e *env)
		export  func(e *env, cancel func(), w io.Writer) error
		want    error
	}{
		"stream breaks off": {export: func(e *env, _ func(), w io.Writer) error {
			var buf bytes.Buffer
			whole(e, &buf)
			w.Write(buf.Bytes()[:512*4+100])
			return nil
		}},
		"producer fails at the end": {want: boom, export: func(e *env, _ func(), w io.Writer) error {
			whole(e, w)
			return boom
		}},
		"cancelled in the middle": {want: context.Canceled, export: func(e *env, cancel func(), w io.Writer) error {
			var buf bytes.Buffer
			whole(e, &buf)
			w.Write(buf.Bytes()[:512*3])
			cancel()
			_, err := w.Write(buf.Bytes()[512*3:])
			return err
		}},
		"cancelled at the end": {want: context.Canceled, export: func(e *env, cancel func(), w io.Writer) error {
			err := whole(e, w)
			cancel()
			return err
		}},
		"the move fails": {want: syscall.EIO, prepare: func(t *testing.T, _ *env) {
			setMoveTo(t, func(*os.Root, string, *os.Root, string) error { return syscall.EIO })
		}},
		"another file system": {prepare: func(t *testing.T, _ *env) {
			setMoveTo(t, func(*os.Root, string, *os.Root, string) error { return syscall.EXDEV })
		}},
		"no folder can be made": {prepare: func(t *testing.T, e *env) { readOnly(t, filepath.Join(e.pool, ".stversions")) }},
		"pool is read-only":     {prepare: func(t *testing.T, e *env) { readOnly(t, e.pool) }},
		".stversions is a link": {prepare: func(t *testing.T, e *env) {
			os.Rename(filepath.Join(e.pool, ".stversions"), filepath.Join(e.pool, "elsewhere"))
			symlink(t, "elsewhere", filepath.Join(e.pool, ".stversions"))
		}},
		".stversions is a file": {prepare: func(t *testing.T, e *env) {
			os.RemoveAll(filepath.Join(e.pool, ".stversions"))
			write(t, e.pool, ".stversions", "x", e.clock)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, gone := range []bool{false, true} { // .stversions, and the original with its folder
				e := newEnv(t)
				if gone {
					if strings.Contains(name, ".stversions") || strings.Contains(name, "read-only") || strings.Contains(name, "no folder") {
						continue
					}
					os.RemoveAll(filepath.Join(e.pool, ".stversions"))
					os.RemoveAll(filepath.Join(e.pool, "sub"))
				}
				if c.prepare != nil {
					c.prepare(t, e)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				export := func(w io.Writer) error {
					if c.export == nil {
						return whole(e, w)
					}
					return c.export(e, cancel, w)
				}
				s := NewService(Deps{Pools: pools{e.pool}, Backup: errArchives{archives{e.fake}, export}, Now: func() time.Time { return e.clock }})
				before := snapshot(t, e.pool)
				sum, err := s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"sub"}, Version: "backup:a2", Beside: true})
				if err == nil || c.want != nil && !errors.Is(err, c.want) || sum.Target != "" || sum.Files != 0 {
					t.Fatalf("%+v %v", sum, err)
				}
				wantAdded(t, before, e.pool)
			}
		})
	}
}

// Folders made for a copy go again if it does not come about.
func TestBesideFolderGoneMoveFails(t *testing.T) {
	e := newEnv(t)
	write(t, e.pool, ".stversions/old/deep/f~20261009-100000.txt", "kept", e.clock)
	os.Mkdir(filepath.Join(e.pool, "old"), 0o755)
	setMoveTo(t, func(*os.Root, string, *os.Root, string) error { return syscall.EIO })
	before := snapshot(t, e.pool)
	_, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"old/deep/f.txt"}, Version: "local:old/deep/f~20261009-100000.txt", Beside: true})
	if !errors.Is(err, syscall.EIO) {
		t.Fatal(err)
	}
	wantAdded(t, before, e.pool)
}

// If .stversions is another file system, nothing is fetched in vain.
func TestBesideOtherFileSystem(t *testing.T) {
	e := newEnv(t)
	orig := sameDevice
	t.Cleanup(func() { sameDevice = orig })
	sameDevice = func(a, b *os.Root) bool { return !orig(a, b) }
	before := snapshot(t, e.pool)
	s := NewService(Deps{Pools: pools{e.pool}, Backup: errArchives{archives{e.fake}, func(io.Writer) error {
		t.Error("asked for the version")
		return nil
	}}})
	_, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub"}, Version: "backup:a2", Beside: true})
	if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "another file system") {
		t.Fatal(err)
	}
	wantAdded(t, before, e.pool)
}

// Every restore ends with its context, whoever produces the stream.
func TestRestoreCancelled(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	to := filepath.Join(t.TempDir(), "out")
	before := snapshot(t, e.pool)
	for _, req := range []model.RestoreRequest{
		{Paths: []string{"sub"}, Version: "current", To: to},
		{Paths: []string{"a.txt"}, Version: "local:a~20261009-100000.txt", InPlace: true},
		{Paths: []string{"a.txt"}, Version: "local:a~20261009-100000.txt", Beside: true},
	} {
		req.Pool = "projects"
		if sum, err := e.s.Restore(ctx, req); !errors.Is(err, context.Canceled) || sum.Files != 0 {
			t.Errorf("%s: %+v %v", req.Version, sum, err)
		}
	}
	wantAdded(t, before, e.pool)
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

// readOnly takes the permission to write into a folder.
func readOnly(t *testing.T, dir string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
}

// A folder that a link leads to, or that was replaced by one or by a file, is
// not written to; also not if that happens during the restore.
func TestBesideParentIsNoFolder(t *testing.T) {
	outside := t.TempDir()
	for name, replace := range map[string]func(p string) error{
		"link out": func(p string) error { return os.Symlink(outside, p) },
		"link in":  func(p string) error { return os.Symlink("other", p) },
		"file":     func(p string) error { return os.WriteFile(p, nil, 0o644) },
	} {
		for _, during := range []bool{false, true} {
			e := newEnv(t)
			os.Mkdir(filepath.Join(e.pool, "other"), 0o755)
			sub := filepath.Join(e.pool, "sub")
			swap := func() {
				if err := errors.Join(os.RemoveAll(sub), replace(sub)); err != nil {
					t.Error(err)
				}
			}
			s := NewService(Deps{Pools: pools{e.pool}, Backup: errArchives{archives{e.fake}, func(w io.Writer) error {
				if during {
					swap()
				}
				return e.fake.ExportTar(context.Background(), repo, "a2", []string{"sub/y"}, w)
			}}})
			if !during {
				swap()
			}
			_, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub/y"}, Version: "backup:a2", Beside: true})
			if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "sub is a link or a file") {
				t.Errorf("%s, during %v: %v", name, during, err)
			}
			for _, dir := range []string{outside, filepath.Join(e.pool, "other")} {
				if es, _ := os.ReadDir(dir); len(es) != 0 {
					t.Errorf("%s, during %v: written to %s", name, during, dir)
				}
			}
			if es, _ := os.ReadDir(filepath.Join(e.pool, ".stversions")); len(es) != 1 {
				t.Errorf("%s, during %v: left in .stversions: %v", name, during, es)
			}
		}
	}
}

// besideTar restores a made-up archive beside folder or file rel.
func besideTar(t *testing.T, e *env, rel string, es ...entry) (model.RestoreSummary, error) {
	t.Helper()
	b := mkTar(t, es, false).Bytes()
	s := NewService(Deps{Pools: pools{e.pool}, Now: func() time.Time { return e.clock }, Backup: errArchives{archives{e.fake}, func(w io.Writer) error {
		_, err := w.Write(b)
		return err
	}}})
	return s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{rel}, Version: "backup:a2", Beside: true})
}

func TestBesideRefusedEntries(t *testing.T) {
	e := newEnv(t)
	outside := t.TempDir()
	symlink(t, outside, filepath.Join(e.pool, "leads-out"))
	before := snapshot(t, e.pool)
	sum, err := besideTar(t, e, "sub",
		entry{name: "sub/", typ: tar.TypeDir},
		entry{name: "sub/abs", link: "/etc/passwd", typ: tar.TypeSymlink},
		entry{name: "sub/up", link: "../../etc", typ: tar.TypeSymlink},
		entry{name: "sub/hard", link: "sub/x", typ: tar.TypeLink},
		entry{name: "sub/versions", link: "../.stversions", typ: tar.TypeSymlink},
		// These lead out of the copy, to what the pool has now.
		entry{name: "sub/a", link: "../a.txt", typ: tar.TypeSymlink},
		entry{name: "sub/out", link: "../leads-out/f", typ: tar.TypeSymlink},
		entry{name: "sub/parent", link: "..", typ: tar.TypeSymlink},
		entry{name: "sub/out2", link: "parent/leads-out/f", typ: tar.TypeSymlink},
		// These stay in it.
		entry{name: "sub/in/deep/l", link: "../../x", typ: tar.TypeSymlink},
		entry{name: "sub/x", body: "X", typ: tar.TypeReg},
		entry{name: "a.txt", body: "not asked for", typ: tar.TypeReg})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Base(sum.Target)
	wantAdded(t, before, e.pool, dir, dir+"/a", dir+"/in", dir+"/in/deep", dir+"/in/deep/l", dir+"/parent", dir+"/x")
	var skipped []string
	for _, s := range sum.Skipped {
		name, _, _ := strings.Cut(s, ":")
		skipped = append(skipped, name)
	}
	if want := []string{"sub/abs", "sub/up", "sub/hard", "sub/versions", "sub/out", "sub/out2"}; !slices.Equal(skipped, want) {
		t.Fatalf("skipped %q", sum.Skipped)
	}
	if read(t, filepath.Join(sum.Target, "in/deep/l")) != "X" {
		t.Fatal("the link leads elsewhere")
	}
}

// If nothing can be restored, there is no copy, and the answer says why.
func TestBesideNothingLeft(t *testing.T) {
	for name, es := range map[string][]entry{
		"all refused":        {{name: "sub/", typ: tar.TypeDir}, {name: "sub/in/", typ: tar.TypeDir}, {name: "sub/l", link: "/etc", typ: tar.TypeSymlink}},
		"the link itself":    {{name: "sub", link: "/etc", typ: tar.TypeSymlink}},
		"nothing in archive": {},
	} {
		e := newEnv(t)
		before := snapshot(t, e.pool)
		sum, err := besideTar(t, e, "sub", es...)
		if err != nil || sum.Target != "" || sum.Files+sum.Dirs+sum.Links != 0 || len(sum.Skipped) != 1 || !strings.HasPrefix(sum.Skipped[0], "sub") {
			t.Errorf("%s: %+v %v", name, sum, err)
		}
		wantAdded(t, before, e.pool)
	}
	e := newEnv(t) // an empty folder is a version like any other
	if sum, err := besideTar(t, e, "sub", entry{name: "sub/", typ: tar.TypeDir}); err != nil || sum.Dirs != 1 || sum.Target == "" {
		t.Fatalf("%+v %v", sum, err)
	}
}

// A copy that cannot be written completely does not come about.
func TestBesideWriteError(t *testing.T) {
	e := newEnv(t)
	orig := noReplace
	t.Cleanup(func() { noReplace = orig })
	var fails error
	noReplace = func(r *os.Root, a, b string) error {
		if path.Base(b) == "y" {
			return fails
		}
		return orig(r, a, b)
	}
	fails = syscall.EINVAL // the file system does not take the name
	if sum := beside(t, e.s, "sub", "backup:a2"); sum.Files != 1 || len(sum.Skipped) != 1 || !strings.HasPrefix(sum.Skipped[0], "sub/y: ") {
		t.Fatalf("%+v", sum)
	}
	fails = syscall.ENOSPC
	before := snapshot(t, e.pool)
	_, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub"}, Version: "backup:a2", Beside: true})
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	wantAdded(t, before, e.pool)
}

// Only a name that the file system does not take is no reason to give up.
func TestBesideNameTooLong(t *testing.T) {
	e := newEnv(t)
	long := strings.Repeat("n", 300)
	before := snapshot(t, e.pool)
	sum, err := besideTar(t, e, "sub", entry{name: "sub/x", body: "x", typ: tar.TypeReg}, entry{name: "sub/" + long, body: "yy", typ: tar.TypeReg},
		entry{name: "sub/" + long + "d/", typ: tar.TypeDir}, entry{name: "sub/" + long + "d/f", body: "f", typ: tar.TypeReg})
	if err != nil || sum.Files != 1 || sum.Bytes != 1 || sum.Dirs != 0 || len(sum.Skipped) != 3 {
		t.Fatalf("%+v %v", sum, err)
	}
	dir := filepath.Base(sum.Target)
	wantAdded(t, before, e.pool, dir, dir+"/x")
}

func TestBesidePermissions(t *testing.T) {
	e := newEnv(t)
	os.Chmod(filepath.Join(e.pool, "sub"), 0o700)
	os.Chmod(filepath.Join(e.pool, "sub/x"), 0o600)
	sum := beside(t, e.s, "sub", "current")
	for p, want := range map[string]fs.FileMode{"": 0o700, "x": 0o600, "y": 0o644} {
		if fi, err := os.Stat(filepath.Join(sum.Target, p)); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%q: %v %v", p, fi.Mode(), err)
		}
	}
}

// cleaner is a stream during which Syncthing cleans up .stversions again and
// again: what looks like an old version and what is empty goes.
type cleaner struct {
	t    *testing.T
	pool string
	r    io.Reader
	runs int
}

func (c *cleaner) Read(b []byte) (int, error) {
	c.runs++
	var dirs []string
	err := filepath.WalkDir(filepath.Join(c.pool, ".stversions"), func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			dirs = append(dirs, p)
		case syncthingTag.MatchString(p):
			return os.Remove(p)
		}
		return nil
	})
	if err != nil {
		c.t.Error(err)
	}
	for _, d := range slices.Backward(dirs) {
		os.Remove(d) // only if it is empty
	}
	return c.r.Read(b[:min(len(b), 256)])
}

func TestBesideWhileSyncthingCleansUp(t *testing.T) {
	pool := t.TempDir()
	w, err := newWorkFolder(pool, "sub")
	if err != nil {
		t.Fatal(err)
	}
	r := &cleaner{t: t, pool: pool, r: mkTar(t, []entry{
		{name: "sub/", typ: tar.TypeDir}, {name: "sub/empty/", typ: tar.TypeDir},
		{name: "sub/a~20200101-000000.txt", body: "1", typ: tar.TypeReg},
		{name: "sub/b~20200101-000000", link: "empty", typ: tar.TypeSymlink},
		{name: "sub/d~20200101-000000.x/", typ: tar.TypeDir}, {name: "sub/d~20200101-000000.x/f", body: "2", typ: tar.TypeReg},
		{name: "sub/late/f", body: "3", typ: tar.TypeReg}, {name: "sub/end/", typ: tar.TypeDir},
	}, false)}
	x := newExtractor(w.root, pool, ExtractOptions{copy: &copyRules{top: "sub", pool: newExtractor(w.pool, pool, ExtractOptions{})}})
	if err := x.run(r); err != nil {
		t.Fatal(err)
	}
	if err := x.finish(); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if name, err := w.place("sub", at, at); err != nil || name != "sub"+stamp(at) {
		t.Fatal(name, err)
	}
	if err := w.remove(); err != nil || len(x.sum.Skipped) != 0 || r.runs < 10 {
		t.Fatal(err, x.sum.Skipped, r.runs)
	}
	d := "sub" + stamp(at)
	wantAdded(t, nil, pool, d, d+"/a~20200101-000000.txt", d+"/b~20200101-000000", d+"/d~20200101-000000.x", d+"/d~20200101-000000.x/f",
		d+"/empty", d+"/end", d+"/late", d+"/late/f")
}

// A folder is scanned only when it is complete: until the move, everything is
// where neither Syncthing nor a backup looks.
func TestBesideIsHiddenUntilComplete(t *testing.T) {
	e := newEnv(t)
	before := snapshot(t, e.pool)
	moves := 0
	setMoveTo(t, func(from *os.Root, src string, to *os.Root, dst string) error {
		moves++
		for _, p := range added(t, before, e.pool) {
			if !strings.HasPrefix(p, ".stversions/"+WorkPrefix) || strings.Contains(p, "/sub/") && strings.Contains(p, ".tmp") {
				t.Errorf("%s before the move", p)
			}
		}
		if kept, incomplete, err := Kept(context.Background(), e.pool, model.SourceLocal); len(kept) != 1 || incomplete || err != nil {
			t.Errorf("%v %v %v", kept, incomplete, err)
		}
		return fsmove.NoReplaceTo(from, src, to, dst)
	})
	beside(t, e.s, "sub", "backup:a2")
	if moves != 1 {
		t.Fatalf("%d moves", moves)
	}
}

func TestBesideRejects(t *testing.T) {
	e := newEnv(t)
	at := e.clock
	before := snapshot(t, e.pool)
	for name, req := range map[string]model.RestoreRequest{
		"with to":       {Paths: []string{"a.txt"}, Version: "backup:a2", To: t.TempDir()},
		"with in place": {Paths: []string{"a.txt"}, Version: "backup:a2", InPlace: true},
		"two paths":     {Paths: []string{"a.txt", "sub"}, Version: "backup:a2"},
		"no path":       {Version: "backup:a2"},
		"the pool":      {Paths: []string{"."}, Version: "backup:a2"},
		"at a time":     {Paths: []string{"a.txt"}, At: &at},
	} {
		req.Pool, req.Beside = "projects", true
		if _, err := e.s.Restore(context.Background(), req); model.KindOf(err) != model.KindUsage {
			t.Errorf("%s: %v", name, err)
		}
	}
	wantAdded(t, before, e.pool)
}

func TestInPlaceUnchanged(t *testing.T) {
	for _, version := range []string{"backup:a2", "local", "hub"} {
		e := newEnv(t)
		s, pool, paths := e.s, e.pool, []string{"sub", "a.txt"}
		switch version {
		case "local":
			paths, version = []string{"a.txt"}, "local:a~20261009-100000.txt"
		case "hub":
			b := newBesideEnv(t)
			s, pool, paths, version = b.s, b.pool, []string{"a.txt"}, "hub:a~20261009-100000.txt"
		default:
			write(t, e.pool, "sub/x", "changed", e.clock)
			symlink(t, "x", filepath.Join(e.pool, "sub/l"))
			e.fake.Create(context.Background(), repo, "a3", e.pool)
			os.Remove(filepath.Join(e.pool, "sub/l"))
			write(t, e.pool, "sub/x", "x2", e.clock)
			version = "backup:a3"
		}
		req := model.RestoreRequest{Pool: "projects", Paths: paths, Version: version, InPlace: true}
		first, err := s.Restore(context.Background(), req)
		if err != nil || first.Files == 0 {
			t.Fatalf("%s: %+v %v", version, first, err)
		}
		before, ino := snapshot(t, pool), map[string]uint64{}
		for p := range before {
			ino[p], _ = inodeOf(t, pool, p)
		}
		sum, err := s.Restore(context.Background(), req)
		if err != nil || sum.Files != 0 || sum.Links != 0 || sum.Replaced != 0 || sum.Bytes != 0 || len(sum.Skipped) != 0 ||
			sum.Unchanged != first.Files+first.Links+first.Unchanged {
			t.Fatalf("%s: %+v after %+v, %v", version, sum, first, err)
		}
		wantAdded(t, before, pool)
		for p := range before {
			if got, _ := inodeOf(t, pool, p); got != ino[p] {
				t.Errorf("%s: %s was written again", version, p)
			}
		}
	}
}

func TestInPlaceSameVersion(t *testing.T) {
	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC) // as mkTar
	for name, c := range map[string]struct {
		make      func(p string)
		e         entry
		unchanged bool
	}{
		"same":                 {func(p string) { write(t, p, "f", "abc", at) }, entry{name: "f", body: "abc", typ: tar.TypeReg}, true},
		"part of a second":     {func(p string) { write(t, p, "f", "abc", at.Add(900*time.Millisecond)) }, entry{name: "f", body: "abc", typ: tar.TypeReg}, true},
		"other permissions":    {func(p string) { write(t, p, "f", "abc", at); os.Chmod(filepath.Join(p, "f"), 0o600) }, entry{name: "f", body: "abc", typ: tar.TypeReg}, true},
		"other time":           {func(p string) { write(t, p, "f", "abc", at.Add(time.Second)) }, entry{name: "f", body: "abc", typ: tar.TypeReg}, false},
		"other size":           {func(p string) { write(t, p, "f", "abcd", at) }, entry{name: "f", body: "abc", typ: tar.TypeReg}, false},
		"same link":            {func(p string) { symlink(t, "x", filepath.Join(p, "f")) }, entry{name: "f", link: "x", typ: tar.TypeSymlink}, true},
		"other link":           {func(p string) { symlink(t, "y", filepath.Join(p, "f")) }, entry{name: "f", link: "x", typ: tar.TypeSymlink}, false},
		"link instead of file": {func(p string) { write(t, p, "x", "abc", at); symlink(t, "x", filepath.Join(p, "f")) }, entry{name: "f", body: "abc", typ: tar.TypeReg}, false},
	} {
		pool := t.TempDir()
		c.make(pool)
		sum, err := Extract(mkTar(t, []entry{c.e}, false), pool, inPlace(at))
		if err != nil || (sum.Unchanged == 1) != c.unchanged || (sum.Files+sum.Links == 0) != c.unchanged || sum.Replaced != sum.Files+sum.Links {
			t.Errorf("%s: %+v %v", name, sum, err)
		}
	}
	// A further hard link is refused, also if the same is there.
	pool := t.TempDir()
	write(t, pool, "f", "", at)
	if sum, err := Extract(mkTar(t, []entry{{name: "f", link: "x", typ: tar.TypeLink}}, false), pool, inPlace(at)); err != nil || len(sum.Skipped) != 1 || sum.Unchanged != 0 {
		t.Fatalf("%+v %v", sum, err)
	}
}

func TestPreciseTime(t *testing.T) {
	b := newBesideEnv(t)
	precise := time.Date(2026, 10, 9, 9, 59, 59, 987654321, time.UTC)
	write(t, b.hub.pool, ".stversions/n~20261009-100000.txt", "n", precise)
	mtime := func(dir string) time.Time {
		fi, err := os.Stat(filepath.Join(dir, "n.txt"))
		if err != nil {
			t.Fatal(err)
		}
		return fi.ModTime()
	}
	for _, c := range []struct {
		s       *Service
		pool    string
		version string
	}{{b.hub.s, b.hub.pool, "local:n~20261009-100000.txt"}, {b.s, b.pool, "hub:n~20261009-100000.txt"}} {
		if _, err := c.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"n.txt"}, Version: c.version, InPlace: true}); err != nil {
			t.Fatal(err)
		}
		if got := mtime(c.pool); !got.Equal(precise) {
			t.Errorf("%s: %v, want %v", c.version, got, precise)
		}
	}
	// From borg it is in whole seconds, and yet the same version.
	e := b.hub
	if _, err := e.fake.Create(context.Background(), repo, "a3", e.pool); err != nil {
		t.Fatal(err)
	}
	req := model.RestoreRequest{Pool: "projects", Paths: []string{"n.txt"}, Version: "backup:a3", InPlace: true}
	if sum, err := e.s.Restore(context.Background(), req); err != nil || sum.Unchanged != 1 {
		t.Fatalf("over the original: %+v %v", sum, err)
	}
	os.Remove(filepath.Join(e.pool, "n.txt"))
	for _, unchanged := range []int{0, 1} {
		sum, err := e.s.Restore(context.Background(), req)
		if err != nil || sum.Unchanged != unchanged || sum.Files != 1-unchanged {
			t.Fatalf("%+v %v", sum, err)
		}
		if got := mtime(e.pool); !got.Equal(precise.Truncate(time.Second)) {
			t.Fatalf("%v", got)
		}
	}
}

func TestFullDisk(t *testing.T) {
	const mb = 1 << 20
	e := newEnv(t)
	big := strings.Repeat("x", 2*mb)
	write(t, e.pool, "sub/big", big, e.clock)
	write(t, e.pool, ".stversions/big~20261009-100000", big, e.clock)
	if _, err := e.fake.Create(context.Background(), repo, "a3", e.pool); err != nil {
		t.Fatal(err)
	}
	write(t, e.pool, "sub/x", "newer", e.clock.Add(time.Minute)) // the only one to reset
	free := int64(spaceReserve + mb)
	deps := e.s.d
	var asked []string
	deps.FreeSpace = func(dir string) (int64, error) { asked = append(asked, dir); return free, nil }
	s := NewService(deps)
	to := filepath.Join(t.TempDir(), "a", "b")
	restore := func(req model.RestoreRequest) error {
		req.Pool = "projects"
		_, err := s.Restore(context.Background(), req)
		return err
	}
	tooBig := map[string]model.RestoreRequest{
		"to":            {Paths: []string{"sub"}, Version: "backup:a3", To: to},
		"default":       {Paths: []string{"sub"}, Version: "backup:a3"},
		"whole pool":    {Paths: []string{""}, Version: "backup:a3", To: to},
		"current":       {Paths: []string{"sub"}, Version: "current", To: to},
		"beside":        {Paths: []string{"sub"}, Version: "backup:a3", Beside: true},
		"beside, kept":  {Paths: []string{"big"}, Version: "local:big~20261009-100000", Beside: true},
		"kept, back in": {Paths: []string{"big"}, Version: "local:big~20261009-100000", InPlace: true},
	}
	before := snapshot(t, e.pool)
	for name, req := range tooBig {
		asked = nil
		err := restore(req)
		if model.KindOf(err) != model.KindConflict || model.CodeOf(err) != model.CodeDiskFull || !strings.Contains(err.Error(), "not enough free space: needs 69.2 MB, 68.2 MB free") {
			t.Errorf("%s: %v", name, err)
		}
		if want := map[bool]string{true: to, false: e.pool}[req.To != ""]; name != "default" && !slices.Equal(asked, []string{want}) {
			t.Errorf("%s: asked for %q", name, asked)
		}
	}
	wantAdded(t, before, e.pool)
	if es, _ := os.ReadDir(e.restore); len(es) != 0 {
		t.Errorf("left %v", es)
	}
	if _, err := os.Lstat(filepath.Dir(to)); !errors.Is(err, fs.ErrNotExist) {
		t.Error("left the target", err)
	}
	// In place only what differs is written.
	if err := restore(model.RestoreRequest{Paths: []string{"sub"}, Version: "backup:a3", InPlace: true}); err != nil {
		t.Error(err)
	}
	free = 0 // nothing to write needs no space
	if err := restore(model.RestoreRequest{Paths: []string{"sub"}, Version: "backup:a3", InPlace: true}); err != nil {
		t.Error(err)
	}
	free = spaceReserve + 3*mb
	for name, req := range tooBig {
		if err := restore(req); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		os.RemoveAll(filepath.Dir(to))
	}
}

// What the hub brings is known only from the list this device has.
func TestFullDiskHub(t *testing.T) {
	b := newBesideEnv(t)
	b.s.d.FreeSpace = func(string) (int64, error) { return 0, nil }
	cat, err := archives{b.hub.fake}.Catalogue(pid)
	if err != nil {
		t.Fatal(err)
	}
	kept, _, err := Kept(context.Background(), b.hub.pool, model.SourceHub)
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []model.RestoreRequest{
		{Paths: []string{"a.txt"}, Version: "hub:a~20261009-100000.txt", Beside: true},
		{Paths: []string{"sub"}, Version: "backup:a2", Beside: true},
	} {
		req.Pool = "projects"
		b.s.copies.pools[pid] = &hubCopy{target: "hub", list: hubList{cat: cat, kept: kept}}
		if _, err := b.s.Restore(context.Background(), req); model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "0 B free") {
			t.Errorf("%s: %v", req.Version, err)
		}
		b.s.copies.pools[pid] = &hubCopy{target: "hub"}
		if _, err := b.s.Restore(context.Background(), req); err != nil {
			t.Errorf("%s, not in the list: %v", req.Version, err)
		}
	}
	b.s.d.FreeSpace = func(string) (int64, error) { return 0, errors.New("no answer") }
	b.s.copies.pools[pid] = &hubCopy{target: "hub", list: hubList{cat: cat, kept: kept}}
	beside(t, b.s, "sub", "backup:a2")
}

func TestSweepWork(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	old, before := now.Add(-25*time.Hour), now.Add(-time.Second)
	write(t, outside, "f", "x", old)
	const ours = ".stversions/" + WorkPrefix
	for rel, at := range map[string]time.Time{ours + "old": before, ours + "new": now.Add(time.Second), ours + "older": old,
		// not made by a restore: the name or the file in it is missing
		ours + "x-1": old, ours + "0123456789abcd": old, ours + "nofile": old, ours + "folder": old, ours + "link1": old, ours: old,
		".stversions/other": old, ".stversions/sub/" + WorkPrefix + "old": old, WorkPrefix + "old": old} {
		write(t, dir, rel+"/a/f", "x", old)
		symlink(t, outside, filepath.Join(dir, rel, "l"))
		switch strings.TrimPrefix(rel, ours) {
		case "nofile":
		case "folder":
			write(t, dir, rel+"/"+holdName+"/f", "x", old)
		case "link1":
			symlink(t, filepath.Join(outside, "f"), filepath.Join(dir, rel, holdName))
		default:
			write(t, dir, rel+"/"+holdName, "", old)
		}
		if err := os.Chtimes(filepath.Join(dir, rel), at, at); err != nil {
			t.Fatal(err)
		}
	}
	write(t, dir, ours+"file", "x", old)
	symlink(t, outside, filepath.Join(dir, ours+"link"))
	want := snapshot(t, dir)
	for p := range want {
		if strings.HasPrefix(p, ours+"old") {
			delete(want, p)
		}
	}
	later := func(now time.Time) func() time.Time {
		return func() time.Time { defer func() { now = now.Add(100 * time.Hour) }(); return now }
	}
	NewService(Deps{Pools: pools{dir}, Now: later(now)}).SweepWork(context.Background())
	wantAdded(t, want, dir)

	linked := t.TempDir() // a link instead of .stversions is not followed
	symlink(t, filepath.Join(dir, ".stversions"), filepath.Join(linked, ".stversions"))
	NewService(Deps{Pools: pools{linked}, Now: later(now.Add(100 * time.Hour))}).SweepWork(context.Background())
	NewService(Deps{Pools: notMember{dir}, Now: later(now.Add(100 * time.Hour))}).SweepWork(context.Background())
	wantAdded(t, want, dir)
	if read(t, filepath.Join(outside, "f")) != "x" {
		t.Fatal("followed a link")
	}
}

// A sweep that is cut short leaves what the next one needs to go on.
func TestRemoveWorkIsResumed(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	name := WorkPrefix + "abc"
	write(t, dir, name+"/"+holdName, "", at)
	write(t, dir, name+"/a/f", "x", at)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	lock(t, filepath.Join(dir, name, "a"))
	if err := removeWork(root, name); err == nil {
		t.Fatal("no error")
	}
	if ours, err := isWork(root, name); !ours || err != nil {
		t.Fatal(ours, err)
	}
	os.Chmod(filepath.Join(dir, name, "a"), 0o755)
	if err := removeWork(root, name); err != nil || len(snapshot(t, dir)) != 0 {
		t.Fatal(err, snapshot(t, dir))
	}
}

// The sweep leaves the working folders of this process alone, however old the
// clock of the disk makes them look.
func TestSweepWorkLeavesOwn(t *testing.T) {
	pool := t.TempDir()
	w, err := newWorkFolder(pool, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := sweepWork(pool, time.Now().Add(100*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pool, w.name)); err != nil {
		t.Fatalf("the copy that is running was removed: %v", err)
	}
	if err := w.remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pool, w.name)); !os.IsNotExist(err) {
		t.Fatal("left behind", err)
	}
}
