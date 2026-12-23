package main

import (
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"testing"
)

func TestTokenMetadataStartupReceiptBounds(t *testing.T) {
	for _, chainID := range []uint64{protocol.Local20ChainID, protocol.ProductionChainID} {
		h := protocol.TokenMetadataActivationHeight(chainID)
		good := protocol.TokenMetadataReceiptValue(chainID)
		other := protocol.TokenMetadataReceiptValue(protocol.Local20ChainID)
		if chainID == protocol.Local20ChainID {
			other = protocol.TokenMetadataReceiptValue(protocol.ProductionChainID)
		}
		for _, tc := range []struct {
			name    string
			height  uint64
			receipt string
			valid   bool
		}{
			{"before missing", h - 1, "", true},
			{"before early", h - 1, good, false},
			{"at missing", h, "", false},
			{"at wrong chain", h, other, false},
			{"at correct", h, good, true},
			{"after missing", h + 1, "", false},
			{"after conflict", h + 1, "conflict", false},
			{"after correct", h + 1, good, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				data := map[string]string{}
				if chainID == protocol.Local20ChainID && tc.height >= protocol.Local20EVMFeeActivationHeight {
					data[keys.KeyProtocolVersion()] = "2"
					data[keys.KeyProtocolUpgradeReceipt(2)] = protocol.UpgradeReceiptValue(protocol.UpgradeSchedule(protocol.Local20ChainID)[0])
				}
				if chainID == protocol.Local20ChainID && tc.height >= protocol.Local20V11ActivationHeight {
					data[keys.KeyProtocolVersion()] = "3"
					data[keys.KeyProtocolUpgradeReceipt(3)] = protocol.UpgradeReceiptValue(protocol.UpgradeSchedule(protocol.Local20ChainID)[1])
				}
				if tc.receipt != "" {
					data[keys.KeyTokenMetadataUpgradeReceipt()] = tc.receipt
				}
				_, err := validatePersistedProtocolUpgradeState(protocolStartupReader{data: data}, chainID, tc.height)
				if (err == nil) != tc.valid {
					t.Fatalf("chain=%d valid=%v err=%v", chainID, tc.valid, err)
				}
			})
		}
	}
}

func TestTokenMetadataGeneratorMatchesChainActivation(t *testing.T) {
	previous := pb.GetDefaultChainID()
	t.Cleanup(func() { pb.SetDefaultChainID(previous) })
	for _, chain := range []uint64{protocol.Local20ChainID, protocol.ProductionChainID, 99999} {
		pb.SetDefaultChainID(chain)
		tx := generateIssueTokenTx("issuer", "New token", "NEW", "100", true, 0)
		if protocol.TokenMetadataActivationHeight(chain) > 0 {
			if err := pb.ValidateIssueTokenMetadata(tx.GetIssueTokenTx().Metadata); err != nil {
				t.Fatalf("chain=%d: %v", chain, err)
			}
		} else if tx.GetIssueTokenTx().Metadata != nil {
			t.Fatalf("changed inactive chain %d issue generator", chain)
		}
	}
}
