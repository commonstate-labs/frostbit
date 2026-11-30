package main

import (
	"crypto/sha256"
	"dex/config"
	frostchain "dex/frost/chain"
	"dex/pb"
	"dex/protocol"
	"encoding/hex"
	"time"

	"google.golang.org/protobuf/proto"
)

                                        
func generateTransferTx(from, to, token, amount, fee string, nonce uint64) *pb.AnyTx {
	anyTx := &pb.AnyTx{
		Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{
				FromAddress: from,
				Fee:         fee,
				Status:      pb.Status_PENDING,
				Nonce:       nonce,
			},
			To:           to,
			TokenAddress: token,
			Amount:       amount,
		}},
	}
	return anyTx
}

                                          
func generateIssueTokenTx(from, name, symbol, supply string, canMint bool, nonce uint64) *pb.AnyTx {
	anyTx := &pb.AnyTx{
		Content: &pb.AnyTx_IssueTokenTx{IssueTokenTx: &pb.IssueTokenTx{
			Base: &pb.BaseMessage{
				FromAddress: from,
				Status:      pb.Status_PENDING,
				Nonce:       nonce,
				Fee:         "1000",
			},
			TotalSupply: supply,
			CanMint:     canMint,
		}},
	}
	if protocol.TokenMetadataActivationHeight(pb.GetDefaultChainID()) > 0 {
		                                                                        
		anyTx.GetIssueTokenTx().Metadata = &pb.TokenMetadata{
			Version: pb.TokenMetadataVersion, Name: name, Symbol: symbol, Decimals: proto.Uint32(8),
			Description: "Simulator token", IconUri: "https://example.invalid/token-icon.png", IconSha256: make([]byte, 32),
		}
	}
	return anyTx
}

                                           
func generateMinerTx(from string, op pb.OrderOp, amount string, nonce uint64) *pb.AnyTx {
	anyTx := &pb.AnyTx{
		Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{
			Base: &pb.BaseMessage{
				FromAddress: from,
				Status:      pb.Status_PENDING,
				Nonce:       nonce,
				Fee:         "1000",
			},
			Op:     op,
			Amount: amount,
		}},
	}
	return anyTx
}

                                                     
func generateWitnessStakeTx(from string, op pb.OrderOp, amount string, nonce uint64) *pb.AnyTx {
	anyTx := &pb.AnyTx{
		Content: &pb.AnyTx_WitnessStakeTx{WitnessStakeTx: &pb.WitnessStakeTx{
			Base: &pb.BaseMessage{
				FromAddress: from,
				Status:      pb.Status_PENDING,
				Nonce:       nonce,
				Fee:         "1000",
			},
			Op:     op,
			Amount: amount,
		}},
	}
	return anyTx
}

                                                    
func generateWitnessRequestTx(from, chain, nativeHash string, vout uint32, script []byte, nativeContract, amount, receiver, fee string, nonce uint64) *pb.AnyTx {
	depositProtocol := uint32(0)
	if frostchain.NormalizeChain(chain) != frostchain.ChainBTC {
		depositProtocol = protocol.DepositProtocolVault
		vout, script = 0, nil
	}
	anyTx := &pb.AnyTx{
		Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: &pb.WitnessRequestTx{
			Base: &pb.BaseMessage{
				FromAddress: from,
				Status:      pb.Status_PENDING,
				Nonce:       nonce,
				Fee:         "1000",
			},
			NativeChain:     chain,
			NativeTxHash:    nativeHash,
			NativeVout:      vout,
			NativeScript:    script,
			Amount:          amount,
			ReceiverAddress: receiver,
			RechargeFee:     fee,
			NativeContract:  nativeContract,
			DepositProtocol: depositProtocol,
		}},
	}
	return anyTx
}

                                                                                                                                                  
                                                                                   
