package backup

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
)

func TestIndexWriteListItemsRemove(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	t1 := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	t2 := t1.Add(24 * time.Hour)
	a1 := borg.Archive{Name: "p-2026-10-08T12:00:00Z", Time: t1}
	a2 := borg.Archive{Name: "p-2026-10-09T12:00:00Z", Time: t2}
	items := []borg.Item{{Path: "a.txt", Type: "-", Size: 5, Mtime: t1}, {Path: "sub", Type: "d"}}
	if err := x.Write("abcd2345abcd2345", a1, items); err != nil {
		t.Fatal(err)
	}
	if err := x.Write("abcd2345abcd2345", a2, items[:1]); err != nil {
		t.Fatal(err)
	}
	as, err := x.Archives("abcd2345abcd2345")
	if err != nil || len(as) != 2 || as[0].Name != a2.Name || !as[1].Time.Equal(t1) {
		t.Fatalf("%+v %v", as, err)
	}
	got, err := x.Items("abcd2345abcd2345", a1.Name)
	if err != nil || len(got) != 2 || got[0] != items[0] {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := x.Items("abcd2345abcd2345", "nope"); !errors.Is(err, ErrNotIndexed) {
		t.Fatal(err)
	}
	if err := x.Remove("abcd2345abcd2345", a1.Name); err != nil {
		t.Fatal(err)
	}
	if as, _ := x.Archives("abcd2345abcd2345"); len(as) != 1 {
		t.Fatalf("%+v", as)
	}
	entries, _ := os.ReadDir(filepath.Join(x.Dir, "abcd2345abcd2345"))
	for _, e := range entries {
		if fi, _ := e.Info(); fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %o", e.Name(), fi.Mode().Perm())
		}
	}
	if err := x.Drop("abcd2345abcd2345"); err != nil {
		t.Fatal(err)
	}
	if as, err := x.Archives("abcd2345abcd2345"); err != nil || len(as) != 0 {
		t.Fatalf("%+v %v", as, err)
	}
}

func TestIndexRejectsBadPoolID(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	if err := x.Write("../x", borg.Archive{Name: "a"}, nil); err == nil {
		t.Fatal("accepted")
	}
	for _, f := range []func() error{
		func() error { return x.Remove("../x", "a") },
		func() error { return x.Drop("../x") },
		func() error { _, err := x.Archives("../x"); return err },
		func() error { _, err := x.Items("../x", "a"); return err },
	} {
		if f() == nil {
			t.Fatal("accepted bad pool id")
		}
	}
}

func TestIndexSkipsCorruptFiles(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	mustNoErr(t, os.MkdirAll(filepath.Join(x.Dir, "abcd2345abcd2345"), 0o700))
	mustNoErr(t, os.WriteFile(filepath.Join(x.Dir, "abcd2345abcd2345", "junk.jsonl.gz"), []byte("not gzip"), 0o600))
	mustNoErr(t, x.Write("abcd2345abcd2345", borg.Archive{Name: "ok", Time: time.Now().UTC()}, nil))
	as, err := x.Archives("abcd2345abcd2345")
	if err != nil || len(as) != 1 {
		t.Fatalf("%+v %v", as, err)
	}
}

