package fsmove

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// renameat2 is a test seam.
var renameat2 = unix.Renameat2

// rename calls renameat2(RENAME_NOREPLACE) on the two folder fds. The
// deferred Close in NoReplace keeps both files alive across the call; Fd
// switches them to blocking mode, which does not matter for folders.
func rename(sd *os.File, sb string, dd *os.File, db, src, dst string) error {
	err := renameat2(int(sd.Fd()), sb, int(dd.Fd()), db, unix.RENAME_NOREPLACE)
	var errno unix.Errno
	switch {
	case err == nil:
		return nil
	case errors.As(err, &errno) && (errno == unix.EINVAL || errno == unix.ENOSYS || errno == unix.EOPNOTSUPP):
		return fmt.Errorf("move %s to %s: %w (%w)", src, dst, ErrUnsupported, err)
	default:
		// EEXIST stays an Errno, which matches fs.ErrExist.
		return &fs.PathError{Op: "move", Path: src + " -> " + dst, Err: err}
	}
}
