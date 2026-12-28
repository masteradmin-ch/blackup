package syncname

import (
	"testing"
	"time"
)

func TestConflict(t *testing.T) {
	tests := []struct {
		name    string
		rel     string
		current string
		shortID string
		wantOK  bool
	}{
		{"with extension", "a/notes.sync-conflict-20261023-222006-LAPTOPA.md", "a/notes.md", "LAPTOPA", true},
		{"no extension", "Makefile.sync-conflict-20261023-222006-LAPTOPA", "Makefile", "LAPTOPA", true},
		{"copy of a copy", "a.sync-conflict-20261001-010101-AAAAAAA.sync-conflict-20261002-020202-BBBBBBB.txt",
			"a.sync-conflict-20261001-010101-AAAAAAA.txt", "BBBBBBB", true},
		{"plain file", "plain.txt", "", "", false},
		{"malformed marker", "a.sync-conflict-bad.txt", "", "", false},
		{"marker only in directory", "d.sync-conflict-20261023-222006-LAPTOPA/file.txt", "", "", false},
		{"temp file of a copy in transit", "d/.syncthing.x.sync-conflict-20261023-222006-LAPTOPA.txt.tmp", "", "", false},
		{"tilde temp file", "~syncthing~x.sync-conflict-20261023-222006-LAPTOPA.txt.tmp", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			current, shortID, ok := Conflict(tt.rel)
			if ok != tt.wantOK || current != tt.current || shortID != tt.shortID {
				t.Fatalf("Conflict(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tt.rel, current, shortID, ok, tt.current, tt.shortID, tt.wantOK)
			}
		})
	}
}

func TestConflictEmptyBase(t *testing.T) {
	for _, rel := range []string{
		"dir/.sync-conflict-20261101-120000-ABCDEFG",
		".sync-conflict-20261101-120000-ABCDEFG",
	} {
		if current, id, ok := Conflict(rel); ok {
			t.Errorf("Conflict(%q) = (%q, %q, true), want not a conflict copy", rel, current, id)
		}
	}
}

func TestIsTemp(t *testing.T) {
	for name, want := range map[string]bool{
		".syncthing.a.txt.tmp": true, "~syncthing~a.txt.tmp": true, ".syncthing.a.txt": false,
		"a.tmp": false, "x.syncthing.a.tmp": false, "a.sync-conflict-20261023-222006-LAPTOPA.tmp": false,
	} {
		if got := IsTemp(name); got != want {
			t.Errorf("IsTemp(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestConflictTime(t *testing.T) {
	at := time.Date(2026, 12, 28, 10, 59, 30, 0, time.Local)
	for rel, want := range map[string]time.Time{
		"d/x.sync-conflict-20261228-105930-ABCDEFG.txt": at,
		// a copy of a copy: the last suffix counts, as in Conflict
		"x.sync-conflict-20200101-000000-ABCDEFG.sync-conflict-20261228-105930-ABCDEFG.txt": at,
		"x.sync-conflict-20261399-105930-ABCDEFG.txt":                                       {},
		"x.txt": {},
	} {
		if got, ok := ConflictTime(rel); !got.Equal(want) || ok == want.IsZero() {
			t.Errorf("%s: %v %v, want %v", rel, got, ok, want)
		}
	}
}
