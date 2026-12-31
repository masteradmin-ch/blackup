package realdir

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// An older kernel, and one that does not know the call: the device decides.
func TestSameMountWithoutID(t *testing.T) {
	t.Cleanup(func() { statx = unix.Statx })
	dir, root := newRoot(t)
	if err := os.Mkdir(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	n := uint64(0)
	for name, f := range map[string]func(int, string, int, int, *unix.Statx_t) error{
		"not in the answer": func(_ int, _ string, _, _ int, st *unix.Statx_t) error { n++; st.Mnt_id = n; return nil },
		"no such call":      func(int, string, int, int, *unix.Statx_t) error { return unix.ENOSYS },
		"filtered":          func(int, string, int, int, *unix.Statx_t) error { return unix.EPERM },
	} {
		statx = f
		if same, err := SameMount(root, "a", root); err != nil || !same {
			t.Errorf("%s: %v %v", name, same, err)
		}
	}
	statx = func(int, string, int, int, *unix.Statx_t) error { return unix.EIO }
	if _, err := SameMount(root, "a", root); err == nil {
		t.Error("an error must not pass for an answer")
	}
}

func TestSameMount(t *testing.T) {
	const env = "BLACKUP_TEST_IN_NAMESPACE"
	if os.Getenv(env) == "" {
		if out, err := exec.Command("unshare", "-Urm", "true").CombinedOutput(); err != nil {
			t.Skipf("no mounts possible here: %v %s", err, out)
		}
		cmd := exec.Command("unshare", "-Urm", os.Args[0], "-test.run=^TestSameMount$", "-test.v")
		cmd.Env = append(os.Environ(), env+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	dir, root := newRoot(t)
	for _, name := range []string{"plain", "bind", "tmpfs"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bind, tmpfs := filepath.Join(dir, "bind"), filepath.Join(dir, "tmpfs")
	if err := syscall.Mount(filepath.Join(dir, "plain"), bind, "", syscall.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Unmount(bind, syscall.MNT_DETACH) })
	if err := syscall.Mount("tmpfs", tmpfs, "tmpfs", 0, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Unmount(tmpfs, syscall.MNT_DETACH) })
	for name, want := range map[string]bool{".": true, "plain": true, "bind": false, "tmpfs": false} {
		if same, err := SameMount(root, name, root); err != nil || same != want {
			t.Errorf("%s: %v %v", name, same, err)
		}
		at, err := Enter(root, name)
		if err != nil {
			t.Fatal(err)
		}
		if same, err := SameMount(at, ".", root); err != nil || same != want {
			t.Errorf("%s opened: %v %v", name, same, err)
		}
		at.Close()
	}
}
