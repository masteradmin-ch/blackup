package ledger

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// line renders one raw log line of dev.
func line(dev string, seq, lamport uint64, typ Type, data any) string {
	b, err := json.Marshal(ev(dev, seq, lamport, typ, data))
	if err != nil {
		panic(err)
	}
	return string(b)
}

// writeLog replaces dev's log in dir with lines.
func writeLog(t *testing.T, dir, dev string, lines ...string) {
	t.Helper()
	ld := filepath.Join(dir, LogDirName)
	if err := os.MkdirAll(ld, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ld, dev+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadLogSkipsLinesAboveCeiling(t *testing.T) {
	buf := withCapturedWarnings(t)
	in := strings.Join([]string{
		line(devA, 1, 1, TypeOpened, nil),
		line(devA, 2, MaxLamport+1, TypeClosed, nil),
		line(devA, 3, math.MaxUint64, TypeClosed, nil),
		line(devA, MaxSeq+1, 4, TypeClosed, nil),
		line(devA, 5, MaxLamport, TypeClosed, nil), // exactly at the ceiling: valid
	}, "\n")
	evs, err := ReadLog(strings.NewReader(in), devA)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].Seq != 1 || evs[1].Seq != 5 {
		t.Fatalf("got %+v, want seq 1 and 5", evs)
	}
	if n := strings.Count(buf.String(), "above the ceiling"); n != 3 {
		t.Fatalf("want 3 ceiling warnings, got %d: %s", n, buf)
	}
}

func TestMergeIgnoresEventsAboveCeiling(t *testing.T) {
	s := Merge(map[string][]Event{
		devA: {created(devA), ev(devA, 2, math.MaxUint64, TypeClosed, nil)},
		devB: {ev(devB, MaxSeq+1, 3, TypeClosed, nil)},
	})
	if !s.Open || s.MaxLamport != 1 {
		t.Fatalf("state = open %v, max lamport %d; want the oversized events ignored", s.Open, s.MaxLamport)
	}
}

// memberAttack sets up the reviewer's H1 case: A created the pool and admitted
// M; M then wrote one line with the largest possible lamport, removing A.
func memberAttack(t *testing.T, lamport uint64) (dir string) {
	t.Helper()
	dir = t.TempDir()
	writeLog(t, dir, devA,
		line(devA, 1, 1, TypeCreated, CreatedData{Name: "p", Secret: []byte("s1"), CreatorName: "A"}),
		line(devA, 2, 2, TypeJoined, JoinedData{Device: devB, Name: "M"}))
	writeLog(t, dir, devB, line(devB, 1, lamport, TypeRemoved, RemovedData{Device: devA}))
	return dir
}

func TestMaxLamportLineDoesNotSilenceHonestMembers(t *testing.T) {
	dir := memberAttack(t, math.MaxUint64)
	a := Open(dir, devA)
	e, err := a.Append(TypeRemoved, RemovedData{Device: devB})
	if err != nil {
		t.Fatal(err)
	}
	if e.Lamport != 3 {
		t.Fatalf("lamport = %d, want 3 (the oversized line must not count)", e.Lamport)
	}
	if _, err := a.Append(TypeClosed, nil); err != nil {
		t.Fatal(err)
	}
	s, err := a.State()
	if err != nil {
		t.Fatal(err)
	}
	if !s.IsMember(devA) || s.IsMember(devB) || s.Open {
		t.Fatalf("members %v open %v; want A a member, M removed and the pool closed", s.Members, s.Open)
	}
}

func TestAppendRefusesLamportOverflow(t *testing.T) {
	dir := memberAttack(t, MaxLamport)
	before, _ := os.ReadFile(filepath.Join(dir, LogDirName, devA+".jsonl"))
	_, err := Open(dir, devA).Append(TypeClosed, nil)
	if !errors.Is(err, ErrLogLimit) || !strings.Contains(err.Error(), "lamport") {
		t.Fatalf("err = %v, want a lamport overflow error (ErrLogLimit)", err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, LogDirName, devA+".jsonl"))
	if string(after) != string(before) {
		t.Fatal("a refused append changed the log")
	}
}

func TestAppendRefusesSeqOverflow(t *testing.T) {
	dir := t.TempDir()
	writeLog(t, dir, devA, line(devA, MaxSeq, 1, TypeOpened, nil))
	if _, err := Open(dir, devA).Append(TypeClosed, nil); !errors.Is(err, ErrLogLimit) || !strings.Contains(err.Error(), "seq") {
		t.Fatalf("err = %v, want a seq overflow error (ErrLogLimit)", err)
	}
}

func TestReadLogRequiresRisingLamport(t *testing.T) {
	buf := withCapturedWarnings(t)
	in := strings.Join([]string{
		line(devA, 1, 5, TypeOpened, nil),
		line(devA, 2, 3, TypeClosed, nil), // backdated
		line(devA, 3, 5, TypeClosed, nil), // same lamport as seq 1
		line(devA, 4, 6, TypeClosed, nil),
	}, "\n")
	evs, err := ReadLog(strings.NewReader(in), devA)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].Seq != 1 || evs[1].Seq != 4 {
		t.Fatalf("got %+v, want seq 1 and 4", evs)
	}
	if n := strings.Count(buf.String(), "lamport not above"); n != 2 {
		t.Fatalf("want 2 warnings, got %d: %s", n, buf)
	}
}

