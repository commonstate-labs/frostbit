package main

import (
	"fmt"
	"net"
	"testing"
)

                                                                             
                                                                                   
func minerLifecycleListenAddress(endpoint, topology, localWallet string) (string, error) {
	if localWallet == "" || localWallet == "false" {
		return endpoint, nil
	}
	if localWallet != "true" || topology != "physical19" {
		return "", fmt.Errorf("local wallet listener requires the physical19 test fixture and true/false")
	}
	host, port, err := net.SplitHostPort(endpoint)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || ip.To4() == nil || !ip.IsPrivate() || port != "6000" {
		return "", fmt.Errorf("local wallet listener requires a physical IPv4 endpoint on port 6000")
	}
	return net.JoinHostPort("0.0.0.0", port), nil
}

func TestMinerLifecycleLocalWalletListener(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint, topology, enabled, want string
		bad                                     bool
	}{
		{"default", "192.168.1.34:6000", "physical19", "", "192.168.1.34:6000", false},
		{"disabled", "192.168.1.34:6000", "physical19", "false", "192.168.1.34:6000", false},
		{"same-port", "192.168.1.34:6000", "physical19", "true", "0.0.0.0:6000", false},
		{"other-fixture", "127.0.0.1:23600", "", "true", "", true},
		{"invalid-switch", "192.168.1.34:6000", "physical19", "yes", "", true},
		{"public-host", "8.8.8.8:6000", "physical19", "true", "", true},
		{"wrong-port", "192.168.1.34:6001", "physical19", "true", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := minerLifecycleListenAddress(tc.endpoint, tc.topology, tc.enabled)
			if (err != nil) != tc.bad || got != tc.want {
				t.Fatalf("got %q, error %v; want %q, error=%t", got, err, tc.want, tc.bad)
			}
		})
	}
}
