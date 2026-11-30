package main

import (
	"context"
	"dex/config"
	"dex/protocol"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"
)

                                                                       
                              
                                                                            
type local20WalletLoopbackTransport struct {
	next           http.RoundTripper
	local          *http.Transport
	endpoints      map[string]string
	verifyIdentity bool
}

func local20WalletLoopbackProfile(chainID uint64, listen string) bool {
	_, port, err := net.SplitHostPort(listen)
	return err == nil && port == "22558" && chainID == protocol.Local20ChainID && isLoopbackListenAddress(listen)
}

func installLocal20WalletLoopback(client *http.Client, chainID uint64, listen string, nodes []string, timeout time.Duration, deployment *local20WalletDeployment) (func(), error) {
	noop := func() {}
	if deployment != nil {
		tr := newLocal20WalletMappedTransport(client.Transport, map[string]string{deployment.WalletNode: deployment.nativeHost}, timeout, 1)
		tr.verifyIdentity = true
		client.Transport = tr
		return tr.local.CloseIdleConnections, nil
	}
	if !local20WalletLoopbackProfile(chainID, listen) {
		return noop, nil
	}
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return noop, err
	}
	tr := newLocal20WalletLoopbackTransport(client.Transport, nodes, addresses, timeout)
	if tr == nil {
		return noop, nil
	}
	client.Transport = tr
	return tr.local.CloseIdleConnections, nil
}

                                                                            
                                                                                  
func newLocal20WalletLoopbackTransport(next http.RoundTripper, nodes []string, addresses []net.Addr, timeout time.Duration) *local20WalletLoopbackTransport {
	assigned := false
	for _, address := range addresses {
		ip, _, err := net.ParseCIDR(address.String())
		if err == nil && ip.Equal(net.ParseIP("192.168.1.4")) {
			assigned = true
			break
		}
	}
	if !assigned {
		return nil
	}
	endpoints := make(map[string]string)
	for _, node := range nodes {
		host, port, err := net.SplitHostPort(node)
		number, portErr := strconv.Atoi(port)
		if err == nil && host == "192.168.1.4" && portErr == nil && strconv.Itoa(number) == port && number >= 24600 && number <= 24621 {
			endpoints[node] = net.JoinHostPort("127.0.0.1", port)
		}
	}
	if len(endpoints) == 0 {
		return nil
	}
	return newLocal20WalletMappedTransport(next, endpoints, timeout, 22)
}

func newLocal20WalletMappedTransport(next http.RoundTripper, endpoints map[string]string, timeout time.Duration, maxIdle int) *local20WalletLoopbackTransport {
	tlsConfig := config.ExplorerNodeTLSConfig().Clone()
	tlsConfig.NextProtos = []string{"http/1.1"}
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	tr := &local20WalletLoopbackTransport{next: next, endpoints: endpoints}
	tr.local = &http.Transport{
		Proxy: nil, TLSClientConfig: tlsConfig,
		MaxIdleConns: maxIdle, MaxIdleConnsPerHost: 2, MaxConnsPerHost: 4,
		IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: timeout,
		ResponseHeaderTimeout: timeout,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			target, err := tr.loopbackTarget(network, address)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, "tcp", target)
		},
	}
	return tr
}

func (t *local20WalletLoopbackTransport) loopbackTarget(network, address string) (string, error) {
	if network != "tcp" && network != "tcp4" {
		return "", errors.New("invalid local wallet transport network")
	}
	target, ok := t.endpoints[address]
	if !ok {
		return "", errExplorerNodeNotAllowed
	}
	return target, nil
}

func (t *local20WalletLoopbackTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("invalid wallet node request")
	}
	_, configured := t.endpoints[req.URL.Host]
	localRoute := (req.Method == http.MethodGet && req.URL.Path == "/local20/evm/nonce") ||
		(req.Method == http.MethodPost && req.URL.Path == "/local20/evm/submit")
	if t.verifyIdentity && req.Method == http.MethodGet && req.URL.Path == "/heightquery" {
		localRoute = true
	}
	if configured && localRoute && req.URL.Scheme == "https" && req.URL.User == nil && req.URL.RawPath == "" {
		                                                                          
		return t.local.RoundTrip(req)
	}
	return t.next.RoundTrip(req)
}
