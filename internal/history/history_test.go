package history

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const pid = "abcdefghijklmnop"

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newStore(t *testing.T, lim Limits) (*Store, *clock, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "history")
	c := &clock{t: time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)}
	return Open(dir, lim, c.now), c, dir
}

func entry(at time.Time, path, dev, origin string) Entry {
	return Entry{At: at, Action: ActionModified, Kind: "file", Path: path, Device: dev, Origin: origin}
}

func TestAppendQueryNewestFirstAndPerms(t *testing.T) {
	s, c, dir := newStore(t, DefaultLimits)
	if err := s.Append(pid, entry(c.t, "a", "D1", OriginLocal), entry(c.t.Add(time.Second), "b", "D2", OriginRemote)); err != nil {
		t.Fatal(err)
	}
	got, err := s.Query(pid, Query{})
	if err != nil || len(got) != 2 || got[0].Path != "b" {
		t.Fatalf("%+v %v", got, err)
	}
	fi, _ := os.Stat(filepath.Join(dir, pid+".jsonl"))
	di, _ := os.Stat(dir)
	if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Fatalf("perms %v %v", fi.Mode().Perm(), di.Mode().Perm())
	}
}

func TestQueryFilters(t *testing.T) {
	s, c, _ := newStore(t, DefaultLimits)
	s.Append(pid,
		entry(c.t.Add(-48*time.Hour), "old/x", "D1", OriginLocal),
		entry(c.t, "src/a", "D1", OriginLocal),
		Entry{At: c.t.Add(time.Second), Action: ActionGap, Note: "restart"},
		entry(c.t.Add(2*time.Second), "src/b", "D2", OriginRemote),
		entry(c.t.Add(3*time.Second), "doc/c", "D2", OriginRemote))
	got, _ := s.Query(pid, Query{Since: c.t.Add(-time.Hour), Device: "D2", PathPrefix: "src/"})
	if len(got) != 2 || got[0].Path != "src/b" || got[1].Action != ActionGap {
		t.Fatalf("%+v", got)
	}
	got, _ = s.Query(pid, Query{Limit: 1})
	if len(got) != 1 || got[0].Path != "doc/c" {
		t.Fatalf("%+v", got)
	}
}

func TestPruneByCountWithSlack(t *testing.T) {
	s, c, dir := newStore(t, Limits{MaxAge: 365 * 24 * time.Hour, MaxEntries: 10})
	for i := range 12 { // 12 = 10 + 20 %: not yet over the slack
		s.Append(pid, entry(c.t.Add(time.Duration(i)*time.Second), fmt.Sprint(i), "D", OriginLocal))
	}
	if n := lines(t, dir); n != 12 {
		t.Fatalf("pruned too early: %d", n)
	}
	s.Append(pid, entry(c.t.Add(13*time.Second), "13", "D", OriginLocal))
	if n := lines(t, dir); n != 10 {
		t.Fatalf("after prune: %d lines", n)
	}
	got, _ := s.Query(pid, Query{})
	if got[0].Path != "13" || got[9].Path != "3" {
		t.Fatalf("kept wrong entries: first %s last %s", got[0].Path, got[9].Path)
	}
}

func TestPruneByAge(t *testing.T) {
	s, c, dir := newStore(t, Limits{MaxAge: 10 * 24 * time.Hour, MaxEntries: 1000})
	s.Append(pid, entry(c.t, "old", "D", OriginLocal))
	c.t = c.t.Add(11 * 24 * time.Hour) // over MaxAge but within the 20 % slack
	s.Append(pid, entry(c.t, "mid", "D", OriginLocal))
	if n := lines(t, dir); n != 2 {
		t.Fatalf("pruned within slack: %d", n)
	}
	c.t = c.t.Add(2 * 24 * time.Hour) // oldest now 13 days > 12
	s.Append(pid, entry(c.t, "new", "D", OriginLocal))
	got, _ := s.Query(pid, Query{})
	if len(got) != 2 || got[1].Path != "mid" {
		t.Fatalf("%+v", got)
	}
}

