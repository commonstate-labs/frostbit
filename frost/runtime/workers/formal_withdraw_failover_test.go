package workers

import (
	"fmt"
	"strings"
	"testing"

	"dex/frost/chain"
	"dex/frost/runtime/planning"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
)

func TestFormalWithdrawFailoverWorkerUsesBoundNetworkForBTCAndETH(t *testing.T) {
	for _, name := range []string{"btc", "eth"} {
		for _, network := range []uint64{0, 50120, 51025, 99999} {
			for _, deposit := range []uint64{0, 50120, 51025, 99999} {
				for _, claimed := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/network=%d/deposit=%d/claimed=%t", name, network, deposit, claimed), func(t *testing.T) {
						r := newTestStateReader()
						r.networkChainID = network
						job := &planning.Job{JobID: strings.Repeat("a", 64), Chain: name, Asset: "asset", VaultID: 0, KeyEpoch: 1, WithdrawIDs: []string{"withdraw"}}
						r.data[keys.KeyLatestHeight()] = []byte(fmt.Sprint(failoverHeight(110)))
						r.data[keys.KeyFrostVaultConfig(name, 0)] = mustMarshalRecoveryProto(t, &pb.FrostVaultConfig{Chain: name, DepositDexChainId: deposit})
						r.data[keys.KeyFrostWithdraw("withdraw")] = mustMarshalRecoveryProto(t, &pb.FrostWithdrawState{WithdrawId: "withdraw", Chain: name, Asset: "asset", RequestHeight: failoverHeight(90), Status: "QUEUED"})
						if claimed {
							r.data[keys.KeyFrostWithdrawJob(job.JobID)] = mustMarshalRecoveryProto(t, &pb.FrostWithdrawJobState{JobId: job.JobID, Chain: name, Asset: job.Asset, VaultId: 0, KeyEpoch: 1, WithdrawIds: job.WithdrawIDs, ClaimHeight: failoverHeight(100), Status: "CLAIMED"})
						}
						members := []string{"member1", "member2", "member3", "member4"}
						worker := newFailoverWorker(t, r, "member1", members, nil, nil)
						decisions, err := worker.resolveWithdrawCoordinations([]*planning.Job{job})
						if network == 0 {
							if err == nil {
								t.Fatal("worker inferred network from deposit domain")
							}
							return
						}
						if err != nil {
							t.Fatal(err)
						}
						decision := decisions[job.JobID]
						wantActive := network == protocol.Local20ChainID || network == protocol.ProductionChainID
						wantRound := uint64(0)
						if wantActive {
							wantRound = 2
							if claimed {
								wantRound = 1
							}
						}
						wantLeader, e := chain.WithdrawCoordinatorAtRound(job.JobID, 1, members, wantRound)
						if e != nil {
							t.Fatal(e)
						}
						if decision.enabled != wantActive || decision.round != wantRound || decision.coordinator != wantLeader {
							t.Fatalf("network/deposit gate mismatch: %+v", decision)
						}
						if wantActive {
							id, round, e := chain.ParseWithdrawSigningSessionID(decision.sessionID)
							if e != nil || id != job.JobID || round != wantRound {
								t.Fatal("worker lost canonical attempt")
							}
						} else if decision.sessionID != job.JobID {
							t.Fatal("unauthorized network created new-format session")
						}
					})
				}
			}
		}
	}
}
