//go:build !windows

package main

import "syscall"

func dupHandleForOwnershipTransfer(fd uintptr) (uintptr, error) {
	dup, err := syscall.Dup(int(fd))
	return uintptr(dup), err
}
