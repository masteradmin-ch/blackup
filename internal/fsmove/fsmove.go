// Package fsmove moves files inside an os.Root without ever replacing an
// existing target.
package fsmove

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"syscall"
)

// ErrUnsupported means the kernel or file system cannot rename without
// replacing (renameat2 with RENAME_NOREPLACE); the caller falls back to its
// own way of moving. Nothing was moved.
var ErrUnsupported = errors.New("rename without replacing is not supported here")

// NoReplace renames src to dst, both clean slash-separated paths below root,
// in one step that fails with an error matching fs.ErrExist if dst exists
// (also as a dangling symlink). The parent folders are opened through root,
// so symlinked parents inside the root are followed and escapes are refused
// exactly as by root's own calls; they are then pinned by fd, and only the
// final names are passed to the kernel, which follows no symlink there (a
// symlink src moves as the link). On an error nothing was moved; an error
// matching ErrUnsupported means the caller should use its fallback.
func NoReplace(root *os.Root, src, dst string) error { return NoReplaceTo(root, src, root, dst) }

// NoReplaceTo is NoReplace from one root to another: src is a path below from,
// dst one below to.
func NoReplaceTo(from *os.Root, src string, to *os.Root, dst string) error {
	if err := checkName(src); err != nil {
		return err
	}
	if err := checkName(dst); err != nil {
		return err
	}
	sd, err := openDir(from, path.Dir(src))
	if err != nil {
		return err
	}
	defer sd.Close()
	dd, err := openDir(to, path.Dir(dst))
	if err != nil {
		return err
	}
	defer dd.Close()
	return rename(sd, path.Base(src), dd, path.Base(dst), src, dst)
}

// checkName accepts a clean relative path whose last name is a real name.
func checkName(p string) error {
	b := path.Base(p)
	if p == "" || path.IsAbs(p) || path.Clean(p) != p || b == "." || b == ".." || b == "/" {
		return &fs.PathError{Op: "move", Path: p, Err: fs.ErrInvalid}
	}
	return nil
}

// openDir opens dir through root and makes sure it is a folder.
func openDir(root *os.Root, dir string) (*os.File, error) {
	f, err := root.Open(dir)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.IsDir() {
		err = &fs.PathError{Op: "move", Path: dir, Err: syscall.ENOTDIR}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