func TestReopenKeepsCountsAndSkipsGarbage(t *testing.T) {
	s, c, dir := newStore(t, Limits{MaxAge: 365 * 24 * time.Hour, MaxEntries: 2})
	s.Append(pid, entry(c.t, "a", "D", OriginLocal))
	f, _ := os.OpenFile(filepath.Join(dir, pid+".jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("not json\n")
	f.Close()
	s2 := Open(dir, Limits{MaxAge: 365 * 24 * time.Hour, MaxEntries: 2}, c.now)
	s2.Append(pid, entry(c.t, "b", "D", OriginLocal), entry(c.t, "c", "D", OriginLocal))
	got, err := s2.Query(pid, Query{})
	if err != nil || len(got) != 2 || got[0].Path != "c" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestCountByDay(t *testing.T) {
	s, c, _ := newStore(t, DefaultLimits)
	day := func(d int) time.Time { return c.t.Add(time.Duration(-d) * 24 * time.Hour) }
	s.Append(pid, entry(day(8), "x", "D", OriginLocal), entry(day(2), "a", "D", OriginLocal),
		entry(day(2), "b", "E", OriginRemote), entry(day(0), "c", "E", OriginRemote),
		Entry{At: day(0), Action: ActionGap})
	got, err := s.CountByDay(pid, 7)
	if err != nil || len(got) != 7 {
		t.Fatalf("%+v %v", got, err)
	}
	if got[6].Day != c.t.Local().Format("2006-01-02") || got[6].Remote != 1 || got[6].Local != 0 {
		t.Fatalf("today = %+v", got[6])
	}
	if got[4].Local != 1 || got[4].Remote != 1 || got[0].Local != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestCountByDaySkipsResolved(t *testing.T) {
	s, c, _ := newStore(t, DefaultLimits)
	s.Append(pid, Entry{At: c.t, Action: ActionResolved, Path: "a", Device: "D", Origin: OriginLocal},
		entry(c.t, "a", "D", OriginLocal))
	got, err := s.CountByDay(pid, 1)
	if err != nil || got[0].Local != 1 || got[0].Remote != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestRemoveAndInvalidPoolID(t *testing.T) {
	s, c, dir := newStore(t, DefaultLimits)
	s.Append(pid, entry(c.t, "a", "D", OriginLocal))
	if err := s.Remove(pid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, pid+".jsonl")); !os.IsNotExist(err) {
		t.Fatal("file still there")
	}
	if err := s.Remove(pid); err != nil {
		t.Fatalf("second remove: %v", err)
	}
	for _, bad := range []string{"../x", "ABC", "", "abcdefghijklmnop/../q"} {
		if err := s.Append(bad, entry(c.t, "a", "D", OriginLocal)); err == nil {
			t.Errorf("pool id %q accepted", bad)
		}
	}
	if got, err := s.Query("qqqqqqqqqqqqqqqq", Query{}); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("missing file: %#v %v", got, err)
	}
}

func lines(t *testing.T, dir string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, pid+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range b {
		if c == '\n' {
			n++
		}
	}
	return n
}

func TestOverlongLineIsSkippedAndCompactedAway(t *testing.T) {
	lim := Limits{MaxAge: 365 * 24 * time.Hour, MaxEntries: 1}
	s, c, dir := newStore(t, lim)
	s.Append(pid, entry(c.t, "a", "D", OriginLocal))
	f, _ := os.OpenFile(filepath.Join(dir, pid+".jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"action":"modified","path":"` + strings.Repeat("x", maxLine+10) + "\"}\n")
	f.Close()
	s2 := Open(dir, lim, c.now)
	got, err := s2.Query(pid, Query{})
	if err != nil || len(got) != 1 || got[0].Path != "a" {
		t.Fatalf("query: %d entries, %v", len(got), err)
	}
	if err := s2.Append(pid, entry(c.t, "b", "D", OriginLocal)); err != nil {
		t.Fatal(err)
	}
	if n := lines(t, dir); n != 1 {
		t.Fatalf("overlong line not compacted away: %d lines", n)
	}
	got, _ = s2.Query(pid, Query{})
	if len(got) != 1 || got[0].Path != "b" {
		t.Fatalf("%+v", got)
	}
}

// P2-39b: a line torn by a crash must not swallow the next appended entry.
func TestAppendAfterTornLineKeepsBothEntries(t *testing.T) {
	s, c, dir := newStore(t, DefaultLimits)
	noErr := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	noErr(s.Append(pid, entry(c.t, "a", "D", OriginLocal)))
	f, err := os.OpenFile(filepath.Join(dir, pid+".jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	noErr(err)
	_, err = f.WriteString(`{"at":"2026-09-28T12:00:00Z","action":"modi`) // torn, no newline
	noErr(err)
	noErr(f.Close())
	s2 := Open(dir, DefaultLimits, c.now) // restart: fresh meta
	noErr(s2.Append(pid, entry(c.t.Add(time.Second), "b", "D", OriginLocal)))
	noErr(s2.Append(pid, entry(c.t.Add(2*time.Second), "c", "D", OriginLocal)))
	got, err := s2.Query(pid, Query{})
	noErr(err)
	if len(got) != 3 || got[0].Path != "c" || got[1].Path != "b" || got[2].Path != "a" {
		t.Fatalf("%+v", got)
	}
}

func TestValidPoolIDInHistory(t *testing.T) {
	s, c, _ := newStore(t, DefaultLimits)
	if err := s.Append("abcd2345", entry(c.t, "a", "D", OriginLocal)); err == nil {
		t.Fatal("short pool id accepted")
	}
}
