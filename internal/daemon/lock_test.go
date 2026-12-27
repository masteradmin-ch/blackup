package daemon

import (
	"errors"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/api"
)

// TestAcquireLockRejectsSecondHolder covers minor finding 10: two daemons
// for the same BLACKUP_HOME must not both proceed past the lock, even though
// the unix-socket "is anyone listening" check on its own is not atomic.
func TestAcquireLockRejectsSecondHolder(t *testing.T) {
	dir := t.TempDir()
	release1, err := acquireLock(dir)
	if err != nil {
		t.Fatalf("first acquireLock: %v", err)
	}
	if _, err := acquireLock(dir); !errors.Is(err, api.ErrDaemonRunning) {
		t.Fatalf("second acquireLock = %v, want api.ErrDaemonRunning", err)
	}
	release1()
	release2, err := acquireLock(dir)
	if err != nil {
		t.Fatalf("acquireLock after release: %v", err)
	}
	release2()
}
