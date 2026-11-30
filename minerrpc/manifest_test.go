package minerrpc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testManifest(t *testing.T) Manifest {
	return Manifest{SchemaVersion: 1, NodeURL: "http://127.0.0.1:12345", Address: "0x" + strings.Repeat("1", 40), ChainID: 1, Endpoint: "192.0.2.1:6000", Token: strings.Repeat("a", 64), StateDir: filepath.Join(t.TempDir(), "state")}
}

func TestPrivateManifestRoundTripAndRotation(t *testing.T) {
	m := testManifest(t)
	path := filepath.Join(t.TempDir(), ManifestName)
	for i := 0; i < 2; i++ {
		if err := Write(path, m); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if got != m {
			t.Fatal("manifest round trip differs")
		}
		m.Token = strings.Repeat("b", 64)
		m.NodeURL = "http://127.0.0.1:23456"
	}
}

func TestManifestRejectsNonLocalEndpoints(t *testing.T) {
	for _, endpoint := range []string{"https://127.0.0.1:12345", "http://localhost:12345", "http://192.0.2.1:12345", "http://127.0.0.1:12345/", "http://user@127.0.0.1:12345", "http://127.0.0.1:12345?", "http://127.0.0.1:12345/#x", "http://127.0.0.1:0001"} {
		m := testManifest(t)
		m.NodeURL = endpoint
		if Validate(m) == nil {
			t.Fatalf("accepted %s", endpoint)
		}
	}
}

func TestManifestRejectsInvalidFileWithoutEchoingSecrets(t *testing.T) {
	m := testManifest(t)
	path := filepath.Join(t.TempDir(), ManifestName)
	if err := Write(path, m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"token":"`+m.Token+`",broken}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil || strings.Contains(err.Error(), m.Token) {
		t.Fatalf("unsafe or absent error: %v", err)
	}
}
