//go:build windows

package main

import "syscall"

func dupHandleForOwnershipTransfer(fd uintptr) (uintptr, error) {
	p, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, err
	}
	var dup syscall.Handle
	err = syscall.DuplicateHandle(p, syscall.Handle(fd), p, &dup, 0, false, syscall.DUPLICATE_SAME_ACCESS)
	return uintptr(dup), err
}
