package borgfake

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFakeCreateListExport(t *testing.T) {
	c := &clock{t: time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)}
	f := New(c.now)
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "A", "sub/b.txt": "BB", ".stversions/x": "v", ".stfolder/m": "", "sub/.syncthing.t.tmp": "t", ".stignore": "i", "sub/.stignore": "n"})
	ctx := context.Background()
	if err := f.Init(ctx, "/r/p"); err != nil {
		t.Fatal(err)
	}
	if err := f.Init(ctx, "/r/p"); !borg.IsAlreadyExists(err) {
		t.Fatalf("second init: %v", err)
	}
	res, err := f.Create(ctx, "/r/p", "p-1", dir)
	if err != nil || res.Files != 3 || res.OriginalBytes != 4 || res.DedupBytes != 4 {
		t.Fatalf("%+v %v", res, err)
	}
	c.t = c.t.Add(time.Hour)
	res, _ = f.Create(ctx, "/r/p", "p-2", dir)
	if res.DedupBytes != 0 {
		t.Fatalf("unchanged content must not count as new: %+v", res)
	}
	as, _ := f.Archives(ctx, "/r/p")
	if len(as) != 2 || as[1].Name != "p-2" || !as[1].Time.Equal(c.t) {
		t.Fatalf("%+v", as)
	}
	items, _ := f.Items(ctx, "/r/p", "p-1")
	var paths []string
	for _, it := range items {
		paths = append(paths, it.Path)
	}
	if !slices.Equal(paths, []string{"a.txt", "sub", "sub/.stignore", "sub/b.txt"}) {
		t.Fatalf("%q", paths)
	}
	var buf bytes.Buffer
	if err := f.ExportTar(ctx, "/r/p", "p-1", []string{"sub"}, &buf); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(&buf)
	var names []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
	if !slices.Equal(names, []string{"sub/", "sub/.stignore", "sub/b.txt"}) {
		t.Fatalf("%q", names)
	}
	// patterns are not patterns here (borg gets pp:<path>)
	buf.Reset()
	if err := f.ExportTar(ctx, "/r/p", "p-1", []string{"sh:**", "re:.*", "su"}, &buf); err != nil {
		t.Fatal(err)
	}
	if h, err := tar.NewReader(&buf).Next(); err != io.EOF {
		t.Fatalf("matched %+v %v", h, err)
	}
}

func TestFakeFailNextAndLock(t *testing.T) {
	f := New(time.Now)
	ctx := context.Background()
	f.Init(ctx, "/r/p")
	boom := &borg.Error{Op: "create", RC: 2, Msg: "boom"}
	f.FailNext("create", boom)
	if _, err := f.Create(ctx, "/r/p", "x", t.TempDir()); !errors.Is(err, boom) {
		t.Fatalf("%v", err)
	}
	f.LockStale("/r/p")
	if _, err := f.Create(ctx, "/r/p", "x", t.TempDir()); !borg.IsLockProblem(err) {
		t.Fatalf("%v", err)
	}
	f.BreakLock(ctx, "/r/p")
	if _, err := f.Create(ctx, "/r/p", "x", t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestFakeHoldAndCancel(t *testing.T) {
	f := New(time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	f.Init(ctx, "/r/p")
	release := f.Hold()
	defer release()
	done := make(chan error, 1)
	go func() { _, err := f.Create(ctx, "/r/p", "x", t.TempDir()); done <- err }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, borg.ErrInterrupted) {
		t.Fatalf("%v", err)
	}
	if len(f.Names("/r/p")) != 0 {
		t.Fatal("interrupted create must not leave an archive")
	}
}

func TestFakePruneKeepsNewestPerDay(t *testing.T) {
	c := &clock{}
	f := New(c.now)
	ctx := context.Background()
	f.Init(ctx, "/r/p")
	dir := t.TempDir()
	for _, a := range []struct {
		name string
		at   time.Time
	}{
		{"d1a", time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)},
		{"d1b", time.Date(2026, 10, 1, 11, 0, 0, 0, time.UTC)},
		{"d2a", time.Date(2026, 10, 2, 10, 0, 0, 0, time.UTC)},
		{"d3a", time.Date(2026, 10, 3, 10, 0, 0, 0, time.UTC)},
	} {
		c.t = a.at
		f.Create(ctx, "/r/p", a.name, dir)
	}
	res, err := f.Prune(ctx, "/r/p", borg.Retention{Daily: 2})
	if err != nil || !slices.Equal(res.Pruned, []string{"d1b", "d1a"}) || !slices.Equal(f.Names("/r/p"), []string{"d2a", "d3a"}) {
		t.Fatalf("%+v %v %q", res, err, f.Names("/r/p"))
	}
}

func TestFakeExportWholeArchiveAndContent(t *testing.T) {
	f := New(time.Now)
	ctx := context.Background()
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "A", "sub/b.txt": "BB"})
	f.Init(ctx, "/r/p")
	if _, err := f.Create(ctx, "/r/p", "p-1", dir); err != nil {
		t.Fatal(err)
	}
	for _, paths := range [][]string{nil, {}} {
		var buf bytes.Buffer
		if err := f.ExportTar(ctx, "/r/p", "p-1", paths, &buf); err != nil {
			t.Fatal(err)
		}
		tr := tar.NewReader(&buf)
		var names []string
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			names = append(names, h.Name)
		}
		if !slices.Equal(names, []string{"a.txt", "sub/", "sub/b.txt"}) {
			t.Fatalf("paths %v: %q", paths, names)
		}
	}
	if b, ok := f.Content("/r/p", "p-1", "sub/b.txt"); !ok || string(b) != "BB" {
		t.Fatalf("%q %v", b, ok)
	}
	if _, ok := f.Content("/r/p", "p-1", "nope"); ok {
		t.Fatal("unexpected content")
	}
	if _, ok := f.Content("/r/q", "p-1", "a.txt"); ok {
		t.Fatal("unexpected content")
	}
}

