                                                                              
package minerrpc

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const ManifestName = "miner-cli.json"
const SchemaVersion = 1

type Manifest struct {
	SchemaVersion int    `json:"schema_version"`
	NodeURL       string `json:"node_url"`
	Address       string `json:"address"`
	ChainID       uint64 `json:"chain_id"`
	Endpoint      string `json:"endpoint"`
	Token         string `json:"token"`
	StateDir      string `json:"state_dir"`
	Keystore      string `json:"keystore,omitempty"`
}

func Validate(m Manifest) error {
	u, err := url.Parse(m.NodeURL)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || u.ForceQuery {
		return fmt.Errorf("miner RPC requires an exact local HTTP endpoint")
	}
	host, port, err := net.SplitHostPort(u.Host)
	n, portErr := strconv.Atoi(port)
	if err != nil || host != "127.0.0.1" || portErr != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return fmt.Errorf("miner RPC endpoint must be 127.0.0.1 with a numeric port")
	}
	key, err := hex.DecodeString(m.Token)
	if err != nil || len(key) != 32 || m.Token != strings.ToLower(m.Token) {
		return fmt.Errorf("invalid local RPC credential")
	}
	if m.SchemaVersion != SchemaVersion || m.ChainID == 0 || len(m.Address) != 42 || !strings.HasPrefix(m.Address, "0x") || strings.ToLower(m.Address) != m.Address {
		return fmt.Errorf("invalid miner CLI manifest identity or version")
	}
	if _, err := hex.DecodeString(m.Address[2:]); err != nil {
		return fmt.Errorf("invalid miner CLI address")
	}
	if !filepath.IsAbs(m.StateDir) || (m.Keystore != "" && !filepath.IsAbs(m.Keystore)) {
		return fmt.Errorf("miner CLI state and keystore paths must be absolute")
	}
	if _, port, err := net.SplitHostPort(m.Endpoint); err != nil || port == "" {
		return fmt.Errorf("invalid advertised miner endpoint")
	}
	return nil
}

func Load(path string) (Manifest, error) {
	var m Manifest
	info, err := os.Lstat(path)
	if err != nil {
		return m, fmt.Errorf("read miner CLI configuration: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > 16384 {
		return m, fmt.Errorf("miner CLI configuration must be a small regular file")
	}
	if err := checkPrivateFile(path, info); err != nil {
		return m, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("invalid miner CLI configuration JSON")
	}
	if err = d.Decode(new(any)); err != io.EOF {
		return Manifest{}, fmt.Errorf("unexpected data in miner CLI configuration")
	}
	if err = Validate(m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

                                                                              
                                                                          
func Write(path string, m Manifest) error {
	if err := Validate(m); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := EnsurePrivateDirectory(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".miner-cli-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := protectPath(tmp, false); err != nil {
		f.Close()
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err == nil {
		_, err = f.Write(append(raw, '\n'))
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp, path)
}

func EnsurePrivateDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("miner CLI directory must not be a symlink")
	}
	return protectPath(path, true)
}
