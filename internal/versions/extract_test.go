package versions

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/fsmove"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

type entry struct {
	name, body, link string
	typ              byte
}

func mkTar(t *testing.T, es []entry, truncate bool) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	mt := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	for _, e := range es {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: 0o644, ModTime: mt, Linkname: e.link}
		if e.typ == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if e.typ == tar.TypeDir {
			h.Mode = 0o755
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(e.body))
	}
	tw.Close()
	if truncate {
		buf.Truncate(buf.Len() - 2000) // cuts into the file content
	}
	return &buf
}

func TestExtractToNewFolder(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "restore")
	os.MkdirAll(dest, 0o700)
	sum, err := Extract(mkTar(t, []entry{
		{name: "sub/", typ: tar.TypeDir}, {name: "sub/a.txt", body: "A", typ: tar.TypeReg},
		{name: "./b.txt", body: "BB", typ: tar.TypeReg}, {name: "sub/l", link: "a.txt", typ: tar.TypeSymlink},
	}, false), dest, ExtractOptions{Now: time.Now()})
	if err != nil || sum.Files != 2 || sum.Dirs != 1 || sum.Links != 1 || sum.Bytes != 3 || len(sum.Skipped) != 0 {
		t.Fatalf("%+v %v", sum, err)
	}
	b, _ := os.ReadFile(filepath.Join(dest, "sub/a.txt"))
	fi, _ := os.Stat(filepath.Join(dest, "sub/a.txt"))
	if string(b) != "A" || !fi.ModTime().Equal(time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)) {
		t.Fatal("content or mtime")
	}
}