func TestFakeMissingRepoAndArchive(t *testing.T) {
	f := New(time.Now)
	ctx := context.Background()
	_, err := f.Archives(ctx, "/r/none")
	if !borg.IsConfigProblem(err) {
		t.Fatalf("missing repo must be a config problem: %v", err)
	}
	f.Init(ctx, "/r/p")
	if _, err := f.Items(ctx, "/r/p", "nope"); err == nil {
		t.Fatal("missing archive must fail")
	}
	if err := f.ExportTar(ctx, "/r/p", "nope", nil, io.Discard); err == nil {
		t.Fatal("missing archive must fail")
	}
	if as, err := f.Archives(ctx, "/r/p"); err != nil || as == nil || len(as) != 0 {
		t.Fatalf("empty repo: %#v %v", as, err)
	}
}

func TestFakeConfigErrorInjection(t *testing.T) {
	f := New(time.Now)
	ctx := context.Background()
	f.Init(ctx, "/r/p")
	f.FailNext("probe", &borg.Error{Op: "probe", RC: 2, MsgID: "SSHAuth", Msg: "denied"})
	if err := f.Probe(ctx, "/r"); !borg.IsConfigProblem(err) {
		t.Fatalf("%v", err)
	}
	if err := f.Probe(ctx, "/r"); err != nil {
		t.Fatalf("failure is consumed once: %v", err)
	}
	if err := f.Probe(ctx, "ssh://bad"); err == nil {
		t.Fatal("invalid target must fail")
	}
	f.FailNext("key-export", &borg.Error{Op: "key", RC: 2, MsgID: "PassphraseWrong"})
	if _, err := f.KeyExportPaper(ctx, "/r/p"); !borg.IsConfigProblem(err) {
		t.Fatalf("%v", err)
	}
	if s, err := f.KeyExportPaper(ctx, "/r/p"); err != nil || s == "" {
		t.Fatalf("%q %v", s, err)
	}
}

func TestFakeCompactInfoAndCalls(t *testing.T) {
	f := New(time.Now)
	ctx := context.Background()
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "AAAA"})
	f.Init(ctx, "/r/p")
	f.Create(ctx, "/r/p", "p-1", dir)
	if err := f.Compact(ctx, "/r/p"); err != nil {
		t.Fatal(err)
	}
	if err := f.Compact(ctx, "/r/none"); err == nil {
		t.Fatal("compact on missing repo must fail")
	}
	if info, err := f.RepoInfo(ctx, "/r/p"); err != nil || info.DedupBytes <= 0 {
		t.Fatalf("%+v %v", info, err)
	}
	want := []string{"init /r/p", "create /r/p", "compact /r/p", "compact /r/none", "info /r/p"}
	if got := f.Calls(); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestFakeHoldReleaseLetsCreateFinish(t *testing.T) {
	f := New(time.Now)
	ctx := context.Background()
	f.Init(ctx, "/r/p")
	release := f.Hold()
	done := make(chan error, 1)
	go func() { _, err := f.Create(ctx, "/r/p", "x", t.TempDir()); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("create must wait: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	release()
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := f.Names("/r/p"); !slices.Equal(got, []string{"x"}) {
		t.Fatalf("%q", got)
	}
}

// Expectations in the Prune tests below were checked against borg 1.4.5
// (borg prune --dry-run --list on a throwaway repo with --timestamp archives).
func TestFakePruneWeeklyMonthlyWithin(t *testing.T) {
	c := &clock{}
	f := New(c.now)
	ctx := context.Background()
	f.Init(ctx, "/r/p")
	dir := t.TempDir()
	for _, a := range []struct {
		name string
		at   time.Time
	}{
		{"old", time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)},
		{"sep", time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)},
		{"oct1", time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)},
		{"oct8", time.Date(2026, 10, 8, 10, 0, 0, 0, time.UTC)},
	} {
		c.t = a.at
		f.Create(ctx, "/r/p", a.name, dir)
	}
	c.t = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
	res, err := f.Prune(ctx, "/r/p", borg.Retention{Within: 3 * 24 * time.Hour, Monthly: 2})
	if err != nil || !slices.Equal(res.Pruned, []string{"oct1"}) {
		t.Fatalf("%+v %v", res, err)
	}
	if got := f.Names("/r/p"); !slices.Equal(got, []string{"old", "sep", "oct8"}) {
		t.Fatalf("%q", got)
	}
	f.LockStale("/r/p")
	if _, err := f.Prune(ctx, "/r/p", borg.Retention{Daily: 1}); !borg.IsLockProblem(err) {
		t.Fatalf("%v", err)
	}
}

