package conflict

import (
	"fmt"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func render(ls []model.DiffLine) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.Op + l.Text
		if l.Op == "@" {
			out[i] = l.Text
		}
	}
	return out
}

func numbered(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line%d\n", i)
	}
	return b.String()
}

func TestDiffIdentical(t *testing.T) {
	if got := Diff([]byte("a\nb\n"), []byte("a\nb\n"), 3); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if got := Diff(nil, nil, 3); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestDiffContextAndHunks(t *testing.T) {
	a := numbered(30)
	b := strings.Replace(a, "line5\n", "FIVE\n", 1)
	b = strings.Replace(b, "line15\n", "FIFTEEN\n", 1)
	got := render(Diff([]byte(a), []byte(b), 3))
	want := []string{
		"@@ -2,7 +2,7 @@", " line2", " line3", " line4", "-line5", "+FIVE", " line6", " line7", " line8",
		"@@ -12,7 +12,7 @@", " line12", " line13", " line14", "-line15", "+FIFTEEN", " line16", " line17", " line18",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

func TestDiffMergesCloseChanges(t *testing.T) {
	a := numbered(12)
	b := strings.Replace(a, "line3\n", "X\n", 1)
	b = strings.Replace(b, "line9\n", "Y\n", 1) // 5 equal lines between: one hunk
	got := render(Diff([]byte(a), []byte(b), 3))
	hunks := 0
	for _, l := range got {
		if strings.HasPrefix(l, "@") {
			hunks++
		}
	}
	if hunks != 1 || got[0] != "@@ -1,12 +1,12 @@" {
		t.Fatalf("got %q", got)
	}
}

func TestDiffHeaderRules(t *testing.T) {
	tests := []struct{ name, a, b, header string }{
		{"single line", "a\n", "b\n", "@@ -1 +1 @@"},
		{"add to empty", "", "a\nb\n", "@@ -0,0 +1,2 @@"},
		{"delete all", "a\nb\n", "", "@@ -1,2 +0,0 @@"},
		{"insert in middle", "a\nb\n", "a\nx\nb\n", "@@ -1,2 +1,3 @@"},
	}
	for _, tc := range tests {
		got := Diff([]byte(tc.a), []byte(tc.b), 3)
		if len(got) == 0 || got[0].Op != "@" || got[0].Text != tc.header {
			t.Errorf("%s: got %v want header %s", tc.name, got, tc.header)
		}
	}
}

func TestDiffMissingTrailingNewline(t *testing.T) {
	got := render(Diff([]byte("a\nb"), []byte("a\nb\n"), 3))
	want := "@@ -1,2 +1,2 @@| a|-b|\\ No newline at end of file|+b"
	if strings.Join(got, "|") != want {
		t.Fatalf("got %q", got)
	}
	// the same text without the newline on both sides is identical
	if got := Diff([]byte("a\nb"), []byte("a\nb"), 3); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestDiffNoNewlineMarker(t *testing.T) {
	got := render(Diff([]byte("a\nx"), []byte("a\nx\n"), 3))
	want := "@@ -1,2 +1,2 @@| a|-x|\\ No newline at end of file|+x"
	if strings.Join(got, "|") != want {
		t.Fatalf("got %q", got)
	}
	// marker on the new side, and as a context line after a change above it
	got = render(Diff([]byte("a\nx\n"), []byte("b\nx"), 3))
	want = "@@ -1,2 +1,2 @@|-a|-x|+b|+x|\\ No newline at end of file"
	if strings.Join(got, "|") != want {
		t.Fatalf("got %q", got)
	}
	got = render(Diff([]byte("a\nx"), []byte("b\nx"), 3))
	want = "@@ -1,2 +1,2 @@|-a|+b| x|\\ No newline at end of file"
	if strings.Join(got, "|") != want {
		t.Fatalf("got %q", got)
	}
}

func TestDiffZeroContext(t *testing.T) {
	got := render(Diff([]byte("a\nb\nc\n"), []byte("a\nB\nc\n"), 0))
	if strings.Join(got, "|") != "@@ -2 +2 @@|-b|+B" {
		t.Fatalf("got %q", got)
	}
}

func TestDiffAppliesBack(t *testing.T) {
	// reconstruct both sides from the diff for varied inputs
	cases := [][2]string{
		{"a\nb\nc\nd\n", "b\nc\nd\ne\n"},
		{"x\ny\nz\n", "z\ny\nx\n"},
		{"", "a\n"},
		{"a\n\n\nb\n", "a\nb\n"},
		{"1\n2\n3\n4\n5\n6\n7\n8\n9\n", "1\n2\nA\n4\n5\n6\nB\nC\n9\n"},
		{"a\nx", "a\nx\n"},
		{"a\nx", "b\nx"},
	}
	for _, c := range cases {
		var rebuilt, old string
		var last string // side(s) the previous line belongs to: "o", "n" or "on"
		for _, l := range Diff([]byte(c[0]), []byte(c[1]), 100) {
			switch l.Op {
			case " ":
				rebuilt += l.Text + "\n"
				old += l.Text + "\n"
				last = "on"
			case "+":
				rebuilt += l.Text + "\n"
				last = "n"
			case "-":
				old += l.Text + "\n"
				last = "o"
			case "\\": // the previous line has no final newline
				if strings.Contains(last, "o") {
					old = strings.TrimSuffix(old, "\n")
				}
				if strings.Contains(last, "n") {
					rebuilt = strings.TrimSuffix(rebuilt, "\n")
				}
			}
		}
		if old != c[0] || rebuilt != c[1] {
			t.Errorf("%q -> %q: old %q rebuilt %q", c[0], c[1], old, rebuilt)
		}
	}
}

func TestDiffHugeDifferenceFallsBack(t *testing.T) {
	var a, b strings.Builder
	for i := 0; i < 5000; i++ {
		fmt.Fprintf(&a, "a%d\n", i)
		fmt.Fprintf(&b, "b%d\n", i)
	}
	got := Diff([]byte(a.String()), []byte(b.String()), 3)
	if len(got) != 10001 || got[0].Text != "@@ -1,5000 +1,5000 @@" {
		t.Fatalf("len %d first %v", len(got), got[0])
	}
}