func TestExtractRejectsEscapes(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "dest")
	os.MkdirAll(dest, 0o700)
	os.Symlink(root, filepath.Join(dest, "out")) // a symlink already pointing outside
	sum, err := Extract(mkTar(t, []entry{
		{name: "../evil", body: "x", typ: tar.TypeReg},
		{name: "/etc/evil", body: "x", typ: tar.TypeReg},
		{name: "a/../../evil", body: "x", typ: tar.TypeReg},
		{name: "abs", link: "/etc/passwd", typ: tar.TypeSymlink},
		{name: "up", link: "../../etc", typ: tar.TypeSymlink},
		{name: "hard", link: "x", typ: tar.TypeLink},
		{name: "dev", typ: tar.TypeChar},
		{name: "out/evil", body: "x", typ: tar.TypeReg},
		{name: ".stversions/x", body: "x", typ: tar.TypeReg},
		{name: strings.Repeat("n/", 2100) + "f", body: "x", typ: tar.TypeReg},
	}, false), dest, ExtractOptions{Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Files != 0 || sum.Links != 0 || len(sum.Skipped) != 10 {
		t.Fatalf("%+v", sum)
	}
	if _, err := os.Stat(filepath.Join(root, "evil")); err == nil {
		t.Fatal("escaped the destination")
	}
}

func TestExtractInPlaceKeepsOldVersion(t *testing.T) {
	pool := t.TempDir()
	os.WriteFile(filepath.Join(pool, "a.txt"), []byte("new"), 0o644)
	os.MkdirAll(filepath.Join(pool, "d"), 0o755)
	now := time.Date(2026, 10, 9, 14, 0, 0, 0, time.Local)
	sum, err := Extract(mkTar(t, []entry{{name: "a.txt", body: "old", typ: tar.TypeReg}, {name: "d", body: "x", typ: tar.TypeReg},
		{name: "keep/new.txt", body: "n", typ: tar.TypeReg}}, false), pool, ExtractOptions{InPlace: true, Now: now})
	if err != nil || sum.Replaced != 1 || sum.Files != 2 || len(sum.Skipped) != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if b, _ := os.ReadFile(filepath.Join(pool, "a.txt")); string(b) != "old" {
		t.Fatal("not restored")
	}
	if b, err := os.ReadFile(filepath.Join(pool, ".stversions", "a~20261009-140000.txt")); err != nil || string(b) != "new" {
		t.Fatal("the replaced file must be kept as a version")
	}
}

func TestExtractNotInPlaceRefusesOverwrite(t *testing.T) {
	dest := t.TempDir()
	os.WriteFile(filepath.Join(dest, "a.txt"), []byte("x"), 0o644)
	_, err := Extract(mkTar(t, []entry{{name: "a.txt", body: "y", typ: tar.TypeReg}}, false), dest, ExtractOptions{Now: time.Now()})
	if err == nil {
		t.Fatal("overwrote")
	}
}

func TestExtractTruncatedStreamFails(t *testing.T) {
	dest := t.TempDir()
	_, err := Extract(mkTar(t, []entry{{name: "big", body: strings.Repeat("x", 4000), typ: tar.TypeReg}}, true), dest, ExtractOptions{Now: time.Now()})
	if err == nil {
		t.Fatal("truncated stream accepted")
	}
	if es, _ := os.ReadDir(dest); len(es) != 0 {
		t.Fatalf("left %v behind", es)
	}
}

func TestExtractUnicodeAndQuotes(t *testing.T) {
	dest := t.TempDir()
	sum, err := Extract(mkTar(t, []entry{{name: "ä ö 'x'.txt", body: "q", typ: tar.TypeReg}}, false), dest, ExtractOptions{Now: time.Now()})
	if err != nil || sum.Files != 1 {
		t.Fatal(sum, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "ä ö 'x'.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestExtractOnlyFilter(t *testing.T) {
	dest := t.TempDir()
	sum, _ := Extract(mkTar(t, []entry{{name: "a", body: "1", typ: tar.TypeReg}, {name: "b", body: "2", typ: tar.TypeReg}}, false), dest,
		ExtractOptions{Now: time.Now(), Only: func(rel string) bool { return rel == "b" }})
	if sum.Files != 1 {
		t.Fatal(sum)
	}
}

// Orchestrator ruling F25: an existing version with the same stamp is never
// overwritten; the backup move takes the next free second instead, so the
// name stays Syncthing's and ParseVersionName (and pool versions) know it.
func TestExtractInPlaceKeepsCollidingVersion(t *testing.T) {
	pool := t.TempDir()
	now := time.Date(2026, 10, 9, 14, 0, 0, 0, time.Local)
	os.MkdirAll(filepath.Join(pool, ".stversions", "sub"), 0o755)
	os.MkdirAll(filepath.Join(pool, "sub"), 0o755)
	os.WriteFile(filepath.Join(pool, ".stversions", "sub", "a~20261009-140000.txt"), []byte("v0"), 0o644)
	os.WriteFile(filepath.Join(pool, "sub", "a.txt"), []byte("v1"), 0o644)
	sum, err := Extract(mkTar(t, []entry{
		{name: "sub/a.txt", body: "v2", typ: tar.TypeReg},
	}, false), pool, ExtractOptions{InPlace: true, Now: now})
	if err != nil || sum.Replaced != 1 || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	// A second in-place restore in the same second collides twice. (With the
	// same size it would be the same version.)
	sum, err = Extract(mkTar(t, []entry{
		{name: "sub/a.txt", body: "v3!", typ: tar.TypeReg},
	}, false), pool, ExtractOptions{InPlace: true, Now: now})
	if err != nil || sum.Replaced != 1 || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	for name, want := range map[string]string{
		".stversions/sub/a~20261009-140000.txt": "v0",
		".stversions/sub/a~20261009-140001.txt": "v1",
		".stversions/sub/a~20261009-140002.txt": "v2",
		"sub/a.txt":                             "v3!",
	} {
		if b, err := os.ReadFile(filepath.Join(pool, name)); err != nil || string(b) != want {
			t.Errorf("%s = %q %v, want %q", name, b, err, want)
		}
	}
	if _, kept, _, err := Local(pool, "sub/a.txt", "local"); err != nil || len(kept) != 3 {
		t.Fatalf("pool versions must list every kept version: %+v %v", kept, err)
	}
	// Without an extension the same.
	os.WriteFile(filepath.Join(pool, "noext"), []byte("n1"), 0o644)
	os.WriteFile(filepath.Join(pool, ".stversions", "noext~20261009-140000"), []byte("n0"), 0o644)
	if _, err := Extract(mkTar(t, []entry{{name: "noext", body: "n2", typ: tar.TypeReg}}, false), pool,
		ExtractOptions{InPlace: true, Now: now}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(pool, ".stversions", "noext~20261009-140001")); err != nil || string(b) != "n1" {
		t.Fatalf("%q %v", b, err)
	}
}

// When every second of the search window is taken, the entry is skipped:
// neither the current file nor any kept version is touched.
func TestExtractInPlaceNeverOverwritesVersions(t *testing.T) {
	pool := t.TempDir()
	now := time.Date(2026, 10, 9, 14, 0, 0, 0, time.Local)
	os.MkdirAll(filepath.Join(pool, ".stversions"), 0o755)
	os.WriteFile(filepath.Join(pool, "a.txt"), []byte("cur"), 0o644)
	for i := range maxVersionSeconds {
		name := VersionName("a.txt", now.Add(time.Duration(i)*time.Second))
		os.WriteFile(filepath.Join(pool, ".stversions", name), []byte(name), 0o644)
	}
	sum, err := Extract(mkTar(t, []entry{{name: "a.txt", body: "new", typ: tar.TypeReg}}, false), pool,
		ExtractOptions{InPlace: true, Now: now})
	if err != nil || sum.Files != 0 || sum.Replaced != 0 || len(sum.Skipped) != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if b, _ := os.ReadFile(filepath.Join(pool, "a.txt")); string(b) != "cur" {
		t.Fatal("current file changed")
	}
	es, _ := os.ReadDir(filepath.Join(pool, ".stversions"))
	if len(es) != maxVersionSeconds {
		t.Fatalf("%d versions", len(es))
	}
	for _, e := range es {
		if b, _ := os.ReadFile(filepath.Join(pool, ".stversions", e.Name())); string(b) != e.Name() {
			t.Fatalf("%s overwritten with %q", e.Name(), b)
		}
	}
}

// Without hard links (some file systems) the move falls back to rename and
// still skips taken names.
func TestExtractInPlaceWithoutHardLinks(t *testing.T) {
	orig := hardLink
	t.Cleanup(func() { hardLink = orig })
	hardLink = func(_ *os.Root, oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.EPERM}
	}
	pool := t.TempDir()
	now := time.Date(2026, 10, 9, 14, 0, 0, 0, time.Local)
	os.MkdirAll(filepath.Join(pool, ".stversions"), 0o755)
	os.WriteFile(filepath.Join(pool, ".stversions", "a~20261009-140000.txt"), []byte("v0"), 0o644)
	os.WriteFile(filepath.Join(pool, "a.txt"), []byte("v1"), 0o644)
	sum, err := Extract(mkTar(t, []entry{{name: "a.txt", body: "v2", typ: tar.TypeReg}}, false), pool,
		ExtractOptions{InPlace: true, Now: now})
	if err != nil || sum.Replaced != 1 || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	for name, want := range map[string]string{
		".stversions/a~20261009-140000.txt": "v0",
		".stversions/a~20261009-140001.txt": "v1",
		"a.txt":                             "v2",
	} {
		if b, err := os.ReadFile(filepath.Join(pool, name)); err != nil || string(b) != want {
			t.Errorf("%s = %q %v, want %q", name, b, err, want)
		}
	}
}

// A hard-link error other than "taken" or "unsupported" skips the entry.
func TestExtractInPlaceLinkErrorSkips(t *testing.T) {
	orig := hardLink
	t.Cleanup(func() { hardLink = orig })
	hardLink = func(_ *os.Root, oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.EIO}
	}
	pool := t.TempDir()
	os.WriteFile(filepath.Join(pool, "a.txt"), []byte("v1"), 0o644)
	sum, err := Extract(mkTar(t, []entry{{name: "a.txt", body: "v2", typ: tar.TypeReg}}, false), pool,
		ExtractOptions{InPlace: true, Now: time.Now()})
	if err != nil || sum.Files != 0 || len(sum.Skipped) != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if b, _ := os.ReadFile(filepath.Join(pool, "a.txt")); string(b) != "v1" {
		t.Fatal("current file changed")
	}
	if got := listTree(t, pool); strings.Join(got, ",") != "a.txt" {
		t.Fatalf("left behind: %v", got)
	}
}

// The temporary file uses Syncthing's own temp pattern, so Syncthing never
// syncs it and borg leaves it out, also for long names.
func TestExtractTempNameIsInternal(t *testing.T) {
	for _, rel := range []string{"a.txt", "sub/ä 'q'.md", "sub/" + strings.Repeat("x", 250)} {
		tmp := tmpName(rel)
		if !borg.IsInternal(tmp) || path.Dir(tmp) != path.Dir(rel) || len(path.Base(tmp)) > 255 {
			t.Errorf("tmpName(%q) = %q", rel, tmp)
		}
		if tmpName(rel) == tmp {
			t.Errorf("tmpName(%q) is not random", rel)
		}
	}
}

func TestExtractInPlaceReplacesSymlink(t *testing.T) {
	pool := t.TempDir()
	os.WriteFile(filepath.Join(pool, "target"), []byte("t"), 0o644)
	os.Symlink("target", filepath.Join(pool, "l"))
	now := time.Date(2026, 10, 9, 14, 0, 0, 0, time.Local)
	sum, err := Extract(mkTar(t, []entry{{name: "l", body: "file now", typ: tar.TypeReg}}, false), pool,
		ExtractOptions{InPlace: true, Now: now})
	if err != nil || sum.Replaced != 1 || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if b, _ := os.ReadFile(filepath.Join(pool, "target")); string(b) != "t" {
		t.Fatal("wrote through the old symlink")
	}
	if l, err := os.Readlink(filepath.Join(pool, ".stversions", "l~20261009-140000")); err != nil || l != "target" {
		t.Fatalf("old symlink not kept: %q %v", l, err)
	}
}

// Symlinks whose target only looks inside after lexical cleaning must not be
// created: "b -> ." makes "b/.." the parent of the restore, and a link below
// a symlinked folder resolves from the real folder, not the lexical one.
func TestExtractRejectsSymlinkTricks(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "dest")
	os.MkdirAll(dest, 0o700)
	sum, err := Extract(mkTar(t, []entry{
		{name: "b", link: ".", typ: tar.TypeSymlink},                  // allowed, stays in the root
		{name: "a", link: "b/..", typ: tar.TypeSymlink},               // real target: parent of dest
		{name: "b/c", link: "..", typ: tar.TypeSymlink},               // lands in dest, points to its parent
		{name: "sv", link: ".stversions", typ: tar.TypeSymlink},       // Syncthing's own folder
		{name: "sub/ok", link: "../b", typ: tar.TypeSymlink},          // fine
		{name: "sub/dot", link: "./x/../../..", typ: tar.TypeSymlink}, // ".." after a name
	}, false), dest, ExtractOptions{Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Links != 2 || len(sum.Skipped) != 4 {
		t.Fatalf("%+v", sum)
	}
	for _, n := range []string{"a", "c", "sv", "sub/dot"} {
		if _, err := os.Lstat(filepath.Join(dest, n)); err == nil {
			t.Errorf("%s was created", n)
		}
	}
}

func TestExtractNFDAndNFCStayDistinct(t *testing.T) {
	dest := t.TempDir()
	nfc, nfd := "ä.txt", "ä.txt"
	sum, err := Extract(mkTar(t, []entry{
		{name: "d \"q\"/" + nfc, body: "nfc", typ: tar.TypeReg},
		{name: "d \"q\"/" + nfd, body: "nfd", typ: tar.TypeReg},
	}, false), dest, ExtractOptions{Now: time.Now()})
	if err != nil || sum.Files != 2 {
		t.Fatalf("%+v %v", sum, err)
	}
	for name, want := range map[string]string{nfc: "nfc", nfd: "nfd"} {
		if b, err := os.ReadFile(filepath.Join(dest, "d \"q\"", name)); err != nil || string(b) != want {
			t.Errorf("%q = %q %v", name, b, err)
		}
	}
}

func TestExtractLongComponentName(t *testing.T) {
	dest := t.TempDir()
	name := strings.Repeat("ü", 125) // 250 bytes, just below NAME_MAX (255)
	sum, err := Extract(mkTar(t, []entry{{name: name, body: "z", typ: tar.TypeReg}}, false), dest, ExtractOptions{Now: time.Now()})
	if err != nil || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, name)); string(b) != "z" {
		t.Fatal("not written under its name")
	}
}

