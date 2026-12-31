package versions

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"

	"github.com/masteradmin-ch/blackup/internal/realdir"
)

// openFolders looks entries up in the order of a list, in which those of a
// folder are near each other: the folders on the way to the last one stay open,
// so not every path is walked from the top. It goes through real folders only.
type openFolders struct {
	root *os.Root
	open []openedFolder // each in the one before
}

type openedFolder struct {
	path string
	root *os.Root
}

func (o *openFolders) close() { o.closeFrom(0) }

func (o *openFolders) closeFrom(n int) {
	for _, f := range o.open[n:] {
		f.root.Close()
	}
	o.open = o.open[:n]
}

// folder is the folder dir ("." is the top); close ends its use, and so does
// the next call.
func (o *openFolders) folder(dir string) (*os.Root, error) {
	keep := 0
	for keep < len(o.open) && (dir == o.open[keep].path || strings.HasPrefix(dir, o.open[keep].path+"/")) {
		keep++
	}
	o.closeFrom(keep)
	at, done := o.root, ""
	if keep > 0 {
		at, done = o.open[keep-1].root, o.open[keep-1].path
	}
	if dir == "." || dir == done {
		return at, nil
	}
	for seg := range strings.SplitSeq(strings.TrimPrefix(strings.TrimPrefix(dir, done), "/"), "/") {
		next, err := realdir.Enter(at, seg)
		if errors.Is(err, realdir.ErrNoFolder) {
			return nil, syscall.ENOTDIR
		}
		if err != nil {
			return nil, err
		}
		at, done = next, path.Join(done, seg)
		o.open = append(o.open, openedFolder{done, next})
	}
	return at, nil
}

// lstat says what is at rel; readlink reads it if it is a link.
func (o *openFolders) lstat(rel string) (fi fs.FileInfo, readlink func() (string, error), err error) {
	at, err := o.folder(path.Dir(rel))
	if err != nil {
		return nil, nil, err
	}
	name := path.Base(rel)
	fi, err = at.Lstat(name)
	return fi, func() (string, error) { return at.Readlink(name) }, err
}

// has looks for what has the name of it, and whether that is the same version
// already.
func (o *openFolders) has(it item) (fi fs.FileInfo, same bool, err error) {
	fi, readlink, err := o.lstat(it.path)
	return fi, err == nil && it.is(fi, readlink), err
}