// A line appended below the lamport of the same log's earlier line is
// dropped, so it cannot undo A's removal of M. This only covers
// inconsistent lines within one version of M's log: M can still rewrite its
// whole log with any lamports (spec §10); nothing short of signed events
// stops that.
func TestLineBackdatedBelowOwnEarlierLineIsIgnored(t *testing.T) {
	withCapturedWarnings(t)
	dir := t.TempDir()
	writeLog(t, dir, devA,
		line(devA, 1, 1, TypeCreated, CreatedData{Name: "p", Secret: []byte("s1"), CreatorName: "A"}),
		line(devA, 2, 2, TypeJoined, JoinedData{Device: devB, Name: "M"}),
		line(devA, 3, 5, TypeRemoved, RemovedData{Device: devB}),
		line(devA, 4, 6, TypeSecretRotated, SecretData{Secret: []byte("s2")}))
	writeLog(t, dir, devB,
		line(devB, 1, 3, TypeRenamed, RenamedData{Name: "M2"}),
		line(devB, 2, 2, TypeRemoved, RemovedData{Device: devA})) // backdated below seq 1
	s, err := Open(dir, devA).State()
	if err != nil {
		t.Fatal(err)
	}
	if !s.IsMember(devA) || s.IsMember(devB) || string(s.Secret) != "s2" {
		t.Fatalf("members %v secret %q; want A a member, M removed, secret s2", s.Members, s.Secret)
	}
}

func TestReadLogStopsAtSizeLimit(t *testing.T) {
	buf := withCapturedWarnings(t)
	orig := maxLogBytes
	t.Cleanup(func() { maxLogBytes = orig })
	l1, l2, l3 := line(devA, 1, 1, TypeOpened, nil), line(devA, 2, 2, TypeClosed, nil), line(devA, 3, 3, TypeOpened, nil)
	in := l1 + "\n" + l2 + "\n" + l3 + "\n"
	// the limit ends inside l3: l1 and l2 are complete, the rest is not read
	maxLogBytes = int64(len(l1) + 1 + len(l2) + 5)
	evs, err := ReadLog(strings.NewReader(in), devA)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[1].Seq != 2 {
		t.Fatalf("got %+v, want seq 1 and 2", evs)
	}
	if !strings.Contains(buf.String(), "log too large") {
		t.Fatalf("no size warning: %s", buf)
	}

	buf.Reset()
	maxLogBytes = int64(len(in))
	if evs, _ := ReadLog(strings.NewReader(in), devA); len(evs) != 3 || strings.Contains(buf.String(), "too large") {
		t.Fatalf("a log of exactly the limit: %d events, log %s", len(evs), buf)
	}
}

func TestReadLogDropsLineCutByTheSizeLimit(t *testing.T) {
	withCapturedWarnings(t)
	orig := maxLogBytes
	t.Cleanup(func() { maxLogBytes = orig })
	l1, l2 := line(devA, 1, 1, TypeOpened, nil), line(devA, 2, 2, TypeClosed, nil)
	maxLogBytes = int64(len(l1) + 1 + len(l2)) // cut right before l2's newline
	evs, _ := ReadLog(strings.NewReader(l1+"\n"+l2+"\n"), devA)
	if len(evs) != 1 {
		t.Fatalf("got %+v, want only seq 1 (a line cut by the limit is not trusted)", evs)
	}
}

func TestAppendRefusesSeqAtOrBelowOwnMark(t *testing.T) {
	dir := t.TempDir()
	l := Open(dir, devA)
	l.OwnSeqMark = 2
	if _, err := l.Append(TypeOpened, nil); !errors.Is(err, ErrOwnLogBehind) {
		t.Fatalf("err = %v, want ErrOwnLogBehind", err)
	}
	if _, err := os.Stat(filepath.Join(dir, LogDirName)); !os.IsNotExist(err) {
		t.Fatalf("refused append created the log dir: %v", err)
	}
	writeLog(t, dir, devA, line(devA, 1, 1, TypeOpened, nil), line(devA, 2, 2, TypeClosed, nil))
	e, err := l.Append(TypeOpened, nil)
	if err != nil || e.Seq != 3 {
		t.Fatalf("Append = %+v, %v; want seq 3", e, err)
	}
}