func TestExtractQuotesUnprintableSkippedNames(t *testing.T) {
	dest := t.TempDir()
	sum, err := Extract(mkTar(t, []entry{{name: "x\x1b[2J", typ: tar.TypeFifo}}, false), dest, ExtractOptions{Now: time.Now()})
	if err != nil || len(sum.Skipped) != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if strings.ContainsRune(sum.Skipped[0], 0x1b) || !strings.Contains(sum.Skipped[0], `"x\x1b[2J"`) {
		t.Fatalf("%q", sum.Skipped[0])
	}
}

func TestExtractBrokenHeaderFails(t *testing.T) {
	dest := t.TempDir()
	buf := mkTar(t, []entry{{name: "a", body: "1", typ: tar.TypeReg}, {name: "b", body: "2", typ: tar.TypeReg}}, false)
	buf.Truncate(1024 + 100) // "a" complete, then half of b's header
	sum, err := Extract(buf, dest, ExtractOptions{Now: time.Now()})
	if err == nil || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
}

// --- Security review round: probes against writes through in-root symlinks,
// interrupted in-place restores and streams without an end marker.

func inPlace(now time.Time) ExtractOptions { return ExtractOptions{InPlace: true, Now: now} }

var reviewNow = time.Date(2026, 10, 9, 14, 0, 0, 0, time.Local)

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

func listTree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && p != dir {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return nil
	})
	return out
}

// Probes 1–3: "b -> ." must not open a way into .stversions or .stfolder.
func TestExtractNoWritesThroughStreamSymlinks(t *testing.T) {
	pool := t.TempDir()
	os.MkdirAll(filepath.Join(pool, ".stversions"), 0o755)
	os.MkdirAll(filepath.Join(pool, ".stfolder"), 0o755)
	os.WriteFile(filepath.Join(pool, ".stversions", "a~20261001-080000.txt"), []byte("genuine"), 0o644)
	sum, err := Extract(mkTar(t, []entry{
		{name: "b", link: ".", typ: tar.TypeSymlink},
		{name: "b/.stversions/fake~20261001-080000.txt", body: "forged", typ: tar.TypeReg},
		{name: "b/.stversions/a~20261001-080000.txt", body: "forged", typ: tar.TypeReg},
		{name: "b/.stfolder/x", body: "x", typ: tar.TypeReg},
		{name: "b/new/", typ: tar.TypeDir},
		{name: "b/l", link: "x", typ: tar.TypeSymlink},
	}, false), pool, inPlace(reviewNow))
	if err != nil || sum.Links != 1 || sum.Files != 0 || sum.Dirs != 0 || sum.Replaced != 0 || len(sum.Skipped) != 5 {
		t.Fatalf("%+v %v", sum, err)
	}
	for _, s := range sum.Skipped {
		if !strings.Contains(s, "symlink") {
			t.Errorf("reason: %s", s)
		}
	}
	if got := readFile(t, filepath.Join(pool, ".stversions", "a~20261001-080000.txt")); got != "genuine" {
		t.Fatalf("version tampered: %q", got)
	}
	want := []string{".stfolder", ".stversions", ".stversions/a~20261001-080000.txt", "b"}
	if got := listTree(t, pool); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("tree %v", got)
	}
}

// Probe 4 (also before "b" exists) and pre-existing user symlinks (Minor 5).
func TestExtractLinkTargetsChecked(t *testing.T) {
	outside := t.TempDir()
	pool := t.TempDir()
	os.Symlink(outside, filepath.Join(pool, "outd"))
	sum, err := Extract(mkTar(t, []entry{
		{name: "c0", link: "b/.stversions", typ: tar.TypeSymlink}, // b not there yet
		{name: "b", link: ".", typ: tar.TypeSymlink},
		{name: "c", link: "b/.stversions", typ: tar.TypeSymlink},
		{name: "c2", link: "b/.stfolder/x", typ: tar.TypeSymlink},
		{name: "ign", link: ".stignore", typ: tar.TypeSymlink},
		{name: "y", link: "outd/OUTSIDE", typ: tar.TypeSymlink},
		{name: "y2", link: "outd", typ: tar.TypeSymlink},
		{name: "sub/y3", link: "../outd/x", typ: tar.TypeSymlink},
		// legitimate chains of links made by this restore stay allowed
		{name: "lib.so.1.2", body: "elf", typ: tar.TypeReg},
		{name: "lib.so.1", link: "lib.so.1.2", typ: tar.TypeSymlink},
		{name: "lib.so", link: "lib.so.1", typ: tar.TypeSymlink},
		{name: "sub/lib", link: "../lib.so", typ: tar.TypeSymlink},
	}, false), pool, inPlace(reviewNow))
	if err != nil || sum.Links != 4 || sum.Files != 1 || len(sum.Skipped) != 7 {
		t.Fatalf("%+v %v", sum, err)
	}
	for _, n := range []string{"c0", "c", "c2", "ign", "y", "y2", "sub/y3"} {
		if _, err := os.Lstat(filepath.Join(pool, n)); err == nil {
			t.Errorf("%s was created", n)
		}
	}
	if got := readFile(t, filepath.Join(pool, "sub", "lib")); got != "elf" {
		t.Fatalf("chain: %q", got)
	}
}

// Probe 5: the Only scope holds on the real path, not the lexical one.
func TestExtractOnlyScopeOnRealPath(t *testing.T) {
	pool := t.TempDir()
	os.MkdirAll(filepath.Join(pool, "other"), 0o755)
	os.WriteFile(filepath.Join(pool, "other", "keep.txt"), []byte("mine"), 0o644)
	only := func(rel string) bool { return rel == "docs" || strings.HasPrefix(rel, "docs/") }
	sum, err := Extract(mkTar(t, []entry{
		{name: "docs/up", link: "..", typ: tar.TypeSymlink},
		{name: "docs/up/.stversions/planted~20261001-080000.txt", body: "p", typ: tar.TypeReg},
		{name: "docs/o", link: "../other", typ: tar.TypeSymlink},
		{name: "docs/o/keep.txt", body: "forged", typ: tar.TypeReg},
		{name: "docs/a.txt", body: "ok", typ: tar.TypeReg},
	}, false), pool, ExtractOptions{InPlace: true, Now: reviewNow, Only: only})
	if err != nil || sum.Files != 1 || sum.Replaced != 0 || len(sum.Skipped) != 2 {
		t.Fatalf("%+v %v", sum, err)
	}
	if got := readFile(t, filepath.Join(pool, "other", "keep.txt")); got != "mine" {
		t.Fatalf("outside the scope: %q", got)
	}
	if _, err := os.Stat(filepath.Join(pool, ".stversions")); err == nil {
		t.Fatal("planted into .stversions")
	}
}