func generateWitnessVoteTx(witness, requestID, chain string, round uint32, voteType pb.WitnessVoteType, nonce uint64) *pb.AnyTx {
	vote := &pb.WitnessVote{
		RequestId:      requestID,
		WitnessAddress: witness,
		VoteType:       voteType,
		Timestamp:      uint64(time.Now().Unix()),
		Round:          round,
	}
	if k := protocol.RechargeEvidenceDepthK(chain); voteType == pb.WitnessVoteType_VOTE_PASS && k > 0 {
		hash := func(label string) string {
			sum := sha256.Sum256([]byte(label + requestID))
			if chain == "btc" || chain == "trx" {
				return hex.EncodeToString(sum[:])
			}
			return "0x" + hex.EncodeToString(sum[:])
		}
		vote.RechargeBlockHeight, vote.RechargeBlockHash = 1, hash("dex-simulated-recharge-block:")
		vote.ReferenceBlockHeight, vote.ReferenceBlockHash = k, hash("dex-simulated-reference-block:")
	}
	return &pb.AnyTx{Content: &pb.AnyTx_WitnessVoteTx{WitnessVoteTx: &pb.WitnessVoteTx{
		Base: &pb.BaseMessage{FromAddress: witness, Status: pb.Status_PENDING, Nonce: nonce, Fee: "1000"},
		Vote: vote,
	}}}
}

                                                                           
func generateWitnessChallengeTx(from, requestID, stakeAmount, reason string, nonce uint64) *pb.AnyTx {
	anyTx := &pb.AnyTx{
		Content: &pb.AnyTx_WitnessChallengeTx{WitnessChallengeTx: &pb.WitnessChallengeTx{
			Base: &pb.BaseMessage{
				FromAddress: from,
				Status:      pb.Status_PENDING,
				Nonce:       nonce,
				Fee:         "1000",
			},
			RequestId:   requestID,
			StakeAmount: stakeAmount,
			Reason:      reason,
		}},
	}
	return anyTx
}

                                                     
func generateWithdrawRequestTx(from, chain, asset, to, amount string, nonce uint64) *pb.AnyTx {
	anyTx := &pb.AnyTx{
		Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
			Base: &pb.BaseMessage{
				FromAddress: from,
				Status:      pb.Status_PENDING,
				Nonce:       nonce,
				Fee:         "1000",
			},
			Chain:  chain,
			Asset:  asset,
			To:     to,
			Amount: amount,
		}},
	}
	return anyTx
}

                                     
func generateOrderTx(from, baseToken, quoteToken, amount, price string, nonce uint64, side pb.OrderSide) *pb.AnyTx {
	anyTx := &pb.AnyTx{
		Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{
				FromAddress: from,
				Fee:         "1000",
				Status:      pb.Status_PENDING,
				Nonce:       nonce,
			},
			BaseToken:  baseToken,
			QuoteToken: quoteToken,
			Op:         pb.OrderOp_ADD,
			Amount:     amount,
			Price:      price,
			Side:       side,
		}},
	}
	return anyTx
}

                                                    
func generateCancelOrderTx(from, orderID string, nonce uint64) *pb.AnyTx {
	return &pb.AnyTx{
		Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{
				FromAddress: from,
				Fee:         "1000",
				Status:      pb.Status_PENDING,
				Nonce:       nonce,
			},
			Op:         pb.OrderOp_REMOVE,
			OpTargetId: orderID,
		}},
	}
}

func generateTransactions(nodes []*NodeInstance, frostCfg config.FrostConfig, witnessCfg config.WitnessConfig, genesisCfg *config.GenesisConfig) *TxSimulator {
	simulator := NewTxSimulator(nodes, frostCfg, witnessCfg, genesisCfg)
	simulator.Start()
	return simulator
}

                                                       
func generateFutureOrderTx(from, pair, quantity, price string, leverage uint64, side int32, isClose bool, nonce uint64) *pb.AnyTx {
	anyTx := &pb.AnyTx{
		Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{
				FromAddress: from,
				Fee:         "1000",
				Status:      pb.Status_PENDING,
				Nonce:       nonce,
			},
			Pair:     pair,
			Side:     side,
			Quantity: quantity,
			Price:    price,
			Leverage: leverage,
			IsClose:  isClose,
		}},
	}
	return anyTx
}
