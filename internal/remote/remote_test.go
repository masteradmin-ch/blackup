package remote

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestEncodeDecodeRoundTrip(t *testing.T) {
	req := model.RemoteRequest{Op: "export", Pool: "abcd2345abcd2345", Paths: []string{"sub", "ä 'x'.txt"}, Version: "backup:p-2026-10-09T12:00:00Z"}
	s, err := Encode(req)
	if err != nil || !strings.HasPrefix(s, Prefix) || strings.ContainsAny(s[len(Prefix):], " '\"$;") {
		t.Fatalf("%q %v", s, err)
	}
	got, err := Decode(s)
	if err != nil || got.Op != "export" || got.Paths[1] != "ä 'x'.txt" || got.Version != req.Version {
		t.Fatalf("%+v %v", got, err)
	}
}

// A hub before the catalogue refuses unknown fields, so requests without a
// revision must not name it.
func TestRevisionIsLeftOutWhenEmpty(t *testing.T) {
	for _, op := range []string{"catalogue", "versions"} {
		s, err := Encode(model.RemoteRequest{Op: op, Pool: "abcd2345abcd2345"})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, Prefix))
		if strings.Contains(string(b), "revision") {
			t.Errorf("%s", b)
		}
	}
	s, err := Encode(model.RemoteRequest{Op: "catalogue", Pool: "abcd2345abcd2345", Revision: "0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Decode(s); err != nil || got.Revision != "0123456789abcdef" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestDecodeAccepts(t *testing.T) {
	seven := 7
	since := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for name, req := range map[string]model.RemoteRequest{
		"versions":          {Op: "versions", Pool: "abcd2345abcd2345", Path: "sub/a.txt"},
		"versions root":     {Op: "versions", Pool: "abcd2345abcd2345"},
		"export root (F12)": {Op: "export", Pool: "abcd2345abcd2345", Paths: []string{""}, Version: "backup:p-2026-10-09T12:00:00Z"},
		"export hub":        {Op: "export", Pool: "abcd2345abcd2345", Paths: []string{"sub/a.txt"}, Version: "hub:sub/a~20261008-100000.txt"},
		"catalogue":         {Op: "catalogue", Pool: "abcd2345abcd2345"},
		"catalogue known":   {Op: "catalogue", Pool: "abcd2345abcd2345", Revision: "0123456789abcdef"},
		"alarms":            {Op: "alarms"},
		"history":           {Op: "alarm-history", Since: since},
		"history all":       {Op: "alarm-history"},
		"ack":               {Op: "ack", AlarmID: "aaaa0001"},
		"ack all":           {Op: "ack", All: true},
		"backup-info":       {Op: "backup-info"},
		"info":              {Op: "info"},
		"backup-set":        {Op: "backup-set", Pool: "abcd2345abcd2345", Patch: &model.BackupSettingsPatch{KeepDaily: &seven}},
	} {
		s, err := Encode(req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := Decode(s); err != nil {
			t.Errorf("%s refused: %v", name, err)
		}
	}
}

// Every valid pool name gives archive names a client can ask for, also
// umlauts, emoji and a leading . _ - (final review I2). The name only
// travels as repo::name behind "--", so a leading "-" is no option.
func TestArchivesOfAllValidPoolNamesCanBeExported(t *testing.T) {
	at := time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
	for _, pool := range []string{"Über Projekte 🚀", "Ärzte", "Österreich", ".dotfiles", "_privat", "-x", "projects"} {
		req := model.RemoteRequest{Op: "export", Pool: "abcd2345abcd2345", Paths: []string{"a.txt"}, Version: "backup:" + borg.ArchiveName(pool, at)}
		s, err := Encode(req)
		if err != nil {
			t.Errorf("%q: %v", pool, err)
			continue
		}
		if got, err := Decode(s); err != nil || got.Version != req.Version {
			t.Errorf("%q: %+v %v", pool, got, err)
		}
	}
}

func TestDecodeRejects(t *testing.T) {
	enc := func(js string) string { return Prefix + base64.RawURLEncoding.EncodeToString([]byte(js)) }
	for name, cmd := range map[string]string{
		"no prefix":              "ls -la",
		"empty":                  "",
		"bad base64":             Prefix + "!!!",
		"padded base64":          Prefix + base64.URLEncoding.EncodeToString([]byte(`{"op":"alarms" }`)),
		"trailing data":          enc(`{"op":"alarms"} {"op":"ack","all":true}`),
		"unknown op":             enc(`{"op":"shell"}`),
		"program info with pool": enc(`{"op":"info","pool":"abcd2345abcd2345"}`),
		"info with pool":         enc(`{"op":"backup-info","pool":"abcd2345abcd2345"}`),
		"set without pool":       enc(`{"op":"backup-set","patch":{"keep_daily":7}}`),
		"set bad pool":           enc(`{"op":"backup-set","pool":"../x","patch":{"keep_daily":7}}`),
		"set no patch":           enc(`{"op":"backup-set","pool":"abcd2345abcd2345"}`),
		"set empty patch":        enc(`{"op":"backup-set","pool":"abcd2345abcd2345","patch":{}}`),
		"set unknown field":      enc(`{"op":"backup-set","pool":"abcd2345abcd2345","patch":{"keep_daily":7,"enabled":false}}`),
		"patch on versions":      enc(`{"op":"versions","pool":"abcd2345abcd2345","path":"a","patch":{"keep_daily":7}}`),
		"set with path":          enc(`{"op":"backup-set","pool":"abcd2345abcd2345","path":"a","patch":{"keep_daily":7}}`),
		"remote-settings":        enc(`{"op":"remote-settings"}`),
		"backup-remote-settings": enc(`{"op":"backup-remote-settings"}`),
		"unknown field":          enc(`{"op":"alarms","cmd":"rm"}`),
		"bad pool":               enc(`{"op":"versions","pool":"../x","path":"a"}`),
		"upper pool":             enc(`{"op":"versions","pool":"ABCD2345","path":"a"}`),
		"dotdot path":            enc(`{"op":"versions","pool":"abcd2345abcd2345","path":"../etc"}`),
		"absolute path":          enc(`{"op":"versions","pool":"abcd2345abcd2345","path":"/etc/passwd"}`),
		"unclean path":           enc(`{"op":"versions","pool":"abcd2345abcd2345","path":"a//b"}`),
		"dot path":               enc(`{"op":"versions","pool":"abcd2345abcd2345","path":"./a"}`),
		"slash end":              enc(`{"op":"versions","pool":"abcd2345abcd2345","path":"a/"}`),
		"stversions":             enc(`{"op":"versions","pool":"abcd2345abcd2345","path":".stversions/a"}`),
		"nul path":               enc(`{"op":"versions","pool":"abcd2345abcd2345","path":"a\u0000b"}`),
		"paths on versions":      enc(`{"op":"versions","pool":"abcd2345abcd2345","path":"a","paths":["b"]}`),
		"local version":          enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a"],"version":"local:x"}`),
		"current version":        enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a"],"version":"current"}`),
		"no version":             enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a"]}`),
		"no paths":               enc(`{"op":"export","pool":"abcd2345abcd2345","version":"backup:a"}`),
		"bad archive":            enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a"],"version":"backup::x"}`),
		"archive dot":            enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a"],"version":"backup:."}`),
		"archive dotdot":         enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a"],"version":"backup:.."}`),
		"archive slash":          enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a"],"version":"backup:a/b"}`),
		"archive ::":             enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a"],"version":"backup:a::b"}`),
		"archive spaces":         enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a"],"version":"backup:a b"}`),
		"hub dotdot":             enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a"],"version":"hub:../a~20261008-100000.txt"}`),
		"root and more":          enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["","a"],"version":"backup:a"}`),
		"export at":              enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a"],"version":"backup:a","at":"2026-10-01T00:00:00Z"}`),
		"export dotdot":          enc(`{"op":"export","pool":"abcd2345abcd2345","paths":["a/../../x"],"version":"backup:a"}`),
		"catalogue no pool":      enc(`{"op":"catalogue"}`),
		"catalogue bad pool":     enc(`{"op":"catalogue","pool":"../x"}`),
		"catalogue path":         enc(`{"op":"catalogue","pool":"abcd2345abcd2345","path":"a"}`),
		"revision short":         enc(`{"op":"catalogue","pool":"abcd2345abcd2345","revision":"0123456789abcde"}`),
		"revision long":          enc(`{"op":"catalogue","pool":"abcd2345abcd2345","revision":"0123456789abcdef0"}`),
		"revision upper":         enc(`{"op":"catalogue","pool":"abcd2345abcd2345","revision":"0123456789ABCDEF"}`),
		"revision newline":       enc(`{"op":"catalogue","pool":"abcd2345abcd2345","revision":"0123456789abcdef\n"}`),
		"revision on versions":   enc(`{"op":"versions","pool":"abcd2345abcd2345","path":"a","revision":"0123456789abcdef"}`),
		"pool on alarms":         enc(`{"op":"alarms","pool":"abcd2345abcd2345"}`),
		"since on ack":           enc(`{"op":"ack","alarm_id":"aaaa0001","since":"2026-10-01T00:00:00Z"}`),
		"ack no id":              enc(`{"op":"ack"}`),
		"ack bad id":             enc(`{"op":"ack","alarm_id":"x; rm -rf"}`),
		"ack id and all":         enc(`{"op":"ack","alarm_id":"aaaa0001","all":true}`),
		"too big":                Prefix + strings.Repeat("A", 70*1024),
	} {
		if _, err := Decode(cmd); err == nil {
			t.Errorf("%s accepted", name)
		} else if model.KindOf(err) != model.KindUsage {
			t.Errorf("%s: kind %s", name, model.KindOf(err))
		}
	}
	many := `{"op":"export","pool":"abcd2345abcd2345","version":"backup:a","paths":[` + strings.Repeat(`"a",`, 1000) + `"a"]}`
	if _, err := Decode(enc(many)); err == nil {
		t.Error("more than 1000 paths accepted")
	}
}

