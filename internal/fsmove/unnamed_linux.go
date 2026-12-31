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

// syncfs is a test seam.
var syncfs = unix.Syncfs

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
	err = unix.Linkat(unix.AT_FDCWD, procPath(f), int(d.Fd()), path.Base(dst), unix.AT_SYMLINK_FOLLOW)
	if err != nil {
		return &fs.PathError{Op: "name", Path: dst, Err: err}
	}
	return nil
}

func syncAll(root *os.Root) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	err = syncfs(int(d.Fd()))
	if err == nil || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) {
		return nil
	}
	return &fs.PathError{Op: "syncfs", Path: root.Name(), Err: err}
}
