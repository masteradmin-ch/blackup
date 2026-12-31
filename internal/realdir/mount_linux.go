package realdir

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// statx is a test seam.
var statx = unix.Statx

// mountID is the ID of the mount that name in at is on; ok is false if the kernel
// does not give it (before 5.8).
func mountID(at *os.Root, name string) (id uint64, ok bool, err error) {
	f, err := at.Open(".")
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	var st unix.Statx_t
	err = statx(int(f.Fd()), name, unix.AT_SYMLINK_NOFOLLOW|unix.AT_NO_AUTOMOUNT, unix.STATX_MNT_ID, &st)
	switch {
	case errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM): // EPERM: a container's filter
		return 0, false, nil
	case err != nil:
		return 0, false, &fs.PathError{Op: "statx", Path: name, Err: err}
	}
	return st.Mnt_id, st.Mask&unix.STATX_MNT_ID != 0, nil
}
