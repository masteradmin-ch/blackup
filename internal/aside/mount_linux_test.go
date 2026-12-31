package aside

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// inNamespace runs the test in a namespace in which it may mount. It is false in
// the outer process, which has only started the inner one.
func inNamespace(t *testing.T) bool {
	t.Helper()
	const env = "BLACKUP_TEST_IN_NAMESPACE"
	if os.Getenv(env) != "" {
		return true
	}
	if out, err := exec.Command("unshare", "-Urm", "true").CombinedOutput(); err != nil {
		t.Skipf("no mounts possible here: %v %s", err, out)
	}
	cmd := exec.Command("unshare", "-Urm", os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), env+"=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return false
}

// A folder of the same file system that is mounted in the pool has the same
// device number. Its files are the originals from elsewhere.
func TestBindMountStays(t *testing.T) {
	if !inNamespace(t) {
		return
	}
	dir, root := newPool(t)
	outside := t.TempDir()
	write(t, outside, "original")
	old := "20260101-000000"
	write(t, dir, "d/a~20261231-115229.txt", "d/sub/b", Dir+"/"+old+"/d/c")
	for _, p := range []string{"d/sub/mounted", Dir + "/" + old + "/d/mounted"} {
		p = filepath.Join(dir, p)
		mkdir(t, p)
		if err := syscall.Mount(outside, p, "", syscall.MS_BIND, ""); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { syscall.Unmount(p, syscall.MNT_DETACH) })
	}
	chmod(t, outside, 0o555)
	t.Cleanup(func() { os.Chmod(outside, 0o755) })

	mustStay(t, dir, root, "d")
	mustStay(t, dir, root, "d/sub/mounted")
	removed, err := Sweep(root, time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), time.Hour, always)
	if err == nil || errors.Is(err, os.ErrNotExist) || len(removed) != 0 {
		t.Errorf("%q %v", removed, err)
	}
	if _, err := os.Stat(filepath.Join(outside, "original")); err != nil {
		t.Error(err)
	}
	if fi, err := os.Stat(outside); err != nil || fi.Mode().Perm() != 0o555 {
		t.Errorf("%v %v", fi, err)
	}
}
