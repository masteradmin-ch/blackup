//go:build linux

package notify

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// StatDisk reports the space of the filesystem path lives on. Its ID is the
// filesystem's mount point (the topmost directory above path on the same
// device), so the alarm key "disk:<ID>" is a path that stays the same across
// reboots and pools added later.
func StatDisk(path string) (Disk, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return Disk{}, err
	}
	if real, err = filepath.Abs(real); err != nil {
		return Disk{}, err
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(real, &st); err != nil {
		return Disk{}, err
	}
	id, err := mountPoint(real)
	if err != nil {
		return Disk{}, err
	}
	bs := uint64(st.Bsize)
	return Disk{Free: uint64(st.Bavail) * bs, Total: uint64(st.Blocks) * bs, ID: id}, nil
}

func deviceOf(p string) (uint64, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return 0, err
	}
	sys, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, errors.New("no device number for " + p)
	}
	return uint64(sys.Dev), nil // Dev is not uint64 on every platform
}

// mountPoint walks up from the absolute path p while the parent is on the
// same device.
func mountPoint(p string) (string, error) {
	dev, err := deviceOf(p)
	if err != nil {
		return "", err
	}
	for {
		parent := filepath.Dir(p)
		if parent == p {
			return p, nil
		}
		if pd, err := deviceOf(parent); err != nil || pd != dev {
			return p, nil
		}
		p = parent
	}
}
