//go:build !windows

package main

import (
	"os"
	"syscall"
)

func duplicateLifecycleTestFD(f *os.File) (int, error) { return syscall.Dup(int(f.Fd())) }
