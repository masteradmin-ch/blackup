package ledger

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	devA = "BQTEDF5-Q6UTW6T-WTW3ITZ-GHSDAMH-TLXNO2W-YYZG7S2-7DAWJML-AYC27Q5"
	devB = "VWUKRIA-POPOL6J-Y7PUIWA-TYSX4RX-IB57UEA-RRTRLQM-U7FLZ7N-5ULEAQU"
)

func TestReadLogSkipsGarbage(t *testing.T) {
	good := `{"v":1,"seq":1,"lamport":1,"device":"` + devA + `","at":"2026-09-27T10:00:00Z","type":"opened"}`
	in := strings.Join([]string{
		good,
		`not json`,
		`{"v":2,"seq":2,"lamport":2,"device":"` + devA + `","type":"opened"}`,
		`{"v":1,"seq":3,"lamport":3,"device":"` + devB + `","type":"opened"}`,
		`{"v":1,"seq":0,"lamport":3,"device":"` + devA + `","type":"opened"}`,
		``,
		`{"v":1,"seq":4,"lamport":4,"device":"` + devA + `","type":"clo`, // torn last line
	}, "\n")
	evs, err := ReadLog(strings.NewReader(in), devA)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Seq != 1 {
		t.Fatalf("got %+v, want only seq 1", evs)
	}
}

// withCapturedWarnings redirects the default slog logger to a buffer for the
// duration of the test and restores it afterwards.
func withCapturedWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestReadLogAcceptsAfterGap(t *testing.T) {
	buf := withCapturedWarnings(t)
	in := strings.Join([]string{
		`{"v":1,"seq":1,"lamport":1,"device":"` + devA + `","type":"opened"}`,
		`{"v":1,"seq":2,"lamport":2,"device":"` + devA + `","type":"opened"}`,
		`{"v":1,"seq":4,"lamport":4,"device":"` + devA + `","type":"closed"}`, // gap: seq 3 lost, still accepted
		`{"v":1,"seq":5,"lamport":5,"device":"` + devA + `","type":"opened"}`, // resumes normally after the gap
	}, "\n")
	evs, err := ReadLog(strings.NewReader(in), devA)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 4 || evs[0].Seq != 1 || evs[1].Seq != 2 || evs[2].Seq != 4 || evs[3].Seq != 5 {
		t.Fatalf("got %+v, want seq 1,2,4,5 (gap accepted, only the missing line is lost)", evs)
	}
	out := buf.String()
	if strings.Count(out, "sequence gap") != 1 {
		t.Fatalf("want exactly one gap warning, got: %s", out)
	}
	if !strings.Contains(out, devA) || !strings.Contains(out, "expected=3") || !strings.Contains(out, "got=4") {
		t.Fatalf("warning log missing device/expected/got: %s", out)
	}
}

func TestReadLogSkipsDuplicate(t *testing.T) {
	buf := withCapturedWarnings(t)
	in := strings.Join([]string{
		`{"v":1,"seq":1,"lamport":1,"device":"` + devA + `","type":"opened"}`,
		`{"v":1,"seq":2,"lamport":2,"device":"` + devA + `","type":"opened"}`,
		`{"v":1,"seq":2,"lamport":3,"device":"` + devA + `","type":"closed"}`, // immediate duplicate of seq 2
		`{"v":1,"seq":3,"lamport":4,"device":"` + devA + `","type":"opened"}`,
		`{"v":1,"seq":2,"lamport":5,"device":"` + devA + `","type":"closed"}`, // regression: seq already passed
		`{"v":1,"seq":4,"lamport":6,"device":"` + devA + `","type":"opened"}`,
	}, "\n")
	evs, err := ReadLog(strings.NewReader(in), devA)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 4 || evs[0].Seq != 1 || evs[1].Seq != 2 || evs[2].Seq != 3 || evs[3].Seq != 4 {
		t.Fatalf("got %+v, want seq 1,2,3,4", evs)
	}
	out := buf.String()
	if strings.Count(out, "duplicate or out-of-order") != 2 {
		t.Fatalf("want 2 duplicate/regression warnings, got: %s", out)
	}
	if !strings.Contains(out, devA) {
		t.Fatalf("warning log missing device: %s", out)
	}
}

