//go:build !windows

package minerrpc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManifestRejectsWorldReadableUnixMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), ManifestName)
	if err := Write(path, testManifest(t)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("accepted public capability file")
	}
}