func TestIndexFileNameIsHashAndHeadIsFlat(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	a := borg.Archive{Name: "p-2026-10-08T12:00:00Z", Time: time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)}
	if err := x.Write("abcd2345abcd2345", a, nil); err != nil {
		t.Fatal(err)
	}
	es, _ := os.ReadDir(filepath.Join(x.Dir, "abcd2345abcd2345"))
	if len(es) != 1 || len(es[0].Name()) != 16+len(".jsonl.gz") || strings.Contains(es[0].Name(), "p-") {
		t.Fatalf("file name: %v", es)
	}
	fi, _ := os.Stat(filepath.Join(x.Dir, "abcd2345abcd2345"))
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %o", fi.Mode().Perm())
	}
	f, err := os.Open(filepath.Join(x.Dir, "abcd2345abcd2345", es[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(zr)
	sc.Scan()
	if got := sc.Text(); got != `{"archive":"p-2026-10-08T12:00:00Z","time":"2026-10-08T12:00:00Z"}` {
		t.Fatalf("head: %s", got)
	}
}

func TestIndexRejectsBadArchiveNames(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	for _, n := range []string{"", "../x", "a/b", "..", `a\b`, "a\x00b"} {
		if err := x.Write("abcd2345abcd2345", borg.Archive{Name: n}, nil); err == nil {
			t.Errorf("Write accepted %q", n)
		}
		if _, err := x.Items("abcd2345abcd2345", n); err == nil || errors.Is(err, ErrNotIndexed) {
			t.Errorf("Items accepted %q: %v", n, err)
		}
		if err := x.Remove("abcd2345abcd2345", n); err == nil {
			t.Errorf("Remove accepted %q", n)
		}
	}
}

func TestIndexIgnoresCheckpointArchives(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	cp := borg.Archive{Name: "p-2026-10-08T12:00:00Z.checkpoint", Time: time.Now().UTC()}
	if err := x.Write("abcd2345abcd2345", cp, []borg.Item{{Path: "a"}}); err != nil {
		t.Fatal(err)
	}
	if as, err := x.Archives("abcd2345abcd2345"); err != nil || len(as) != 0 {
		t.Fatalf("%+v %v", as, err)
	}
	if _, err := x.Items("abcd2345abcd2345", cp.Name); !errors.Is(err, ErrNotIndexed) {
		t.Fatal(err)
	}
}

func TestIndexWriteReplacesAndEmptyItems(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	a := borg.Archive{Name: "ok", Time: time.Now().UTC()}
	mustNoErr(t, x.Write("abcd2345abcd2345", a, []borg.Item{{Path: "a"}, {Path: "b"}}))
	if err := x.Write("abcd2345abcd2345", a, nil); err != nil {
		t.Fatal(err)
	}
	got, err := x.Items("abcd2345abcd2345", "ok")
	if err != nil || len(got) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if as, _ := x.Archives("abcd2345abcd2345"); len(as) != 1 {
		t.Fatalf("%+v", as)
	}
}

func mustNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// onlyFile returns the path of the single index file of a pool.
func onlyFile(t *testing.T, x *Index, id string) string {
	t.Helper()
	es, err := os.ReadDir(filepath.Join(x.Dir, id))
	mustNoErr(t, err)
	if len(es) != 1 {
		t.Fatalf("want one file, got %v", es)
	}
	return filepath.Join(x.Dir, id, es[0].Name())
}

func writeSample(t *testing.T, x *Index, name string, n int) borg.Archive {
	t.Helper()
	a := borg.Archive{Name: name, Time: time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)}
	items := make([]borg.Item, n)
	for i := range items {
		items[i] = borg.Item{Path: fmt.Sprintf("dir/file-%d.txt", i), Type: "-", Size: int64(i)}
	}
	mustNoErr(t, x.Write("abcd2345abcd2345", a, items))
	return a
}

func TestIndexGarbageFileIsCorruptNotMissing(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	writeSample(t, x, "ok", 0)
	mustNoErr(t, os.WriteFile(onlyFile(t, x, "abcd2345abcd2345"), []byte("garbage"), 0o600))
	if _, err := x.Items("abcd2345abcd2345", "ok"); !errors.Is(err, ErrCorrupt) || errors.Is(err, ErrNotIndexed) {
		t.Fatalf("want ErrCorrupt, got %v", err)
	}
}

func TestIndexTruncatedFileIsNotIndexed(t *testing.T) {
	for _, cut := range []int{1, 10, 40, 100} {
		x := &Index{Dir: t.TempDir()}
		writeSample(t, x, "ok", 200)
		p := onlyFile(t, x, "abcd2345abcd2345")
		b, err := os.ReadFile(p)
		mustNoErr(t, err)
		mustNoErr(t, os.WriteFile(p, b[:len(b)-cut], 0o600))
		if as, err := x.Archives("abcd2345abcd2345"); err != nil || len(as) != 0 {
			t.Fatalf("cut %d: Archives = %+v %v", cut, as, err)
		}
		if _, err := x.Items("abcd2345abcd2345", "ok"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("cut %d: Items err = %v", cut, err)
		}
	}
}

func TestIndexTruncatedAfterHeadIsNotIndexed(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	writeSample(t, x, "ok", 500)
	p := onlyFile(t, x, "abcd2345abcd2345")
	// Keep the start of the gzip stream (it holds the head) but drop the end,
	// as a crash during a non-atomic copy would.
	b, err := os.ReadFile(p)
	mustNoErr(t, err)
	mustNoErr(t, os.WriteFile(p, b[:len(b)/2], 0o600))
	if as, _ := x.Archives("abcd2345abcd2345"); len(as) != 0 {
		t.Fatalf("truncated file listed: %+v", as)
	}
}

func TestIndexChecksumFailureDetectedByItemsAndCleanup(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	var logs []string
	x.Logf = func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	writeSample(t, x, "ok", 300)
	p := onlyFile(t, x, "abcd2345abcd2345")
	b, err := os.ReadFile(p)
	mustNoErr(t, err)
	// Flip a byte inside the gzip body; trailer and head stay intact.
	b[len(b)/2] ^= 0xff
	mustNoErr(t, os.WriteFile(p, b, 0o600))
	if _, err := x.Items("abcd2345abcd2345", "ok"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Items err = %v", err)
	}
	n, err := x.Cleanup("abcd2345abcd2345")
	if err != nil || n != 1 {
		t.Fatalf("Cleanup = %d %v", n, err)
	}
	if as, _ := x.Archives("abcd2345abcd2345"); len(as) != 0 {
		t.Fatalf("%+v", as)
	}
	if len(logs) == 0 {
		t.Fatal("removal not logged")
	}
	// A reindex can now write the archive again.
	writeSample(t, x, "ok", 3)
	if got, err := x.Items("abcd2345abcd2345", "ok"); err != nil || len(got) != 3 {
		t.Fatalf("%v %v", got, err)
	}
}

func TestIndexArchivesReadsOnlyHead(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	// A file with a valid head and trailer but garbage items: Archives lists it
	// (it never decompresses past the head), Items reports corruption.
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write([]byte(`{"archive":"ok","time":"2026-10-08T12:00:00Z"}` + "\n" + "not json\n"))
	mustNoErr(t, err)
	mustNoErr(t, zw.Close())
	gz := buf.Len()
	buf.WriteString(trailerLine(1, gz))
	dir := filepath.Join(x.Dir, "abcd2345abcd2345")
	mustNoErr(t, os.MkdirAll(dir, 0o700))
	mustNoErr(t, os.WriteFile(filepath.Join(dir, fileName("ok")), buf.Bytes(), 0o600))
	if as, err := x.Archives("abcd2345abcd2345"); err != nil || len(as) != 1 || as[0].Name != "ok" {
		t.Fatalf("%+v %v", as, err)
	}
	if _, err := x.Items("abcd2345abcd2345", "ok"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Items err = %v", err)
	}
}

func TestIndexItemsCountMismatchIsCorrupt(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write([]byte(`{"archive":"ok","time":"2026-10-08T12:00:00Z"}` + "\n" + `{"path":"a","type":"-","size":0,"mtime":"0001-01-01T00:00:00Z"}` + "\n"))
	mustNoErr(t, err)
	mustNoErr(t, zw.Close())
	gz := buf.Len()
	buf.WriteString(trailerLine(2, gz)) // claims two items
	dir := filepath.Join(x.Dir, "abcd2345abcd2345")
	mustNoErr(t, os.MkdirAll(dir, 0o700))
	mustNoErr(t, os.WriteFile(filepath.Join(dir, fileName("ok")), buf.Bytes(), 0o600))
	if _, err := x.Items("abcd2345abcd2345", "ok"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Items err = %v", err)
	}
}

func TestIndexTempFilesIgnoredAndCleaned(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	writeSample(t, x, "ok", 1)
	dir := filepath.Join(x.Dir, "abcd2345abcd2345")
	fresh := filepath.Join(dir, ".0123456789abcdef.jsonl.gz.tmp-111")
	stale := filepath.Join(dir, ".fedcba9876543210.jsonl.gz.tmp-222")
	mustNoErr(t, os.WriteFile(fresh, []byte("x"), 0o600))
	mustNoErr(t, os.WriteFile(stale, []byte("x"), 0o600))
	old := time.Now().Add(-2 * time.Hour)
	mustNoErr(t, os.Chtimes(stale, old, old))
	if as, err := x.Archives("abcd2345abcd2345"); err != nil || len(as) != 1 {
		t.Fatalf("%+v %v", as, err)
	}
	// Write removes stale temps but keeps a fresh one (a concurrent writer's).
	writeSample(t, x, "second", 1)
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stale temp survived Write: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("fresh temp removed: %v", err)
	}
	mustNoErr(t, os.Chtimes(fresh, old, old))
	n, err := x.Cleanup("abcd2345abcd2345")
	if err != nil || n != 1 {
		t.Fatalf("Cleanup = %d %v", n, err)
	}
	if as, _ := x.Archives("abcd2345abcd2345"); len(as) != 2 {
		t.Fatalf("Cleanup removed good files: %+v", as)
	}
}

