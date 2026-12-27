//go:build !linux

package borg

import "syscall"

func sysProcAttr() *syscall.SysProcAttr { return nil }