// Probe 6: Syncthing's own files (borg.IsInternal) are never restored.
func TestExtractRefusesInternalFiles(t *testing.T) {
	pool := t.TempDir()
	os.WriteFile(filepath.Join(pool, ".stignore"), []byte("mine"), 0o644)
	sum, err := Extract(mkTar(t, []entry{
		{name: ".stignore", body: "*", typ: tar.TypeReg},
		{name: "sub/.syncthing.x.tmp", body: "t", typ: tar.TypeReg},
		{name: "~syncthing~y.tmp", body: "t", typ: tar.TypeReg},
		{name: "sub/.stignore", body: "nested is a normal file", typ: tar.TypeReg},
	}, false), pool, inPlace(reviewNow))
	if err != nil || sum.Files != 1 || len(sum.Skipped) != 3 {
		t.Fatalf("%+v %v", sum, err)
	}
	if got := readFile(t, filepath.Join(pool, ".stignore")); got != "mine" {
		t.Fatalf(".stignore rewritten: %q", got)
	}
}

// Important #2: the current file stays in place until the new content is
// complete; a broken stream leaves it untouched.
func TestExtractInPlaceTruncatedKeepsCurrent(t *testing.T) {
	pool := t.TempDir()
	os.WriteFile(filepath.Join(pool, "big"), []byte("current"), 0o644)
	_, err := Extract(mkTar(t, []entry{{name: "big", body: strings.Repeat("x", 4000), typ: tar.TypeReg}}, true), pool, inPlace(reviewNow))
	if err == nil {
		t.Fatal("truncated stream accepted")
	}
	if got := readFile(t, filepath.Join(pool, "big")); got != "current" {
		t.Fatalf("current file: %q", got)
	}
	if got := listTree(t, pool); strings.Join(got, ",") != "big" {
		t.Fatalf("left behind: %v", got)
	}
}

func TestExtractInPlaceFailedRenameKeepsCurrent(t *testing.T) {
	orig := renameInto
	t.Cleanup(func() { renameInto = orig })
	renameInto = func(_ *os.Root, oldname, newname string) error {
		return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: syscall.EIO}
	}
	for _, typ := range []byte{tar.TypeReg, tar.TypeSymlink} {
		pool := t.TempDir()
		os.WriteFile(filepath.Join(pool, "a.txt"), []byte("current"), 0o644)
		sum, err := Extract(mkTar(t, []entry{{name: "a.txt", body: "new", link: "x", typ: typ}}, false), pool, inPlace(reviewNow))
		if err != nil || sum.Replaced != 0 || sum.Files+sum.Links != 0 || len(sum.Skipped) != 1 {
			t.Fatalf("%c: %+v %v", typ, sum, err)
		}
		if got := readFile(t, filepath.Join(pool, "a.txt")); got != "current" {
			t.Fatalf("%c: current file: %q", typ, got)
		}
		if got := listTree(t, pool); strings.Join(got, ",") != "a.txt" { // no empty .stversions left
			t.Fatalf("%c: left behind: %v", typ, got)
		}
	}
}

// Something that comes to be there at the last moment is kept like what was
// there before.
func TestExtractInPlaceKeepsWhatJustCame(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error // of the move without replacing, where there is none
	}{{"unnamed", nil}, {"renameat2", nil}, {"without it", fsmove.ErrUnsupported}} {
		t.Run(tc.name, func(t *testing.T) {
			orig, origName := noReplace, nameFile
			t.Cleanup(func() { noReplace, nameFile = orig, origName })
			pool := t.TempDir()
			if tc.name == "unnamed" {
				needUnnamed(t, pool)
			} else {
				withoutUnnamed(t)
			}
			nameFile = func(f *os.File, r *os.Root, to string) error {
				if to == "a.txt" {
					os.WriteFile(filepath.Join(pool, "a.txt"), []byte("just came"), 0o644)
				}
				return origName(f, r, to)
			}
			noReplace = func(r *os.Root, from, to string) error {
				if to == "a.txt" {
					os.WriteFile(filepath.Join(pool, "a.txt"), []byte("just came"), 0o644)
				}
				if tc.err != nil {
					return tc.err
				}
				return orig(r, from, to)
			}
			sum, err := Extract(mkTar(t, []entry{{name: "a.txt", body: "new", typ: tar.TypeReg}}, false), pool, inPlace(reviewNow))
			if err != nil || sum.Files != 1 || sum.Replaced != 1 || len(sum.Skipped) != 0 {
				t.Fatalf("%+v %v", sum, err)
			}
			if got := readFile(t, filepath.Join(pool, "a.txt")); got != "new" {
				t.Fatalf("%q", got)
			}
			if got := readFile(t, filepath.Join(pool, ".stversions/a~20261009-140000.txt")); got != "just came" {
				t.Fatalf("%q", got)
			}
		})
	}
	orig, origName := noReplace, nameFile
	t.Cleanup(func() { noReplace, nameFile = orig, origName })
	noReplace = func(*os.Root, string, string) error { return fs.ErrExist } // gone again at each look
	nameFile = func(*os.File, *os.Root, string) error { return fs.ErrExist }
	pool := t.TempDir()
	sum, err := Extract(mkTar(t, []entry{{name: "a.txt", body: "new", typ: tar.TypeReg}}, false), pool, inPlace(reviewNow))
	if err != nil || sum.Files != 0 || len(sum.Skipped) != 1 || len(listTree(t, pool)) != 0 {
		t.Fatalf("%+v %v", sum, err)
	}
}

// Of very many skipped entries only the first are named, but all are counted.
func TestExtractCountsSkipped(t *testing.T) {
	const n = model.MaxSkipped + 5
	es := []entry{{name: "ok", body: "x", typ: tar.TypeReg}}
	for i := range n {
		es = append(es, entry{name: fmt.Sprintf(".stfolder/%d", i), body: "x", typ: tar.TypeReg})
	}
	sum, err := Extract(mkTar(t, es, false), t.TempDir(), inPlace(reviewNow))
	if err != nil || len(sum.Skipped) != model.MaxSkipped || sum.SkippedTotal != n || sum.SkippedCount() != n || !strings.HasPrefix(sum.Skipped[0], ".stfolder/0") {
		t.Fatalf("%d of %d %v", len(sum.Skipped), sum.SkippedTotal, err)
	}
	var all model.RestoreSummary
	first, a, b := model.SkippedEntry{Path: "first", Text: "t"}, model.SkippedEntry{Path: "a"}, model.SkippedEntry{Path: "b"}
	all.Skip(1, first)
	all.Skip(sum.SkippedCount(), sum.SkippedEntries...)
	all.Skip(2, a, b)
	if len(all.Skipped) != model.MaxSkipped || len(all.SkippedEntries) != model.MaxSkipped || all.Skipped[0] != "first: t" || all.SkippedEntries[0] != first || all.SkippedCount() != n+3 {
		t.Fatalf("%d of %d", len(all.Skipped), all.SkippedCount())
	}
	few := model.RestoreSummary{Skipped: []string{}}
	few.Skip(2, a, b)
	if len(few.Skipped) != 2 || few.SkippedTotal != 0 || few.SkippedCount() != 2 {
		t.Fatalf("%+v", few)
	}
}

