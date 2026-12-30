package syncname

import (
	"strings"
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

func TestCleanRel(t *testing.T) {
	for in, want := range map[string]string{
		"": "", ".": "", "a/b": "a/b", "./a//b/": "a/b", "a/.stversions": "a/.stversions", "..a/b..": "..a/b..",
	} {
		if got, err := CleanRel(in); err != nil || got != want {
			t.Errorf("CleanRel(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"/abs", "..", "../x", "a/../../x", "a/../b", ".stversions/x", ".stfolder", "./.stfolder/x"} {
		if _, err := CleanRel(bad); err == nil {
			t.Errorf("CleanRel(%q) accepted", bad)
		}
	}
}

func TestValidRel(t *testing.T) {
	for p, want := range map[string]bool{
		"a": true, "a/b": true, "": false, ".": false, "a/": false, "a//b": false, "/a": false, "a/../b": false, ".stversions/a": false, "a\x00": false,
		strings.Repeat("n", MaxPath): true, strings.Repeat("n", MaxPath+1): false,
		strings.Repeat("d/", MaxLevels-1) + "f": true, strings.Repeat("d/", MaxLevels) + "f": false,
	} {
		if ValidRel(p) != want {
			t.Errorf("%.40q: %v", p, !want)
		}
	}
}

func TestNewFolders(t *testing.T) {
	list, prev, n := []string{"a", "a-b/x", "a/x", "a/x/y/z", "a/xy/z", "a0/b/c", "b/b/c"}, "", 0
	for _, p := range list {
		n += NewFolders(prev, p)
		prev = p
	}
	if n != 9 { // a-b, a, a/x, a/x/y, a/xy, a0, a0/b, b, b/b
		t.Fatal(n)
	}
}
