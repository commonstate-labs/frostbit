package main

import (
	"dex/protocol"
	"fmt"
	"net"
)

const localDevnetGuardianEndpoint = "http://127.0.0.1:16021"

func validateLocalDevnetTopology(chainID uint64, validators, identities int, host string, endpoints []string) error {
	if (chainID != 51520 && chainID != protocol.Local20ChainID) || validators != 20 || identities != validators || len(endpoints) != validators {
		return fmt.Errorf("local-devnet20 requires chain ID 50120 or 51520 and exactly 20 genesis validators")
	}
	if !net.ParseIP(host).IsLoopback() {
		return fmt.Errorf("local-devnet20 requires a loopback advertise host")
	}
	for _, endpoint := range endpoints {
		ip, _, err := net.SplitHostPort(endpoint)
		if err != nil || !net.ParseIP(ip).IsLoopback() {
			return fmt.Errorf("local-devnet20 requires loopback validator endpoints, got %q", endpoint)
		}
	}
	return nil
}