func TestIndexCleanupRemovesForeignAndKeepsGood(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	writeSample(t, x, "ok", 2)
	dir := filepath.Join(x.Dir, "abcd2345abcd2345")
	mustNoErr(t, os.WriteFile(filepath.Join(dir, "junk.jsonl.gz"), []byte("not gzip"), 0o600))
	mustNoErr(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600))
	// A valid file under the wrong name (e.g. copied by hand) is not found by
	// Items, so it is removed as well.
	b, err := os.ReadFile(filepath.Join(dir, fileName("ok")))
	mustNoErr(t, err)
	mustNoErr(t, os.WriteFile(filepath.Join(dir, "0000000000000000.jsonl.gz"), b, 0o600))
	n, err := x.Cleanup("abcd2345abcd2345")
	if err != nil || n != 3 {
		t.Fatalf("Cleanup = %d %v", n, err)
	}
	if got, err := x.Items("abcd2345abcd2345", "ok"); err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if n, err := x.Cleanup("zzzz2222zzzz2222"); err != nil || n != 0 {
		t.Fatalf("Cleanup of unknown pool = %d %v", n, err)
	}
	if _, err := x.Cleanup("../x"); err == nil {
		t.Fatal("bad pool id accepted")
	}
}

func TestIndexLogsSkippedFiles(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	var logs []string
	x.Logf = func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	dir := filepath.Join(x.Dir, "abcd2345abcd2345")
	mustNoErr(t, os.MkdirAll(dir, 0o700))
	mustNoErr(t, os.WriteFile(filepath.Join(dir, "junk.jsonl.gz"), []byte("not gzip"), 0o600))
	if as, err := x.Archives("abcd2345abcd2345"); err != nil || len(as) != 0 {
		t.Fatalf("%+v %v", as, err)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "junk.jsonl.gz") {
		t.Fatalf("logs: %q", logs)
	}
}

