package pool

import (
	"os"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/invite"
)

// testDevice returns a valid, deterministic Syncthing device ID.
func testDevice(n byte) string {
	var b [32]byte
	b[0] = n
	return invite.DeviceIDFromBytes(b)
}

// fakeClock is a controllable time source for tests.
type fakeClock struct{ t time.Time }

func newClock() *fakeClock                   { return &fakeClock{t: time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)} }
func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

// skipIfRoot skips tests that rely on permission bits: root ignores them.
func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permission bits do not apply to root")
	}
}
