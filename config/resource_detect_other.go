//go:build !linux

package config

import "runtime/debug"

func detectSystemMemoryBytes() (uint64, string) {
	return selectEffectiveMemory(0, 0, "", debug.SetMemoryLimit(-1))
}

func detectNoFileLimit() uint64 {
	return 0
}
