//go:build !windows

package minerrpc

import (
	"fmt"
	"os"
)

func protectPath(path string, directory bool) error {
	mode := os.FileMode(0600)
	if directory {
		mode = 0700
	}
	return os.Chmod(path, mode)
}
func checkPrivateFile(path string, info os.FileInfo) error {
	if info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("miner CLI configuration must have mode 0600")
	}
	return nil
}
