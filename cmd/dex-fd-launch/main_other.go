//go:build !linux

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "dex-fd-launch requires Linux (SO_PEERCRED, pipe2, execve)")
	os.Exit(1)
}
