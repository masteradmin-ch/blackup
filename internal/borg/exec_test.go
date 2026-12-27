package borg

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const fakeScript = `#!/bin/bash
printf '%s\n' "$@" > "$FAKE_DIR/args"
env > "$FAKE_DIR/env"
cat <&3 > "$FAKE_DIR/pass" 2>/dev/null
pwd > "$FAKE_DIR/pwd"
if [ -n "$FAKE_SLEEP" ]; then
  if [ -n "$FAKE_IGNORE_INT" ]; then trap '' INT; exec sleep "$FAKE_SLEEP"; fi
  trap 'echo INT > "$FAKE_DIR/sig"; echo "Got Ctrl-C / SIGINT." >&2; kill "$!" 2>/dev/null; exit 42' INT
  sleep "$FAKE_SLEEP" & wait
fi
printf '%s' "$FAKE_STDOUT"
[ -n "$FAKE_GRANDCHILD" ] && { sleep 2 2>/dev/null & }
[ -n "$FAKE_STDERR_FILE" ] && cat "$FAKE_STDERR_FILE" >&2
printf '%s' "$FAKE_STDERR" >&2
[ -n "$FAKE_KILL" ] && kill -9 $$
exit "${FAKE_RC:-0}"
`

type fakeBin struct {
	dir string
	x   *Exec
}

func newFakeBin(t *testing.T) *fakeBin {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "borg")
	if err := os.WriteFile(bin, []byte(fakeScript), 0o700); err != nil {
		t.Fatal(err)
	}
	pass := filepath.Join(dir, "passphrase")
	if err := os.WriteFile(pass, []byte("s3cret-pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_DIR", dir)
	t.Setenv("BORG_REPO", "/leaked/from/parent")
	t.Setenv("TZ", "Europe/Zurich")
	return &fakeBin{dir: dir, x: &Exec{Bin: bin, PassFile: pass, BaseDir: filepath.Join(dir, "base"), KillDelay: 2 * time.Second}}
}

func (f *fakeBin) read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestExecEnvironmentAndPassphrase(t *testing.T) {
	f := newFakeBin(t)
	t.Setenv("FAKE_STDOUT", `{"archives":[{"name":"p-2026-10-09T12:00:00Z","time":"2026-10-09T12:00:01.000000"},{"name":"p-x.checkpoint","time":"2026-10-09T11:00:00.000000"}]}`)
	as, err := f.x.Archives(context.Background(), "/repo/p")
	if err != nil {
		t.Fatal(err)
	}
	if len(as) != 1 || as[0].Name != "p-2026-10-09T12:00:00Z" || !as[0].Time.Equal(time.Date(2026, 10, 9, 12, 0, 1, 0, time.UTC)) {
		t.Fatalf("%+v", as)
	}
	env := f.read(t, "env")
	for _, want := range []string{"TZ=UTC\n", "BORG_PASSPHRASE_FD=3\n", "BORG_BASE_DIR=" + f.x.BaseDir + "\n", "LANG=C.UTF-8\n", "BORG_EXIT_CODES=legacy\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %q", want)
		}
	}
	if strings.Contains(env, "BORG_REMOTE_PATH") {
		t.Fatal("no remote path for a local repository")
	}
	if strings.Contains(env, "/leaked/from/parent") || strings.Contains(env, "s3cret") {
		t.Fatalf("env leaks: %s", env)
	}
	if got := f.read(t, "pass"); got != "s3cret-pass" {
		t.Fatalf("passphrase on fd 3 = %q (trailing newline must be trimmed)", got)
	}
	if args := f.read(t, "args"); args != "list\n--json\n--log-json\n/repo/p\n" {
		t.Fatalf("args %q", args)
	}
}

func TestExecCreateParsesStatsAndWarnings(t *testing.T) {
	f := newFakeBin(t)
	dir := t.TempDir()
	t.Setenv("FAKE_STDOUT", `{"archive":{"name":"p-1","stats":{"nfiles":3,"original_size":100,"deduplicated_size":40}}}`)
	t.Setenv("FAKE_STDERR", `{"type":"log_message","levelname":"WARNING","message":"x: open: [Errno 13] Permission denied","name":"borg.archiver"}`+"\n")
	t.Setenv("FAKE_RC", "1")
	res, err := f.x.Create(context.Background(), "/repo/p", "p-1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 3 || res.OriginalBytes != 100 || res.DedupBytes != 40 || len(res.Warnings) != 1 {
		t.Fatalf("%+v", res)
	}
	if strings.TrimSpace(f.read(t, "pwd")) != dir {
		t.Fatal("create must run inside the pool folder")
	}
	args := f.read(t, "args")
	for _, want := range []string{"create\n--json\n--log-json\n", "--exclude\nsh:**/.syncthing.*.tmp\n", "/repo/p::p-1\n.\n"} {
		if !strings.Contains(args, want) {
			t.Errorf("args lack %q:\n%s", want, args)
		}
	}
}

