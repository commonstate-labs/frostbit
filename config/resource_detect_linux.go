//go:build linux

package config

import (
	"os"
	"runtime/debug"
	"syscall"
)

func detectSystemMemoryBytes() (uint64, string) {
	var hostMem uint64
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		hostMem = parseLinuxMemTotal(raw)
	}
	var cgroupMem uint64
	var cgroupSource string
	if cgRaw, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		cgroupMem, cgroupSource = detectCgroupMemoryLimitFromFS("/sys/fs/cgroup", cgRaw, hostMem, os.ReadFile)
	}
	return selectEffectiveMemory(hostMem, cgroupMem, cgroupSource, debug.SetMemoryLimit(-1))
}

func detectNoFileLimit() uint64 {
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err != nil {
		return 0
	}
	return rl.Cur
}
