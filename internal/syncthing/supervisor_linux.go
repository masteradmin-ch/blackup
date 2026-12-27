//go:build linux

package syncthing

import "syscall"

// sysProcAttr makes the kernel kill Syncthing if the daemon dies.
// Pdeathsig is delivered per calling OS thread, not per process; this is
// still safe here because blackup never pins the caller to an OS thread
// with runtime.LockOSThread.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
