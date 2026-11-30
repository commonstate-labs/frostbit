package vm

import (
	"strings"

	"dex/pb"
	"dex/protocol"
)

                                                                                                                                 
func WithPassEvidenceForTest(vote *pb.WitnessVote, chain string) *pb.WitnessVote {
	hash := func(b string) string {
		if chain == "btc" || chain == "trx" {
			return strings.Repeat(b, 32)
		}
		return "0x" + strings.Repeat(b, 32)
	}
	vote.RechargeBlockHeight, vote.RechargeBlockHash = 100, hash("aa")
	vote.ReferenceBlockHeight, vote.ReferenceBlockHash = 99+protocol.RechargeEvidenceDepthK(chain), hash("bb")
	return vote
}
