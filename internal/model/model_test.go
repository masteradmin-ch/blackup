package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestErrorKind(t *testing.T) {
	err := fmt.Errorf("wrapped: %w", Errorf(KindConflict, "pool %q exists", "p"))
	if KindOf(err) != KindConflict || KindOf(errors.New("x")) != KindInternal {
		t.Fatal("KindOf wrong")
	}
	var e *Error
	if !errors.As(err, &e) || e.Message != `pool "p" exists` {
		t.Fatalf("e = %+v", e)
	}
	b, _ := json.Marshal(e)
	if string(b) != `{"kind":"conflict","error":"pool \"p\" exists"}` {
		t.Fatalf("json = %s", b)
	}
}

func TestWithKindKeepsTheCause(t *testing.T) {
	cause := errors.New("limit")
	err := fmt.Errorf("ctx: %w", WithKind(KindConflict, fmt.Errorf("%w; do this", cause)))
	if KindOf(err) != KindConflict || !errors.Is(err, cause) || err.Error() != "ctx: limit; do this" {
		t.Fatalf("err = %v (kind %s)", err, KindOf(err))
	}
	b, _ := json.Marshal(errors.Unwrap(err))
	if string(b) != `{"kind":"conflict","error":"limit; do this"}` {
		t.Fatalf("json = %s", b)
	}
}

func TestWithCodeKeepsTheCause(t *testing.T) {
	cause := errors.New("hub not reachable")
	err := WithCode(KindConflict, CodeHubUnreachable, fmt.Errorf("%w: timed out", cause))
	if KindOf(err) != KindConflict || CodeOf(err) != CodeHubUnreachable || !errors.Is(err, cause) || err.Error() != "hub not reachable: timed out" {
		t.Fatalf("err = %v (kind %s, code %q)", err, KindOf(err), CodeOf(err))
	}
	b, _ := json.Marshal(err)
	if string(b) != `{"kind":"conflict","error":"hub not reachable: timed out","code":"hub_unreachable"}` {
		t.Fatalf("json = %s", b)
	}
}

func TestNotes(t *testing.T) {
	AddNote(context.Background(), "dropped") // no collector: no panic
	ctx, n := WithNotes(context.Background())
	AddNote(ctx, "a")
	type other struct{}
	AddNote(context.WithValue(ctx, other{}, 1), "b")
	if got := n.List(); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatal(got)
	}
}

// Very long names must not make the answer of a restore too large for a window.
func TestSkipIsBoundInBytes(t *testing.T) {
	long := func(i int) SkippedEntry {
		return SkippedEntry{Path: fmt.Sprintf("%d%s", i, strings.Repeat("<", 4000)), Text: strings.Repeat("ä", 100)}
	}
	var s RestoreSummary
	for i := range 3 * MaxSkipped {
		s.Skip(1, long(i))
	}
	s.Skip(1, SkippedEntry{Path: "short"}) // what comes after the first that is only counted is counted, too
	size := 0
	for i, e := range s.SkippedEntries {
		if s.Skipped[i] != e.Line() || e != long(i) {
			t.Fatalf("line %d is not that of its entry", i)
		}
		size += len(s.Skipped[i]) + len(e.Path) + len(e.Text)
	}
	if len(s.Skipped) != len(s.SkippedEntries) || len(s.Skipped) < 50 || size > MaxSkippedBytes || s.SkippedCount() != 3*MaxSkipped+1 {
		t.Fatalf("%d lines, %d entries, %d bytes, %d in all", len(s.Skipped), len(s.SkippedEntries), size, s.SkippedCount())
	}
	if b, _ := json.Marshal(s); len(b) > 8<<20 {
		t.Fatalf("%d bytes", len(b))
	}
	// the job adds up the parts of a restore
	total := RestoreSummary{}
	total.Skip(1, SkippedEntry{Path: "first"})
	total.Skip(s.SkippedCount(), s.SkippedEntries...)
	if len(total.Skipped) != len(total.SkippedEntries) || total.SkippedCount() != 3*MaxSkipped+2 {
		t.Fatalf("%d lines, %d entries, %d in all", len(total.Skipped), len(total.SkippedEntries), total.SkippedCount())
	}
}
