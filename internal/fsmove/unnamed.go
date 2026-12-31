package fsmove

import (
	"errors"
	"os"
	"time"
)

// ErrNoUnnamed means that a file without a name cannot be made here; the caller
// falls back to a file with a temporary name. Name can fail for other reasons.
var ErrNoUnnamed = errors.New("files without a name are not supported here")

// Unnamed makes a file in the folder dir below root that has no name yet, so that
// nobody else can find or delete it. If it is closed without Name, or after a
// crash, nothing of it is left. dir is opened through root like in NoReplace.
func Unnamed(root *os.Root, dir string, perm os.FileMode) (*os.File, error) {
	return unnamed(root, dir, perm)
}

// Name gives a file from Unnamed its name dst below root, in one step that fails
// with an error matching fs.ErrExist if dst exists (also as a dangling symlink).
// It works once.
func Name(f *os.File, root *os.Root, dst string) error {
	if err := checkName(dst); err != nil {
		return err
	}
	return name(f, root, dst)
}

// SetTime sets the changed time of a file from Unnamed.
func SetTime(f *os.File, t time.Time) error { return os.Chtimes(procPath(f), t, t) }

// SyncAll writes everything on the file system of root to the disk, where the
// kernel can. Some file systems (older btrfs) do not keep a file
// from Unnamed through a crash that was synced only before it got its name.
func SyncAll(root *os.Root) error { return syncAll(root) }
