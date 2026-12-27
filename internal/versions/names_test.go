package versions

import (
	"testing"
	"time"
)

func TestVersionNamesRoundTrip(t *testing.T) {
	at := time.Date(2026, 10, 9, 12, 0, 5, 0, time.Local)
	for orig, want := range map[string]string{
		"a.txt":          "a~20261009-120005.txt",
		"sub/a.txt":      "sub/a~20261009-120005.txt",
		"noext":          "noext~20261009-120005",
		".bashrc":        "~20261009-120005.bashrc",
		"weird~1.tar.gz": "weird~1.tar~20261009-120005.gz",
		"ä ö 'x'.md":     "ä ö 'x'~20261009-120005.md",
	} {
		got := VersionName(orig, at)
		if got != want {
			t.Errorf("VersionName(%q) = %q, want %q", orig, got, want)
		}
		back, when, ok := ParseVersionName(got)
		if !ok || back != orig || !when.Equal(at) {
			t.Errorf("ParseVersionName(%q) = %q %v %v", got, back, when, ok)
		}
	}
	if _, _, ok := ParseVersionName("plain.txt"); ok {
		t.Fatal("no tag")
	}
}

func TestCleanRel(t *testing.T) {
	for in, want := range map[string]string{"": "", ".": "", "a/b": "a/b", "./a//b/": "a/b"} {
		if got, err := CleanRel(in); err != nil || got != want {
			t.Errorf("CleanRel(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"/abs", "../x", "a/../../x", ".stversions/x", ".stfolder"} {
		if _, err := CleanRel(bad); err == nil {
			t.Errorf("CleanRel(%q) accepted", bad)
		}
	}
}

func TestParseVersionNameEdgeCases(t *testing.T) {
	at := time.Date(2026, 10, 2, 10, 0, 0, 0, time.Local)
	// An original name that already carries a tag: only the last one counts.
	back, when, ok := ParseVersionName("a~20261001-100000~20261002-100000.txt")
	if !ok || back != "a~20261001-100000.txt" || !when.Equal(at) {
		t.Fatalf("several tags: %q %v %v", back, when, ok)
	}
	// Names with ~, spaces, quotes and decomposed (NFD) umlauts round-trip.
	for _, orig := range []string{"a~b.txt", "x ~ y 'z' \"q\".md", "äö.txt", "~~", "a.tar.gz"} {
		name := VersionName(orig, at)
		back, when, ok := ParseVersionName(name)
		if !ok || back != orig || !when.Equal(at) {
			t.Errorf("round trip %q via %q: %q %v %v", orig, name, back, when, ok)
		}
	}
	// The tag must end at the extension or the end of the name.
	for _, bad := range []string{"a~20261001-1000001.txt", "a~20261001-10000.txt", "a~20261001-100000x.txt", "~2026100-100000"} {
		if _, _, ok := ParseVersionName(bad); ok {
			t.Errorf("%q parsed as a version name", bad)
		}
	}
	if back, _, ok := ParseVersionName("noext~20261001-100000"); !ok || back != "noext" {
		t.Errorf("tag at end of name: %q %v", back, ok)
	}
}
