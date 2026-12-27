//go:build !linux

package syncthing

import "syscall"

// sysProcAttr has no extra death-signal support on non-Linux platforms.
func sysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{} }
