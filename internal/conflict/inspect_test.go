package conflict

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

const cp = "d/a.sync-conflict-20260101-120000-ABCDEFG.txt"

func newRoot(t *testing.T, files map[string]string) *os.Root {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	if err := root.MkdirAll("d", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := root.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

var members = map[string]string{"ABCDEFG-1234567-8901234-5678901-2345678-9012345-6789012-3456789": "laptop"}

func TestListStatOnly(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy!"})
	mt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(root.Name()+"/"+cp, mt, mt); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("a.txt", "d/b.sync-conflict-20260101-120000-ABCDEFG.txt"); err != nil {
		t.Fatal(err)
	}
	items := List(root, []string{cp, "d/b.sync-conflict-20260101-120000-ABCDEFG.txt"}, members)
	if len(items) != 2 {
		t.Fatalf("items %v", items)
	}
	a := items[0]
	if a.Path != cp || a.CurrentPath != "d/a.txt" || a.Origin != "laptop" || !a.Regular {
		t.Fatalf("item %+v", a)
	}
	if !a.Copy.Exists || a.Copy.Size != 5 || !a.Copy.MTime.Equal(mt) || !a.Current.Exists || a.Current.Size != 3 {
		t.Fatalf("sides %+v", a)
	}
	b := items[1]
	if b.Regular || !b.Copy.Exists || b.Current.Exists {
		t.Fatalf("symlink item %+v", b)
	}
}

func TestListSkipsVanishedAndInvalid(t *testing.T) {
	root := newRoot(t, map[string]string{cp: "x"})
	got := List(root, []string{"d/gone.sync-conflict-20260101-120000-ABCDEFG.txt", "d/plain.txt", cp, "../x.sync-conflict-20260101-120000-ABCDEFG"}, nil)
	if len(got) != 1 || got[0].Path != cp || got[0].Origin != "ABCDEFG" {
		t.Fatalf("got %+v", got)
	}
}

func TestShowTextDiff(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "a\nb\nc\n", cp: "a\nB\nc\n"})
	v, err := Show(context.Background(), root, cp, members)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Text || v.Item.Path != cp || v.Item.Origin != "laptop" {
		t.Fatalf("view %+v", v)
	}
	if got := strings.Join(render(v.Lines), "|"); got != "@@ -1,3 +1,3 @@| a|-b|+B| c" {
		t.Fatalf("got %q", got)
	}
}

func TestShowMissingCurrent(t *testing.T) {
	root := newRoot(t, map[string]string{cp: "x\ny\n"})
	v, err := Show(context.Background(), root, cp, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Text || v.Item.Current.Exists {
		t.Fatalf("view %+v", v)
	}
	if got := strings.Join(render(v.Lines), "|"); got != "@@ -0,0 +1,2 @@|+x|+y" {
		t.Fatalf("got %q", got)
	}
}

func TestShowBinary(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "text\n", cp: "bi\x00nary"})
	v, err := Show(context.Background(), root, cp, nil)
	if err != nil || v.Text || len(v.Lines) != 0 {
		t.Fatalf("view %+v err %v", v, err)
	}
	root = newRoot(t, map[string]string{"d/a.txt": "ok\n", cp: "bad\xff\xfe"})
	if v, err = Show(context.Background(), root, cp, nil); err != nil || v.Text {
		t.Fatalf("invalid utf8: %+v %v", v, err)
	}
}

func TestShowTooBig(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "x\n", cp: strings.Repeat("a", TextLimit+1)})
	v, err := Show(context.Background(), root, cp, nil)
	if err != nil || v.Text || len(v.Lines) != 0 {
		t.Fatalf("view %+v err %v", v, err)
	}
	if v.Item.Copy.Size != TextLimit+1 || !v.TooLarge {
		t.Fatalf("size %d too large %v", v.Item.Copy.Size, v.TooLarge)
	}
	// exactly the limit is still text
	root = newRoot(t, map[string]string{"d/a.txt": "x\n", cp: strings.Repeat("a", TextLimit)})
	if v, err = Show(context.Background(), root, cp, nil); err != nil || !v.Text {
		t.Fatalf("at limit: %+v %v", v, err)
	}
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func TestReadTextReadsAtMostLimitPlusOne(t *testing.T) {
	cr := &countingReader{r: bytes.NewReader(make([]byte, 5*TextLimit))}
	data, tooBig, err := readText(cr)
	if err != nil || !tooBig || cr.n > TextLimit+1 || len(data) != TextLimit+1 {
		t.Fatalf("n=%d len=%d tooBig=%v err=%v", cr.n, len(data), tooBig, err)
	}
}

func TestShowErrors(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "x", cp: "y"})
	if _, err := Show(context.Background(), root, "d/a.txt", nil); model.KindOf(err) != model.KindUsage {
		t.Fatalf("non-copy: %v", err)
	}
	if _, err := Show(context.Background(), root, "d/n.sync-conflict-20260101-120000-ABCDEFG.txt", nil); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("missing: %v", err)
	}
	// the path is cleaned and checked like resolve's (usage, not internal)
	for _, p := range []string{"../x.sync-conflict-20260101-120000-ABCDEFG", "/x.sync-conflict-20260101-120000-ABCDEFG",
		".stversions/x.sync-conflict-20260101-120000-ABCDEFG", ".stfolder/x.sync-conflict-20260101-120000-ABCDEFG"} {
		if _, err := Show(context.Background(), root, p, nil); model.KindOf(err) != model.KindUsage {
			t.Fatalf("%s: %v (kind %q)", p, err, model.KindOf(err))
		}
	}
	if v, err := Show(context.Background(), root, "./"+cp, nil); err != nil || v.Item.Path != cp {
		t.Fatalf("unclean path: %+v %v", v, err)
	}
}

