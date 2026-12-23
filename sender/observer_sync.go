package sender

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"dex/config"
)

                                                                             
                                                                             
func (sm *SenderManager) ConfigureObserverSyncPeers(pinFile string) error {
	if pinFile == "" {
		return nil
	}
	if sm.cfg == nil || !sm.cfg.ExplorerObserver {
		return fmt.Errorf("pinned sync peers require an Explorer observer")
	}
	if err := config.ValidateExplorerServiceToken(config.ExplorerServiceToken()); err != nil {
		return err
	}
	raw, err := os.ReadFile(pinFile)
	if err != nil {
		return fmt.Errorf("read observer sync pins: %w", err)
	}
	var pins map[string]string
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &pins); err != nil {
		return fmt.Errorf("decode observer sync pins: %w", err)
	}
	if len(pins) == 0 {
		return fmt.Errorf("observer sync pin file is empty")
	}
	clients := make(map[string]*http.Client, len(pins))
	for endpoint, digest := range pins {
		host, port, err := net.SplitHostPort(endpoint)
		n, portErr := strconv.ParseUint(port, 10, 16)
		if err != nil || host == "" || portErr != nil || n == 0 || strings.ContainsAny(endpoint, "@/\\?#%* \t\r\n") {
			return fmt.Errorf("invalid observer sync host:port %q", endpoint)
		}
		pin, err := hex.DecodeString(digest)
		if err != nil || len(pin) != sha256.Size {
			return fmt.Errorf("invalid observer sync certificate SHA-256 for %q", endpoint)
		}
		clients[endpoint] = newPinnedObserverClient(endpoint, [sha256.Size]byte(pin), sm.cfg.Network.ConnectionTimeout)
	}
	sm.observerSyncPeers = clients
	return nil
}

type observerSyncTransport struct {
	endpoint string
	*http.Transport
}

func newPinnedObserverClient(endpoint string, pin [sha256.Size]byte, timeout time.Duration) *http.Client {
	transport := &http.Transport{
		DisableCompression:  true,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13,
			NextProtos: []string{"http/1.1"},
			                                                                   
			                                                                  
			InsecureSkipVerify: true,
			VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.PeerCertificates) == 0 || sha256.Sum256(state.PeerCertificates[0].Raw) != pin {
					return fmt.Errorf("observer sync certificate mismatch for %s", endpoint)
				}
				return nil
			},
		},
	}
	return &http.Client{
		Transport:     &observerSyncTransport{endpoint: endpoint, Transport: transport},
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func observerSyncPath(path string) bool {
	switch path {
	case "/getsyncblocks", "/getblock", "/statedb/snapshot/shards", "/statedb/checkpoint/files", "/statedb/checkpoint/chunk":
		return true
	default:
		return false
	}
}

func (t *observerSyncTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL
	if req.Method != http.MethodPost || u.Scheme != "https" || u.Host != t.endpoint || (req.Host != "" && req.Host != t.endpoint) ||
		u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.EscapedPath() != u.Path || !observerSyncPath(u.Path) {
		return nil, fmt.Errorf("request outside permitted observer sync endpoint")
	}
	token := config.ExplorerServiceToken()
	if err := config.ValidateExplorerServiceToken(token); err != nil {
		return nil, err
	}
	out := req.Clone(req.Context())
	out.Header.Set(config.ExplorerServiceHeader, "explorer")
	out.Header.Set(config.ExplorerServiceTokenHeader, token)
	return t.Transport.RoundTrip(out)
}

                                                                                             
func (sm *SenderManager) HasObserverSyncPeers() bool { return sm != nil && len(sm.observerSyncPeers) > 0 }

                                                                                 
func (sm *SenderManager) IsObserverSyncPeer(endpoint string) bool {
	return sm != nil && endpoint != "" && sm.observerSyncPeers[endpoint] != nil
}

                                                                        
                                                                   
func (sm *SenderManager) syncReadClient(endpoint, path string) *http.Client {
	if peer := sm.observerSyncPeers[endpoint]; peer != nil && observerSyncPath(path) {
		return peer
	}
	return sm.httpClient
}

func (sm *SenderManager) sendSyncBlocks(task *SendTask, _ *http.Client) error {
	return doSendSyncRequest(task, sm.syncReadClient(task.Target, "/getsyncblocks"))
}
