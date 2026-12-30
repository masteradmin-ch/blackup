package versions

import (
	"io/fs"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// The entry has its whole path; the reason need not repeat a very long one.
func TestReasonsShortenPaths(t *testing.T) {
	long := strings.Repeat("ordner-ä/", 400) + "file.txt"
	for name, err := range map[string]error{
		"path": &fs.PathError{Op: "openat", Path: long, Err: syscall.EACCES},
		"link": &os.LinkError{Op: "renameat", Old: long, New: long, Err: syscall.EACCES},
	} {
		why := because(err)
		if len(why.text) > 700 || !strings.Contains(why.text, "file.txt: permission denied") || !strings.Contains(why.text, "…") || why.code != model.SkipNoPermission {
			t.Errorf("%s: %q", name, why.text)
		}
		if e := refusal("x", why); e.Text != why.text { // nothing cut in the middle of a character
			t.Errorf("%s: %q", name, e.Text)
		}
	}
	if why := because(&fs.PathError{Op: "openat", Path: "a/b", Err: syscall.EACCES}); why.text != "openat a/b: permission denied" {
		t.Errorf("%q", why.text)
	}
	r := newRules(ExtractOptions{}, func(string) (fs.FileMode, error) { return 0, nil }, nil)
	if why, err := r.parents(strings.Repeat("a", 3000)); err != nil || why.code != model.SkipBelow || len(why.text) > 400 {
		t.Errorf("%q %v", why.text, err)
	}
}
