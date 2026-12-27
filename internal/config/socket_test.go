package config

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"
)

// stubRunUser points the /run/user base and the uid at test values and
// restores them after the test.
func stubRunUser(t *testing.T, base string, uid int) {
	t.Helper()
	oldBase, oldUID := runUserBase, currentUID
	runUserBase, currentUID = base, func() int { return uid }
	t.Cleanup(func() { runUserBase, currentUID = oldBase, oldUID })
}

func stubOwner(t *testing.T, uid int) {
	t.Helper()
	old := ownerOf
	ownerOf = func(fs.FileInfo) int { return uid }
	t.Cleanup(func() { ownerOf = old })
}

// privateDir returns a new folder with mode 0700 (t.TempDir gives 0755),
// one the socket rule accepts as a runtime folder.
func privateDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.Chmod(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

// userDir creates base/<uid> with mode perm and returns it.
func userDir(t *testing.T, base string, uid int, perm os.FileMode) string {
	t.Helper()
	d := filepath.Join(base, strconv.Itoa(uid))
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d, perm); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestRuntimeDirXDG(t *testing.T) {
	uid := os.Getuid()
	x := privateDir(t)
	if got := runtimeDir(x, uid, t.TempDir(), "/state"); got != x {
		t.Fatalf("absolute xdg: got %s", got)
	}
	if got := runtimeDir(x+"/", uid, t.TempDir(), "/state"); got != x {
		t.Fatalf("xdg with trailing slash: got %s", got)
	}
	if got := runtimeDir("x", uid, filepath.Join(t.TempDir(), "none"), "/state"); got != "/state" {
		t.Fatalf("relative xdg must be ignored: got %s", got)
	}
}

// S2: XDG_RUNTIME_DIR passes the same check as /run/user/<uid> (a real
// folder of the uid, no group/other bits); otherwise rules 2/3 apply.
func TestRuntimeDirXDGRejected(t *testing.T) {
	uid := os.Getuid()
	none := filepath.Join(t.TempDir(), "none")
	t.Run("foreign owner", func(t *testing.T) {
		x := privateDir(t)
		stubOwner(t, uid+1)
		if got := runtimeDir(x, uid, none, "/state"); got != "/state" {
			t.Fatalf("got %s", got)
		}
	})
	t.Run("group/other bits", func(t *testing.T) {
		x := t.TempDir()
		if err := os.Chmod(x, 0o755); err != nil {
			t.Fatal(err)
		}
		if got := runtimeDir(x, uid, none, "/state"); got != "/state" {
			t.Fatalf("got %s", got)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		real := privateDir(t)
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(real, link); err != nil {
			t.Fatal(err)
		}
		for _, x := range []string{link, link + "/"} {
			if got := runtimeDir(x, uid, none, "/state"); got != "/state" {
				t.Fatalf("%s: got %s", x, got)
			}
		}
	})
	t.Run("missing", func(t *testing.T) {
		if got := runtimeDir(none, uid, none, "/state"); got != "/state" {
			t.Fatalf("got %s", got)
		}
	})
	t.Run("falls through to run/user", func(t *testing.T) {
		base := t.TempDir()
		d := userDir(t, base, uid, 0o700)
		x := t.TempDir()
		if err := os.Chmod(x, 0o755); err != nil {
			t.Fatal(err)
		}
		if got := runtimeDir(x, uid, base, "/state"); got != d {
			t.Fatalf("got %s, want %s", got, d)
		}
	})
}

// Review focus 2: the hub's service user via sudo -u has no XDG_RUNTIME_DIR
// but a systemd-managed /run/user/<uid>.
func TestRuntimeDirRunUser(t *testing.T) {
	uid := os.Getuid()
	base := t.TempDir()
	d := userDir(t, base, uid, 0o700)
	if got := runtimeDir("", uid, base, "/state"); got != d {
		t.Fatalf("got %s, want %s", got, d)
	}
}

func TestRuntimeDirRunUserRejected(t *testing.T) {
	uid := os.Getuid()
	t.Run("group/other bits", func(t *testing.T) {
		base := t.TempDir()
		userDir(t, base, uid, 0o755)
		if got := runtimeDir("", uid, base, "/state"); got != "/state" {
			t.Fatalf("got %s", got)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		base := t.TempDir()
		target := filepath.Join(t.TempDir(), "real")
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(base, strconv.Itoa(uid))); err != nil {
			t.Fatal(err)
		}
		if got := runtimeDir("", uid, base, "/state"); got != "/state" {
			t.Fatalf("got %s", got)
		}
	})
	t.Run("foreign owner", func(t *testing.T) {
		base := t.TempDir()
		userDir(t, base, uid, 0o700)
		stubOwner(t, uid+1)
		if got := runtimeDir("", uid, base, "/state"); got != "/state" {
			t.Fatalf("got %s", got)
		}
	})
	t.Run("missing", func(t *testing.T) {
		if got := runtimeDir("", uid, t.TempDir(), "/state"); got != "/state" {
			t.Fatalf("got %s", got)
		}
	})
	t.Run("regular file", func(t *testing.T) {
		base := t.TempDir()
		if err := os.WriteFile(filepath.Join(base, strconv.Itoa(uid)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := runtimeDir("", uid, base, "/state"); got != "/state" {
			t.Fatalf("got %s", got)
		}
	})
}

func TestSocketCandidatesOrderAndDedup(t *testing.T) {
	uid := os.Getuid()
	base := t.TempDir()
	run := userDir(t, base, uid, 0o700)
	stubRunUser(t, base, uid)
	t.Setenv("BLACKUP_HOME", "")
	t.Setenv("XDG_STATE_HOME", "/x/state")
	state := "/x/state/blackup/blackup.sock"
	own := filepath.Join(run, "blackup.sock")

	t.Setenv("XDG_RUNTIME_DIR", run)
	p, err := ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{own, state}; p.Socket != own || !slices.Equal(p.SocketCandidates, want) {
		t.Fatalf("xdg = run/user: socket %s, candidates %v, want %v", p.Socket, p.SocketCandidates, want)
	}

	other := privateDir(t)
	t.Setenv("XDG_RUNTIME_DIR", other)
	p, _ = ResolvePaths()
	if want := []string{filepath.Join(other, "blackup.sock"), own, state}; p.Socket != want[0] || !slices.Equal(p.SocketCandidates, want) {
		t.Fatalf("xdg = /other: socket %s, candidates %v, want %v", p.Socket, p.SocketCandidates, want)
	}

	t.Setenv("XDG_RUNTIME_DIR", "")
	p, _ = ResolvePaths()
	if want := []string{own, state}; p.Socket != own || !slices.Equal(p.SocketCandidates, want) {
		t.Fatalf("no xdg: socket %s, candidates %v, want %v", p.Socket, p.SocketCandidates, want)
	}

	home := t.TempDir()
	t.Setenv("BLACKUP_HOME", home)
	p, _ = ResolvePaths()
	if want := []string{filepath.Join(home, "blackup.sock")}; !slices.Equal(p.SocketCandidates, want) {
		t.Fatalf("BLACKUP_HOME: candidates %v, want %v", p.SocketCandidates, want)
	}
}

// listen starts a unix listener at path that accepts and closes connections.
func listen(t *testing.T, path string) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
}

func dialUnix(s string) error {
	c, err := net.Dial("unix", s)
	if err != nil {
		return err
	}
	return c.Close()
}

func TestPickSocket(t *testing.T) {
	uid := os.Getuid()
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.sock")
	live := filepath.Join(dir, "live.sock")
	listen(t, live)
	if got, err := PickSocket([]string{missing, live}, uid, dialUnix); err != nil || got != live {
		t.Fatalf("got %s, want %s", got, live)
	}
}

func TestPickSocketSkipsMissingWithoutDial(t *testing.T) {
	dir := t.TempDir()
	var dialed []string
	dial := func(s string) error { dialed = append(dialed, s); return os.ErrNotExist }
	a, b := filepath.Join(dir, "a.sock"), filepath.Join(dir, "b.sock")
	if got, err := PickSocket([]string{a, b}, os.Getuid(), dial); err != nil || got != a {
		t.Fatalf("got %s, want first candidate", got)
	}
	if len(dialed) != 0 {
		t.Fatalf("dialed missing sockets: %v", dialed)
	}
}

// Review focus 3: su without -l carries another user's XDG_RUNTIME_DIR; a
// socket of another owner is never connected to.
func TestPickSocketSkipsForeignOwner(t *testing.T) {
	uid := os.Getuid()
	dir := t.TempDir()
	first := filepath.Join(dir, "first.sock")
	live := filepath.Join(dir, "live.sock")
	listen(t, live)
	stubOwner(t, uid+1)
	dialed := false
	dial := func(s string) error { dialed = true; return dialUnix(s) }
	if got, err := PickSocket([]string{first, live}, uid, dial); err != nil || got != first {
		t.Fatalf("got %s, want cands[0]", got)
	}
	if dialed {
		t.Fatal("dialed a foreign-owned socket")
	}
}

func TestPickSocketNoneAlive(t *testing.T) {
	uid := os.Getuid()
	dir := t.TempDir()
	stale := filepath.Join(dir, "stale.sock")
	staleSocket(t, stale)
	a := filepath.Join(dir, "a.sock")
	if got, err := PickSocket([]string{a, stale}, uid, dialUnix); err != nil || got != a {
		t.Fatalf("got %s, want cands[0]", got)
	}
}

func TestPickSocketSkipsRegularFile(t *testing.T) {
	uid := os.Getuid()
	dir := t.TempDir()
	file := filepath.Join(dir, "file.sock")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(dir, "live.sock")
	listen(t, live)
	dialed := []string{}
	dial := func(s string) error { dialed = append(dialed, s); return dialUnix(s) }
	if got, err := PickSocket([]string{file, live}, uid, dial); err != nil || got != live {
		t.Fatalf("got %s, want %s", got, live)
	}
	if !slices.Equal(dialed, []string{live}) {
		t.Fatalf("dialed %v", dialed)
	}
}

func TestPickSocketEmpty(t *testing.T) {
	if got, err := PickSocket(nil, os.Getuid(), dialUnix); err != nil || got != "" {
		t.Fatalf("got %q", got)
	}
}

// staleSocket leaves a socket file at path that nobody ever listened on:
// mknod creates the node without any socket, so no listening fd exists that
// a forked child could inherit; a connect always gets ECONNREFUSED. Mirrors
// stale_socket in gui/src-tauri/src/platform.rs.
func staleSocket(t *testing.T, path string) {
	t.Helper()
	if err := syscall.Mknod(path, syscall.S_IFSOCK|0o600, 0); err != nil {
		t.Fatal(err)
	}
}

// S1: nothing answered and the primary socket is an own stale socket:
// returned as before, so the client reports "daemon not running".
func TestPickSocketOwnStaleFirst(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.sock")
	staleSocket(t, first)
	got, err := PickSocket([]string{first}, os.Getuid(), dialUnix)
	if err != nil || got != first {
		t.Fatalf("got %q, %v", got, err)
	}
}

// S1: a live socket of another user at candidate 1 with no live fallback is
// refused with a typed error, never dialed.
func TestPickSocketForeignFirstNotDialed(t *testing.T) {
	uid := os.Getuid()
	dir := t.TempDir()
	first := filepath.Join(dir, "first.sock")
	listen(t, first)
	stubOwner(t, uid+1)
	dialed := false
	dial := func(s string) error { dialed = true; return dialUnix(s) }
	got, err := PickSocket([]string{first, filepath.Join(dir, "state.sock")}, uid, dial)
	var ue *UnsafeSocketError
	if !errors.As(err, &ue) || ue.Path != first || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
	if want := "socket " + first + " belongs to another user"; err.Error() != want {
		t.Fatalf("error %q, want %q", err, want)
	}
	if dialed {
		t.Fatal("dialed a foreign-owned socket")
	}
}

// S1: a regular file at candidate 1 is refused, never dialed.
func TestPickSocketRegularFileFirstNotDialed(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.sock")
	if err := os.WriteFile(first, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dialed := false
	dial := func(s string) error { dialed = true; return dialUnix(s) }
	got, err := PickSocket([]string{first}, os.Getuid(), dial)
	var ue *UnsafeSocketError
	if !errors.As(err, &ue) || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
	if want := "socket " + first + " is not a socket"; err.Error() != want {
		t.Fatalf("error %q, want %q", err, want)
	}
	if dialed {
		t.Fatal("dialed a regular file")
	}
}

// S1: a symlink at candidate 1 (even to an own live socket) is not a socket.
func TestPickSocketSymlinkFirstNotDialed(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "live.sock")
	listen(t, live)
	first := filepath.Join(dir, "first.sock")
	if err := os.Symlink(live, first); err != nil {
		t.Fatal(err)
	}
	got, err := PickSocket([]string{first}, os.Getuid(), dialUnix)
	var ue *UnsafeSocketError
	if !errors.As(err, &ue) || ue.Reason != "is not a socket" || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
}