func TestExtractInPlaceSymlinkOverFileKeepsVersion(t *testing.T) {
	pool := t.TempDir()
	os.WriteFile(filepath.Join(pool, "a.txt"), []byte("current"), 0o644)
	sum, err := Extract(mkTar(t, []entry{{name: "a.txt", link: "b.txt", typ: tar.TypeSymlink}}, false), pool, inPlace(reviewNow))
	if err != nil || sum.Replaced != 1 || sum.Links != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if l, _ := os.Readlink(filepath.Join(pool, "a.txt")); l != "b.txt" {
		t.Fatalf("link %q", l)
	}
	if got := readFile(t, filepath.Join(pool, ".stversions", "a~20261009-140000.txt")); got != "current" {
		t.Fatalf("version %q", got)
	}
}

// Minor 1: a stream without the end-of-archive marker is incomplete, even
// when it ends at an entry boundary.
func TestExtractRequiresEndMarker(t *testing.T) {
	for name, es := range map[string][]entry{
		"text":  {{name: "a", body: "1", typ: tar.TypeReg}},
		"zeros": {{name: "z", body: strings.Repeat("\x00", 1024), typ: tar.TypeReg}},
		"dir":   {{name: "d/", typ: tar.TypeDir}},
	} {
		buf := mkTar(t, es, false)
		buf.Truncate(buf.Len() - 1024)
		if _, err := Extract(buf, t.TempDir(), ExtractOptions{Now: reviewNow}); err == nil {
			t.Errorf("%s: missing end marker accepted", name)
		}
	}
	if _, err := Extract(bytes.NewReader(nil), t.TempDir(), ExtractOptions{Now: reviewNow}); err == nil {
		t.Error("empty stream accepted")
	}
	if _, err := Extract(mkTar(t, nil, false), t.TempDir(), ExtractOptions{Now: reviewNow}); err != nil {
		t.Errorf("empty archive: %v", err)
	}
}

// Minor 2: reasons from OS errors are sanitized as well.
func TestExtractSanitizesReasons(t *testing.T) {
	dest := t.TempDir()
	os.WriteFile(filepath.Join(dest, "x\x1b[2J"), nil, 0o644)
	sum, err := Extract(mkTar(t, []entry{{name: "x\x1b[2J/y", body: "y", typ: tar.TypeReg}}, false), dest, ExtractOptions{Now: reviewNow})
	if err != nil || len(sum.Skipped) != 1 || strings.ContainsRune(sum.Skipped[0], 0x1b) {
		t.Fatalf("%q %v", sum.Skipped, err)
	}
}

// Minor 3: depth is capped and deep folders are checked once.
func TestExtractDepthCapAndSpeed(t *testing.T) {
	dest := t.TempDir()
	deep := strings.Repeat("d/", syncname.MaxLevels) + "f" // below the name limit, above the depth cap
	var es []entry
	es = append(es, entry{name: deep, body: "x", typ: tar.TypeReg})
	dir := strings.Repeat("d/", 400)
	for i := range 300 {
		es = append(es, entry{name: dir + "f" + strconv.Itoa(i), body: "x", typ: tar.TypeReg})
	}
	start := time.Now()
	sum, err := Extract(mkTar(t, es, false), dest, ExtractOptions{Now: reviewNow})
	if err != nil || sum.Files != 300 || len(sum.Skipped) != 1 || !strings.Contains(sum.Skipped[0], "deep") {
		t.Fatalf("%+v %v", sum.Skipped, err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Fatalf("took %v", d)
	}
}

// Minor 4: a duplicate entry says so.
func TestExtractDuplicateEntryError(t *testing.T) {
	_, err := Extract(mkTar(t, []entry{{name: "a", body: "1", typ: tar.TypeReg}, {name: "a", body: "2", typ: tar.TypeReg}}, false),
		t.TempDir(), ExtractOptions{Now: reviewNow})
	if err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatal(err)
	}
}

// sealHeader sets a raw tar header's type flag and recomputes its checksum.
func sealHeader(b []byte, typ byte) {
	b[156] = typ
	copy(b[148:156], "        ")
	sum := 0
	for _, c := range b[:512] {
		sum += int(c)
	}
	copy(b[148:156], fmt.Sprintf("%06o\x00 ", sum))
}

func paxRecord(k, v string) string {
	n := len(k) + len(v) + 3
	for len(fmt.Sprintf("%d %s=%s\n", n, k, v)) != n {
		n++
	}
	return fmt.Sprintf("%d %s=%s\n", n, k, v)
}

