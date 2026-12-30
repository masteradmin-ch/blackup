package versions

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestServeCatalogue(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	c, err := e.s.d.Backup.Catalogue(pid)
	if err != nil {
		t.Fatal(err)
	}
	a, err := e.s.ServeCatalogue(ctx, pid, "")
	if err != nil || a.Unchanged || a.Revision != c.Revision() {
		t.Fatalf("%+v %v", a, err)
	}
	if got, err := catalogue.Decode(a.Data); err != nil || got.Revision() != c.Revision() {
		t.Fatalf("%v", err)
	}
	if len(a.Kept) != 1 || a.Kept[0].ID != "hub:a~20261009-100000.txt" || a.Kept[0].Path != "a.txt" || !a.Kept[0].Exists {
		t.Fatalf("%+v", a.Kept)
	}

	// the device has it already: no data, but the kept versions of now
	write(t, e.pool, ".stversions/sub/x~20261009-110000", "x3", e.clock)
	same, err := e.s.ServeCatalogue(ctx, pid, a.Revision)
	if err != nil || !same.Unchanged || same.Data != nil || same.Revision != a.Revision || len(same.Kept) != 2 {
		t.Fatalf("%+v %v", same, err)
	}

	// a new archive: everything again
	e.fake.Create(ctx, repo, "a3", e.pool)
	next, err := e.s.ServeCatalogue(ctx, pid, a.Revision)
	if err != nil || next.Unchanged || next.Revision == a.Revision {
		t.Fatalf("%+v %v", next, err)
	}
	if got, err := catalogue.Decode(next.Data); err != nil || len(got.States) != 3 {
		t.Fatalf("%v", err)
	}
}

func TestServeCatalogueWithoutBackup(t *testing.T) {
	e := newEnv(t)
	s := NewService(Deps{Pools: pools{e.pool}})
	for _, revision := range []string{"", "0123456789abcdef"} {
		a, err := s.ServeCatalogue(context.Background(), pid, revision)
		if err != nil || a.Revision != "" || a.Unchanged || a.Data != nil || len(a.Kept) != 1 {
			t.Fatalf("%+v %v", a, err)
		}
	}
	empty := NewService(Deps{Pools: pools{newPool(t)}})
	a, err := empty.ServeCatalogue(context.Background(), pid, "")
	if err != nil {
		t.Fatal(err)
	}
	if b, err := json.Marshal(a); err != nil || string(b) != `{"revision":"","unchanged":false,"kept":[]}` {
		t.Fatalf("%s %v", b, err)
	}
}

func TestServeCatalogueByExactPoolID(t *testing.T) {
	e := newEnv(t)
	for _, ref := range []string{"abcd", "projects", "zzzz2345zzzz2345"} {
		if _, err := e.s.ServeCatalogue(context.Background(), ref, ""); model.KindOf(err) != model.KindNotFound {
			t.Errorf("%s: %v", ref, err)
		}
	}
}

// The device learns that the list has gaps; the hub's log says why, in one
// line however many there are.
func TestServeCatalogueIncompleteKept(t *testing.T) {
	e := newEnv(t)
	for _, dir := range []string{"l1", "l2"} {
		write(t, e.pool, ".stversions/"+dir+"/x~20261009-110000", "x", e.clock)
		lock(t, filepath.Join(e.pool, ".stversions", dir))
	}
	var logs strings.Builder
	s := NewService(Deps{Pools: pools{e.pool}, Backup: archives{e.fake}, Log: slog.New(slog.NewTextHandler(&logs, nil))})
	a, err := s.ServeCatalogue(context.Background(), pid, "")
	if err != nil || !a.KeptIncomplete || len(a.Kept) != 1 || a.Data == nil {
		t.Fatalf("%+v %v", a, err)
	}
	if n := strings.Count(logs.String(), "\n"); n != 1 || !strings.Contains(logs.String(), "permission denied") {
		t.Fatalf("%d lines: %s", n, logs.String())
	}
	if b, err := json.Marshal(a); err != nil || !strings.Contains(string(b), `"kept_incomplete":true`) {
		t.Fatalf("%s %v", b, err)
	}
	// devices ask again and again: the same reason is not logged twice
	ask := func(want int) {
		t.Helper()
		if _, err := s.ServeCatalogue(context.Background(), pid, ""); err != nil || strings.Count(logs.String(), "\n") != want {
			t.Fatalf("%v\n%s", err, logs.String())
		}
	}
	ask(1)
	first, second := "l1", "l2" // as the file system lists them
	if strings.Contains(logs.String(), ".stversions/l2") {
		first, second = second, first
	}
	os.Chmod(filepath.Join(e.pool, ".stversions", first), 0o755)
	ask(2) // the other folder
	os.Chmod(filepath.Join(e.pool, ".stversions", second), 0o755)
	ask(2)
	os.Chmod(filepath.Join(e.pool, ".stversions", second), 0)
	ask(3)
}