func TestIndexItemsRejectsCheckpointEvenIfFileExists(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	name := "p-2026-10-08T12:00:00Z.checkpoint"
	// Plant a file as an older version might have written it.
	data, err := encodeIndex(borg.Archive{Name: name, Time: time.Now().UTC()}, []borg.Item{{Path: "a"}})
	mustNoErr(t, err)
	dir := filepath.Join(x.Dir, "abcd2345abcd2345")
	mustNoErr(t, os.MkdirAll(dir, 0o700))
	mustNoErr(t, os.WriteFile(filepath.Join(dir, fileName(name)), data, 0o600))
	if _, err := x.Items("abcd2345abcd2345", name); !errors.Is(err, ErrNotIndexed) {
		t.Fatalf("Items err = %v", err)
	}
	if as, _ := x.Archives("abcd2345abcd2345"); len(as) != 0 {
		t.Fatalf("%+v", as)
	}
	if n, err := x.Cleanup("abcd2345abcd2345"); err != nil || n != 1 {
		t.Fatalf("Cleanup = %d %v", n, err)
	}
}

func TestIndexArchivesOrderEqualTimesByName(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	ts := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	for _, n := range []string{"c", "a", "b"} {
		mustNoErr(t, x.Write("abcd2345abcd2345", borg.Archive{Name: n, Time: ts}, nil))
	}
	as, err := x.Archives("abcd2345abcd2345")
	if err != nil || len(as) != 3 || as[0].Name != "a" || as[1].Name != "b" || as[2].Name != "c" {
		t.Fatalf("%+v %v", as, err)
	}
}

