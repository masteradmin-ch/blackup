package borg

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

const repoDir = "/home/u/.local/share/blackup/borg/abcd2345"

func TestSummary(t *testing.T) {
	sysinfo := "\n\nPlatform: Linux fedora 7.2.7 x86_64\nBorg: 1.4.5  Python: CPython 3.11.14\nPID: 1  CWD: /home/u\nsys.argv: ['borg', 'create']\nSSH_ORIGINAL_COMMAND: None\n"
	tb := "Traceback (most recent call last):\n  File \"borg/archiver.py\", line 5917, in main\n    return run()\n"
	cases := []struct{ name, in, want string }{
		{"one line stays", "Connection closed by remote host", "Connection closed by remote host"},
		{"plain line with errno stays", "cannot read the passphrase file: [Errno 2] no such file", "cannot read the passphrase file: [Errno 2] no such file"},
		{"surrounding space", "  boom \n", "boom"},
		{"os error", tb + "PermissionError: [Errno 13] Permission denied: '/r/config'" + sysinfo, "Permission denied: '/r/config'"},
		{"module path dropped", tb + "borg.locking.LockTimeout: Failed to create/acquire the lock /r/lock.exclusive (timeout)." + sysinfo,
			"LockTimeout: Failed to create/acquire the lock /r/lock.exclusive (timeout)."},
		{"exception without text", tb + "AssertionError" + sysinfo, "AssertionError"},
		{"chained: last exception wins", tb + "KeyError: 'x'\n\nDuring handling of the above exception, another exception occurred:\n\n" +
			tb + "borg.remote.ConnectionClosed: Connection closed by remote host" + sysinfo, "ConnectionClosed: Connection closed by remote host"},
		{"text before the traceback is not the cause", "Local Exception\n" + tb + "OSError: [Errno 28] No space left on device" + sysinfo, "No space left on device"},
		{"traceback cut before its exception", tb + "  File \"borg/x.py\", line 1, in y\n", "borg failed with an internal error (see the daemon log)"},
		{"multi line joined", "Repository /r does not exist.\n\nUse borg init first.", "Repository /r does not exist. Use borg init first."},
		{"empty", " \n ", "borg gave no error message (see the daemon log)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Summary(c.in)
			if got != c.want {
				t.Fatalf("Summary(%q)\n got  %q\n want %q", c.in, got, c.want)
			}
			if again := Summary(got); again != got {
				t.Fatalf("not idempotent: %q -> %q", got, again)
			}
		})
	}
}

func TestSummaryIsCappedOnRunes(t *testing.T) {
	got := Summary(strings.Repeat("ä", 1000))
	if n := utf8.RuneCountInString(got); n != maxSummary || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Fatalf("%d runes, valid %v: %q", n, utf8.ValidString(got), got)
	}
	if Summary(got) != got {
		t.Fatal("a capped summary must stay as it is")
	}
}

// runFixture runs the fake borg with the stderr of a real (or, for the remote
// cases, realistic) failed run from testdata.
func runFixture(t *testing.T, name string) *Error {
	t.Helper()
	f := newFakeBin(t)
	path, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_STDERR_FILE", path)
	t.Setenv("FAKE_RC", "2")
	_, err = f.x.Create(context.Background(), "/repo/p", "p-1", t.TempDir())
	var be *Error
	if !errors.As(err, &be) {
		t.Fatalf("%#v", err)
	}
	return be
}

