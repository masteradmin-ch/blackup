package backup

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStatusStoreRoundTrip(t *testing.T) {
	s := NewStatusStore(t.TempDir())
	st, err := s.Load("abcd2345abcd2345")
	if err != nil || st.PoolID != "abcd2345abcd2345" || st.State != StateNew {
		t.Fatalf("%+v %v", st, err)
	}
	st.State, st.LastSuccess, st.Failures = StateFailing, time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC), 2
	if err := s.Save(st); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Load("abcd2345abcd2345")
	if got.State != StateFailing || !got.LastSuccess.Equal(st.LastSuccess) || got.Failures != 2 {
		t.Fatalf("%+v", got)
	}
	all, bad, err := s.All()
	if err != nil || len(all) != 1 || len(bad) != 0 {
		t.Fatalf("%v %v %v", all, bad, err)
	}
	if err := s.Save(Status{PoolID: "../evil"}); err == nil {
		t.Fatal("invalid pool id accepted")
	}
}

func TestStatusStoreCorruptFileIsAnError(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "abcd2345abcd2345.json"), []byte("{nope"), 0o600)
	s := NewStatusStore(dir)
	if _, err := s.Load("abcd2345abcd2345"); err == nil {
		t.Fatal("corrupt status accepted")
	}
	// One broken file must not hide the others (final review I1).
	if err := s.Save(Status{PoolID: "wxyz2345wxyz2345", State: StateOK}); err != nil {
		t.Fatal(err)
	}
	all, bad, err := s.All()
	if err != nil || len(all) != 1 || all[0].PoolID != "wxyz2345wxyz2345" || len(bad) != 1 || bad["abcd2345abcd2345"] == nil {
		t.Fatalf("%+v %v %v", all, bad, err)
	}
}

func TestStatusFileIsPrivate(t *testing.T) {
	dir := t.TempDir()
	s := NewStatusStore(dir)
	if err := s.Save(Status{PoolID: "abcd2345abcd2345", State: StateOK}); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, filepath.Join(dir, "abcd2345abcd2345.json")); m != 0o600 {
		t.Fatalf("mode %o", m)
	}
}