func TestAppendAssignsSeqAndLamport(t *testing.T) {
	dir := t.TempDir()
	a := Open(dir, devA)
	b := Open(dir, devB)
	fixed := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	a.Now = func() time.Time { return fixed }

	e1, err := a.Append(TypeOpened, nil)
	if err != nil {
		t.Fatal(err)
	}
	e2, _ := b.Append(TypeClosed, nil)
	e3, _ := a.Append(TypeRenamed, RenamedData{Name: "x"})

	if e1.Seq != 1 || e1.Lamport != 1 || !e1.At.Equal(fixed) {
		t.Fatalf("e1 = %+v", e1)
	}
	if e2.Seq != 1 || e2.Lamport != 2 {
		t.Fatalf("e2 = %+v", e2)
	}
	if e3.Seq != 2 || e3.Lamport != 3 {
		t.Fatalf("e3 = %+v", e3)
	}
	var d RenamedData
	if err := json.Unmarshal(e3.Data, &d); err != nil || d.Name != "x" {
		t.Fatalf("data = %s", e3.Data)
	}
	fi, err := os.Stat(filepath.Join(dir, LogDirName, devA+".jsonl"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("log file perm: %v %v", fi.Mode(), err)
	}
}

func TestAppendAfterTornLineStartsFreshLine(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, LogDirName), 0o700)
	p := filepath.Join(dir, LogDirName, devA+".jsonl")
	os.WriteFile(p, []byte(`{"v":1,"seq":1,"lamport":1,"device":"`+devA+`","type":"opened"}`+"\n"+`{"v":1,"seq":2,"lam`), 0o600)
	l := Open(dir, devA)
	e, err := l.Append(TypeClosed, nil)
	if err != nil {
		t.Fatal(err)
	}
	if e.Seq != 2 {
		t.Fatalf("seq = %d, want 2 (torn line ignored)", e.Seq)
	}
	logs, _ := LoadDir(dir)
	if len(logs[devA]) != 2 {
		t.Fatalf("events = %+v, want 2", logs[devA])
	}
}

func TestLoadDirIgnoresForeignFiles(t *testing.T) {
	dir := t.TempDir()
	Open(dir, devA).Append(TypeOpened, nil)
	ld := filepath.Join(dir, LogDirName)
	os.WriteFile(filepath.Join(ld, devA+".sync-conflict-20260927-120000-ABCDEFG.jsonl"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(ld, ".syncthing."+devA+".jsonl.tmp"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(ld, "README"), []byte("x"), 0o600)
	logs, err := LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || len(logs[devA]) != 1 {
		t.Fatalf("logs = %+v", logs)
	}
}

func TestLoadDirMissingIsEmpty(t *testing.T) {
	logs, err := LoadDir(filepath.Join(t.TempDir(), "nope"))
	if err != nil || len(logs) != 0 {
		t.Fatalf("logs=%v err=%v", logs, err)
	}
}

func TestReadLogSkipsOverlongLine(t *testing.T) {
	buf := withCapturedWarnings(t)
	long := `{"v":1,"seq":2,"lamport":2,"device":"` + devA + `","type":"ignores_set","data":"` + strings.Repeat("x", 2<<20) + `"}`
	in := strings.Join([]string{
		`{"v":1,"seq":1,"lamport":1,"device":"` + devA + `","type":"opened"}`,
		long,
		`{"v":1,"seq":3,"lamport":3,"device":"` + devA + `","type":"closed"}`,
		long, // over-long last line without newline
	}, "\n")
	evs, err := ReadLog(strings.NewReader(in), devA)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].Seq != 1 || evs[1].Seq != 3 {
		t.Fatalf("got %+v, want seq 1 and 3", evs)
	}
	if strings.Count(buf.String(), "over-long") != 2 {
		t.Fatalf("want two warnings, got: %s", buf.String())
	}
}

// Deferred T4: creating the log dir and the own log file is made durable by
// fsyncing their parent directories, so a power loss right after the first
// append cannot lose the whole own log.
func TestAppendSyncsNewDirectoryEntries(t *testing.T) {
	var synced []string
	orig := syncDir
	syncDir = func(dir string) error { synced = append(synced, dir); return nil }
	t.Cleanup(func() { syncDir = orig })

	dir := t.TempDir()
	l := Open(dir, devA)
	if _, err := l.Append(TypeOpened, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{dir, filepath.Join(dir, LogDirName)}
	if !slices.Equal(synced, want) {
		t.Fatalf("synced %v, want %v", synced, want)
	}
	synced = nil
	if _, err := l.Append(TypeClosed, nil); err != nil {
		t.Fatal(err)
	}
	if len(synced) != 0 {
		t.Fatalf("existing entries synced again: %v", synced)
	}
}

// Review follow-up M5: once the event is written and fsynced, a failing
// fsync of the log dir entry is only logged; the caller gets the event.
func TestAppendDirSyncFailureAfterWriteIsOnlyLogged(t *testing.T) {
	buf := withCapturedWarnings(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, LogDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	orig := syncDir
	syncDir = func(string) error { return os.ErrPermission }
	t.Cleanup(func() { syncDir = orig })
	e, err := Open(dir, devA).Append(TypeOpened, nil)
	if err != nil || e.Seq != 1 {
		t.Fatalf("Append = %+v, %v; want the event and no error", e, err)
	}
	if !strings.Contains(buf.String(), "level=WARN") || !strings.Contains(buf.String(), "sync") {
		t.Fatalf("dir sync failure not logged: %s", buf)
	}
	logs, _ := LoadDir(dir)
	if len(logs[devA]) != 1 {
		t.Fatal("event not written")
	}
}