func TestMergeRecordsLastSeqPerDevice(t *testing.T) {
	s := Merge(map[string][]Event{
		devA: {created(devA), ev(devA, 4, 2, TypeOpened, nil)},
		devB: {ev(devB, 7, 3, TypeClosed, nil)},
	})
	if s.LastSeq[devA] != 4 || s.LastSeq[devB] != 7 {
		t.Fatalf("LastSeq = %v", s.LastSeq)
	}
}

func TestAppendRefusesWhenOwnLogNearSizeLimit(t *testing.T) {
	orig := maxLogBytes
	t.Cleanup(func() { maxLogBytes = orig })
	dir := t.TempDir()
	first := line(devA, 1, 1, TypeOpened, nil)
	writeLog(t, dir, devA, first)
	maxLogBytes = MaxLineBytes + int64(len(first)) + 1 // exactly the own file size left for lines
	_, err := Open(dir, devA).Append(TypeClosed, nil)
	if !errors.Is(err, ErrLogLimit) || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("err = %v, want a size limit error (ErrLogLimit)", err)
	}
	maxLogBytes++
	if _, err := Open(dir, devA).Append(TypeClosed, nil); err != nil {
		t.Fatalf("below the limit: %v", err)
	}
}

func TestCheckOwnSeq(t *testing.T) {
	if err := CheckOwnSeq(3, 3); err != nil {
		t.Fatalf("log at the mark: %v", err)
	}
	if err := CheckOwnSeq(0, 0); err != nil {
		t.Fatalf("no mark: %v", err)
	}
	if err := CheckOwnSeq(2, 3); !errors.Is(err, ErrOwnLogBehind) || !strings.Contains(err.Error(), "seq 2") {
		t.Fatalf("behind: %v", err)
	}
}

// Review 3, finding 2: a line no reader would accept is refused before
// anything is written, instead of being skipped by every reader later.
func TestAppendRefusesOverlongLine(t *testing.T) {
	dir := t.TempDir()
	a := Open(dir, devA)
	if _, err := a.Append(TypeOpened, nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, LogDirName, devA+".jsonl")
	before, _ := os.ReadFile(path)
	huge := IgnoresData{Patterns: []string{strings.Repeat("x", MaxLineBytes)}}
	_, err := a.Append(TypeIgnoresSet, huge)
	if !errors.Is(err, ErrLineTooLong) || errors.Is(err, ErrLogLimit) {
		t.Fatalf("err = %v, want ErrLineTooLong", err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(before) {
		t.Fatal("a refused append changed the log")
	}
	// a line just at the limit (newline included) is still written and read
	now := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	a.Now = func() time.Time { return now }
	empty, _ := json.Marshal(IgnoresData{Patterns: []string{""}})
	base, _ := json.Marshal(Event{V: FormatVersion, Seq: 2, Lamport: 2, Device: devA, At: now, Type: TypeIgnoresSet, Data: empty})
	pad := MaxLineBytes - 1 - len(base) // the newline completes the line
	if _, err := a.Append(TypeIgnoresSet, IgnoresData{Patterns: []string{strings.Repeat("y", pad)}}); err != nil {
		t.Fatalf("line at the limit refused: %v", err)
	}
	s, err := a.State()
	if err != nil {
		t.Fatal(err)
	}
	if s.LastSeq[devA] != 2 {
		t.Fatalf("LastSeq = %d, want 2 (the line at the limit must be readable)", s.LastSeq[devA])
	}
}

func TestCheckLimits(t *testing.T) {
	orig := maxLogBytes
	t.Cleanup(func() { maxLogBytes = orig })
	dir := t.TempDir()
	first := line(devA, 1, 1, TypeOpened, nil)
	writeLog(t, dir, devA, first)
	a := Open(dir, devA)
	for _, tc := range []struct {
		name string
		st   PoolState
		want string
	}{
		{"fine", PoolState{LastSeq: map[string]uint64{devA: 1}, MaxLamport: MaxLamport - 1}, ""},
		{"seq", PoolState{LastSeq: map[string]uint64{devA: MaxSeq}, MaxLamport: 1}, "seq"},
		{"lamport", PoolState{LastSeq: map[string]uint64{devA: 1}, MaxLamport: MaxLamport}, "lamport"},
	} {
		err := a.CheckLimits(tc.st)
		if tc.want == "" && err != nil || tc.want != "" && (!errors.Is(err, ErrLogLimit) || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}
	maxLogBytes = MaxLineBytes + int64(len(first)) + 1
	if err := a.CheckLimits(PoolState{}); !errors.Is(err, ErrLogLimit) || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("size: err = %v", err)
	}
}
