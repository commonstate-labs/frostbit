package vm

import (
	"dex/assetid"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
	"fmt"
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestProcessMinerExitUnlocksDifferentiatedFreezeAndConservativeUnion(t *testing.T) {
	seedExiting := func(sv StateView, hot, reward string, exitHeight uint64, recordKicked bool) {
		rawAcct, err := proto.Marshal(&pb.Account{Address: hot, RewardAddress: reward, IsMiner: false})
		if err != nil {
			t.Fatal(err)
		}
		sv.Set(keys.KeyAccount(hot), rawAcct)
		SetBalance(sv, hot, assetid.FB, &pb.TokenBalance{Balance: "0", MinerLockedBalance: "3200000000"})
		rawReward, err := proto.Marshal(&pb.Account{Address: reward})
		if err != nil {
			t.Fatal(err)
		}
		sv.Set(keys.KeyAccount(reward), rawReward)
		SetBalance(sv, reward, assetid.FB, &pb.TokenBalance{Balance: "0"})
		rawExit, err := proto.Marshal(&pb.MinerExitRecord{
			MinerAddress:  hot,
			ExitHeight:    exitHeight,
			RewardAddress: reward,
			Kicked:        recordKicked,
		})
		if err != nil {
			t.Fatal(err)
		}
		sv.Set(keys.KeyMinerExitRecord(hot), rawExit)
	}

	sv := NewStateView(nil, nil)
	cfg := liveness.DefaultConfig()
	cfg.MinSamples, cfg.MinReporters, cfg.WindowFloor, cfg.WindowCeil, cfg.OfflineGraceBlocks = 3, 3, 3, 3, 1
	tr := liveness.NewTracker(cfg)

	hotVol := "0x1111111111111111111111111111111111111111"
	hotKickBoth := "0x2222222222222222222222222222222222222222"
	hotKickLegacyInfoOnly := "0x3333333333333333333333333333333333333333"
	hotKickRecordOnly := "0x4444444444444444444444444444444444444444"
	reward := "0x9999999999999999999999999999999999999999"

	                                                                                                 
	for _, addr := range []string{hotVol, hotKickBoth, hotKickLegacyInfoOnly} {
		if _, err := tr.RegisterMinerAtHeight(sv, addr, protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := tr.RemoveMiner(sv, hotVol, 10); err != nil {
		t.Fatal(err)
	}
	                                                                          
	for h := uint64(1); h <= 4; h++ {
		tr.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("rep-%d", h), []uint32{1, 2}, []uint32{1, 2}, nil)
	}
	seedExiting(sv, hotVol, reward, 10, false)
	seedExiting(sv, hotKickBoth, reward, 10, true)
	seedExiting(sv, hotKickLegacyInfoOnly, reward, 10, false)                                                  
	seedExiting(sv, hotKickRecordOnly, reward, 10, true)                                               

	exec := &Executor{LivenessTracker: tr, networkChainID: protocol.Local20ChainID}

	                                                                                                             
	if err := exec.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 110}}, sv); err != nil {
		t.Fatalf("unlock at 110: %v", err)
	}
	if _, exists, _ := sv.Get(keys.KeyMinerExitRecord(hotVol)); exists {
		t.Fatal("voluntary exit did not unlock at 10+100")
	}
	for _, addr := range []string{hotKickBoth, hotKickLegacyInfoOnly, hotKickRecordOnly} {
		if _, exists, _ := sv.Get(keys.KeyMinerExitRecord(addr)); !exists {
			t.Fatalf("kicked miner %s unlocked prematurely at height 110", addr)
		}
	}

	                                          
	if err := exec.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 309}}, sv); err != nil {
		t.Fatalf("unlock at 309: %v", err)
	}
	for _, addr := range []string{hotKickBoth, hotKickLegacyInfoOnly, hotKickRecordOnly} {
		if _, exists, _ := sv.Get(keys.KeyMinerExitRecord(addr)); !exists {
			t.Fatalf("kicked miner %s unlocked prematurely at height 309", addr)
		}
	}

	                                                                                                               
	if err := exec.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 310}}, sv); err != nil {
		t.Fatalf("unlock at 310: %v", err)
	}
	for _, addr := range []string{hotKickBoth, hotKickLegacyInfoOnly, hotKickRecordOnly} {
		if _, exists, _ := sv.Get(keys.KeyMinerExitRecord(addr)); exists {
			t.Fatalf("kicked miner %s remained locked at height 310", addr)
		}
	}
	if got := GetBalance(sv, reward, assetid.FB).Balance; got != "12800000000" {
		t.Fatalf("reward balance=%s want 12800000000 (4*32 FB, zero slashing)", got)
	}
}

func TestBuildCertificateActiveMinersUsesMinOfMaturedAndLocked(t *testing.T) {
	sv := NewStateView(nil, nil)
	km := utils.NewKeyManager()
	if err := km.InitKeyRandom(); err != nil {
		t.Fatal(err)
	}
	blsKey, err := km.BLSPublicKeyBytes()
	if err != nil {
		t.Fatal(err)
	}
	seedCertificateMinerAccount(t, sv, "topup-miner", blsKey)
	seedCertificateMinerAccount(t, sv, "slashed-miner", blsKey)
	SetBalance(sv, "topup-miner", assetid.FB, &pb.TokenBalance{Balance: "0", MinerLockedBalance: "32000000000"})                 
	SetBalance(sv, "slashed-miner", assetid.FB, &pb.TokenBalance{Balance: "0", MinerLockedBalance: "6400000000"})                   

	tr := liveness.NewTrackerWithVaultMaturity(liveness.DefaultConfig(), 100)
	                                                                                                             
	if _, err := tr.RegisterMinerAtHeight(sv, "topup-miner", protocol.MinMinerStakeRaw, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.RegisterMinerAtHeight(sv, "topup-miner", 10*protocol.MinMinerStakeRaw, 1); err != nil {
		t.Fatal(err)
	}
	                                                                                     
	if _, err := tr.RegisterMinerAtHeight(sv, "slashed-miner", 10*protocol.MinMinerStakeRaw, 0); err != nil {
		t.Fatal(err)
	}

	miners, err := BuildCertificateActiveMiners(tr, sv)
	if err != nil {
		t.Fatal(err)
	}
	if len(miners) != 2 {
		t.Fatalf("len(miners)=%d want 2", len(miners))
	}
	if miners[0].Address != "topup-miner" || miners[0].EffectiveWeight != 1 {
		t.Fatalf("unmatured topup inflated weight: %+v", miners[0])
	}
	if miners[1].Address != "slashed-miner" || miners[1].EffectiveWeight != 2 {
		t.Fatalf("slashed locked stake did not cap weight: %+v", miners[1])
	}
}
