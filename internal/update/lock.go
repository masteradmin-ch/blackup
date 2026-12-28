package update

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ErrRunning: another update of this installation is running.
var ErrRunning = errors.New("another update is already running")

// Lock makes sure that only one update runs. The kernel releases it when the
// process ends, however it ends.
func Lock(stateDir string) (release func(), err error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(stateDir, "update.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrRunning
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return func() { f.Close() }, nil
}

var errOlder = errors.New("the latest release is older")

// allowed refuses anything but a newer release.
func allowed(current, target string) error {
	c, ok := Parse(current)
	if !ok {
		return fmt.Errorf("this is a development build (%s), it is not updated", current)
	}
	t, ok := Parse(target)
	switch {
	case !ok:
		return fmt.Errorf("%q is not a release", target)
	case t.Compare(c) == 0:
		return fmt.Errorf("%s is already installed", t)
	case t.Compare(c) < 0:
		return fmt.Errorf("%w: %s, installed is %s", errOlder, t, c)
	}
	return nil
}
