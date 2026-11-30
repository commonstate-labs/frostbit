//go:build windows

package main

import (
	"golang.org/x/sys/windows"
	"os"
)

func duplicateLifecycleTestFD(f *os.File) (int, error) {
	var handle windows.Handle
	process := windows.CurrentProcess()
	err := windows.DuplicateHandle(process, windows.Handle(f.Fd()), process, &handle, 0, false, windows.DUPLICATE_SAME_ACCESS)
	return int(handle), err
}
