package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/remote"
)

func (f *fake) RemoteShow(context.Context) (model.RemoteView, error) {
	return f.remote, f.rec("RemoteShow")
}
func (f *fake) RemoteSet(_ context.Context, target string) (model.RemoteView, error) {
	v := model.RemoteView{Configured: true, Target: target, KeyFile: "/h/.ssh/blackup_restore", Device: "LAPAAAA-B",
		PublicKey: "ssh-ed25519 AAAAk blackup-restore@lap", AuthorizedKeysLine: `command="blackup remote-serve --device LAPAAAA-B",restrict ssh-ed25519 AAAAk blackup-restore@lap`}
	return v, f.rec("RemoteSet:" + target)
}
func (f *fake) RemoteClear(context.Context) error { return f.rec("RemoteClear") }
func (f *fake) RemoteServe(_ context.Context, device string, req model.RemoteRequest, w io.Writer) error {
	f.lastRequest = req
	if err := f.rec("RemoteServe:" + device + ":" + req.Op); err != nil {
		return err
	}
	_, err := io.WriteString(w, f.serveOut)
	return err
}

func mustEncode(t *testing.T, req model.RemoteRequest) string {
	t.Helper()
	s, err := remote.Encode(req)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const lapID = "LAPAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA"

// runServe runs `blackup remote-serve` with SSH_ORIGINAL_COMMAND = cmd and
// records which variables it reads.
func runServe(t *testing.T, f *fake, cmd string, args ...string) (int, string, string, []string) {
	t.Helper()
	var out, errb bytes.Buffer
	var read []string
	a := &App{Stdout: &out, Stderr: &errb, Connect: func() (api.Full, error) { return f, nil },
		Getenv: func(k string) string {
			read = append(read, k)
			if k == "SSH_ORIGINAL_COMMAND" {
				return cmd
			}
			return "evil"
		}}
	code := a.Run(append([]string{"remote-serve"}, args...))
	return code, out.String(), errb.String(), read
}

func TestRemoteServe(t *testing.T) {
	f := &fake{serveOut: "TARDATA"}
	cmd := mustEncode(t, model.RemoteRequest{Op: "export", Pool: "abcd2345abcd2345", Paths: []string{"a b"}, Version: "backup:x"})
	code, out, errs, read := runServe(t, f, cmd, "--device", lapID)
	if code != 0 || out != "TARDATA" || errs != "" || !slices.Equal(read, []string{"SSH_ORIGINAL_COMMAND"}) {
		t.Fatalf("%d %q %q %v", code, out, errs, read)
	}
	if f.calls[0] != "RemoteServe:"+lapID+":export" || f.lastRequest.Paths[0] != "a b" {
		t.Fatal(f.calls, f.lastRequest)
	}
}

func TestRemoteServeRefuses(t *testing.T) {
	ok := mustEncode(t, model.RemoteRequest{Op: "alarms"})
	for name, c := range map[string]struct {
		cmd  string
		args []string
		want string
	}{
		"shell command":  {"ls -la", []string{"--device", lapID}, "may only be used by blackup"},
		"empty command":  {"", []string{"--device", lapID}, "may only be used by blackup"},
		"no device":      {ok, nil, "--device"},
		"bad device":     {ok, []string{"--device", "LAP;rm"}, "device"},
		"extra argument": {ok, []string{"--device", lapID, "x"}, "argument"},
	} {
		f := &fake{}
		code, out, errs, _ := runServe(t, f, c.cmd, c.args...)
		if code != 2 || out != "" || !strings.Contains(errs, c.want) || len(f.calls) != 0 {
			t.Errorf("%s: %d %q %q %v", name, code, out, errs, f.calls)
		}
	}
}

// Errors go to stderr as one short line; refusals exit 2, failures 1, a
// stopped daemon 3.
func TestRemoteServeErrors(t *testing.T) {
	cmd := mustEncode(t, model.RemoteRequest{Op: "alarms"})
	f := &fake{err: model.Errorf(model.KindUsage, "this device is not a member of that pool")}
	code, _, errs, _ := runServe(t, f, cmd, "--device", lapID)
	if code != 2 || errs != "error: this device is not a member of that pool\n" {
		t.Fatalf("%d %q", code, errs)
	}
	f = &fake{err: model.Errorf(model.KindNotFound, "%s", "pool \"x\" not found:\nline two\x1b[31m "+strings.Repeat("x", 1000))}
	code, _, errs, _ = runServe(t, f, cmd, "--device", lapID)
	if code != 2 || strings.Count(errs, "\n") != 1 || strings.Contains(errs, "\x1b") || len(errs) > 400 {
		t.Fatalf("%d %q", code, errs)
	}
	// M5: internal errors (e.g. borg's, naming the Storage Box) stay in the
	// hub's log
	f = &fake{err: errors.New("Repository ssh://u000000-sub0@u000000-sub0.your-storagebox.de:23/./blackup/x does not exist")}
	code, _, errs, _ = runServe(t, f, cmd, "--device", lapID)
	if code != 1 || errs != "error: the request failed on the hub (see its log)\n" {
		t.Fatalf("%d %q", code, errs)
	}
	f = &fake{err: api.ErrUnreachable}
	if code, _, _, _ = runServe(t, f, cmd, "--device", lapID); code != 3 {
		t.Fatal(code)
	}
	// a code survives: in front of the message, still exit 2
	f = &fake{err: model.ErrorWithCode(model.KindUsage, model.CodeRemoteSettingsDenied, "the backup settings can only be changed on the hub")}
	code, _, errs, _ = runServe(t, f, cmd, "--device", lapID)
	if code != 2 || errs != "error: [remote_settings_denied] the backup settings can only be changed on the hub\n" {
		t.Fatalf("%d %q", code, errs)
	}
}

func TestRemoteServeIsHidden(t *testing.T) {
	_, out, _ := run(t, &fake{}, "--help")
	if strings.Contains(out, "remote-serve") {
		t.Fatal(out)
	}
}

func TestBackupRemoteCommands(t *testing.T) {
	f := &fake{}
	code, out, errs := run(t, f, "backup", "remote", "set", "user@hub")
	if code != 0 || !strings.Contains(out, "Hub: user@hub") || !strings.Contains(out, `command="blackup remote-serve --device LAPAAAA-B",restrict ssh-ed25519`) ||
		!strings.Contains(out, "allow-restore.sh <hub> --client <this device>") ||
		!strings.Contains(out, "absolute path of blackup") { // final review minor 4
		t.Fatalf("%d %q %q", code, out, errs)
	}
	f.remote = model.RemoteView{KeyFile: "/k"}
	if code, out, _ = run(t, f, "backup", "remote", "show"); code != 0 || !strings.Contains(out, "No hub set up.") || !strings.Contains(out, "Key: /k") {
		t.Fatalf("%d %q", code, out)
	}
	if code, out, _ = run(t, f, "backup", "remote", "clear"); code != 0 || !strings.Contains(out, "key is kept") {
		t.Fatalf("%d %q", code, out)
	}
	if code, out, _ = run(t, f, "backup", "remote", "clear", "--json"); code != 0 || strings.TrimSpace(out) != "{\n  \"configured\": false\n}" {
		t.Fatalf("%d %q", code, out)
	}
	var v model.RemoteView
	if code, out, _ = run(t, f, "backup", "remote", "show", "--json"); code != 0 || json.Unmarshal([]byte(out), &v) != nil || v.KeyFile != "/k" {
		t.Fatalf("%d %q", code, out)
	}
	want := []string{"RemoteSet:user@hub", "RemoteShow", "RemoteClear", "RemoteClear", "RemoteShow"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("%q", f.calls)
	}
	if code, _, _ = run(t, f, "backup", "remote", "set"); code != 2 {
		t.Fatal(code)
	}
}

func TestNotifyShowsHubAlarms(t *testing.T) {
	f := &fake{hubAlarm: true}
	code, out, _ := run(t, f, "notify", "status")
	if code != 0 || !strings.Contains(out, "[hub] Disk of the hub is full") || !strings.Contains(out, "Backup of projects is failing") {
		t.Fatalf("%d %q", code, out)
	}
	code, out, _ = run(t, f, "status")
	if code != 0 || !strings.Contains(out, "[hub] Disk of the hub is full") {
		t.Fatalf("%d %q", code, out)
	}
	code, out, _ = run(t, f, "notify", "history")
	if code != 0 || !strings.Contains(out, "[hub] Disk of the hub is full") {
		t.Fatalf("%d %q", code, out)
	}
	code, out, _ = run(t, f, "notify", "ack", "--all")
	if code != 0 || !strings.Contains(out, "2 alarm(s) marked as read (including the hub's)") {
		t.Fatalf("%d %q", code, out)
	}
	code, out, _ = run(t, f, "notify", "ack", "beef0001")
	if code != 0 || !strings.Contains(out, "1 alarm(s) marked as read on the hub") {
		t.Fatalf("%d %q", code, out)
	}
	var st model.NotifyStatusView
	if code, out, _ = run(t, f, "notify", "status", "--json"); code != 0 || json.Unmarshal([]byte(out), &st) != nil || !st.Alarms[1].OnHub {
		t.Fatalf("%d %q", code, out)
	}
}

// F16: a hub that cannot be asked is a note on stderr; the local results
// come all the same.
func TestNotifyHubNotReachable(t *testing.T) {
	f := &fake{hubError: "hub not reachable: ssh: timed out", note: "alarms of the hub not listed: hub not reachable: ssh: timed out\x1b"}
	code, out, _ := run(t, f, "notify", "status")
	if code != 0 || !strings.Contains(out, "Alarms of the hub not shown: hub not reachable: ssh: timed out") || !strings.Contains(out, "Backup of projects is failing") {
		t.Fatalf("%d %q", code, out)
	}
	code, out, errs := run(t, f, "status")
	if code != 0 || !strings.Contains(errs, "note: alarms of the hub not shown: hub not reachable: ssh: timed out") || strings.Contains(out, "not reachable") {
		t.Fatalf("I2: %d %q %q", code, out, errs)
	}
	code, out, errs = run(t, f, "notify", "history", "--json")
	if code != 0 || !strings.HasPrefix(out, "[") || !strings.Contains(errs, "note: \"alarms of the hub not listed") || strings.Contains(errs, "\x1b") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
}

type blockingWriter struct{ release chan struct{} }

func (b blockingWriter) Write(p []byte) (int, error) {
	<-b.release
	return 0, errors.New("closed")
}

// A client that stops reading (a dead ssh connection) must not keep
// remote-serve alive forever: after serveStall it exits.
func TestRemoteServeExitsWhenTheClientStopsReading(t *testing.T) {
	old := serveStall
	serveStall = 100 * time.Millisecond
	t.Cleanup(func() { serveStall = old })
	f := &fake{serveOut: "TARDATA"}
	out := blockingWriter{release: make(chan struct{})}
	var errb bytes.Buffer
	exited := make(chan int, 1)
	a := &App{Stdout: out, Stderr: &errb, Connect: func() (api.Full, error) { return f, nil },
		Getenv: func(string) string { return mustEncode(t, model.RemoteRequest{Op: "alarms"}) },
		Exit:   func(code int) { exited <- code; close(out.release) }}
	done := make(chan int, 1)
	go func() { done <- a.Run([]string{"remote-serve", "--device", lapID}) }()
	select {
	case code := <-exited:
		if code != 1 {
			t.Fatal(code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("remote-serve kept waiting for the client")
	}
	<-done
	if !strings.Contains(errb.String(), "the client stopped reading") {
		t.Fatalf("%q", errb.String())
	}
}
