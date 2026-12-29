package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPutGetPersist(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Put(Pool{ID: "abcdabcdabcdabcd", Name: "projects", Path: "/x", Status: StatusMember}); err != nil {
		t.Fatal(err)
	}
	s.Put(Pool{ID: "efghefghefghefgh", Name: "docs", Path: "/y", Status: StatusJoining, Invite: "BLK1-X"})
	s.Put(Pool{ID: "abcdabcdabcdabcd", Name: "projects", Path: "/x2", Status: StatusMember}) // replace

	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	pools := s2.Pools()
	if len(pools) != 2 || pools[0].Name != "docs" || pools[1].Path != "/x2" {
		t.Fatalf("pools = %+v", pools)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm = %v", fi.Mode().Perm())
	}
}

func TestDelete(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "s.json"))
	s.Put(Pool{ID: "abcdabcdabcdabcd", Name: "a"})
	if err := s.Delete("abcdabcdabcdabcd"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("abcdabcdabcdabcd"); ok {
		t.Fatal("still there")
	}
	if err := s.Delete("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestResolve(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "s.json"))
	s.Put(Pool{ID: "abcd1111aaaaaaaa", Name: "projects"})
	s.Put(Pool{ID: "abcd2222aaaaaaaa", Name: "docs"})
	for ref, want := range map[string]string{"projects": "abcd1111aaaaaaaa", "abcd2": "abcd2222aaaaaaaa"} {
		p, err := s.Resolve(ref)
		if err != nil || p.ID != want {
			t.Errorf("Resolve(%q) = %v, %v", ref, p.ID, err)
		}
	}
	if _, err := s.Resolve("abcd"); !errors.Is(err, ErrAmbiguous) {
		t.Errorf("ambiguous: %v", err)
	}
	if _, err := s.Resolve("abc"); !errors.Is(err, ErrNotFound) {
		t.Errorf("short prefix must not match: %v", err)
	}
	if _, err := s.Resolve("zzz"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
}

// A pool may carry the ID of another one as its local name (an old store):
// the ID still means the pool it belongs to.
func TestResolveExactIDWinsOverName(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "s.json"))
	s.Put(Pool{ID: "abcd1111aaaaaaaa", Name: "abcd2222aaaaaaaa"})
	s.Put(Pool{ID: "abcd2222aaaaaaaa", Name: "docs"})
	if p, err := s.Resolve("abcd2222aaaaaaaa"); err != nil || p.Name != "docs" {
		t.Fatalf("Resolve(ID) = %+v, %v", p, err)
	}
	if p, err := s.Resolve("abcd1111aaaaaaaa"); err != nil || p.ID != "abcd1111aaaaaaaa" {
		t.Fatalf("Resolve(other ID) = %+v, %v", p, err)
	}
}

func TestOpenCorruptFails(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.json")
	os.WriteFile(p, []byte("{"), 0o600)
	if _, err := Open(p); err == nil {
		t.Fatal("expected error for corrupt state")
	}
}

func TestOwnSeqPersistsAndNeverDecreases(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.json")
	s, _ := Open(p)
	if err := s.Put(Pool{ID: "abcdabcdabcdabcd", Name: "a", OwnSeq: 5}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(Pool{ID: "abcdabcdabcdabcd", Name: "a", Status: StatusLeaving, OwnSeq: 2}); err != nil {
		t.Fatal(err)
	}
	s2, _ := Open(p)
	if got, _ := s2.Get("abcdabcdabcdabcd"); got.OwnSeq != 5 || got.Status != StatusLeaving {
		t.Fatalf("pool = %+v, want own seq 5 kept and status updated", got)
	}
	s2.Delete("abcdabcdabcdabcd")
	s2.Put(Pool{ID: "abcdabcdabcdabcd", Name: "a", OwnSeq: 1}) // a new entry starts over
	if got, _ := s2.Get("abcdabcdabcdabcd"); got.OwnSeq != 1 {
		t.Fatalf("own seq = %d, want 1", got.OwnSeq)
	}
}

// A state.json written before keep-versions existed has no such field; the
// pool loads with nil (= default), and an explicit 0 (off) survives a reload.
func TestKeepVersionsFieldCompat(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	old := `{"pools":[{"id":"abcdabcdabcdabcd","name":"projects","path":"/x","status":"member","joined_at":"2026-01-01T00:00:00Z"}]}`
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	pools := s.Pools()
	if len(pools) != 1 || pools[0].KeepVersionsS != nil {
		t.Fatalf("old state must load with nil: %+v", pools)
	}
	zero := 0
	pools[0].KeepVersionsS = &zero
	if err := s.Put(pools[0]); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := s2.Pools()[0].KeepVersionsS; got == nil || *got != 0 {
		t.Fatalf("off lost on reload: %v", got)
	}
}