// failing is a backup whose catalogue cannot be had.
type failing struct {
	archives
	err error
}

func (f failing) Catalogue(string) (*catalogue.Catalogue, error) { return nil, f.err }

func TestServeCatalogueFails(t *testing.T) {
	e := newEnv(t)
	broken := errors.New("broken")
	s := NewService(Deps{Pools: pools{e.pool}, Backup: failing{archives{e.fake}, broken}})
	if _, err := s.ServeCatalogue(context.Background(), pid, ""); !errors.Is(err, broken) {
		t.Fatal(err)
	}
}

func TestKeptVersionJSON(t *testing.T) {
	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	b, err := json.Marshal(model.KeptVersion{ID: "local:a~20261001-100000", Path: "a", Stored: at, Mtime: at, Size: 1})
	if want := `{"id":"local:a~20261001-100000","path":"a","stored":"2026-10-01T08:00:00Z","mtime":"2026-10-01T08:00:00Z","size":1,"exists":false}`; err != nil || string(b) != want {
		t.Fatalf("%s %v", b, err)
	}
}

// All devices ask after a backup: the list is packed once for them, and does not
// stay in memory.
func TestServeCatalogueEncodesOnce(t *testing.T) {
	old := encodedFor
	encodedFor = 300 * time.Millisecond
	t.Cleanup(func() { encodedFor = old })
	e := newEnv(t)
	first, err := e.s.ServeCatalogue(context.Background(), pid, "")
	if err != nil {
		t.Fatal(err)
	}
	again, err := e.s.ServeCatalogue(context.Background(), pid, "x")
	if err != nil || &first.Data[0] != &again.Data[0] {
		t.Fatal("packed again", err)
	}
	e.fake.Create(context.Background(), repo, "a3", e.pool)
	next, err := e.s.ServeCatalogue(context.Background(), pid, first.Revision)
	if err != nil || next.Revision == first.Revision || slices.Equal(next.Data, first.Data) {
		t.Fatal("not the new one", err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		e.s.served.encoding.Lock()
		n := len(e.s.served.last)
		e.s.served.encoding.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("still in memory")
		}
	}
}

// A version with a time that no answer can hold is listed without it.
func TestKeptImpossibleTime(t *testing.T) {
	if fi, err := os.Stat("/dev/shm"); err == nil && fi.IsDir() {
		t.Setenv("TMPDIR", "/dev/shm") // unlike most file systems it holds such a time
	}
	e := newEnv(t)
	name := ".stversions/odd~20261009-100000.txt"
	write(t, e.pool, name, "x", e.clock)
	far := syscall.Timespec{Sec: time.Date(20000, 1, 1, 0, 0, 0, 0, time.UTC).Unix()} // os.Chtimes cannot
	if err := syscall.UtimesNano(filepath.Join(e.pool, name), []syscall.Timespec{far, far}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(e.pool, name)); err != nil || fi.ModTime().Year() != 20000 {
		t.Skip("the file system has no such time")
	}
	a, err := e.s.ServeCatalogue(context.Background(), pid, "")
	if err != nil || a.KeptIncomplete || len(a.Kept) != 2 || a.Kept[1].Path != "odd.txt" || !a.Kept[1].Mtime.IsZero() {
		t.Fatalf("%+v %v", a, err)
	}
	b, err := json.Marshal(a.Kept)
	if err != nil {
		t.Fatal(err)
	}
	if ks, err := readKept(b); err != nil || len(ks) != 2 || !ks[1].Mtime.IsZero() {
		t.Fatalf("%+v %v", ks, err)
	}
	v, err := e.s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "odd.txt"})
	if _, jerr := json.Marshal(v); err != nil || jerr != nil || len(v.Files) != 1 {
		t.Fatalf("%+v %v %v", v, err, jerr)
	}
	if f, ok := PickVersion(v, time.Now()); ok { // nobody knows when it was in place
		t.Fatalf("%+v", f)
	}
}
