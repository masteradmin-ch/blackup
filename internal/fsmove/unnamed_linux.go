package fsmove

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strconv"

	"golang.org/x/sys/unix"
)

// linkat is a test seam.
var linkat = unix.Linkat

// procPath leads to the open file itself, whatever its name is.
func procPath(f *os.File) string { return "/proc/self/fd/" + strconv.Itoa(int(f.Fd())) }

func unnamed(root *os.Root, dir string, perm os.FileMode) (*os.File, error) {
	f, err := root.OpenFile(dir, unix.O_TMPFILE|os.O_RDWR, perm)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoUnnamed, err)
	}
	// Without /proc it could never get a name.
	there, err := os.Stat(procPath(f))
	if err == nil {
		var fi fs.FileInfo
		if fi, err = f.Stat(); err == nil && !os.SameFile(there, fi) {
			err = errors.New("/proc shows another file")
		}
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("%w: %w", ErrNoUnnamed, err)
	}
	return f, nil
}

func name(f *os.File, root *os.Root, dst string) error {
	d, err := openDir(root, path.Dir(dst))
	if err != nil {
		return err
	}
	defer d.Close()
	err = linkat(unix.AT_FDCWD, procPath(f), int(d.Fd()), path.Base(dst), unix.AT_SYMLINK_FOLLOW)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EPERM) || errors.Is(err, unix.EXDEV) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOSYS):
		return fmt.Errorf("name %s: %w (%w)", dst, ErrNoUnnamed, err)
	}
	return &fs.PathError{Op: "name", Path: dst, Err: err}
}