func prepare(t *testing.T, f *Fake, c *clock, names map[string]time.Time, order []string) {
	t.Helper()
	ctx := context.Background()
	f.Init(ctx, "/r/p")
	dir := t.TempDir()
	for _, n := range order {
		c.t = names[n]
		if _, err := f.Create(ctx, "/r/p", n, dir); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFakePruneEarlierRulesDoNotCountTowardLaterOnes(t *testing.T) {
	c := &clock{}
	f := New(c.now)
	at := map[string]time.Time{}
	var order []string
	for d := 1; d <= 9; d++ {
		n := fmt.Sprintf("d0%d", d)
		at[n] = time.Date(2026, 10, d, 10, 0, 0, 0, time.UTC)
		order = append(order, n)
	}
	at["d09b"] = time.Date(2026, 10, 9, 11, 0, 0, 0, time.UTC)
	order = append(order, "d09b")
	prepare(t, f, c, at, order)
	res, err := f.Prune(context.Background(), "/r/p", borg.Retention{Daily: 2, Weekly: 2})
	// borg: daily #1 d09b, daily #2 d08, weekly #1 d04 (the week of d05-d09
	// was already kept), weekly[oldest] #2 d01.
	if err != nil || !slices.Equal(f.Names("/r/p"), []string{"d01", "d04", "d08", "d09b"}) {
		t.Fatalf("%+v %v %q", res, err, f.Names("/r/p"))
	}
	if !slices.Equal(res.Pruned, []string{"d09", "d07", "d06", "d05", "d03", "d02"}) {
		t.Fatalf("%q", res.Pruned)
	}
}

func TestFakePruneKeepsOldestWhenQuotaNotReached(t *testing.T) {
	c := &clock{}
	f := New(c.now)
	prepare(t, f, c, map[string]time.Time{
		"a": time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC),
		"b": time.Date(2026, 10, 2, 10, 0, 0, 0, time.UTC),
	}, []string{"a", "b"})
	// borg: daily #1 b, weekly[oldest] #1 a.
	res, err := f.Prune(context.Background(), "/r/p", borg.Retention{Daily: 1, Weekly: 3})
	if err != nil || len(res.Pruned) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestFakePruneWithoutRulesFailsAndKeepsEverything(t *testing.T) {
	c := &clock{t: time.Now()}
	f := New(c.now)
	prepare(t, f, c, map[string]time.Time{"a": c.t}, []string{"a"})
	_, err := f.Prune(context.Background(), "/r/p", borg.Retention{})
	var be *borg.Error
	if !errors.As(err, &be) || be.MsgID != "CommandError" || be.RC != 2 {
		t.Fatalf("%v", err)
	}
	if !slices.Equal(f.Names("/r/p"), []string{"a"}) {
		t.Fatal("nothing may be deleted")
	}
}

func TestFakePruneDropsCheckpointsAndArchivesFiltersThem(t *testing.T) {
	c := &clock{}
	f := New(c.now)
	prepare(t, f, c, map[string]time.Time{
		"p-1":                 time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC),
		"p-2.checkpoint":      time.Date(2026, 10, 2, 9, 0, 0, 0, time.UTC),
		"p-2":                 time.Date(2026, 10, 2, 10, 0, 0, 0, time.UTC),
		"p-3.checkpoint.1234": time.Date(2026, 10, 3, 9, 0, 0, 0, time.UTC),
	}, []string{"p-1", "p-2.checkpoint", "p-2", "p-3.checkpoint.1234"})
	ctx := context.Background()
	as, err := f.Archives(ctx, "/r/p")
	if err != nil || len(as) != 2 || as[0].Name != "p-1" || as[1].Name != "p-2" {
		t.Fatalf("%+v %v", as, err)
	}
	res, err := f.Prune(ctx, "/r/p", borg.Retention{Daily: 5})
	if err != nil || !slices.Equal(res.Pruned, []string{"p-3.checkpoint.1234", "p-2.checkpoint"}) || !slices.Equal(f.Names("/r/p"), []string{"p-1", "p-2"}) {
		t.Fatalf("%+v %v %q", res, err, f.Names("/r/p"))
	}
}

func TestFakeCreateDuplicateNameFails(t *testing.T) {
	f := New(time.Now)
	ctx := context.Background()
	f.Init(ctx, "/r/p")
	if _, err := f.Create(ctx, "/r/p", "x", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	_, err := f.Create(ctx, "/r/p", "x", t.TempDir())
	var be *borg.Error
	if !errors.As(err, &be) || be.MsgID != "Archive.AlreadyExists" || be.RC != 2 {
		t.Fatalf("%v", err)
	}
	if len(f.Names("/r/p")) != 1 {
		t.Fatal("duplicate must not be stored")
	}
}

func TestFakeCreateWithCancelledContext(t *testing.T) {
	f := New(time.Now)
	f.Init(context.Background(), "/r/p")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Create(ctx, "/r/p", "x", t.TempDir()); !errors.Is(err, borg.ErrInterrupted) {
		t.Fatalf("%v", err)
	}
	if len(f.Names("/r/p")) != 0 {
		t.Fatal("cancelled create must not leave an archive")
	}
}

func TestFakeHoldReleaseOfOldHoldKeepsNewOne(t *testing.T) {
	f := New(time.Now)
	ctx := context.Background()
	f.Init(ctx, "/r/p")
	release1 := f.Hold()
	release2 := f.Hold()
	defer release2()
	release1()
	done := make(chan error, 1)
	go func() { _, err := f.Create(ctx, "/r/p", "x", t.TempDir()); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("second hold must still block: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	release2()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestFakeContentIsACopy(t *testing.T) {
	f := New(time.Now)
	ctx := context.Background()
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "AAA"})
	f.Init(ctx, "/r/p")
	f.Create(ctx, "/r/p", "p-1", dir)
	b, _ := f.Content("/r/p", "p-1", "a.txt")
	b[0] = 'X'
	if b2, _ := f.Content("/r/p", "p-1", "a.txt"); string(b2) != "AAA" {
		t.Fatalf("stored data was modified: %q", b2)
	}
}

func TestFakeCreateSkipsSpecialFilesAndWarnsOnUnreadable(t *testing.T) {
	f := New(time.Now)
	ctx := context.Background()
	dir := t.TempDir()
	write(t, dir, map[string]string{"ok.txt": "ok", "locked/in.txt": "x", "secret.txt": "s"})
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		os.Chmod(filepath.Join(dir, "locked"), 0)
		os.Chmod(filepath.Join(dir, "secret.txt"), 0)
		t.Cleanup(func() { os.Chmod(filepath.Join(dir, "locked"), 0o755) })
	}
	f.Init(ctx, "/r/p")
	done := make(chan struct{})
	var res borg.CreateResult
	var err error
	go func() { res, err = f.Create(ctx, "/r/p", "p-1", dir); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("create blocked (FIFO opened?)")
	}
	if err != nil {
		t.Fatalf("unreadable files are warnings, not errors: %v", err)
	}
	items, _ := f.Items(ctx, "/r/p", "p-1")
	for _, it := range items {
		if it.Path == "pipe" {
			t.Fatal("FIFO must not be archived")
		}
	}
	if os.Geteuid() == 0 {
		return
	}
	if len(res.Warnings) != 2 {
		t.Fatalf("want warnings for locked/ and secret.txt: %q", res.Warnings)
	}
	if !strings.HasPrefix(res.Warnings[0], "locked") && !strings.HasPrefix(res.Warnings[1], "locked") {
		t.Fatalf("%q", res.Warnings)
	}
	if _, ok := f.Content("/r/p", "p-1", "ok.txt"); !ok {
		t.Fatal("readable files must still be archived")
	}
}

func TestFakeConcurrentUse(t *testing.T) {
	f := New(time.Now)
	ctx := context.Background()
	f.Init(ctx, "/r/p")
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "A"})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.FailNext("compact", &borg.Error{Op: "compact", RC: 2, Msg: "x"})
			if _, err := f.Create(ctx, "/r/p", fmt.Sprintf("a%d", i), dir); err != nil {
				t.Error(err)
			}
			f.Archives(ctx, "/r/p")
			f.Items(ctx, "/r/p", fmt.Sprintf("a%d", i))
			f.Compact(ctx, "/r/p")
			f.Names("/r/p")
			f.Content("/r/p", fmt.Sprintf("a%d", i), "a.txt")
			f.Calls()
		}()
	}
	wg.Wait()
	if len(f.Names("/r/p")) != 8 {
		t.Fatalf("%q", f.Names("/r/p"))
	}
}
