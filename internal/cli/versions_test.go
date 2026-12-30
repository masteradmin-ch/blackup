package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestParseAt(t *testing.T) {
	now := time.Date(2026, 10, 9, 15, 30, 0, 0, time.Local)
	for in, want := range map[string]time.Time{
		"2h":                   now.Add(-2 * time.Hour),
		"-3d":                  now.AddDate(0, 0, -3),
		"90s":                  now.Add(-90 * time.Second),
		"15m":                  now.Add(-15 * time.Minute),
		"2026-10-08":           time.Date(2026, 10, 8, 0, 0, 0, 0, time.Local),
		"2026-10-08 18:00":     time.Date(2026, 10, 8, 18, 0, 0, 0, time.Local),
		"2026-10-08T18:00":     time.Date(2026, 10, 8, 18, 0, 0, 0, time.Local),
		"yesterday 18:00":      time.Date(2026, 10, 8, 18, 0, 0, 0, time.Local),
		"yesterday":            time.Date(2026, 10, 8, 0, 0, 0, 0, time.Local),
		"today 09:15":          time.Date(2026, 10, 9, 9, 15, 0, 0, time.Local),
		"2026-10-08T16:00:00Z": time.Date(2026, 10, 8, 16, 0, 0, 0, time.UTC),
	} {
		if got, err := parseAt(in, now); err != nil || !got.Equal(want) {
			t.Errorf("parseAt(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	first := time.Date(2026, 3, 1, 10, 0, 0, 0, time.Local)
	if got, err := parseAt("yesterday 18:00", first); err != nil || !got.Equal(time.Date(2026, 2, 28, 18, 0, 0, 0, time.Local)) {
		t.Errorf("month boundary: %v %v", got, err)
	}
	for _, bad := range []string{"", "soon", "25:00", "2026-13-01", "today 24:00", "yesterday 9", "2w", "99999999999999h", "99999999999999999999s"} {
		if _, err := parseAt(bad, now); err == nil {
			t.Errorf("parseAt(%q) accepted", bad)
		}
	}
}

func TestPoolVersionsAndRestoreCommands(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "pool", "versions", "projects", "a.txt")
	if code != 0 || f.calls[0] != "Versions:projects:a.txt" || !strings.Contains(out, "backup:a2") || !strings.Contains(out, "in 2 backups") {
		t.Fatalf("%d %v\n%s", code, f.calls, out)
	}
	// notes go to stderr, also with --json (spec §12aq, final review minor 3)
	for _, args := range [][]string{{"pool", "versions", "projects", "a.txt"}, {"--json", "pool", "versions", "projects", "a.txt"}} {
		f = &fake{versionNotes: []string{"hub not reachable"}}
		code, out, errOut := run(t, f, args...)
		if code != 0 || strings.Contains(out, "note:") || !strings.Contains(errOut, "note: hub not reachable") {
			t.Fatalf("%v: %d\n%s\n%s", args, code, out, errOut)
		}
	}
	f = &fake{}
	code, out, _ = run(t, f, "pool", "restore", "projects", "sub", "a.txt", "--version", "backup:a2", "--to", "/tmp/r")
	if code != 0 || f.calls[0] != "Restore:projects:sub,a.txt:backup:a2::/tmp/r:false" || !strings.Contains(out, "Restored 3 files") {
		t.Fatalf("%d %v\n%s", code, f.calls, out)
	}
	if code, _, _ := run(t, &fake{}, "pool", "restore", "projects", "a.txt"); code != 2 {
		t.Fatal("restore needs --at or --version")
	}
}

func TestPoolRestoreFlags(t *testing.T) {
	f := &fake{}
	if code, _, errs := run(t, f, "pool", "restore", "projects", "a.txt", "--at", "2026-10-08T16:00:00Z", "--in-place"); code != 0 ||
		f.calls[0] != "Restore:projects:a.txt::2026-10-08T16:00:00Z::true" {
		t.Fatalf("%d %v %s", code, f.calls, errs)
	}
	// F13: --to is made absolute here, where the user's working folder is.
	f = &fake{}
	abs, _ := filepath.Abs("out")
	if code, _, _ := run(t, f, "pool", "restore", "projects", "a.txt", "--version", "current", "--to", "out"); code != 0 ||
		f.calls[0] != "Restore:projects:a.txt:current::"+abs+":false" {
		t.Fatalf("%v", f.calls)
	}
	for _, args := range [][]string{
		{"pool", "restore", "projects", "a.txt", "--at", "2h", "--version", "current"},
		{"pool", "restore", "projects", "a.txt", "--at", "soon"},
		{"pool", "restore", "projects"},
		{"pool", "versions", "projects"},
	} {
		f := &fake{}
		if code, _, _ := run(t, f, args...); code != 2 || len(f.calls) != 0 {
			t.Errorf("%v: %d %v", args, code, f.calls)
		}
	}
}

func TestPoolVersionsOutputs(t *testing.T) {
	var buf strings.Builder
	at := time.Date(2026, 10, 8, 3, 0, 0, 0, time.Local)
	printVersions(&buf, model.VersionsView{Pool: "projects", Path: "", Kind: model.KindDir, Points: []model.FolderPoint{
		{ID: "current", Source: "current", Time: at, Files: 3, Bytes: 2048},
		{ID: "backup:a1", Source: "backup", Time: at, Files: 2, Bytes: 1024},
	}, Notes: []string{"not in the local index"}})
	out := buf.String()
	for _, want := range []string{"Folder . ", "blackup pool restore projects . --version <id>", "backup:a1", "current"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	buf.Reset()
	printVersions(&buf, model.VersionsView{Pool: "my pool", Path: "it's a dir", Kind: model.KindDir})
	if !strings.Contains(buf.String(), `blackup pool restore 'my pool' 'it'"'"'s a dir' --version <id>`) {
		t.Fatal(buf.String())
	}
	buf.Reset()
	printVersions(&buf, model.VersionsView{Pool: "projects", Path: "a\x1b.txt", Kind: model.KindMissing})
	if !strings.Contains(buf.String(), `No versions of "a\x1b.txt" found.`) {
		t.Fatal(buf.String())
	}
	buf.Reset()
	printVersions(&buf, model.VersionsView{Kind: model.KindFile, Files: []model.FileVersion{
		{ID: "local:a~20261008-030000.txt", Source: "local", Mtime: at, Replaced: at},
		{ID: "backup:a1", Source: "backup", Mtime: at, First: at, Last: at, Archives: 1},
	}})
	if out := buf.String(); !strings.Contains(out, "local versions (replaced 2026-10-08 03:00)") || !strings.Contains(out, "in the backup of 2026-10-08 03:00") {
		t.Fatal(out)
	}
	// a kept conflict copy names the copy it comes back as
	buf.Reset()
	printVersions(&buf, model.VersionsView{Kind: model.KindFile, Files: []model.FileVersion{
		{ID: "local:a.sync-conflict-20261008-030000-ABCDEFG~20261008-030000.txt", Source: "local", Mtime: at, Replaced: at,
			Name: "a.sync-conflict-20261008-030000-ABCDEFG\x1b.txt"},
	}})
	if out := buf.String(); !strings.Contains(out, `local versions (replaced 2026-10-08 03:00), other version "a.sync-conflict-20261008-030000-ABCDEFG\x1b.txt"`) {
		t.Fatal(out)
	}
}

func TestPoolRestoreEscapesSource(t *testing.T) {
	code, out, _ := run(t, &fake{}, "pool", "restore", "projects", "a.txt", "--version", "local:a\x1b[31m.txt", "--to", "/r")
	if code != 0 || strings.Contains(out, "\x1b") || !strings.Contains(out, `"local:a\x1b[31m.txt"`) {
		t.Fatalf("%d %q", code, out)
	}
}

func TestPoolVersionsAndRestoreJSONListsNeverNull(t *testing.T) {
	f := &fake{nilLists: true}
	_, out, _ := run(t, f, "--json", "pool", "versions", "projects", "x")
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil || v["files"] == nil || v["points"] == nil || v["notes"] == nil {
		t.Fatalf("%v\n%s", err, out)
	}
	_, out, _ = run(t, f, "--json", "pool", "restore", "projects", "x", "--version", "current", "--to", "/r")
	if err := json.Unmarshal([]byte(out), &v); err != nil || v["skipped"] == nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// busyFake's Restore waits until someone asked for the backup status.
type busyFake struct {
	*fake
	asked  chan struct{}
	once   sync.Once
	status []model.BackupStatusView
}

func (b *busyFake) BackupStatus(context.Context, string) ([]model.BackupStatusView, error) {
	b.once.Do(func() { close(b.asked) })
	return b.status, nil
}

func (b *busyFake) Restore(ctx context.Context, r model.RestoreRequest) (model.RestoreSummary, error) {
	select {
	case <-b.asked:
	case <-time.After(5 * time.Second):
	}
	return model.RestoreSummary{Target: "/r", Skipped: []string{}}, nil
}

func TestPoolRestoreSaysWhatItWaitsFor(t *testing.T) {
	old := restoreWaitHint
	restoreWaitHint = 10 * time.Millisecond
	defer func() { restoreWaitHint = old }()
	b := &busyFake{fake: &fake{}, asked: make(chan struct{}), status: []model.BackupStatusView{
		{Pool: "notes", State: model.BackupOK}, {Pool: "projects", State: model.BackupRunning}}}
	code, _, errs := runSvc(t, b, "pool", "restore", "projects", "a.txt", "--version", "backup:a2", "--to", "/r")
	if code != 0 || !strings.Contains(errs, "a backup of projects is running; the restore may wait for it") {
		t.Fatalf("%d %q", code, errs)
	}
	// Nothing running: no message.
	b = &busyFake{fake: &fake{}, asked: make(chan struct{}), status: []model.BackupStatusView{{Pool: "projects", State: model.BackupOK}}}
	if code, _, errs = runSvc(t, b, "pool", "restore", "projects", "a.txt", "--at", "2h", "--to", "/r"); code != 0 || errs != "" {
		t.Fatalf("%d %q", code, errs)
	}
}

func TestRestoredSaysPoolFolderMissing(t *testing.T) {
	const want = "the pool folder is not there; versions on this device were not considered"
	for _, missing := range []bool{true, false} {
		var b strings.Builder
		printRestored(&b, model.RestoreSummary{Target: "/tmp/r", Files: 1, PoolFolderMissing: missing}, false)
		if strings.Contains(b.String(), want) != missing {
			t.Errorf("%v: %q", missing, b.String())
		}
	}
}