func TestIndexGarbledTrailerIsNotIndexed(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	writeSample(t, x, "ok", 50)
	p := onlyFile(t, x, "abcd2345abcd2345")
	b, err := os.ReadFile(p)
	mustNoErr(t, err)
	i := bytes.LastIndex(b, []byte("\n"+trailerPrefix)) + 1
	items, gz, err := parseTrailer(b[i-1:])
	mustNoErr(t, err)
	// The gzip length points a few bytes short: the head is still readable,
	// but the trailer no longer describes the file.
	bad := append(append([]byte{}, b[:i]...), []byte(trailerLine(items, gz-5))...)
	mustNoErr(t, os.WriteFile(p, bad, 0o600))
	if as, err := x.Archives("abcd2345abcd2345"); err != nil || len(as) != 0 {
		t.Fatalf("garbled file listed: %+v %v", as, err)
	}
	if _, err := x.Items("abcd2345abcd2345", "ok"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Items err = %v", err)
	}
}

func TestIndexCleanupSkipsSubdirectory(t *testing.T) {
	x := &Index{Dir: t.TempDir()}
	var logs []string
	x.Logf = func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	writeSample(t, x, "ok", 1)
	dir := filepath.Join(x.Dir, "abcd2345abcd2345")
	mustNoErr(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o700))
	mustNoErr(t, os.WriteFile(filepath.Join(dir, "sub", "f"), []byte("x"), 0o600))
	mustNoErr(t, os.WriteFile(filepath.Join(dir, "junk.jsonl.gz"), []byte("not gzip"), 0o600))
	n, err := x.Cleanup("abcd2345abcd2345")
	if err != nil || n != 1 {
		t.Fatalf("Cleanup = %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sub", "f")); err != nil {
		t.Fatalf("subfolder content touched: %v", err)
	}
	found := false
	for _, l := range logs {
		found = found || strings.Contains(l, "sub")
	}
	if !found {
		t.Fatalf("skip not logged: %q", logs)
	}
}

func TestIndexLogsStaleTempRemovalFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("directory permissions do not apply to root")
	}
	x := &Index{Dir: t.TempDir()}
	var logs []string
	x.Logf = func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	writeSample(t, x, "ok", 1)
	dir := filepath.Join(x.Dir, "abcd2345abcd2345")
	stale := filepath.Join(dir, ".fedcba9876543210.jsonl.gz.tmp-222")
	mustNoErr(t, os.WriteFile(stale, []byte("x"), 0o600))
	old := time.Now().Add(-2 * time.Hour)
	mustNoErr(t, os.Chtimes(stale, old, old))
	mustNoErr(t, os.Chmod(dir, 0o500))
	defer os.Chmod(dir, 0o700)
	if n := removeStaleTemps(dir, "index", x.logf); n != 0 {
		t.Fatalf("removed %d", n)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], ".tmp-222") {
		t.Fatalf("logs: %q", logs)
	}
	// An unreadable directory is logged as well.
	logs = nil
	mustNoErr(t, os.Chmod(dir, 0o000))
	removeStaleTemps(dir, "index", x.logf)
	if len(logs) != 1 {
		t.Fatalf("ReadDir failure not logged: %q", logs)
	}
}
