package daemon

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// fakeSyncthing writes a fake "syncthing" binary that answers --version and
// generate the way the real binary does, and runs serveScript for "serve" —
// letting tests drive Supervisor/Run's failure paths without a real
// Syncthing instance.
func fakeSyncthing(t *testing.T, serveScript string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "syncthing")
	script := "#!/bin/sh\n" +
		"case \"$1\" in\n" +
		"  --version)\n" +
		"    echo 'syncthing v2.1.3 \"Hafnium Hornet\" (go1.26.7 linux-amd64) mockbuild'\n" +
		"    exit 0 ;;\n" +
		"  generate)\n" +
		"    for a in \"$@\"; do case \"$a\" in --home=*) h=\"${a#--home=}\";; esac; done\n" +
		"    mkdir -p \"$h\"\n" +
		"    touch \"$h/cert.pem\"\n" +
		"    exit 0 ;;\n" +
		"  device-id)\n" +
		"    echo SAME-ID\n" +
		"    exit 0 ;;\n" +
		"  serve)\n" +
		"    " + serveScript + "\n" +
		"    ;;\n" +
		"esac\n" +
		"exit 1\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// captureLog returns a logger writing to buf (at Debug level, so tests see
// everything) and the buffer itself.
func captureLog() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

// runTestPaths prepares a fresh BLACKUP_HOME with config.json pointing at
// bin as the Syncthing binary, using only loopback/local settings so the
// daemon never touches the network.
func runTestPaths(t *testing.T, bin string) config.Paths {
	t.Helper()
	t.Setenv("BLACKUP_HOME", t.TempDir())
	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SyncthingPath = bin
	cfg.ListenAddresses = []string{"tcp://127.0.0.1:0"}
	cfg.DisableGlobalDiscovery, cfg.DisableLocalDiscovery, cfg.DisableRelays, cfg.DisableNAT = true, true, true, true
	if err := cfg.Save(paths.ConfigFile); err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestStartingGateAnswersStartingUntilOpened(t *testing.T) {
	g := &startingGate{}
	dir, err := os.MkdirTemp("", "bkg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: g}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	c := api.NewClient(sock)
	_, err = c.Status(context.Background())
	var me *model.Error
	if !errors.As(err, &me) || !strings.Contains(me.Message, "starting") {
		t.Fatalf("status while starting: %v", err)
	}
	g.open(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"device_id":"ME"}`))
	}))
	st, err := c.Status(context.Background())
	if err != nil || st.DeviceID != "ME" {
		t.Fatalf("status after open: %+v %v", st, err)
	}
}

// syncthingProcsFor lists running syncthing processes serving home.
func syncthingProcsFor(t *testing.T, home string) []string {
	t.Helper()
	ents, _ := os.ReadDir("/proc")
	var out []string
	for _, e := range ents {
		cmd, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		if bytes.Contains(cmd, []byte("--home="+home)) {
			out = append(out, e.Name()+": "+string(bytes.ReplaceAll(cmd, []byte{0}, []byte{' '})))
		}
	}
	return out
}

func TestRunSmoke(t *testing.T) {
	if _, err := exec.LookPath("syncthing"); err != nil || testing.Short() {
		t.Skip("syncthing not installed")
	}
	base, _ := os.MkdirTemp("", "bkd")
	t.Cleanup(func() { os.RemoveAll(base) })
	t.Setenv("BLACKUP_HOME", base)
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/latest" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Write([]byte(`{"tag_name":"v99.0.0"}`))
	}))
	defer releases.Close()
	t.Setenv("BLACKUP_UPDATE_URL", releases.URL)
	paths, _ := config.ResolvePaths()
	cfg, _ := config.Load(paths.ConfigFile)
	cfg.ListenAddresses = []string{"tcp://127.0.0.1:0"}
	cfg.DisableGlobalDiscovery, cfg.DisableLocalDiscovery, cfg.DisableRelays, cfg.DisableNAT = true, true, true, true
	cfg.ReconcileIntervalS = 1
	if err := cfg.Save(paths.ConfigFile); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, paths, quiet()) }()

	c := api.NewClient(paths.Socket)
	deadline := time.Now().Add(60 * time.Second)
	for {
		if _, err := c.Status(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon did not come up")
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := Run(context.Background(), paths, quiet()); !errors.Is(err, api.ErrDaemonRunning) {
		t.Fatalf("second daemon: %v", err)
	}
	if procs := syncthingProcsFor(t, paths.SyncthingHome); len(procs) != 1 {
		t.Fatalf("syncthing processes while running: %v", procs)
	}
	if v, err := c.UpdateCheck(ctx); err != nil || v.Latest != "v99.0.0" || !v.Enabled {
		t.Fatalf("update check: %+v %v", v, err)
	}
	if v, err := c.UpdateSettings(ctx, model.UpdateSettingsRequest{}); err != nil || v.Enabled || v.Latest != "v99.0.0" {
		t.Fatalf("daily check off: %+v %v", v, err)
	}
	if _, err := os.Stat(paths.UpdateFile()); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "bkdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if _, err := c.CreatePool(ctx, "smoke", dir, false); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(30 * time.Second)
	for {
		list, _ := c.ListPools(ctx)
		if len(list) == 1 && list[0].State == "idle" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pool never became idle: %+v", list)
		}
		time.Sleep(300 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(dir, ".stfolder")); err != nil {
		t.Fatal("Syncthing did not take over the pool folder")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("daemon did not stop")
	}
	if _, err := c.Status(context.Background()); !errors.Is(err, api.ErrUnreachable) {
		t.Fatalf("daemon still reachable after stop: %v", err)
	}
	if procs := syncthingProcsFor(t, paths.SyncthingHome); len(procs) != 0 {
		t.Fatalf("syncthing left running after stop: %v", procs)
	}
}

// TestRunLogsStartupInfo checks finding 4 of the final review: the daemon
// logs its lifecycle clearly at Info (startup with version/paths/device ID,
// api listening, shutdown) and never logs the Syncthing API key. Runs a real
// Syncthing since the fake binary from fakeSyncthing cannot serve the GUI
// API well enough to reach the "running"/"stopping" log lines.
func TestRunLogsStartupInfo(t *testing.T) {
	if _, err := exec.LookPath("syncthing"); err != nil || testing.Short() {
		t.Skip("syncthing not installed")
	}
	base, _ := os.MkdirTemp("", "bkd")
	t.Cleanup(func() { os.RemoveAll(base) })
	t.Setenv("BLACKUP_HOME", base)
	paths, _ := config.ResolvePaths()
	cfg, _ := config.Load(paths.ConfigFile)
	cfg.ListenAddresses = []string{"tcp://127.0.0.1:0"}
	cfg.DisableGlobalDiscovery, cfg.DisableLocalDiscovery, cfg.DisableRelays, cfg.DisableNAT = true, true, true, true
	cfg.ReconcileIntervalS = 1
	if err := cfg.Save(paths.ConfigFile); err != nil {
		t.Fatal(err)
	}
	log, buf := captureLog()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, paths, log) }()

	c := api.NewClient(paths.Socket)
	deadline := time.Now().Add(60 * time.Second)
	for {
		if _, err := c.Status(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon did not come up")
		}
		time.Sleep(200 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("daemon did not stop")
	}

	out := buf.String()
	for _, want := range []string{
		`msg="blackup daemon starting"`, "version=", "config=", "state_dir=", "syncthing_home=", "pools_dir=", "socket=",
		`msg="api listening"`, `msg="looking for new versions" component=update daily=true`,
		`msg="blackup daemon running"`, "device=",
		`msg="blackup daemon stopping"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log missing %q\nfull log:\n%s", want, out)
		}
	}
	// The real API key is generated internally and never handed to the
	// test; guard against it leaking by checking no line mentions a
	// key-ish field name at all (the key itself is only ever passed via
	// STGUIAPIKEY env, never logged).
	for _, line := range strings.Split(out, "\n") {
		low := strings.ToLower(line)
		if strings.Contains(low, "apikey") || strings.Contains(low, "api_key") || strings.Contains(low, "api-key") {
			t.Errorf("log line mentions an API key field: %s", line)
		}
	}
}

