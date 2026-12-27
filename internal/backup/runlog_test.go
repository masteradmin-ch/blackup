package backup

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRunLogNewestFirstFiltersAndTrims(t *testing.T) {
	l := NewRunLog(t.TempDir(), 5)
	t0 := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	for i := range 7 {
		res := ResultOK
		if i%3 == 0 {
			res = ResultFailed
		}
		if err := l.Append("abcd2345abcd2345", RunEntry{Start: t0.Add(time.Duration(i) * time.Hour), Result: res}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := l.Read("abcd2345abcd2345", RunQuery{})
	if err != nil || len(all) != 5 || !all[0].Start.Equal(t0.Add(6*time.Hour)) {
		t.Fatalf("%d %v %+v", len(all), err, all)
	}
	failed, _ := l.Read("abcd2345abcd2345", RunQuery{FailedOnly: true})
	if len(failed) != 2 { // i = 6 and 3 are left after trimming to 5
		t.Fatalf("%+v", failed)
	}
	since, _ := l.Read("abcd2345abcd2345", RunQuery{Since: t0.Add(5 * time.Hour), Limit: 1})
	if len(since) != 1 || !since[0].Start.Equal(t0.Add(6*time.Hour)) {
		t.Fatalf("%+v", since)
	}
	none, err := l.Read("zzzz2345zzzz2345", RunQuery{})
	if err != nil || len(none) != 0 {
		t.Fatalf("%v %v", none, err)
	}
}

type captureHandler struct {
	mu   sync.Mutex
	msgs []string
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.msgs = append(h.msgs, r.Message)
	return nil
}
func (h *captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *captureHandler) WithGroup(string) slog.Handler      { return h }
func (h *captureHandler) count(msg string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, m := range h.msgs {
		if m == msg {
			n++
		}
	}
	return n
}

func TestRunLogNonPositiveMaxDoesNotWipe(t *testing.T) {
	for _, max := range []int{0, -3} {
		l := NewRunLog(t.TempDir(), max)
		for i := range 3 {
			if err := l.Append("abcd2345abcd2345", RunEntry{Start: time.Unix(int64(i), 0), Result: ResultOK}); err != nil {
				t.Fatal(err)
			}
		}
		if got, _ := l.Read("abcd2345abcd2345", RunQuery{}); len(got) != 3 {
			t.Fatalf("max %d: %d entries", max, len(got))
		}
	}
	if DefaultMaxRuns != 2000 {
		t.Fatal(DefaultMaxRuns)
	}
}

func TestRunLogCapsMessageAndSurvivesLongLine(t *testing.T) {
	dir := t.TempDir()
	l := NewRunLog(dir, 10)
	if err := l.Append("abcd2345abcd2345", RunEntry{Result: ResultFailed, Message: strings.Repeat("ä", 5000)}); err != nil {
		t.Fatal(err)
	}
	got, _ := l.Read("abcd2345abcd2345", RunQuery{})
	if len(got) != 1 || len(got[0].Message) > maxMessage+len("…") || !utf8.ValidString(got[0].Message) {
		t.Fatalf("message not capped: %d", len(got[0].Message))
	}
	// a line far above any scanner limit, e.g. from an older version
	huge := `{"start":"2026-10-09T00:00:00Z","result":"ok","message":"` + strings.Repeat("x", 3<<20) + `"}` + "\n"
	f, err := os.OpenFile(filepath.Join(dir, "abcd2345abcd2345.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(huge); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := l.Append("abcd2345abcd2345", RunEntry{Result: ResultOK}); err != nil {
		t.Fatalf("append after a huge line: %v", err)
	}
	if got, err := l.Read("abcd2345abcd2345", RunQuery{}); err != nil || len(got) != 3 {
		t.Fatalf("%d %v", len(got), err)
	}
}

func TestRunLogReportsDamagedLines(t *testing.T) {
	dir := t.TempDir()
	h := &captureHandler{}
	l := NewRunLog(dir, 10)
	l.Logger = slog.New(h)
	writeFile(t, filepath.Join(dir, "abcd2345abcd2345.jsonl"), []byte("{broken\n"+`{"result":"ok"}`+"\nnot json\n"), 0o600)
	got, err := l.Read("abcd2345abcd2345", RunQuery{})
	if err != nil || len(got) != 1 || h.count("skipped damaged run log lines") != 1 {
		t.Fatalf("%v %v %v", got, err, h.msgs)
	}
}

func TestRunLogTrimFailureDoesNotFailAppend(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("directory permissions do not apply to root")
	}
	dir := t.TempDir()
	h := &captureHandler{}
	l := NewRunLog(dir, 1) // trims once there are 2 entries
	l.Logger = slog.New(h)
	if err := l.Append("abcd2345abcd2345", RunEntry{Result: ResultOK}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil { // the file stays appendable, a temp file cannot be created
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if err := l.Append("abcd2345abcd2345", RunEntry{Result: ResultOK}); err != nil {
		t.Fatalf("saved entry reported as failed: %v", err)
	}
	if h.count("cannot trim the run log") != 1 {
		t.Fatalf("no warning: %v", h.msgs)
	}
	if got, _ := l.Read("abcd2345abcd2345", RunQuery{}); len(got) != 2 {
		t.Fatalf("%d entries", len(got))
	}
}

func TestRunLogFileIsPrivate(t *testing.T) {
	dir := t.TempDir()
	l := NewRunLog(dir, 5)
	if err := l.Append("abcd2345abcd2345", RunEntry{Result: ResultOK}); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, filepath.Join(dir, "abcd2345abcd2345.jsonl")); m != 0o600 {
		t.Fatalf("mode %o", m)
	}
	for range 6 { // 7 entries > max*6/5: trimming rewrites the file; it must stay private
		if err := l.Append("abcd2345abcd2345", RunEntry{Result: ResultOK}); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := l.Read("abcd2345abcd2345", RunQuery{}); len(got) != 5 {
		t.Fatalf("trim did not run: %d entries", len(got))
	}
	if m := mode(t, filepath.Join(dir, "abcd2345abcd2345.jsonl")); m != 0o600 {
		t.Fatalf("mode after trim %o", m)
	}
}

func TestRunLogConcurrentAppendAndRead(t *testing.T) {
	l := NewRunLog(t.TempDir(), 20)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 10 {
				if err := l.Append("abcd2345abcd2345", RunEntry{Start: time.Unix(int64(i*100+j), 0), Result: ResultOK}); err != nil {
					t.Error(err)
				}
				if _, err := l.Read("abcd2345abcd2345", RunQuery{}); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if got, _ := l.Read("abcd2345abcd2345", RunQuery{}); len(got) < 20 || len(got) > 24 {
		t.Fatalf("%d entries", len(got))
	}
}
