//go:build !linux

package pool

import "time"

var processStart = time.Now()

// sinceBoot leaves sleep out here, so that sets are kept longer.
func sinceBoot() time.Duration { return time.Since(processStart) }