func TestValidDevice(t *testing.T) {
	if !ValidDevice(lap) || ValidDevice("LAP") || ValidDevice("") || ValidDevice(strings.ToLower(lap)) || ValidDevice(lap+"\n") {
		t.Fatal("device id check")
	}
}

func sshScript(t *testing.T, body string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "ssh")
	if err := os.WriteFile(script, []byte("#!/bin/bash\nprintf '%s\\n' \"$@\" > \""+dir+"/args\"\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return script, dir
}

func TestClientCallsSSHAndReportsErrors(t *testing.T) {
	script, dir := sshScript(t, `if [ -n "$FAIL" ]; then echo "error: this device is not a member of that pool" >&2; exit 2; fi
printf 'PAYLOAD'
`)
	c := &Client{SSH: script, Target: "docker", Key: "/k/blackup_restore"}
	var out bytes.Buffer
	if err := c.Call(context.Background(), model.RemoteRequest{Op: "alarms"}, &out); err != nil || out.String() != "PAYLOAD" {
		t.Fatalf("%q %v", out.String(), err)
	}
	args, err := os.ReadFile(filepath.Join(dir, "args"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"-i\n/k/blackup_restore\n", "BatchMode=yes", "IdentitiesOnly=yes", "StrictHostKeyChecking=yes", "ConnectTimeout=5",
		"ServerAliveInterval=15", "ServerAliveCountMax=3", "-T\ndocker\n" + Prefix} {
		if !strings.Contains(string(args), want) {
			t.Errorf("args lack %q:\n%s", want, args)
		}
	}
	t.Setenv("FAIL", "1")
	err = c.Call(context.Background(), model.RemoteRequest{Op: "alarms"}, &out)
	if err == nil || err.Error() != "hub: this device is not a member of that pool" || errors.Is(err, model.ErrHubUnreachable) {
		t.Fatal(err)
	}
	// exit 2 is a refusal of the hub: it keeps its kind (exit 2 here too,
	// final review minor 2)
	if model.KindOf(err) != model.KindUsage {
		t.Fatalf("kind %v", model.KindOf(err))
	}
}

// ssh's own failures (exit 255) mean the hub was not reached; the hub's
// text is untrusted: one line, no control characters, bounded.
func TestClientUnreachableAndUntrustedStderr(t *testing.T) {
	script, _ := sshScript(t, `if [ -n "$DOWN" ]; then echo "ssh: connect to host docker port 22: Connection timed out" >&2; exit 255; fi
printf 'first\n' >&2; printf 'evil\033[31m %s' "$(head -c 2000 /dev/zero | tr '\0' x)" >&2; exit 1
`)
	c := &Client{SSH: script, Target: "docker", Key: "/k"}
	err := c.Call(context.Background(), model.RemoteRequest{Op: "alarms"}, &bytes.Buffer{})
	if err == nil || !strings.HasPrefix(err.Error(), "hub: evil") || strings.ContainsAny(err.Error(), "\033\n") || len(err.Error()) > 400 ||
		model.KindOf(err) != model.KindInternal {
		t.Fatalf("%q", err)
	}
	t.Setenv("DOWN", "1")
	err = c.Call(context.Background(), model.RemoteRequest{Op: "alarms"}, &bytes.Buffer{})
	if !errors.Is(err, model.ErrHubUnreachable) || err.Error() != "hub not reachable: ssh: connect to host docker port 22: Connection timed out" {
		t.Fatal(err)
	}
	c.SSH = filepath.Join(t.TempDir(), "missing")
	if err = c.Call(context.Background(), model.RemoteRequest{Op: "alarms"}, &bytes.Buffer{}); !errors.Is(err, model.ErrHubUnreachable) || !strings.HasPrefix(err.Error(), "hub not reachable: ") {
		t.Fatal(err)
	}
}

// A hub that does not answer in time counts as not reachable.
func TestClientDeadlineIsUnreachable(t *testing.T) {
	script, _ := sshScript(t, "exec sleep 30\n")
	c := &Client{SSH: script, Target: "docker", Key: "/k"}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := c.Call(ctx, model.RemoteRequest{Op: "alarms"}, &bytes.Buffer{})
	if !errors.Is(err, model.ErrHubUnreachable) || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 10*time.Second {
		t.Fatal(err, time.Since(start))
	}
}

type failWriter struct{ n int }

func (f *failWriter) Write(p []byte) (int, error) {
	f.n += len(p)
	return 0, errors.New("reader gone")
}

// A consumer that stops reading must not leave ssh blocked on a full pipe.
func TestClientStopsSSHWhenTheReaderStops(t *testing.T) {
	script, _ := sshScript(t, "exec cat /dev/zero\n")
	c := &Client{SSH: script, Target: "docker", Key: "/k"}
	done := make(chan error, 1)
	go func() { done <- c.Call(context.Background(), model.RemoteRequest{Op: "alarms"}, &failWriter{}) }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "reader gone") {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("ssh kept running")
	}
}

func TestClientRefusesBadRequests(t *testing.T) {
	c := &Client{SSH: "/bin/false", Target: "docker", Key: "/k"}
	if err := c.Call(context.Background(), model.RemoteRequest{Op: "shell"}, &bytes.Buffer{}); err == nil {
		t.Fatal("sent an invalid request")
	}
	c.Target = "-oProxyCommand=x"
	if err := c.Call(context.Background(), model.RemoteRequest{Op: "alarms"}, &bytes.Buffer{}); err == nil {
		t.Fatal("used an option as target")
	}
}

// A refusal with a code keeps it across ssh (Phase-4 spec §4.3 rule 5);
// anything that only looks like a code is plain text.
func TestClientKeepsTheErrorCode(t *testing.T) {
	script, _ := sshScript(t, `echo "error: $MSG" >&2; exit 2
`)
	c := &Client{SSH: script, Target: "docker", Key: "/k"}
	t.Setenv("MSG", "[remote_settings_denied] the backup settings can only be changed on the hub")
	err := c.Call(context.Background(), model.RemoteRequest{Op: "backup-info"}, io.Discard)
	if model.CodeOf(err) != model.CodeRemoteSettingsDenied || model.KindOf(err) != model.KindUsage ||
		err.Error() != "hub: the backup settings can only be changed on the hub" {
		t.Fatalf("%v (code %q)", err, model.CodeOf(err))
	}
	// A code with a hyphen, as the hub writes it.
	t.Setenv("MSG", Refusal(model.CodeStateGone, "backup x not found"))
	err = c.Call(context.Background(), model.RemoteRequest{Op: "backup-info"}, io.Discard)
	if model.CodeOf(err) != model.CodeStateGone || err.Error() != "hub: backup x not found" {
		t.Fatalf("%v (code %q)", err, model.CodeOf(err))
	}
	for _, msg := range []string{"[rm -rf] x", "[UPPER] x", "no code here", "[" + strings.Repeat("a", 41) + "] x"} {
		t.Setenv("MSG", msg)
		err := c.Call(context.Background(), model.RemoteRequest{Op: "backup-info"}, io.Discard)
		if model.CodeOf(err) != "" || !strings.Contains(err.Error(), "hub: ") {
			t.Errorf("%q: %v (code %q)", msg, err, model.CodeOf(err))
		}
	}
}

// The operations a member may ask for are pinned: none of them may reach
// the remote-settings switch, which is changed on the hub only (Phase-4
// spec §4.3 rule 2). A new operation must be added here on purpose.
func TestAllowedOperationsArePinned(t *testing.T) {
	want := []string{"ack", "alarm-history", "alarms", "backup-info", "backup-set", "catalogue", "export", "info", "versions"}
	if got := slices.Sorted(maps.Keys(fields)); !slices.Equal(got, want) {
		t.Fatalf("allowed operations %v, want %v", got, want)
	}
}
