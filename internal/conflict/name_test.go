package conflict

import "testing"

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		rel     string
		current string
		shortID string
		wantOK  bool
	}{
		{"with extension", "a/notes.sync-conflict-20261023-222006-OAOFF5G.md", "a/notes.md", "OAOFF5G", true},
		{"no extension", "Makefile.sync-conflict-20261023-222006-OAOFF5G", "Makefile", "OAOFF5G", true},
		{"reflog case", "x/main.sync-conflict-20261023-222006-OAOFF5G", "x/main", "OAOFF5G", true},
		{"copy of a copy", "a.sync-conflict-20261001-010101-AAAAAAA.sync-conflict-20261002-020202-BBBBBBB.txt",
			"a.sync-conflict-20261001-010101-AAAAAAA.txt", "BBBBBBB", true},
		{"double extension", "archive.tar.sync-conflict-20261023-222006-OAOFF5G.gz", "archive.tar.gz", "OAOFF5G", true},
		{"plain file", "plain.txt", "", "", false},
		{"malformed marker", "a.sync-conflict-bad.txt", "", "", false},
		{"marker only in directory", "d.sync-conflict-20261023-222006-OAOFF5G/file.txt", "", "", false},
		{"temp file in transit", ".syncthing.x.sync-conflict-20261023-222006-OAOFF5G.txt.tmp", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			current, shortID, ok := Parse(tt.rel)
			if ok != tt.wantOK || current != tt.current || shortID != tt.shortID {
				t.Fatalf("Parse(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tt.rel, current, shortID, ok, tt.current, tt.shortID, tt.wantOK)
			}
		})
	}
}

func TestOriginName(t *testing.T) {
	members := map[string]string{
		"OAOFF5G-AAAAAAA-BBBBBBB-CCCCCCC-DDDDDDD-EEEEEEE-FFFFFFF-GGGGGGG": "laptop",
		"ZZZZZZZ-AAAAAAA-BBBBBBB-CCCCCCC-DDDDDDD-EEEEEEE-FFFFFFF-GGGGGGG": "hub",
	}
	if got := OriginName("OAOFF5G", members); got != "laptop" {
		t.Fatalf("got %q, want laptop", got)
	}
	if got := OriginName("QQQQQQQ", members); got != "QQQQQQQ" {
		t.Fatalf("got %q, want the short ID", got)
	}
	if got := OriginName("OAOFF5G", nil); got != "OAOFF5G" {
		t.Fatalf("got %q, want the short ID", got)
	}
}

func TestInternal(t *testing.T) {
	const m = ".sync-conflict-20261101-120000-ABCDEFG"
	for _, tt := range []struct {
		copy, current string
		want          bool
	}{
		{".stignore" + m, ".stignore", true},
		{".syncthing.a.tmp" + m, ".syncthing.a.tmp", true},
		{"d/~syncthing~a.tmp" + m, "d/~syncthing~a.tmp", true},
		{".stversions/a" + m + ".txt", ".stversions/a.txt", true},
		{"sub/.stignore" + m, "sub/.stignore", false},
		{"a" + m + ".txt", "a.txt", false},
	} {
		if got := Internal(tt.copy, tt.current); got != tt.want {
			t.Errorf("Internal(%q, %q) = %v, want %v", tt.copy, tt.current, got, tt.want)
		}
	}
}

func TestExcluded(t *testing.T) {
	const m = ".sync-conflict-20261101-120000-ABCDEFG"
	for rel, want := range map[string]bool{
		".stignore" + m:                   true,
		".syncthing.a.tmp" + m:            true,
		"d/.syncthing.x" + m + ".txt.tmp": true,
		".stfolder/x" + m:                 true,
		"a" + m + ".txt":                  false,
		"sub/.stignore" + m:               false,
		"odd.sync-conflict-name.txt":      false, // listed by name, as before
	} {
		if got := Excluded(rel); got != want {
			t.Errorf("Excluded(%q) = %v, want %v", rel, got, want)
		}
	}
}

func TestMemberName(t *testing.T) {
	members := map[string]string{"OAOFF5G-AAAAAAA": "laptop"}
	if got, ok := MemberName("OAOFF5G", members); got != "laptop" || !ok {
		t.Errorf("member: %q %v", got, ok)
	}
	for _, id := range []string{"QQQQQQQ", ""} {
		if got, ok := MemberName(id, members); got != "" || ok {
			t.Errorf("%q: %q %v, want no name", id, got, ok)
		}
	}
}
