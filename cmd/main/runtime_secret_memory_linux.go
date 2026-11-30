//go:build linux

package main

import "dex/utils"

func hardenRuntimeSecretMemory() error { return utils.HardenSecretMemory() }