func TestExecErrorCarriesMsgID(t *testing.T) {
	f := newFakeBin(t)
	t.Setenv("FAKE_STDERR", "Remote: Permission denied (publickey).\n"+`{"type":"log_message","levelname":"ERROR","message":"passphrase supplied … is incorrect. s3cret-pass","msgid":"PassphraseWrong"}`+"\n")
	t.Setenv("FAKE_RC", "2")
	err := f.x.Compact(context.Background(), "/repo/p")
	var be *Error
	if !errors.As(err, &be) || be.RC != 2 || be.MsgID != "PassphraseWrong" || !be.ConfigProblem() {
		t.Fatalf("%#v", err)
	}
	if strings.Contains(be.Msg, "s3cret") {
		t.Fatalf("passphrase leaked: %q", be.Msg)
	}
}

func TestExecErrorWithoutJSONUsesLastLine(t *testing.T) {
	f := newFakeBin(t)
	t.Setenv("FAKE_STDERR", "Remote: ssh: connect to host x port 23: Connection timed out\nConnection closed by remote host\n")
	t.Setenv("FAKE_RC", "2")
	err := f.x.Compact(context.Background(), "/repo/p")
	var be *Error
	if !errors.As(err, &be) || be.MsgID != "" || be.Msg != "Connection closed by remote host" {
		t.Fatalf("%#v", err)
	}
}

func TestExecCancelSendsSIGINT(t *testing.T) {
	f := newFakeBin(t)
	t.Setenv("FAKE_SLEEP", "30")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := f.x.Create(ctx, "/repo/p", "p-1", t.TempDir())
	if !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err %v", err)
	}
	if took := time.Since(start); took > 1500*time.Millisecond { // KillDelay is 2s
		t.Fatalf("took %v: borg was not stopped by SIGINT", took)
	}
	if got := strings.TrimSpace(f.read(t, "sig")); got != "INT" {
		t.Fatalf("fake borg did not see SIGINT: %q", got)
	}
}

