//go:build !linux

package realdir

import "os"

// mountID: only Linux has one.
func mountID(*os.Root, string) (uint64, bool, error) { return 0, false, nil }
