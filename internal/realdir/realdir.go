// Package realdir opens folders inside an os.Root by going only through real
// folders. os.Root alone follows a link as long as it stays inside.
package realdir

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
)

// ErrNoFolder is for a link or a file where a folder should be. From Open it
// comes in an *fs.PathError with the path below root.
var ErrNoFolder = errors.New("not a folder")

// Missing says what Open does where a folder is missing.
type Missing int

const (
	Fail Missing = iota // with an error matching fs.ErrNotExist
	Last                // open the last folder that is there
	Make                // make it
)

// Open opens the folder dir, a clean path below root. With Make the missing
// folders get mode, and made lists them, deepest first; after an error none of
// them is left.
func Open(root *os.Root, dir string, missing Missing, mode fs.FileMode) (at *os.Root, made []string, err error) {
	if at, err = root.OpenRoot("."); err != nil || dir == "." {
		return at, nil, err
	}
	p := ""
	for seg := range strings.SplitSeq(dir, "/") {
		p = path.Join(p, seg)
		next, err := Enter(at, seg)
		if missing != Fail && errors.Is(err, fs.ErrNotExist) {
			if missing == Last {
				return at, nil, nil
			}
			if err = at.Mkdir(seg, mode); err == nil {
				made = append([]string{p}, made...)
			}
			if err == nil || errors.Is(err, fs.ErrExist) {
				next, err = Enter(at, seg)
			}
		}
		at.Close()
		if err != nil {
			Remove(root, made)
			if errors.Is(err, ErrNoFolder) {
				err = &fs.PathError{Op: "open", Path: p, Err: err}
			}
			return nil, nil, err
		}
		at = next
	}
	return at, made, nil
}

// Enter opens the folder name in at, which must not be a link.
func Enter(at *os.Root, name string) (*os.Root, error) {
	named, err := at.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !named.IsDir() {
		return nil, ErrNoFolder
	}
	next, err := at.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	// It may have been replaced by a link in between.
	if opened, err := next.Stat("."); err != nil || !os.SameFile(named, opened) {
		next.Close()
		return nil, errors.Join(ErrNoFolder, err)
	}
	return next, nil
}

// Remove removes folders made earlier, as far as they are empty.
func Remove(root *os.Root, dirs []string) {
	for _, d := range dirs {
		_ = root.Remove(d)
	}
}

// SameMount reports whether name in the folder at is on the same mounted file
// system as the folder b, so that a rename between them can work. A folder of
// the same file system that is mounted there (a bind mount) has the same device
// number, only the ID of the mount tells; where the kernel does not give it, the
// device decides.
func SameMount(at *os.Root, name string, b *os.Root) (bool, error) {
	x, err := at.Lstat(name)
	if err != nil {
		return false, err
	}
	y, err := b.Stat(".")
	if err != nil {
		return false, err
	}
	sx, okX := x.Sys().(*syscall.Stat_t)
	sy, okY := y.Sys().(*syscall.Stat_t)
	if okX && okY && sx.Dev != sy.Dev {
		return false, nil
	}
	mx, okX, err := mountID(at, name)
	if err != nil {
		return false, err
	}
	my, okY, err := mountID(b, ".")
	if err != nil {
		return false, err
	}
	return !okX || !okY || mx == my, nil
}
