package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/masteradmin-ch/blackup/internal/api"
)

const lockFileName = "daemon.lock"

// acquireLock takes a non-blocking exclusive flock on <stateDir>/daemon.lock,
// held for the life of the process (until release is called). Without it,
// two daemons started at the same instant for the same BLACKUP_HOME could
// both pass api.Listen's "is anyone listening" check, since dialing the
// socket, removing a dead leftover and listening again is not atomic; both
// would then drive the same Syncthing home and ledger. The lock closes that
// window and is taken before the socket check for exactly that reason.
//
// A stale lock file left by a crashed daemon is harmless: flock is released
// automatically when the holding process exits or closes the fd, regardless
// of whether it removed the file.
func acquireLock(stateDir string) (release func(), err error) {
	path := filepath.Join(stateDir, lockFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, api.ErrDaemonRunning
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
