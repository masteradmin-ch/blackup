package borg

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestArchiveNameSanitizes(t *testing.T) {
	at := time.Date(2026, 10, 9, 14, 2, 3, 0, time.FixedZone("CEST", 2*3600))
	for in, want := range map[string]string{
		"projects":     "projects-2026-10-09T12:02:03Z",
		"my notes/äö'": "my_notes____-2026-10-09T12:02:03Z",
		"":             "pool-2026-10-09T12:02:03Z",
	} {
		if got := ArchiveName(in, at); got != want {
			t.Errorf("ArchiveName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsCheckpoint(t *testing.T) {
	if !IsCheckpoint("p-2026-10-09T12:02:03Z.checkpoint") || !IsCheckpoint("p-x.checkpoint.1") || IsCheckpoint("p-2026-10-09T12:02:03Z") {
		t.Fatal("checkpoint detection")
	}
}

func TestParseTarget(t *testing.T) {
	tg, err := ParseTarget("ssh://u000000-sub0@u000000-sub0.your-storagebox.de:23/./blackup")
	if err != nil || !tg.SSH() || tg.User != "u000000-sub0" || tg.Host != "u000000-sub0.your-storagebox.de" || tg.Port != 23 || tg.Path != "./blackup" {
		t.Fatalf("%+v %v", tg, err)
	}
	if got := tg.Repo("abcd1234"); got != "ssh://u000000-sub0@u000000-sub0.your-storagebox.de:23/./blackup/abcd1234" {
		t.Fatalf("repo %q", got)
	}
	loc, err := ParseTarget("/srv/backup/")
	if err != nil || loc.SSH() || loc.Repo("abcd") != "/srv/backup/abcd" {
		t.Fatalf("%+v %v", loc, err)
	}
	for _, bad := range []string{"", "relative/dir", "http://x/y", "ssh://host/./b", "ssh://u@h:0/./b", "ssh://u@h:23", "ssh://u@h:23/./b;rm", "ssh://u@-oProxyCommand=x:23/./b", "ssh://u:pw@h.example.org:23/./b", "ssh://u@h.example.org:23/./b?x=1", "ssh://u@h.example.org:23/./b#f"} {
		if _, err := ParseTarget(bad); err == nil {
			t.Errorf("ParseTarget(%q) accepted", bad)
		}
	}
}

func TestErrorClasses(t *testing.T) {
	cfg := &Error{Op: "list", RC: 2, MsgID: "PassphraseWrong", Msg: "wrong"}
	lock := &Error{Op: "create", RC: 2, MsgID: "LockTimeout", Msg: "lock"}
	other := &Error{Op: "create", RC: 2, MsgID: "ConnectionClosed", Msg: "net"}
	if !IsConfigProblem(fmt.Errorf("x: %w", cfg)) || IsConfigProblem(other) || !IsLockProblem(lock) || IsLockProblem(cfg) {
		t.Fatal("classification")
	}
	if !strings.Contains(cfg.Error(), "borg list failed (rc 2): wrong") {
		t.Fatal(cfg.Error())
	}
	if IsConfigProblem(errors.New("plain")) {
		t.Fatal("plain error is no config problem")
	}
}

func TestCleanRedactsAndTruncates(t *testing.T) {
	got := Clean("bad passphrase hunter2 here "+strings.Repeat("x", 600), "hunter2")
	if strings.Contains(got, "hunter2") || len([]rune(got)) > 500 || !strings.Contains(got, "[redacted]") {
		t.Fatalf("%q", got)
	}
	if Clean("abc", "") != "abc" {
		t.Fatal("empty secret")
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{"/a/b": "'/a/b'", "/it's": `'/it'"'"'s'`} {
		if got := ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestRetentionArgs(t *testing.T) {
	got := strings.Join(Retention{Within: 48 * time.Hour, Daily: 7, Weekly: 4, Monthly: 12}.args(), " ")
	if got != "--keep-within 2d --keep-daily 7 --keep-weekly 4 --keep-monthly 12" {
		t.Fatal(got)
	}
	if got := strings.Join(Retention{Within: 36 * time.Hour}.args(), " "); got != "--keep-within 36H" {
		t.Fatal(got)
	}
}

func TestIsInternal(t *testing.T) {
	for rel, want := range map[string]bool{
		".stfolder": true, ".stfolder/marker": true, ".stversions": true, ".stversions/a~20261009-120000.txt": true,
		".stignore": true, "./.stignore": true, ".syncthing.a.tmp": true, "sub/.syncthing.a.tmp": true,
		"sub/~syncthing~b.tmp": true, "~syncthing~b.tmp": true,
		"sub/.stignore": false, "sub/.stfolder": false, "sub/.stversions/keep": false, ".stignore2": false,
		"a.txt": false, "sub/b.tmp": false, ".syncthing.tmp.x": false, ".stignore/x": false,
	} {
		if got := IsInternal(rel); got != want {
			t.Errorf("IsInternal(%q) = %v, want %v", rel, got, want)
		}
	}
}
