package cli

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// fakeDaemon serves GET /v1/status on a unix socket at path, answering with
// device name name; everything else is 404.
func fakeDaemon(t *testing.T, path, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(model.StatusView{DeviceName: name, APILevel: model.APILevel})
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { srv.Close() })
}

// privateDir returns a new folder with mode 0700 (t.TempDir gives 0755),
// one the socket rule accepts as XDG_RUNTIME_DIR.
func privateDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.Chmod(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

// runReal runs the CLI with the real connect().
func runReal(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Connect: connect}
	code := a.Run(args)
	return code, out.String(), errb.String()
}

// container case: the daemon started without XDG_RUNTIME_DIR listens in
// the state folder; the CLI runs with XDG_RUNTIME_DIR set.
func TestCLIFindsDaemonAtStateSocket(t *testing.T) {
	defer config.SetRunUserBaseForTest(filepath.Join(t.TempDir(), "none"))()
	state := t.TempDir()
	t.Setenv("BLACKUP_HOME", "")
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("XDG_RUNTIME_DIR", privateDir(t))
	fakeDaemon(t, filepath.Join(state, "blackup", "blackup.sock"), "statehost")
	code, out, errOut := runReal(t, "status")
	if code != 0 || !strings.Contains(out, "statehost") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

// Reverse: the daemon listens in XDG_RUNTIME_DIR (systemd); the CLI runs
// without the variable (sudo -u) and finds it below /run/user/<uid>.
func TestCLIFindsDaemonAtRunUserSocket(t *testing.T) {
	base := t.TempDir()
	run := filepath.Join(base, strconv.Itoa(os.Getuid()))
	if err := os.Mkdir(run, 0o700); err != nil {
		t.Fatal(err)
	}
	defer config.SetRunUserBaseForTest(base)()
	t.Setenv("BLACKUP_HOME", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", "")
	fakeDaemon(t, filepath.Join(run, "blackup.sock"), "runhost")
	code, out, errOut := runReal(t, "status")
	if code != 0 || !strings.Contains(out, "runhost") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

// S1: candidate 1 is a live socket of another user and nothing else
// answers: the real client path never dials it.
func TestCLINeverDialsForeignFirstSocket(t *testing.T) {
	defer config.SetRunUserBaseForTest(filepath.Join(t.TempDir(), "none"))()
	run := privateDir(t)
	t.Setenv("BLACKUP_HOME", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", run)
	sock := filepath.Join(run, "blackup.sock")
	fakeDaemon(t, sock, "foreignhost")
	uid := os.Getuid()
	// the runtime folder stays ours; only the socket file is foreign
	defer config.SetOwnerOfForTest(func(fi fs.FileInfo) int {
		if fi.Mode().Type() == fs.ModeSocket {
			return uid + 1
		}
		return uid
	})()
	code, out, errOut := runReal(t, "status")
	if code == 0 || strings.Contains(out, "foreignhost") {
		t.Fatalf("connected to a foreign socket: code %d, out %q", code, out)
	}
	if want := "socket " + sock + " belongs to another user"; !strings.Contains(errOut, want) {
		t.Fatalf("stderr %q, want %q", errOut, want)
	}
}

// S1: a regular file at candidate 1 is never dialed.
func TestCLINeverDialsNonSocketFirst(t *testing.T) {
	defer config.SetRunUserBaseForTest(filepath.Join(t.TempDir(), "none"))()
	run := privateDir(t)
	t.Setenv("BLACKUP_HOME", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", run)
	sock := filepath.Join(run, "blackup.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runReal(t, "status")
	if code != 1 || !strings.Contains(errOut, "socket "+sock+" is not a socket") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}