// TestRunStartupTimeoutIncludesSupervisorState covers minor finding 8: when
// Syncthing never becomes ready, the returned error includes the
// supervisor's restart count and LastError, not just "context deadline
// exceeded".
func TestRunStartupTimeoutIncludesSupervisorState(t *testing.T) {
	old := syncthingReadyTimeout
	syncthingReadyTimeout = 2 * time.Second
	t.Cleanup(func() { syncthingReadyTimeout = old })

	bin := fakeSyncthing(t, `echo "bind: address already in use" >&2; exit 1`)
	paths := runTestPaths(t, bin)

	err := Run(context.Background(), paths, quiet())
	if err == nil {
		t.Fatal("want an error")
	}
	if !strings.Contains(err.Error(), "restarts=") {
		t.Errorf("error missing restart count: %v", err)
	}
	if !strings.Contains(err.Error(), "last error:") || strings.Contains(err.Error(), "last error: none") {
		t.Errorf("error missing supervisor's last error: %v", err)
	}
}

// TestRunCtxCancelDuringStartupReturnsNil covers the other half of minor
// finding 8: a context cancelled while still waiting for Syncthing (e.g.
// SIGTERM arriving during startup) is a clean stop, not a failure — so
// systemd sees exit code 0, not 1.
func TestRunCtxCancelDuringStartupReturnsNil(t *testing.T) {
	bin := fakeSyncthing(t, `trap 'exit 0' TERM; while true; do sleep 0.05; done`) // never answers the GUI API
	paths := runTestPaths(t, bin)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, paths, quiet()) }()

	time.Sleep(300 * time.Millisecond) // let Run get past EnsureHome/generate into WaitReady
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil for a clean stop during startup", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not return after ctx cancel")
	}
}