func TestExecErrorFromBorgOutput(t *testing.T) {
	cases := []struct {
		file, msgID, msg string
		lock, config     bool
		output           []string // must all be in Output
	}{
		{file: "repo-permission-denied.stderr", msgID: "Exception",
			msg:    "Permission denied: '" + repoDir + "/config'",
			output: []string{"Local Exception", "Traceback (most recent call last):", "Platform: Linux", "AssertionError: cleanup happened"}},
		{file: "lock-failed-traceback.stderr", msgID: "LockFailed", lock: true,
			msg:    "Failed to create/acquire the lock " + repoDir + "/lock.exclusive ([Errno 13] Permission denied: '" + repoDir + "/lock.exclusive.pp62jla6.tmp').",
			output: []string{"Traceback (most recent call last):", "borg.locking.LockFailed"}},
		{file: "lock-timeout.stderr", msgID: "LockTimeout", lock: true,
			msg: "Failed to create/acquire the lock " + repoDir + "/lock.exclusive (timeout)."},
		{file: "connection-closed.stderr", msgID: "ConnectionClosedWithHint",
			msg:    "Connection closed by remote host. Is borg working on the server?",
			output: []string{"Remote: ssh: connect to host x port 23: Connection refused"}},
		{file: "connection-closed-traceback.stderr",
			msg:    "ConnectionClosed: Connection closed by remote host",
			output: []string{"Remote: Connection to u000000-sub0.your-storagebox.de closed by remote host.", "SSH_ORIGINAL_COMMAND"}},
		{file: "remote-exception.stderr", msgID: "PermissionError",
			msg:    "Permission denied: '/home/u000000-sub0/blackup/abcd2345/config'",
			output: []string{"Borg server: Platform", "File \"borg/remote.py\""}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			be := runFixture(t, c.file)
			if be.MsgID != c.msgID || be.Msg != c.msg || be.LockProblem() != c.lock || be.ConfigProblem() != c.config {
				t.Fatalf("got msgid %q lock %v config %v msg\n %q\nwant msgid %q msg\n %q", be.MsgID, be.LockProblem(), be.ConfigProblem(), be.Msg, c.msgID, c.msg)
			}
			if strings.Contains(be.Error(), "\n") || strings.Contains(be.Error(), "Traceback") {
				t.Fatalf("error text is not one short line: %q", be.Error())
			}
			// Output keeps borg's own text; only Msg is summarized.
			for _, w := range c.output {
				if !strings.Contains(be.Output, w) {
					t.Errorf("output lacks %q:\n%s", w, be.Output)
				}
			}
		})
	}
}

func TestExecOutputRedactsThePassphrase(t *testing.T) {
	f := newFakeBin(t)
	t.Setenv("FAKE_STDERR", `{"type":"log_message","levelname":"ERROR","message":"Traceback (most recent call last):\n  File \"x\"\nValueError: bad s3cret-pass\n","msgid":"Exception"}`+"\n")
	t.Setenv("FAKE_RC", "2")
	err := f.x.Compact(context.Background(), "/repo/p")
	var be *Error
	if !errors.As(err, &be) || strings.Contains(be.Output, "s3cret") || strings.Contains(be.Msg, "s3cret") || !strings.Contains(be.Output, "[redacted]") {
		t.Fatalf("%#v", err)
	}
	if be.Msg != "ValueError: bad [redacted]" {
		t.Fatalf("%q", be.Msg)
	}
}

func TestExecOutputKeepsTheTailWhenLarge(t *testing.T) {
	f := newFakeBin(t)
	big := filepath.Join(f.dir, "big")
	if err := os.WriteFile(big, []byte(strings.Repeat("noise ä line\n", maxOutput/5)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_STDERR_FILE", big)
	t.Setenv("FAKE_STDERR", `{"type":"log_message","levelname":"ERROR","message":"final","msgid":"Exception"}`+"\n")
	t.Setenv("FAKE_RC", "2")
	err := f.x.Compact(context.Background(), "/repo/p")
	var be *Error
	if !errors.As(err, &be) || len(be.Output) > maxOutput || !strings.HasSuffix(be.Output, "ERROR: final") ||
		!strings.HasPrefix(be.Output, "noise ä line\n") || !utf8.ValidString(be.Output) {
		t.Fatalf("len %d, tail %q", len(be.Output), be.Output[max(0, len(be.Output)-40):])
	}
}

func TestExecLogsEveryFailedRunOnceWithItsOutput(t *testing.T) {
	f := newFakeBin(t)
	var log strings.Builder
	f.x.Log = slog.New(slog.NewTextHandler(&log, nil))
	path, err := filepath.Abs(filepath.Join("testdata", "repo-permission-denied.stderr"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_STDERR_FILE", path)
	t.Setenv("FAKE_RC", "2")
	// Not only backups: a restore (export-tar) must leave borg's output too.
	if err := f.x.ExportTar(context.Background(), "/repo/p", "p-1", []string{"a"}, io.Discard); err == nil {
		t.Fatal("want an error")
	}
	out := log.String()
	if strings.Count(out, "level=ERROR") != 1 || !strings.Contains(out, `msg="borg failed"`) || !strings.Contains(out, "op=export-tar") ||
		!strings.Contains(out, "msgid=Exception") || !strings.Contains(out, "Traceback (most recent call last):") ||
		!strings.Contains(out, "Platform: Linux") || strings.Contains(out, "s3cret") {
		t.Fatalf("log:\n%s", out)
	}
	log.Reset()
	t.Setenv("FAKE_STDERR_FILE", "")
	t.Setenv("FAKE_STDERR", `{"type":"log_message","levelname":"WARNING","message":"file changed while we backed it up"}`+"\n")
	t.Setenv("FAKE_RC", "1")
	if err := f.x.Compact(context.Background(), "/repo/p"); err != nil || log.Len() != 0 {
		t.Fatalf("a run with warnings is no failure: %v\n%s", err, log.String())
	}
}