// A sparse entry claims a logical size its few bytes expand to (holes); a
// hostile stream could make the restore read or write petabytes of zeros.
// blackup's producers never write sparse entries, so the restore refuses
// them, in the old GNU format and in GNU's PAX format.
func TestExtractRefusesSparseEntries(t *testing.T) {
	const huge = int64(1) << 50 // 1 PiB
	gnu := func() []byte {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		tw.WriteHeader(&tar.Header{Name: "s", Typeflag: tar.TypeReg, Mode: 0o644, Format: tar.FormatGNU})
		tw.Close()
		b := buf.Bytes()
		real := b[483:495] // real size, base-256
		clear(real)
		real[0] = 0x80
		for i := range 8 {
			real[11-i] = byte(huge >> (8 * i))
		}
		sealHeader(b, tar.TypeGNUSparse)
		return b
	}
	pax := func() []byte {
		recs := paxRecord("GNU.sparse.major", "0") + paxRecord("GNU.sparse.minor", "1") +
			paxRecord("GNU.sparse.size", strconv.FormatInt(huge, 10)) +
			paxRecord("GNU.sparse.numblocks", "0") + paxRecord("GNU.sparse.map", "")
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		tw.WriteHeader(&tar.Header{Name: "PaxHeaders/s", Typeflag: tar.TypeReg, Size: int64(len(recs)), Format: tar.FormatUSTAR})
		tw.Write([]byte(recs))
		tw.WriteHeader(&tar.Header{Name: "s", Typeflag: tar.TypeReg, Mode: 0o644, Format: tar.FormatUSTAR})
		tw.Close()
		b := buf.Bytes()
		sealHeader(b, tar.TypeXHeader)
		return b
	}
	for name, b := range map[string][]byte{"gnu": gnu(), "pax": pax()} {
		done := make(chan error, 1)
		go func() {
			_, err := Extract(bytes.NewReader(b), t.TempDir(), ExtractOptions{Now: reviewNow})
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "sparse") {
				t.Fatalf("%s: %v", name, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: expanding the sparse entry", name)
		}
	}
}

// Re-review Minor 1: link targets are resolved through the links this
// restore created, so no alias reaches Syncthing's own files; .stignore as a
// link's last name is refused anywhere, also when the alias appears later.
func TestExtractLinkTargetsResolvedThroughStreamLinks(t *testing.T) {
	pool := t.TempDir()
	os.WriteFile(filepath.Join(pool, ".stignore"), []byte("mine"), 0o644)
	sum, err := Extract(mkTar(t, []entry{
		{name: "c0", link: "x/.stignore", typ: tar.TypeSymlink}, // before x exists
		{name: "b", link: ".", typ: tar.TypeSymlink},
		{name: "x", link: ".", typ: tar.TypeSymlink},
		{name: "c1", link: "b/.stignore", typ: tar.TypeSymlink},
		{name: "c2", link: "b/b/.syncthing.a.tmp", typ: tar.TypeSymlink},
		{name: "p", link: "q", typ: tar.TypeSymlink},
		{name: "q", link: "p", typ: tar.TypeSymlink},
		{name: "c3", link: "p/z", typ: tar.TypeSymlink}, // loop
		{name: "ok", link: "b/b/data.txt", typ: tar.TypeSymlink},
	}, false), pool, inPlace(reviewNow))
	if err != nil || sum.Links != 5 || len(sum.Skipped) != 4 {
		t.Fatalf("%+v %v", sum, err)
	}
	for _, n := range []string{"c0", "c1", "c2", "c3"} {
		if _, err := os.Lstat(filepath.Join(pool, n)); err == nil {
			t.Errorf("%s was created", n)
		}
	}
	// A real folder reached through a stream link must not become a cached
	// "real" path under the link's name.
	pool = t.TempDir()
	os.MkdirAll(filepath.Join(pool, "sub"), 0o755)
	sum, err = Extract(mkTar(t, []entry{
		{name: "b", link: ".", typ: tar.TypeSymlink},
		{name: "l", link: "b/sub/f", typ: tar.TypeSymlink}, // caches the real "sub"
		{name: "b/sub/g", body: "g", typ: tar.TypeReg},
	}, false), pool, inPlace(reviewNow))
	if err != nil || sum.Links != 2 || sum.Files != 0 || len(sum.Skipped) != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if _, err := os.Lstat(filepath.Join(pool, "sub", "g")); err == nil {
		t.Fatal("written through b")
	}
}

// Re-review Minor 2: deep link targets are checked in linear time.
func TestExtractDeepLinkTargetsFast(t *testing.T) {
	dest := t.TempDir()
	deep := strings.Repeat("d/", syncname.MaxLevels-2) + "f"
	es := []entry{{name: deep, body: "x", typ: tar.TypeReg}}
	for i := range 300 {
		es = append(es, entry{name: "l" + strconv.Itoa(i), link: deep, typ: tar.TypeSymlink})
	}
	start := time.Now()
	sum, err := Extract(mkTar(t, es, false), dest, ExtractOptions{Now: reviewNow})
	if err != nil || sum.Files != 1 || sum.Links != 300 {
		t.Fatalf("%+v %v", sum.Skipped, err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
}

// Re-review Minor 3: without hard links, a failure to put the old file back
// is reported (the old file is then only in .stversions).
func TestExtractReportsFailedUndo(t *testing.T) {
	origLink, origRename := hardLink, renameInto
	t.Cleanup(func() { hardLink, renameInto = origLink, origRename })
	hardLink = func(_ *os.Root, oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.EXDEV}
	}
	renameInto = func(_ *os.Root, oldname, newname string) error {
		return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: syscall.EIO}
	}
	pool := t.TempDir()
	os.WriteFile(filepath.Join(pool, "a.txt"), []byte("current"), 0o644)
	sum, err := Extract(mkTar(t, []entry{{name: "a.txt", body: "new", typ: tar.TypeReg}}, false), pool, inPlace(reviewNow))
	if err != nil || len(sum.Skipped) != 1 || strings.Contains(sum.Skipped[0], "back") {
		t.Fatalf("undo works here: %q %v", sum.Skipped, err)
	}
	if got := readFile(t, filepath.Join(pool, "a.txt")); got != "current" {
		t.Fatalf("not put back: %q", got)
	}
	// Now make the undo fail too: the old file stays in .stversions and the
	// summary says so.
	os.Chmod(pool, 0o755)
	renameInto = func(r *os.Root, oldname, newname string) error {
		os.Chmod(pool, 0o555) // no more renames in the pool folder
		return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: syscall.EIO}
	}
	t.Cleanup(func() { os.Chmod(pool, 0o755) })
	sum, err = Extract(mkTar(t, []entry{{name: "a.txt", body: "new", typ: tar.TypeReg}}, false), pool, inPlace(reviewNow))
	os.Chmod(pool, 0o755)
	if err != nil || len(sum.Skipped) != 1 || !strings.Contains(sum.Skipped[0], "putting the old file back failed") ||
		!strings.Contains(sum.Skipped[0], ".stversions/a~20261009-140000.txt") {
		t.Fatalf("%q %v", sum.Skipped, err)
	}
	if got := readFile(t, filepath.Join(pool, ".stversions", "a~20261009-140000.txt")); got != "current" {
		t.Fatalf("old file lost: %q", got)
	}
}

// Re-review Minor 4: a failed install leaves no empty .stversions folders.
func TestExtractFailedInstallLeavesNoEmptyVersionDirs(t *testing.T) {
	orig := renameInto
	t.Cleanup(func() { renameInto = orig })
	renameInto = func(_ *os.Root, oldname, newname string) error {
		return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: syscall.EIO}
	}
	pool := t.TempDir()
	os.MkdirAll(filepath.Join(pool, "s", "t"), 0o755)
	os.MkdirAll(filepath.Join(pool, ".stversions", "keep"), 0o755)
	os.WriteFile(filepath.Join(pool, "s", "t", "a.txt"), []byte("current"), 0o644)
	sum, err := Extract(mkTar(t, []entry{{name: "s/t/a.txt", body: "new", typ: tar.TypeReg}}, false), pool, inPlace(reviewNow))
	if err != nil || len(sum.Skipped) != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	want := ".stversions,.stversions/keep,s,s/t,s/t/a.txt"
	if got := strings.Join(listTree(t, pool), ","); got != want {
		t.Fatalf("tree %s", got)
	}
}

