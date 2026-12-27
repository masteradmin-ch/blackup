package pathguard

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func mustNorm(t *testing.T, p string) string {
	t.Helper()
	n, err := Normalize(p)
	if err != nil {
		t.Fatalf("Normalize(%q): %v", p, err)
	}
	return n
}

func TestNormalizeExpandsHomeAndCleans(t *testing.T) {
	home, _ := os.UserHomeDir()
	got := mustNorm(t, "~/a/../b/")
	want, _ := filepath.EvalSymlinks(home)
	if got != filepath.Join(want, "b") {
		t.Fatalf("got %q, want %q", got, filepath.Join(want, "b"))
	}
}

func TestNormalizeResolvesSymlinkPrefix(t *testing.T) {
	dir := mustNorm(t, t.TempDir())
	real := filepath.Join(dir, "real")
	os.Mkdir(real, 0o755)
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if got := mustNorm(t, filepath.Join(link, "not", "yet")); got != filepath.Join(real, "not", "yet") {
		t.Fatalf("got %q", got)
	}
}

func TestWithin(t *testing.T) {
	cases := []struct {
		parent, child string
		want          bool
	}{
		{"/a/proj", "/a/proj/x", true},
		{"/a/proj", "/a/proj", false},
		{"/a/proj", "/a/project", false},
		{"/a/proj", "/a", false},
		{"/", "/a", true},
	}
	for _, c := range cases {
		if got := Within(c.parent, c.child); got != c.want {
			t.Errorf("Within(%q,%q) = %v, want %v", c.parent, c.child, got, c.want)
		}
	}
}

func testRules(t *testing.T) (Rules, string) {
	base := mustNorm(t, t.TempDir())
	home := filepath.Join(base, "home")
	state := filepath.Join(home, ".local", "state", "blackup")
	os.MkdirAll(state, 0o700)
	return Rules{Home: home, StateDir: state}, home
}

func TestCheckConflicts(t *testing.T) {
	r, home := testRules(t)
	pool := filepath.Join(home, "projects")
	os.MkdirAll(pool, 0o755)
	existing := []Existing{{PoolName: "projects", Path: pool}}

	cases := []struct {
		name string
		path string
		kind ConflictKind
	}{
		{"same", pool, Same},
		{"inside", filepath.Join(pool, "sub"), Inside},
	}
	for _, c := range cases {
		var ce *ConflictError
		err := r.Check(c.path, existing)
		if !errors.As(err, &ce) || ce.Kind != c.kind || ce.PoolName != "projects" {
			t.Errorf("%s: err = %v, want conflict %s", c.name, err, c.kind)
		}
	}

	outer := filepath.Join(home, "outer")
	inner := filepath.Join(outer, "inner")
	os.MkdirAll(inner, 0o755)
	var ce *ConflictError
	if err := r.Check(outer, []Existing{{PoolName: "inner", Path: inner}}); !errors.As(err, &ce) || ce.Kind != Contains {
		t.Errorf("outer around inner: err = %v, want Contains", err)
	}
	if err := r.Check(filepath.Join(home, "project"), existing); err != nil {
		t.Errorf("sibling with common prefix must be allowed: %v", err)
	}
}

func TestCheckForbidden(t *testing.T) {
	r, home := testRules(t)
	for _, p := range []string{"/", "/etc", "/etc/foo", "/usr/share/x", "/proc/1", "/tmp", "/var", home, r.StateDir, filepath.Join(r.StateDir, "x"), filepath.Dir(home)} {
		if err := r.Check(p, nil); err == nil {
			t.Errorf("Check(%q) = nil, want error", p)
		}
	}
	if err := r.Check(filepath.Join(home, "ok"), nil); err != nil {
		t.Errorf("home subdir must be allowed: %v", err)
	}
}

func TestCheckNotDirAndNotWritable(t *testing.T) {
	r, home := testRules(t)
	f := filepath.Join(home, "file")
	os.WriteFile(f, []byte("x"), 0o644)
	if err := r.Check(f, nil); !errors.Is(err, ErrNotDir) {
		t.Errorf("file: err = %v, want ErrNotDir", err)
	}
	ro := filepath.Join(home, "ro")
	os.Mkdir(ro, 0o555)
	t.Cleanup(func() { os.Chmod(ro, 0o755) })
	if os.Getuid() != 0 {
		if err := r.Check(filepath.Join(ro, "new"), nil); !errors.Is(err, ErrNotWritable) {
			t.Errorf("read-only parent: err = %v, want ErrNotWritable", err)
		}
	}
}

func TestCheckUnicodeAndSpaces(t *testing.T) {
	r, home := testRules(t)
	p := filepath.Join(home, "Meine Projekte", "Über straße")
	if err := r.Check(mustNorm(t, p), nil); err != nil {
		t.Fatalf("unicode path rejected: %v", err)
	}
}

func TestCheckSymlinkToExistingPool(t *testing.T) {
	r, home := testRules(t)
	pool := filepath.Join(home, "projects")
	os.MkdirAll(pool, 0o755)
	link := filepath.Join(home, "alias")
	os.Symlink(pool, link)
	var ce *ConflictError
	if err := r.Check(mustNorm(t, link), []Existing{{PoolName: "projects", Path: pool}}); !errors.As(err, &ce) || ce.Kind != Same {
		t.Fatalf("symlink to pool: err = %v, want Same conflict", err)
	}
}
