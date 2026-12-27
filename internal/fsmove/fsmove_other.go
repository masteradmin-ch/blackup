//go:build !linux

package fsmove

import (
	"fmt"
	"os"
)

// rename has no RENAME_NOREPLACE outside Linux: callers use their fallback.
func rename(_ *os.File, _ string, _ *os.File, _, src, dst string) error {
	return fmt.Errorf("move %s to %s: %w", src, dst, ErrUnsupported)
}
