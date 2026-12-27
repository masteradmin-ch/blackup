//go:build linux

package borg

import "syscall"

// Pdeathsig fires when the OS thread that forked borg exits, not only when
// the process does (golang/go#27505); run keeps its goroutine locked to that
// thread from Start to Wait.
//
// sysProcAttr makes the kernel interrupt borg if the daemon dies, so borg
// writes no further and releases its lock (spike P11).
func sysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Pdeathsig: syscall.SIGINT} }