func TestShowNonRegularCopy(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "x"})
	if err := root.Symlink("/etc/passwd", cp); err != nil {
		t.Fatal(err)
	}
	v, err := Show(context.Background(), root, cp, nil)
	if err != nil || v.Text || v.Item.Regular || len(v.Lines) != 0 {
		t.Fatalf("view %+v err %v", v, err)
	}
}

// Security I1: copies of Syncthing's own files are never listed or shown.
func TestListAndShowSkipInternal(t *testing.T) {
	st := ".stignore.sync-conflict-20261101-120000-ABCDEFG"
	tmp := ".syncthing.a.tmp.sync-conflict-20261101-120000-ABCDEFG"
	root := newRoot(t, map[string]string{".stignore": "x\n", st: "*\n", tmp: "t", cp: "c"})
	if got := List(root, []string{st, tmp, cp}, nil); len(got) != 1 || got[0].Path != cp {
		t.Fatalf("list %+v", got)
	}
	for _, p := range []string{st, tmp} {
		if _, err := Show(context.Background(), root, p, nil); model.KindOf(err) != model.KindUsage {
			t.Fatalf("show %s: %v", p, err)
		}
	}
}

// M5/(f): a side swapped for a FIFO or a symlink after the listing is not
// opened through: no blocking, no following.
func TestReadSideRefusesFIFOAndSymlink(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "secret\n"})
	if err := syscall.Mkfifo(root.Name()+"/d/fifo", 0o644); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("a.txt", "d/link"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"d/fifo", "d/link"} {
		done := make(chan struct{})
		var ok bool
		var err error
		go func() {
			defer close(done)
			_, ok, _, err = readSide(root, p, true)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: readSide blocks", p)
		}
		if ok || err != nil {
			t.Fatalf("%s: ok %v err %v", p, ok, err)
		}
	}
}

// M6: a side with more lines than maxDiffLines is too large to diff, so a
// diff request never builds an answer of a million lines.
func TestShowTooManyLines(t *testing.T) {
	many := strings.Repeat("x\n", maxDiffLines+1)
	root := newRoot(t, map[string]string{"d/a.txt": "x\n", cp: many})
	v, err := Show(context.Background(), root, cp, nil)
	if err != nil || v.Text || !v.TooLarge || len(v.Lines) != 0 {
		t.Fatalf("view text=%v tooLarge=%v lines=%d err %v", v.Text, v.TooLarge, len(v.Lines), err)
	}
	root = newRoot(t, map[string]string{"d/a.txt": "y\n", cp: strings.Repeat("x\n", maxDiffLines)})
	if v, err = Show(context.Background(), root, cp, nil); err != nil || !v.Text {
		t.Fatalf("at the line limit: text=%v err %v", v.Text, err)
	}
}

func TestShowIdentical(t *testing.T) {
	big := strings.Repeat("a\x00", TextLimit) // binary and over the text limit
	for name, tc := range map[string]struct {
		current, copy string
		want          bool
	}{
		"text":             {"a\n", "a\n", true},
		"empty":            {"", "", true},
		"big binary":       {big, big, true},
		"last byte":        {big, big[:len(big)-1] + "x", false},
		"other size":       {"a", "ab", false},
		"same size, other": {"ab", "ba", false},
	} {
		t.Run(name, func(t *testing.T) {
			v, err := Show(context.Background(), newRoot(t, map[string]string{"d/a.txt": tc.current, cp: tc.copy}), cp, nil)
			if err != nil || v.Identical != tc.want {
				t.Fatalf("identical %v, want %v (%v)", v.Identical, tc.want, err)
			}
		})
	}
	// an empty copy of a deleted file is not identical to it
	if v, err := Show(context.Background(), newRoot(t, map[string]string{cp: ""}), cp, nil); err != nil || v.Identical {
		t.Fatalf("missing current: %+v %v", v, err)
	}
	// the file in use is a symlink of the copy's size to a file with the copy's
	// content: not followed
	link := newRoot(t, map[string]string{"d/b.txt": "b.txt", cp: "b.txt"})
	if err := link.Symlink("b.txt", "d/a.txt"); err != nil {
		t.Fatal(err)
	}
	if v, err := Show(context.Background(), link, cp, nil); err != nil || v.Item.Current.Size != v.Item.Copy.Size || v.Identical {
		t.Fatalf("symlink in use: %+v %v", v, err)
	}
	// nor is a symlink as the copy
	root := newRoot(t, map[string]string{"d/a.txt": "x", "d/b.txt": "x"})
	if err := root.Symlink("b.txt", cp); err != nil {
		t.Fatal(err)
	}
	if v, err := Show(context.Background(), root, cp, nil); err != nil || v.Identical {
		t.Fatalf("symlink: %+v %v", v, err)
	}
}

func TestShowStopsComparingWhenCancelled(t *testing.T) {
	big := strings.Repeat("a", 4*TextLimit)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Show(ctx, newRoot(t, map[string]string{"d/a.txt": big, cp: big}), cp, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want canceled", err)
	}
}

// Comparing huge files must not cost the view itself.
func TestShowGivesUpComparing(t *testing.T) {
	old := compareTimeout
	compareTimeout = 0
	t.Cleanup(func() { compareTimeout = old })
	big := strings.Repeat("a", 4*TextLimit)
	v, err := Show(context.Background(), newRoot(t, map[string]string{"d/a.txt": big, cp: big}), cp, nil)
	if err != nil || v.Identical || !v.TooLarge {
		t.Fatalf("%+v %v", v, err)
	}
}