func TestExecCancelKillsAfterKillDelay(t *testing.T) {
	f := newFakeBin(t)
	f.x.KillDelay = 400 * time.Millisecond
	t.Setenv("FAKE_SLEEP", "30")
	t.Setenv("FAKE_IGNORE_INT", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := f.x.Create(ctx, "/repo/p", "p-1", t.TempDir())
	took := time.Since(start)
	if !errors.Is(err, ErrInterrupted) || took < 500*time.Millisecond || took > 5*time.Second {
		t.Fatalf("err %v after %v", err, took)
	}
}

func TestExecKilledBySignalIsAnError(t *testing.T) {
	f := newFakeBin(t)
	t.Setenv("FAKE_KILL", "1")
	t.Setenv("FAKE_STDOUT", `{"type":"d","path":"a"}`+"\n")
	var be *Error
	if err := f.x.Compact(context.Background(), "/repo/p"); !errors.As(err, &be) || be.RC != 2 || !strings.Contains(be.Msg, "killed") {
		t.Fatalf("compact: %#v", err)
	}
	if items, err := f.x.Items(context.Background(), "/repo/p", "a"); err == nil {
		t.Fatalf("items of a killed borg accepted: %+v", items)
	}
	if key, err := f.x.KeyExportPaper(context.Background(), "/repo/p"); err == nil {
		t.Fatalf("key export of a killed borg accepted: %q", key)
	}
	var buf bytes.Buffer
	if err := f.x.ExportTar(context.Background(), "/repo/p", "p-1", nil, &buf); err == nil {
		t.Fatal("truncated tar reported as success")
	}
}

func TestExecEmptyPassphraseIsConfigError(t *testing.T) {
	for name, content := range map[string]*string{
		"no file configured": nil,
		"empty file":         ptr(""),
		"whitespace only":    ptr(" \n"),
	} {
		f := newFakeBin(t)
		f.x.PassFile = ""
		if content != nil {
			f.x.PassFile = filepath.Join(f.dir, "pass-"+strings.ReplaceAll(name, " ", "-"))
			if err := os.WriteFile(f.x.PassFile, []byte(*content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		err := f.x.Init(context.Background(), "/repo/p")
		var be *Error
		if !IsConfigProblem(err) || !errors.As(err, &be) || !strings.Contains(be.Msg, "not set or empty") {
			t.Errorf("%s: %v", name, err)
		}
		if _, statErr := os.Stat(filepath.Join(f.dir, "args")); statErr == nil {
			t.Errorf("%s: borg was started", name)
		}
	}
}

func ptr(s string) *string { return &s }

func TestExecTailBufferKeepsTailBeyondCap(t *testing.T) {
	var tb tailBuffer
	chunk := strings.Repeat("a", 1<<20)
	for range 12 { // 12 MiB, well beyond maxStderr
		tb.Write([]byte(chunk))
	}
	tb.Write([]byte("END\n"))
	got := tb.bytes()
	if len(got) > maxStderr || !strings.HasSuffix(string(got), "END\n") {
		t.Fatalf("len %d, tail %q", len(got), got[max(0, len(got)-8):])
	}
	if len(tb.b) > 2*maxStderr {
		t.Fatalf("buffer grew to %d", len(tb.b))
	}
}

func TestExecStdoutNotBlockedByLeftoverGrandchild(t *testing.T) {
	f := newFakeBin(t)
	f.x.KillDelay = 300 * time.Millisecond
	t.Setenv("FAKE_GRANDCHILD", "1")
	t.Setenv("FAKE_STDOUT", "TARDATA")
	var buf bytes.Buffer
	start := time.Now()
	if err := f.x.ExportTar(context.Background(), "/repo/p", "p-1", nil, &buf); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 1500*time.Millisecond || buf.String() != "TARDATA" {
		t.Fatalf("took %v, got %q", took, buf.String())
	}
}

func TestExecExportTarToSlowWriter(t *testing.T) {
	f := newFakeBin(t)
	f.x.KillDelay = 100 * time.Millisecond
	t.Setenv("FAKE_STDOUT", "TARDATA")
	w := &slowWriter{delay: 700 * time.Millisecond}
	if err := f.x.ExportTar(context.Background(), "/repo/p", "p-1", nil, w); err != nil {
		t.Fatalf("slow consumer aborted the run: %v", err)
	}
	if w.buf.String() != "TARDATA" {
		t.Fatalf("%q", w.buf.String())
	}
}

type slowWriter struct {
	delay time.Duration
	buf   bytes.Buffer
}

func (s *slowWriter) Write(p []byte) (int, error) {
	time.Sleep(s.delay)
	return s.buf.Write(p)
}

func TestExecKeepsFinalErrorAfterHugeStderr(t *testing.T) {
	f := newFakeBin(t)
	huge := filepath.Join(f.dir, "huge")
	if err := os.WriteFile(huge, []byte(strings.Repeat("x", 2<<20)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_STDERR_FILE", huge)
	t.Setenv("FAKE_STDERR", `{"type":"log_message","levelname":"ERROR","message":"boom","msgid":"Repository.DoesNotExist"}`+"\n")
	t.Setenv("FAKE_RC", "2")
	err := f.x.Compact(context.Background(), "/repo/p")
	var be *Error
	if !errors.As(err, &be) || be.MsgID != "Repository.DoesNotExist" {
		t.Fatalf("%#v", err)
	}
}

func TestExecExportTarStreamsStdout(t *testing.T) {
	f := newFakeBin(t)
	t.Setenv("FAKE_STDOUT", "TARDATA")
	t.Setenv("FAKE_STDERR", `{"type":"log_message","levelname":"WARNING","message":"Include pattern 'x' never matched."}`+"\n")
	t.Setenv("FAKE_RC", "1")
	var buf bytes.Buffer
	if err := f.x.ExportTar(context.Background(), "/repo/p", "p-1", []string{"a b", "x"}, &buf); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "TARDATA" || f.read(t, "args") != "export-tar\n--log-json\n/repo/p::p-1\n-\n--\npp:a b\npp:x\n" {
		t.Fatalf("%q %q", buf.String(), f.read(t, "args"))
	}
}

// Export paths come from clients (remote-serve): one that starts with "-"
// must reach borg as a path, never as an option, and one like "sh:**" never
// as a pattern (M1: every path goes as a path prefix, pp:).
func TestExecExportTarPathsAreNeverOptions(t *testing.T) {
	f := newFakeBin(t)
	t.Setenv("FAKE_STDOUT", "TARDATA")
	if err := f.x.ExportTar(context.Background(), "/repo/p", "p-1", []string{"--rsh=evil", "-x", "sh:**", "re:.*"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got := f.read(t, "args"); got != "export-tar\n--log-json\n/repo/p::p-1\n-\n--\npp:--rsh=evil\npp:-x\npp:sh:**\npp:re:.*\n" {
		t.Fatalf("%q", got)
	}
}

func TestExecRSHUsesKeyAndBatchMode(t *testing.T) {
	x := &Exec{SSH: "/usr/bin/ssh", SSHKey: "/home/u/.ssh/it's key", RemotePath: "borg-1.4"}
	want := `/usr/bin/ssh -i '/home/u/.ssh/it'"'"'s key' -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o ServerAliveInterval=30 -o ServerAliveCountMax=4`
	if got := x.RSH(); got != want {
		t.Fatalf("%s\nwant %s", got, want)
	}
	env := strings.Join(x.Env(true), "\n")
	if !strings.Contains(env, "BORG_RSH="+want) || !strings.Contains(env, "BORG_PASSCOMMAND=cat ''") || !strings.Contains(env, "BORG_REMOTE_PATH=borg-1.4") {
		t.Fatalf("%s", env)
	}
}

func TestExecRSHHonorsSSHPathWithoutKey(t *testing.T) {
	x := &Exec{SSH: "/opt/my tools/ssh"}
	if got := x.RSH(); !strings.HasPrefix(got, "'/opt/my tools/ssh' -o BatchMode=yes") {
		t.Fatal(got)
	}
	if env := strings.Join(x.Env(false), "\n"); !strings.Contains(env, "BORG_RSH='/opt/my tools/ssh' -o") {
		t.Fatal(env)
	}
	if env := strings.Join((&Exec{}).Env(false), "\n"); strings.Contains(env, "BORG_RSH") {
		t.Fatal("BORG_RSH set without ssh settings")
	}
}

func TestEnvDropsInheritedLocale(t *testing.T) {
	t.Setenv("LC_CTYPE", "de_DE.ISO-8859-1")
	t.Setenv("LC_MESSAGES", "de_DE")
	if env := strings.Join((&Exec{}).Env(false), "\n"); strings.Contains(env, "LC_") {
		t.Fatal(env)
	}
}

func TestProbeNeedsKeyForSSH(t *testing.T) {
	x := &Exec{}
	if err := x.Probe(context.Background(), "ssh://u@h.example.org:23/./b"); err == nil || !strings.Contains(err.Error(), "ssh key") {
		t.Fatalf("%v", err)
	}
}

func TestExecSSHAuthFailureIsConfigProblem(t *testing.T) {
	for _, line := range []string{
		"u@h: Permission denied (publickey).",
		"Host key verification failed.",
	} {
		f := newFakeBin(t)
		t.Setenv("FAKE_STDERR", line+"\n"+`{"type":"log_message","levelname":"ERROR","message":"Connection closed by remote host","msgid":"ConnectionClosedWithHint"}`+"\n")
		t.Setenv("FAKE_RC", "2")
		err := f.x.Compact(context.Background(), "ssh://u@h.example.org:23/./b/p")
		var be *Error
		if !errors.As(err, &be) || be.MsgID != "SSHAuth" || !IsConfigProblem(err) || be.Msg != line {
			t.Errorf("%q: %#v", line, err)
		}
	}
	// Other connection trouble stays retryable.
	f := newFakeBin(t)
	t.Setenv("FAKE_STDERR", "ssh: connect to host h port 23: Connection timed out\n")
	t.Setenv("FAKE_RC", "2")
	if err := f.x.Compact(context.Background(), "/repo/p"); err == nil || IsConfigProblem(err) {
		t.Fatalf("timeout classified as config problem: %v", err)
	}
}

// The shell variant is for `eval "$(blackup backup env p)"`: only the
// variables a user needs, nothing that changes the shell itself (TZ, LANG).
func TestEnvForShellOnlyUserVariables(t *testing.T) {
	t.Setenv("BORG_PASSPHRASE", "inherited")
	keys := func(env []string) []string {
		var ks []string
		for _, kv := range env {
			k, _, _ := strings.Cut(kv, "=")
			ks = append(ks, k)
		}
		return ks
	}
	x := &Exec{SSH: "/usr/bin/ssh", SSHKey: "/k", RemotePath: "borg-1.4", BaseDir: "/b", PassFile: "/p"}
	if got := keys(x.Env(true)); !slices.Equal(got, []string{"BORG_BASE_DIR", "BORG_PASSCOMMAND", "BORG_RSH", "BORG_REMOTE_PATH"}) {
		t.Fatalf("ssh: %v", got)
	}
	x = &Exec{BaseDir: "/b", PassFile: "/p"}
	if got := keys(x.Env(true)); !slices.Equal(got, []string{"BORG_BASE_DIR", "BORG_PASSCOMMAND"}) {
		t.Fatalf("local: %v", got)
	}
	// The runs themselves keep their fixed environment.
	run := strings.Join(x.Env(false), "\n")
	for _, want := range []string{"TZ=UTC", "LANG=C.UTF-8", "BORG_EXIT_CODES=legacy", "BORG_PASSPHRASE_FD=3"} {
		if !strings.Contains(run, want) {
			t.Errorf("run env lacks %s", want)
		}
	}
}
