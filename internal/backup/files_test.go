package backup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mode(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func TestFilesEnsureCreatesPrivateDirs(t *testing.T) {
	f := Files{Dir: filepath.Join(t.TempDir(), "backup")}
	if err := f.Ensure(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{f.Dir, f.StatusDir(), f.RunsDir(), f.IndexDir(), f.CatalogueDir(), f.BorgBase()} {
		if m := mode(t, d); m != 0o700 {
			t.Errorf("%s mode %o", d, m)
		}
	}
}

func TestPassphraseIsRandomAndWrittenOnce(t *testing.T) {
	a, err := GeneratePassphrase()
	b, _ := GeneratePassphrase()
	if err != nil || len(a) != 43 || a == b {
		t.Fatalf("%q %q %v", a, b, err)
	}
	p := filepath.Join(t.TempDir(), "passphrase")
	if err := WritePassphrase(p, a); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, p); m != 0o600 {
		t.Fatalf("mode %o", m)
	}
	if got, _ := os.ReadFile(p); string(got) != a+"\n" {
		t.Fatalf("%q", got)
	}
	if err := WritePassphrase(p, b); !errors.Is(err, ErrPassphraseExists) {
		t.Fatalf("overwrite: %v", err)
	}
}

func TestValidPoolID(t *testing.T) {
	for id, ok := range map[string]bool{"abcd2345abcd2345": true, "abcd2345": false, "ab": false, "../x": false, "ABCD": false, "abc1": false} {
		if ValidPoolID(id) != ok {
			t.Errorf("ValidPoolID(%q) != %v", id, ok)
		}
	}
}

func TestFilesEnsureTightensExistingDirs(t *testing.T) {
	f := Files{Dir: filepath.Join(t.TempDir(), "backup")}
	if err := os.MkdirAll(f.StatusDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.Ensure(); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, f.StatusDir()); m != 0o700 {
		t.Fatalf("mode %o", m)
	}
}

func writeFile(t *testing.T, p string, b []byte, perm os.FileMode) {
	t.Helper()
	if err := os.WriteFile(p, b, perm); err != nil {
		t.Fatal(err)
	}
}

func TestFilesEnsureIsIdempotent(t *testing.T) {
	f := Files{Dir: filepath.Join(t.TempDir(), "backup")}
	for range 2 {
		if err := f.Ensure(); err != nil {
			t.Fatal(err)
		}
	}
	if m := mode(t, f.BorgBase()); m != 0o700 {
		t.Fatalf("mode %o", m)
	}
}

func TestWritePassphraseFailureLeavesNoFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "passphrase")
	orig := syncFile
	defer func() { syncFile = orig }()
	syncFile = func(*os.File) error { return errors.New("disk full") }
	if err := WritePassphrase(p, "secret"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a failed write left a file behind: %v", err)
	}
	syncFile = orig
	if err := WritePassphrase(p, "secret"); err != nil {
		t.Fatalf("retry after a failure: %v", err)
	}
}

func TestValidPoolIDAcceptsRealIDs(t *testing.T) {
	if !ValidPoolID("mfrggzdfmztwq2lk") { // 16 characters like real pool IDs
		t.Fatal("real pool id rejected")
	}
	if _, err := poolFile("/d", "../x", ".json"); err == nil {
		t.Fatal("path traversal accepted")
	}
}
