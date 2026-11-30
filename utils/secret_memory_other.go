//go:build !linux

package utils

func HardenSecretMemory() error { return nil }
