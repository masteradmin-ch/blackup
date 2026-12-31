package pool

import (
	"time"

	"golang.org/x/sys/unix"
)

// sinceBoot is the time since the start of the device, sleep included.
func sinceBoot() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0 // every Linux that Go runs on has it; without it nothing is deleted
	}
	return time.Duration(ts.Nano())
}