// Each entry that is left out has a code for the reason, as far as there is one.
func TestSkippedCodes(t *testing.T) {
	pool := t.TempDir()
	for _, d := range []string{"dir", "ro"} {
		if err := os.Mkdir(filepath.Join(pool, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(pool, "file"), nil, 0o644)
	os.Chmod(filepath.Join(pool, "ro"), 0o500)
	defer os.Chmod(filepath.Join(pool, "ro"), 0o700)
	es := []entry{
		{name: "abs", link: "/etc/passwd", typ: tar.TypeSymlink},
		{name: "dir", body: "x", typ: tar.TypeReg},
		{name: "file", typ: tar.TypeDir},
		{name: "file/below", body: "x", typ: tar.TypeReg},
		{name: "hard", link: "x", typ: tar.TypeLink},
		{name: strings.Repeat("n", 256), body: "x", typ: tar.TypeReg},
		{name: strings.Repeat("n/", 2100) + "f", body: "x", typ: tar.TypeReg},
		{name: ".stversions/x", body: "x", typ: tar.TypeReg},
		{name: "../evil", body: "x", typ: tar.TypeReg},
	}
	want := []string{model.SkipLinkOutside, model.SkipFolderThere, model.SkipNoFolder, model.SkipBelow, model.SkipUnsupported, model.SkipTooLong, model.SkipTooLong, model.SkipInternal, ""}
	if os.Geteuid() != 0 { // root writes everywhere
		es, want = append(es, entry{name: "ro/a", body: "x", typ: tar.TypeReg}), append(want, model.SkipNoPermission)
	}
	sum, err := Extract(mkTar(t, es, false), pool, inPlace(reviewNow))
	if err != nil || len(sum.SkippedEntries) != len(want) || len(sum.Skipped) != len(want) {
		t.Fatalf("%+v %v", sum, err)
	}
	for i, e := range sum.SkippedEntries {
		if e.Code != want[i] || e.Text == "" || e.Line() != sum.Skipped[i] {
			t.Errorf("%+v, want %q", e, want[i])
		}
	}
	for err, want := range map[error]string{syscall.ENOSPC: model.CodeDiskFull, syscall.EDQUOT: model.CodeDiskFull, syscall.EIO: ""} {
		if got := because(&os.PathError{Op: "write", Path: "a", Err: err}); got.code != want {
			t.Errorf("%v: %q", err, got.code)
		}
	}
}

// A link that no restore would make is no reason to complain if it is there
// already; one that is different is still refused, and nothing goes through it.
func TestExtractSameLink(t *testing.T) {
	pool, out := t.TempDir(), t.TempDir()
	for name, target := range map[string]string{"same": out, "other": "/etc/hosts", "up": "../../x", "alias": "."} {
		if err := os.Symlink(target, filepath.Join(pool, name)); err != nil {
			t.Fatal(err)
		}
	}
	os.Symlink(out, filepath.Join(pool, "below"))
	before := listTree(t, pool)
	es := []entry{
		{name: "same", link: out, typ: tar.TypeSymlink},
		{name: "up", link: "../../x", typ: tar.TypeSymlink},
		{name: "other", link: "/etc/passwd", typ: tar.TypeSymlink},
		{name: "gone/abs", link: "/etc/passwd", typ: tar.TypeSymlink},
		{name: "alias/below", link: out, typ: tar.TypeSymlink}, // is there, but behind a link
		{name: "same/evil", body: "x", typ: tar.TypeReg},
		{name: "through", link: "same/x", typ: tar.TypeSymlink},
	}
	sum, err := Extract(mkTar(t, es, false), pool, inPlace(reviewNow))
	if err != nil || sum.Unchanged != 2 || sum.Links+sum.Files+sum.Replaced != 0 || len(sum.Skipped) != 5 {
		t.Fatalf("%+v %v", sum, err)
	}
	if after := listTree(t, pool); !slices.Equal(before, after) {
		t.Errorf("%q, was %q", after, before)
	}
	if es, err := os.ReadDir(out); err != nil || len(es) != 0 {
		t.Errorf("%v %v", es, err)
	}
	if target, _ := os.Readlink(filepath.Join(pool, "other")); target != "/etc/hosts" {
		t.Error(target)
	}
	// anywhere else than in place it is not there
	sum, err = Extract(mkTar(t, es[:1], false), t.TempDir(), ExtractOptions{Now: reviewNow})
	if err != nil || sum.Unchanged != 0 || len(sum.Skipped) != 1 {
		t.Errorf("%+v %v", sum, err)
	}
}

// needUnnamed skips the test where files without a name are not supported.
func needUnnamed(t *testing.T, dir string) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	f, err := fsmove.Unnamed(root, ".", 0o600)
	if err != nil {
		if os.Getenv("BLACKUP_TEST_NEED_TMPFILE") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	f.Close()
}

// withoutUnnamed is a file system without them.
func withoutUnnamed(t *testing.T) {
	t.Helper()
	orig := unnamed
	t.Cleanup(func() { unnamed = orig })
	unnamed = func(*os.Root, string, os.FileMode) (*os.File, error) { return nil, fsmove.ErrNoUnnamed }
}

// tmpNames are the files that have one of Syncthing's names for temporary files.
func tmpNames(t *testing.T, dir string) (out []string) {
	t.Helper()
	for _, rel := range listTree(t, dir) {
		if syncname.IsTemp(path.Base(rel)) {
			out = append(out, filepath.Join(dir, rel))
		}
	}
	return out
}

// deletingFolder does to the folder what Syncthing does while it wants to delete
// it: files with its temporary names go, and then the folder, if it is empty.
func deletingFolder(t *testing.T, dir string) {
	t.Helper()
	for _, p := range tmpNames(t, dir) {
		if err := os.Remove(p); err != nil {
			t.Error(err)
		}
	}
	for _, rel := range slices.Backward(listTree(t, dir)) {
		if p := filepath.Join(dir, rel); isDir(p) {
			_ = os.Remove(p)
		}
	}
	_ = os.Remove(dir)
}

func isDir(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir()
}

// atRead calls f once the reader is asked for what is after the first n bytes.
type atRead struct {
	r io.Reader
	n int
	f func()
}

func (a *atRead) Read(p []byte) (int, error) {
	if a.n <= 0 && a.f != nil {
		a.f()
		a.f = nil
	}
	if a.f != nil && len(p) > a.n {
		p = p[:a.n]
	}
	n, err := a.r.Read(p)
	a.n -= n
	return n, err
}

// Restored right after it was deleted on another device: Syncthing still wants to
// delete the folder, and does so while a file is being written.
func TestExtractWhileSyncthingDeletesTheFolder(t *testing.T) {
	es := []entry{{name: "House/a.txt", body: "new a", typ: tar.TypeReg}, {name: "House/b.txt", body: "new b", typ: tar.TypeReg},
		{name: "House/sub/c.txt", body: "new c", typ: tar.TypeReg}, {name: "House/l", link: "a.txt", typ: tar.TypeSymlink}}
	for name, there := range map[string]string{"with an ignored file": "House/build", "empty": ""} {
		for i, at := range []int{block + 2, 3*block + 2, 5*block + 2} { // in a.txt, b.txt, c.txt; mkTar has a header and a block for each
			t.Run(fmt.Sprintf("%s, file %d", name, i+1), func(t *testing.T) {
				pool := t.TempDir()
				needUnnamed(t, pool)
				os.Mkdir(filepath.Join(pool, "House"), 0o755)
				if there != "" {
					os.WriteFile(filepath.Join(pool, there), []byte("own"), 0o644)
				}
				ran := false
				r := &atRead{mkTar(t, es, false), at, func() { ran = true; deletingFolder(t, filepath.Join(pool, "House")) }}
				sum, err := Extract(r, pool, inPlace(reviewNow))
				if err != nil || !ran || sum.Files != 3 || sum.Links != 1 || len(sum.Skipped) != 0 {
					t.Fatalf("%+v %v", sum, err)
				}
				for _, e := range es[:3] {
					if got := readFile(t, filepath.Join(pool, e.name)); got != e.body {
						t.Errorf("%s: %q", e.name, got)
					}
				}
				if left := tmpNames(t, pool); len(left) != 0 {
					t.Errorf("left behind: %v", left)
				}
			})
		}
	}
}

// Without files that have no name, a temporary one is used as before: what
// Syncthing deletes is named, and the files after it are restored.
func TestExtractWhileSyncthingDeletesTheFolderWithoutUnnamed(t *testing.T) {
	withoutUnnamed(t)
	pool := t.TempDir()
	os.Mkdir(filepath.Join(pool, "House"), 0o755)
	r := &atRead{mkTar(t, []entry{{name: "House/a.txt", body: "a", typ: tar.TypeReg}, {name: "House/b.txt", body: "b", typ: tar.TypeReg}}, false),
		block, func() { deletingFolder(t, filepath.Join(pool, "House")) }}
	sum, err := Extract(r, pool, inPlace(reviewNow))
	if err != nil || sum.Files != 1 || len(sum.Skipped) != 1 || !strings.HasPrefix(sum.Skipped[0], "House/a.txt: ") {
		t.Fatalf("%+v %v", sum, err)
	}
	if got := strings.Join(listTree(t, pool), ","); got != "House,House/b.txt" {
		t.Fatalf("%s", got)
	}
}

// A file system that makes files without a name, but gives them none: a server in
// between or a security module can give any reason.
func TestExtractInPlaceCannotName(t *testing.T) {
	orig := nameFile
	t.Cleanup(func() { nameFile = orig })
	for _, errno := range []syscall.Errno{syscall.EINVAL, syscall.ENOENT, syscall.EIO, syscall.EACCES, syscall.EPERM} {
		t.Run(errno.Error(), func(t *testing.T) {
			nameFile = func(*os.File, *os.Root, string) error { return &fs.PathError{Op: "name", Path: "x", Err: errno} }
			pool := t.TempDir()
			needUnnamed(t, pool)
			os.WriteFile(filepath.Join(pool, "a.txt"), []byte("current"), 0o644)
			sum, err := Extract(mkTar(t, []entry{{name: "a.txt", body: "new", typ: tar.TypeReg}, {name: "sub/b.txt", body: "b", typ: tar.TypeReg}}, false), pool, inPlace(reviewNow))
			if err != nil || sum.Files != 2 || sum.Replaced != 1 || len(sum.Skipped) != 0 {
				t.Fatalf("%+v %v", sum, err)
			}
			for rel, want := range map[string]string{"a.txt": "new", "sub/b.txt": "b", ".stversions/a~20261009-140000.txt": "current"} {
				if got := readFile(t, filepath.Join(pool, rel)); got != want {
					t.Errorf("%s: %q", rel, got)
				}
			}
			fi, err := os.Stat(filepath.Join(pool, "sub/b.txt"))
			if err != nil || fi.Mode().Perm() != 0o644 || !fi.ModTime().Equal(time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)) {
				t.Errorf("%v %v", fi, err)
			}
			if left := tmpNames(t, pool); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

// A full disk: the name alone is no reason to write the file once more, and
// writing it once more ends the restore like writing any other file.
func TestExtractInPlaceCannotNameFull(t *testing.T) {
	origName, origCopy := nameFile, copyContent
	t.Cleanup(func() { nameFile, copyContent = origName, origCopy })
	for _, errno := range []syscall.Errno{syscall.ENOSPC, syscall.EDQUOT} {
		for _, inCopy := range []bool{false, true} {
			copies := 0
			nameFile = func(*os.File, *os.Root, string) error {
				if inCopy {
					return syscall.EINVAL
				}
				return errno
			}
			copyContent = func(w io.Writer, r io.Reader) (int64, error) {
				if _, again := r.(*os.File); again {
					copies++
					return 0, errno
				}
				return origCopy(w, r)
			}
			pool := t.TempDir()
			needUnnamed(t, pool)
			sum, err := Extract(mkTar(t, []entry{{name: "a.txt", body: "new", typ: tar.TypeReg}}, false), pool, inPlace(reviewNow))
			if inCopy && (copies != 1 || !errors.Is(err, errno) || !strings.Contains(err.Error(), "the restore broke off in a.txt")) {
				t.Errorf("%v in the copy: %d copies, %v", errno, copies, err)
			}
			if !inCopy && (copies != 0 || err != nil || len(sum.SkippedEntries) != 1 || sum.SkippedEntries[0].Code != model.CodeDiskFull) {
				t.Errorf("%v at the name: %d copies, %+v %v", errno, copies, sum, err)
			}
			if got := listTree(t, pool); sum.Files != 0 || len(got) != 0 {
				t.Errorf("%v: %+v, left behind: %v", errno, sum, got)
			}
		}
	}
}

// The folder goes right before the file is made in it.
func TestExtractFolderGoesBeforeTheFile(t *testing.T) {
	pool := t.TempDir()
	needUnnamed(t, pool)
	orig := unnamed
	t.Cleanup(func() { unnamed = orig })
	calls := 0
	unnamed = func(r *os.Root, dir string, mode os.FileMode) (*os.File, error) {
		if calls++; calls == 1 {
			os.RemoveAll(filepath.Join(pool, "House"))
		}
		return orig(r, dir, mode)
	}
	sum, err := Extract(mkTar(t, []entry{{name: "House/sub/a.txt", body: "a", typ: tar.TypeReg}}, false), pool, inPlace(reviewNow))
	if err != nil || sum.Files != 1 || len(sum.Skipped) != 0 || calls != 2 || readFile(t, filepath.Join(pool, "House/sub/a.txt")) != "a" {
		t.Fatalf("%+v %v, %d calls", sum, err, calls)
	}
}

// Some file systems do not keep a file through a crash that was synced before it
// had a name, so all is synced once at the end.
func TestExtractInPlaceSyncsAtTheEnd(t *testing.T) {
	orig := syncAll
	t.Cleanup(func() { syncAll = orig })
	calls, answer := 0, error(nil)
	syncAll = func(*os.Root) error { calls++; return answer }
	es := []entry{{name: "a", body: "1", typ: tar.TypeReg}, {name: ".stfolder/x", body: "2", typ: tar.TypeReg}, {name: "b", body: "3", typ: tar.TypeReg}}
	run := func(opt ExtractOptions, truncate bool) (model.RestoreSummary, error) {
		t.Helper()
		calls = 0
		dir := t.TempDir()
		needUnnamed(t, dir)
		return Extract(mkTar(t, es, truncate), dir, opt)
	}
	if sum, err := run(inPlace(reviewNow), false); err != nil || sum.Files != 2 || len(sum.Skipped) != 1 || calls != 1 {
		t.Errorf("%+v %v, %d calls", sum, err, calls)
	}
	if _, err := run(inPlace(reviewNow), true); err == nil || calls != 1 {
		t.Errorf("broken off: %v, %d calls", err, calls)
	}
	if _, err := run(ExtractOptions{Now: reviewNow}, false); err != nil || calls != 0 {
		t.Errorf("to a new folder: %v, %d calls", err, calls)
	}
	answer = syscall.EIO
	if sum, err := run(inPlace(reviewNow), false); !errors.Is(err, syscall.EIO) || !strings.Contains(err.Error(), "the restore broke off") || sum.Files != 2 {
		t.Errorf("%+v %v", sum, err)
	}
}

// Until it is complete, a file has no name: a crash leaves nothing. Then it has
// its permissions and time, also in place of another one.
func TestExtractInPlaceUnnamed(t *testing.T) {
	pool := t.TempDir()
	needUnnamed(t, pool)
	os.WriteFile(filepath.Join(pool, "a.txt"), []byte("current"), 0o600)
	before := strings.Join(listTree(t, pool), ",")
	seen := ""
	r := &atRead{mkTar(t, []entry{{name: "a.txt", body: "new", typ: tar.TypeReg}}, false), block + 1, func() { seen = strings.Join(listTree(t, pool), ",") }}
	sum, err := Extract(r, pool, inPlace(reviewNow))
	if err != nil || sum.Files != 1 || sum.Replaced != 1 || seen != before {
		t.Fatalf("%+v %v, seen %q", sum, err, seen)
	}
	fi, err := os.Stat(filepath.Join(pool, "a.txt"))
	if err != nil || fi.Mode().Perm() != 0o644 || !fi.ModTime().Equal(time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)) || readFile(t, filepath.Join(pool, "a.txt")) != "new" {
		t.Errorf("%v %v", fi, err)
	}
	if left := tmpNames(t, pool); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// The folder went and a link has its name now: nothing is written through it.
func TestExtractFolderBecomesLink(t *testing.T) {
	pool, other := t.TempDir(), t.TempDir()
	needUnnamed(t, pool)
	os.Mkdir(filepath.Join(pool, "House"), 0o755)
	os.Mkdir(filepath.Join(pool, "Other"), 0o755)
	for _, target := range []string{other, "Other"} {
		os.RemoveAll(filepath.Join(pool, "House"))
		os.Mkdir(filepath.Join(pool, "House"), 0o755)
		r := &atRead{mkTar(t, []entry{{name: "House/a.txt", body: "a", typ: tar.TypeReg}, {name: "House/b.txt", body: "b", typ: tar.TypeReg}}, false), 3 * block, // while b.txt is written
			func() {
				os.RemoveAll(filepath.Join(pool, "House"))
				os.Symlink(target, filepath.Join(pool, "House"))
			}}
		sum, err := Extract(r, pool, inPlace(reviewNow))
		if err != nil || sum.Files != 1 || len(sum.Skipped) != 1 || !strings.HasPrefix(sum.Skipped[0], "House/b.txt: ") {
			t.Fatalf("%+v %v", sum, err)
		}
	}
	if got := append(listTree(t, other), listTree(t, filepath.Join(pool, "Other"))...); len(got) != 0 {
		t.Fatalf("written through a link: %v", got)
	}
}