// TestRunConcurrentStartOnlyOneWins covers minor finding 10: several Run()
// calls racing for the same BLACKUP_HOME at (as close as a test can get to)
// the same instant must have exactly one winner; the rest must fail fast
// with api.ErrDaemonRunning instead of also proceeding to drive the same
// Syncthing home and ledger.
func TestRunConcurrentStartOnlyOneWins(t *testing.T) {
	bin := fakeSyncthing(t, `trap 'exit 0' TERM; while true; do sleep 0.05; done`) // never answers the GUI API
	paths := runTestPaths(t, bin)

	const n = 5
	ctx, cancel := context.WithCancel(context.Background())
	results := make(chan error, n)
	for range n {
		go func() { results <- Run(ctx, paths, quiet()) }()
	}
	time.Sleep(500 * time.Millisecond) // let them race through startup
	cancel()

	var rejected int
	for range n {
		select {
		case err := <-results:
			switch {
			case errors.Is(err, api.ErrDaemonRunning):
				rejected++
			case err == nil:
				// the winner: cancelled cleanly while waiting for Syncthing
			default:
				t.Errorf("unexpected result: %v", err)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("a Run() call never returned")
		}
	}
	if rejected != n-1 {
		t.Fatalf("rejected = %d, want %d (exactly one daemon should win the race)", rejected, n-1)
	}
}

// fakeSyncthingServerSrc is a minimal stand-in for the real "syncthing"
// binary, compiled on the fly (see buildFakeSyncthingServer). Unlike
// fakeSyncthing's shell script, it actually serves a tiny HTTP API, which
// TestRunVerifiesDeviceIDAgainstHomeCertBeforePinning and
// TestRunAcceptsMatchingDeviceID need: the "device-id" subcommand and the
// served API's reported ID are independently configurable (FAKE_DEVICE_ID /
// FAKE_SERVE_ID env vars), letting the tests simulate a home certificate and
// a running API instance that agree, or do not.
const fakeSyncthingServerSrc = `package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func flagValue(args []string, prefix string) string {
	for _, a := range args {
		if strings.HasPrefix(a, prefix) {
			return strings.TrimPrefix(a, prefix)
		}
	}
	return ""
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		os.Exit(1)
	}
	switch args[0] {
	case "--version":
		fmt.Println(` + "`syncthing v2.1.3 \"Hafnium Hornet\" (go1.26.7 linux-amd64) mockbuild`" + `)
	case "generate":
		home := flagValue(args, "--home=")
		os.MkdirAll(home, 0o700)
		os.WriteFile(filepath.Join(home, "cert.pem"), nil, 0o600)
	case "device-id":
		fmt.Println(os.Getenv("FAKE_DEVICE_ID"))
	case "serve":
		// each byte of the file is one exit before it works
		if f := os.Getenv("FAKE_EXITS"); f != "" {
			if b, _ := os.ReadFile(f); len(b) > 0 {
				os.WriteFile(f, b[1:], 0o600)
				os.Exit(3)
			}
		}
		addr := flagValue(args, "--gui-address=")
		id := os.Getenv("FAKE_SERVE_ID")
		http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Syncthing-Id", id)
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/rest/system/status" {
				json.NewEncoder(w).Encode(map[string]string{"myID": id})
			} else {
				w.Write([]byte("{}"))
			}
		})
		ln, err := net.Listen("unix", strings.TrimPrefix(addr, "unix://"))
		if err != nil {
			os.Exit(2)
		}
		http.Serve(ln, nil)
	default:
		os.Exit(1)
	}
}
`

// buildFakeSyncthingServer compiles fakeSyncthingServerSrc into a binary and
// returns its path.
func buildFakeSyncthingServer(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "fakesyncthing.go")
	if err := os.WriteFile(src, []byte(fakeSyncthingServerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "syncthing")
	out, err := exec.Command("go", "build", "-o", bin, src).CombinedOutput()
	if err != nil {
		t.Fatalf("build fake syncthing server: %v\n%s", err, out)
	}
	return bin
}

// TestRunVerifiesDeviceIDAgainstHomeCertBeforePinning covers review
// follow-up item 2: the expected device ID must be derived independently
// from the home's own certificate (via DeviceIDOf), not just trusted from
// whichever process answers the API first. A fake syncthing whose API
// claims a different ID than "device-id --home" reports must make Run()
// fail during startup, before it ever reaches the pool manager / reconcile
// loop.
func TestRunVerifiesDeviceIDAgainstHomeCertBeforePinning(t *testing.T) {
	bin := buildFakeSyncthingServer(t)
	paths := runTestPaths(t, bin)
	t.Setenv("FAKE_DEVICE_ID", "REAL-DEVICE-FROM-CERT")
	t.Setenv("FAKE_SERVE_ID", "SQUATTER-OR-STALE-ID")

	err := Run(context.Background(), paths, quiet())
	if err == nil {
		t.Fatal("want a startup error on device id mismatch")
	}
	for _, want := range []string{"REAL-DEVICE-FROM-CERT", "SQUATTER-OR-STALE-ID"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

// TestRunAcceptsMatchingDeviceID is the flip side: when the API's MyID
// matches the home certificate's device ID, startup proceeds normally.
func TestRunAcceptsMatchingDeviceID(t *testing.T) {
	bin := buildFakeSyncthingServer(t)
	paths := runTestPaths(t, bin)
	t.Setenv("FAKE_DEVICE_ID", "SAME-ID")
	t.Setenv("FAKE_SERVE_ID", "SAME-ID")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, paths, quiet()) }()

	c := api.NewClient(paths.Socket)
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := c.Status(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("daemon never became ready (device id check likely rejected a match)")
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil after a clean stop", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not stop")
	}
}
