package vm

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"dex/assetid"
	"dex/formal/itftrace"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"

	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/proto"
)

type formalChurnFreezeModelState struct {
	Height          int64
	MinerState      map[int64]int64
	InfoExitHeight  map[int64]int64
	InfoKicked      map[int64]bool
	ExitRecExists   map[int64]bool
	ExitRecHeight   map[int64]int64
	ExitRecKicked   map[int64]bool
	ActivationEpoch int64
	EpochUsed       int64
	EpochQuota      int64
	PersistedEpoch  int64
	PersistedUsed   int64
	PersistedQuota  int64
}

func decodeFormalChurnFreezeState(s itftrace.State) (formalChurnFreezeModelState, error) {
	var out formalChurnFreezeModelState
	var err error
	if out.Height, err = s.Int("height"); err != nil {
		return out, err
	}
	if out.MinerState, err = s.MapIntInt("minerState"); err != nil {
		return out, err
	}
	if out.InfoExitHeight, err = s.MapIntInt("infoExitHeight"); err != nil {
		return out, err
	}
	if out.InfoKicked, err = s.MapIntBool("infoKicked"); err != nil {
		return out, err
	}
	if out.ExitRecExists, err = s.MapIntBool("exitRecExists"); err != nil {
		return out, err
	}
	if out.ExitRecHeight, err = s.MapIntInt("exitRecHeight"); err != nil {
		return out, err
	}
	if out.ExitRecKicked, err = s.MapIntBool("exitRecKicked"); err != nil {
		return out, err
	}
	if out.ActivationEpoch, err = s.Int("activationEpoch"); err != nil {
		return out, err
	}
	if out.EpochUsed, err = s.Int("epochUsed"); err != nil {
		return out, err
	}
	if out.EpochQuota, err = s.Int("epochQuota"); err != nil {
		return out, err
	}
	if out.PersistedEpoch, err = s.Int("persistedEpoch"); err != nil {
		return out, err
	}
	if out.PersistedUsed, err = s.Int("persistedUsed"); err != nil {
		return out, err
	}
	if out.PersistedQuota, err = s.Int("persistedQuota"); err != nil {
		return out, err
	}
	return out, nil
}

                                                                               
                                                                     
type formalLivenessMemStore struct {
	kv map[string][]byte
}

func newFormalLivenessMemStore() *formalLivenessMemStore {
	return &formalLivenessMemStore{kv: make(map[string][]byte)}
}

func (s *formalLivenessMemStore) Set(k string, v []byte) {
	s.kv[k] = append([]byte(nil), v...)
}

func (s *formalLivenessMemStore) Del(k string) {
	delete(s.kv, k)
}

func (s *formalLivenessMemStore) Get(k string) ([]byte, error) {
	v, ok := s.kv[k]
	if !ok {
		return nil, pebble.ErrNotFound
	}
	return append([]byte(nil), v...), nil
}

func (s *formalLivenessMemStore) Scan(prefix string) (map[string][]byte, error) {
	out := make(map[string][]byte)
	for k, v := range s.kv {
		if strings.HasPrefix(k, prefix) {
			out[k] = append([]byte(nil), v...)
		}
	}
	return out, nil
}

func formalLivenessStateToModel(tracker *liveness.Tracker, addr string) int64 {
	snap := tracker.GetMinerSnapshot(addr)
	if snap == nil {
		return 0           
	}
	switch liveness.MinerState(snap.State) {
	case liveness.StateProbation:
		return 1
	case liveness.StateActive:
		return 2
	case liveness.StateFrozen:
		return 3
	default:
		return -1
	}
}

func TestFormalConsensusHardeningChurnFreezeITF(t *testing.T) {
	mainPath := os.Getenv("DEX_FORMAL_ITF_CHURN_EXIT_FREEZE")
	legacyPath := os.Getenv("DEX_FORMAL_ITF_CHURN_EXIT_LEGACY")
	if mainPath == "" {
		t.Skip("churn/freeze ITF env vars are set by formal/formal_consensus_security_hardening.ps1")
	}
	t.Run("churn-fifo-restart-and-freeze", func(t *testing.T) {
		replayFormalChurnFreezeMainITF(t, mainPath)
	})
	t.Run("legacy-one-sided-kicked-union", func(t *testing.T) {
		if legacyPath == "" {
			t.Fatalf("missing DEX_FORMAL_ITF_CHURN_EXIT_LEGACY")
		}
		replayFormalChurnFreezeLegacyUnionITF(t, legacyPath)
	})
}

func replayFormalChurnFreezeMainITF(t *testing.T, path string) {
	t.Helper()
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatalf("load ITF %s: %v", path, err)
	}
	if len(trace.States) < 2 {
		t.Fatalf("trace too short: %d", len(trace.States))
	}

	                                                                                                       
	                                                                                               
	                                                                                            
	const heightShift uint64 = 3
	const epochShift int64 = 1

	addrs := make([]string, 5)
	for i := 0; i < 5; i++ {
		addrs[i] = newMinerTestKey(t).GetAddress()
	}

	cfg := liveness.DefaultConfig()
	cfg.MinSamples = 1
	cfg.MinReporters = 1
	cfg.WindowFloor = 2
	cfg.WindowCeil = 2
	cfg.OfflineGraceBlocks = 1
	cfg.FreezeBlocks = 2

	store := newFormalLivenessMemStore()
	tracker := liveness.NewTracker(cfg)
	tracker.SetStore(store)
	tracker.SetKickedFreezeBlocks(5)

	                                                                                      
	for _, i := range []int{0, 1} {
		if _, err := tracker.RegisterMinerAtHeight(store, addrs[i], protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatalf("register active %d: %v", i, err)
		}
	}
	for _, i := range []int{2, 3, 4} {
		if _, err := tracker.RegisterMinerAtHeight(store, addrs[i], protocol.MinMinerStakeRaw, 1); err != nil {
			t.Fatalf("register probation %d: %v", i, err)
		}
	}
	                                                                                                     
	tracker.ProcessBlockWithOnlineReporter(store, 2, "rep-seed", []uint32{0}, []uint32{0}, nil)
	tracker.SetActivationChurnPolicy(3, 1, 2)

	sv := newFormalMinerExitStateView()
	for i := 0; i < 5; i++ {
		seedMinerTestAccount(t, sv, &pb.Account{Address: addrs[i], RewardAddress: addrs[i], IsMiner: true}, "0", fmt.Sprintf("%d", protocol.MinMinerStakeRaw))
	}

	prev, err := decodeFormalChurnFreezeState(trace.States[0])
	if err != nil {
		t.Fatalf("decode state[0]: %v", err)
	}

	for step := 1; step < len(trace.States); step++ {
		cur, err := decodeFormalChurnFreezeState(trace.States[step])
		if err != nil {
			t.Fatalf("decode state[%d]: %v", step, err)
		}
		goH := uint64(cur.Height) + heightShift

		switch {
		case cur.Height == prev.Height+1:
			                                                                                            
			var sampled, offline, online []uint32
			for i := 0; i < 5; i++ {
				idx := uint32(i)
				if prev.MinerState[int64(i)] == 2 && cur.MinerState[int64(i)] == 3 && cur.InfoKicked[int64(i)] {
					sampled = append(sampled, idx)
					offline = append(offline, idx)
				} else if prev.MinerState[int64(i)] == 1 {
					                                                                       
					sampled = append(sampled, idx)
					online = append(online, idx)
				}
			}
			kicked, _ := tracker.ProcessBlockWithOnlineReporter(store, goH, fmt.Sprintf("rep-%d", step), sampled, offline, online)
			for _, kIdx := range kicked {
				if err := ensureMinerExitRecord(sv, addrs[kIdx], goH, true); err != nil {
					t.Fatalf("step %d: ensureMinerExitRecord kicked %d: %v", step, kIdx, err)
				}
			}
			                                                                                   
			if err := tracker.ReloadFromDBChecked(); err != nil {
				t.Fatalf("step %d: ReloadFromDBChecked: %v", step, err)
			}

		default:
			                                                      
			for i := 0; i < 5; i++ {
				mi := int64(i)
				if !prev.ExitRecExists[mi] && cur.ExitRecExists[mi] && !cur.ExitRecKicked[mi] {
					if err := tracker.RemoveMiner(store, addrs[i], goH); err != nil {
						t.Fatalf("step %d: RemoveMiner %d: %v", step, i, err)
					}
					if err := ensureMinerExitRecord(sv, addrs[i], goH, false); err != nil {
						t.Fatalf("step %d: ensureMinerExitRecord voluntary %d: %v", step, i, err)
					}
				}
				if prev.ExitRecExists[mi] && !cur.ExitRecExists[mi] {
					                                                                                     
					raw, ok, err := sv.Get(keys.KeyMinerExitRecord(addrs[i]))
					if err != nil || !ok {
						t.Fatalf("step %d: missing exit record for miner %d", step, i)
					}
					var rec pb.MinerExitRecord
					if err := proto.Unmarshal(raw, &rec); err != nil {
						t.Fatal(err)
					}
					snap := tracker.GetMinerSnapshot(addrs[i])
					unionKicked := rec.Kicked || (snap != nil && snap.Kicked)
					reqFreeze := tracker.FreezeBlocksFor(unionKicked)
					if goH < rec.ExitHeight || goH-rec.ExitHeight < reqFreeze {
						t.Fatalf("step %d: model unlocked miner %d early at h=%d exit=%d req=%d", step, i, goH, rec.ExitHeight, reqFreeze)
					}
					                                                                                   
					if _, regErr := tracker.RegisterMinerAtHeight(store, addrs[i], protocol.MinMinerStakeRaw, rec.ExitHeight+reqFreeze-1); regErr == nil {
						t.Fatalf("step %d: RegisterMinerAtHeight allowed miner %d rejoin before freeze expiry", step, i)
					}
					sv.Del(keys.KeyMinerExitRecord(addrs[i]))
					if err := tracker.UnregisterMiner(store, addrs[i]); err != nil {
						t.Fatalf("step %d: UnregisterMiner %d: %v", step, i, err)
					}
				}
			}
		}

		                                                                                      
		for i := 0; i < 5; i++ {
			mi := int64(i)
			gotState := formalLivenessStateToModel(tracker, addrs[i])
			if gotState != cur.MinerState[mi] {
				t.Fatalf("step %d (h=%d): miner %d state=%d want=%d", step, cur.Height, i, gotState, cur.MinerState[mi])
			}
			snap := tracker.GetMinerSnapshot(addrs[i])
			gotKicked := snap != nil && snap.Kicked
			if gotKicked != cur.InfoKicked[mi] {
				t.Fatalf("step %d: miner %d infoKicked=%v want=%v", step, i, gotKicked, cur.InfoKicked[mi])
			}
			_, recExists, _ := sv.Get(keys.KeyMinerExitRecord(addrs[i]))
			if recExists != cur.ExitRecExists[mi] {
				t.Fatalf("step %d: miner %d exitRecExists=%v want=%v", step, i, recExists, cur.ExitRecExists[mi])
			}
		}

		if cur.Height > 0 {
			rawG, err := store.Get(keys.KeyLivenessGlobal())
			if err != nil {
				t.Fatalf("step %d: read persisted GlobalInfo: %v", step, err)
			}
			var g liveness.GlobalInfo
			if err := json.Unmarshal(rawG, &g); err != nil {
				t.Fatalf("step %d: decode GlobalInfo: %v", step, err)
			}
			if int64(g.ActivationChurnEpoch) != cur.PersistedEpoch+epochShift {
				t.Fatalf("step %d: GlobalInfo epoch=%d want=%d", step, g.ActivationChurnEpoch, cur.PersistedEpoch+epochShift)
			}
			if g.ActivationChurnUsed != int(cur.PersistedUsed) {
				t.Fatalf("step %d: GlobalInfo used=%d want=%d", step, g.ActivationChurnUsed, cur.PersistedUsed)
			}
			if g.ActivationChurnQuota != int(cur.PersistedQuota) {
				t.Fatalf("step %d: GlobalInfo quota=%d want=%d", step, g.ActivationChurnQuota, cur.PersistedQuota)
			}
		}
		prev = cur
	}
}

func replayFormalChurnFreezeLegacyUnionITF(t *testing.T, path string) {
	t.Helper()
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatalf("load legacy ITF %s: %v", path, err)
	}

	addrs := make([]string, 5)
	for i := 0; i < 5; i++ {
		addrs[i] = newMinerTestKey(t).GetAddress()
	}

	cfg := liveness.DefaultConfig()
	cfg.FreezeBlocks = 2
	store := newFormalLivenessMemStore()
	sv := newFormalMinerExitStateView()

	initModel, err := decodeFormalChurnFreezeState(trace.States[0])
	if err != nil {
		t.Fatalf("decode legacy state[0]: %v", err)
	}
	                                                                               
	for i := 0; i < 5; i++ {
		mi := int64(i)
		m := &liveness.MinerInfo{
			Index:      uint32(i),
			Address:    addrs[i],
			State:      liveness.MinerState(initModel.MinerState[mi] - 1),
			Stake:      protocol.MinMinerStakeRaw,
			ExitHeight: uint64(initModel.InfoExitHeight[mi]),
			Kicked:     initModel.InfoKicked[mi],
		}
		raw, _ := json.Marshal(m)
		store.Set(keys.KeyLivenessMiner(uint32(i)), raw)
		if initModel.ExitRecExists[mi] {
			recBytes, _ := MarshalProto(&pb.MinerExitRecord{
				MinerAddress:  addrs[i],
				RewardAddress: addrs[i],
				ExitHeight:    uint64(initModel.ExitRecHeight[mi]),
				Kicked:        initModel.ExitRecKicked[mi],
			})
			sv.Set(keys.KeyMinerExitRecord(addrs[i]), recBytes)
		}
	}
	gBytes, _ := json.Marshal(&liveness.GlobalInfo{
		NextIndex:            5,
		ActiveCount:          1,
		ProbationCnt:         1,
		WindowSize:           2,
		LastProcessedHeight:  1,
		ActivationChurnEpoch: 0,
		ActivationChurnUsed:  0,
		ActivationChurnQuota: 1,
	})
	store.Set(keys.KeyLivenessGlobal(), gBytes)

	tracker := liveness.NewTracker(cfg)
	tracker.SetKickedFreezeBlocks(5)
	tracker.SetStore(store)

	prev := initModel
	for step := 1; step < len(trace.States); step++ {
		cur, err := decodeFormalChurnFreezeState(trace.States[step])
		if err != nil {
			t.Fatalf("decode legacy state[%d]: %v", step, err)
		}
		h := uint64(cur.Height)

		                                                                                             
		                                                                          
		for _, kickedMiner := range []int{0, 1} {
			if cur.ExitRecExists[int64(kickedMiner)] {
				raw, exists, _ := sv.Get(keys.KeyMinerExitRecord(addrs[kickedMiner]))
				if !exists {
					t.Fatalf("step %d: kicked miner %d exit record missing prematurely", step, kickedMiner)
				}
				var rec pb.MinerExitRecord
				_ = proto.Unmarshal(raw, &rec)
				snap := tracker.GetMinerSnapshot(addrs[kickedMiner])
				unionKicked := rec.Kicked || (snap != nil && snap.Kicked)
				if !unionKicked {
					t.Fatalf("step %d: conservative union lost kicked flag for miner %d", step, kickedMiner)
				}
				req := tracker.FreezeBlocksFor(unionKicked)
				if h >= rec.ExitHeight+req && h < 6 {
					t.Fatalf("step %d: kicked miner %d freeze expired early at h=%d (req=%d)", step, kickedMiner, h, req)
				}
			}
		}

		                                                 
		for i := 0; i < 5; i++ {
			mi := int64(i)
			if prev.ExitRecExists[mi] && !cur.ExitRecExists[mi] {
				raw, _, _ := sv.Get(keys.KeyMinerExitRecord(addrs[i]))
				var rec pb.MinerExitRecord
				_ = proto.Unmarshal(raw, &rec)
				snap := tracker.GetMinerSnapshot(addrs[i])
				unionKicked := rec.Kicked || (snap != nil && snap.Kicked)
				req := tracker.FreezeBlocksFor(unionKicked)
				if h < rec.ExitHeight+req {
					t.Fatalf("step %d: miner %d unlocked at h=%d < exit(%d)+req(%d)", step, i, h, rec.ExitHeight, req)
				}
				sv.Del(keys.KeyMinerExitRecord(addrs[i]))
				if err := tracker.UnregisterMiner(store, addrs[i]); err != nil {
					t.Fatalf("step %d: UnregisterMiner %d: %v", step, i, err)
				}
			}
			if prev.MinerState[mi] == 0 && cur.MinerState[mi] == 1 {
				if _, err := tracker.RegisterMinerAtHeight(store, addrs[i], protocol.MinMinerStakeRaw, h); err != nil {
					t.Fatalf("step %d: RegisterMinerAtHeight after unlock for miner %d failed: %v", step, i, err)
				}
			}
		}
		                                                                                                 
		if cur.MinerState[0] == 3 && h < 6 {
			if _, err := tracker.RegisterMinerAtHeight(store, addrs[0], protocol.MinMinerStakeRaw, h); err == nil {
				t.Fatalf("step %d: RegisterMinerAtHeight allowed kicked miner 0 rejoin at h=%d < 6", step, h)
			}
		}
		for i := 0; i < 5; i++ {
			if got := formalLivenessStateToModel(tracker, addrs[i]); got != cur.MinerState[int64(i)] {
				t.Fatalf("step %d: miner %d state=%d want=%d", step, i, got, cur.MinerState[int64(i)])
			}
		}
		prev = cur
	}
}

                                                                              
                                                  
                                                                                   
                                                                                     
                                                                              
                                                                               
func TestFormalConsensusHardeningChurnEpoch0MidEpochAndRestart(t *testing.T) {
	cfg := liveness.DefaultConfig()
	cfg.MinSamples = 1
	cfg.MinReporters = 1
	cfg.WindowFloor = 1
	cfg.WindowCeil = 1

	store := newFormalLivenessMemStore()
	tracker := liveness.NewTracker(cfg)
	tracker.SetStore(store)
	                                                                                             
	tracker.SetActivationChurnPolicy(10, 1, 2)

	addrs := make([]string, 6)
	for i := 0; i < 6; i++ {
		addrs[i] = newMinerTestKey(t).GetAddress()
	}
	                                                                                   
	for i := 0; i < 3; i++ {
		if _, err := tracker.RegisterMinerAtHeight(store, addrs[i], protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatal(err)
		}
	}
	                                          
	for i := 3; i < 6; i++ {
		if _, err := tracker.RegisterMinerAtHeight(store, addrs[i], protocol.MinMinerStakeRaw, 1); err != nil {
			t.Fatal(err)
		}
	}

	                                                                                   
	                                                                        
	tracker.ProcessBlockWithOnlineReporter(store, 2, "rep-1", []uint32{3, 4, 5}, nil, []uint32{3, 4, 5})
	if liveness.MinerState(tracker.GetMinerSnapshot(addrs[3]).State) != liveness.StateActive {
		t.Fatal("Epoch 0 failed to promote lowest-index eligible miner 3 (Epoch 0 init may be stuck at quota=0)")
	}
	if liveness.MinerState(tracker.GetMinerSnapshot(addrs[4]).State) != liveness.StateProbation ||
		liveness.MinerState(tracker.GetMinerSnapshot(addrs[5]).State) != liveness.StateProbation {
		t.Fatal("Epoch 0 exceeded quota=1 or violated FIFO order")
	}

	                                                                
	                                                                            
	tracker.ProcessBlockWithOnlineReporter(store, 3, "rep-2", []uint32{4, 5}, nil, []uint32{4, 5})
	if liveness.MinerState(tracker.GetMinerSnapshot(addrs[4]).State) != liveness.StateProbation {
		t.Fatal("mid-epoch activeCount increase inflated Epoch 0 quota beyond snapshot=1")
	}

	                                                                                      
	                                                                                   
	if err := tracker.ReloadFromDBChecked(); err != nil {
		t.Fatalf("ReloadFromDBChecked: %v", err)
	}
	tracker.ProcessBlockWithOnlineReporter(store, 4, "rep-3", []uint32{4, 5}, nil, []uint32{4, 5})
	if liveness.MinerState(tracker.GetMinerSnapshot(addrs[4]).State) != liveness.StateProbation ||
		liveness.MinerState(tracker.GetMinerSnapshot(addrs[5]).State) != liveness.StateProbation {
		t.Fatal("restart lost persisted ActivationChurnUsed and over-promoted in Epoch 0")
	}

	                                                                                                        
	                                                                                         
	tracker.ProcessBlockWithOnlineReporter(store, 10, "rep-4", []uint32{4, 5}, nil, []uint32{4, 5})
	if liveness.MinerState(tracker.GetMinerSnapshot(addrs[4]).State) != liveness.StateActive ||
		liveness.MinerState(tracker.GetMinerSnapshot(addrs[5]).State) != liveness.StateActive {
		t.Fatal("deferred Probation miners 4 & 5 failed to promote in Epoch 1 with quota=2")
	}
}

                                                                               
                                                                                                     
                                                                                  
                                                                                                        
func TestFormalConsensusHardeningExitFreezeUnionAndDualEntry(t *testing.T) {
	chains := []struct {
		name         string
		chainID      uint64
		kickedFreeze uint64
	}{
		{name: "local20-100-vs-300", chainID: protocol.Local20ChainID, kickedFreeze: protocol.Local20KickedExitFreezeBlocks},
		{name: "prod-100-vs-120960", chainID: protocol.ProductionChainID, kickedFreeze: protocol.KickedExitFreezeBlocks},
	}

	for _, tc := range chains {
		t.Run(tc.name, func(t *testing.T) {
			const exitHeight uint64 = 10
			sv := newFormalMinerExitStateView()
			store := newFormalLivenessMemStore()
			tracker := liveness.NewTracker(liveness.DefaultConfig())
			tracker.SetStore(store)
			exec := &Executor{LivenessTracker: tracker, networkChainID: tc.chainID}
			if err := exec.applyChainProbationPolicy(); err != nil {
				t.Fatal(err)
			}

			                                     
			                                                                                      
			                                                                                      
			                                                                                       
			legacyKicked := newMinerTestKey(t).GetAddress()
			recordKicked := newMinerTestKey(t).GetAddress()
			voluntary := newMinerTestKey(t).GetAddress()

			stakeStr := fmt.Sprintf("%d", protocol.MinMinerStakeRaw)
			seedFrozen := func(idx uint32, addr string, infoKicked, recKicked bool) {
				seedMinerTestAccount(t, sv, &pb.Account{
					Address: addr, RewardAddress: addr, Index: uint64(idx), IsMiner: false,
				}, stakeStr, stakeStr)
				recBytes, err := MarshalProto(&pb.MinerExitRecord{
					MinerAddress:  addr,
					RewardAddress: addr,
					ExitHeight:    exitHeight,
					Kicked:        recKicked,
				})
				if err != nil {
					t.Fatal(err)
				}
				sv.Set(keys.KeyMinerExitRecord(addr), recBytes)

				mBytes, err := json.Marshal(&liveness.MinerInfo{
					Index:      idx,
					Address:    addr,
					State:      liveness.StateFrozen,
					Stake:      protocol.MinMinerStakeRaw,
					ExitHeight: exitHeight,
					Kicked:     infoKicked,
				})
				if err != nil {
					t.Fatal(err)
				}
				store.Set(keys.KeyLivenessMiner(idx), mBytes)
				sv.Set(keys.KeyLivenessMiner(idx), mBytes)
			}

			seedFrozen(0, legacyKicked, true, false)
			seedFrozen(1, recordKicked, false, true)
			seedFrozen(2, voluntary, false, false)
			gBytes, _ := json.Marshal(&liveness.GlobalInfo{NextIndex: 3})
			store.Set(keys.KeyLivenessGlobal(), gBytes)
			if err := tracker.ReloadFromDBChecked(); err != nil {
				t.Fatal(err)
			}

			tryAddTx := func(addr string) bool {
				handler := &MinerTxHandler{}
				tx := &pb.AnyTx{
					Content: &pb.AnyTx_MinerTx{
						MinerTx: &pb.MinerTx{
							Base:         &pb.BaseMessage{TxId: "rejoin-" + addr, FromAddress: addr},
							Op:           pb.OrderOp_ADD,
							MinerAddress: addr,
							Amount:       stakeStr,
						},
					},
				}
				_, receipt, err := handler.DryRun(tx, sv)
				return err == nil && receipt != nil && receipt.Status == "SUCCEED"
			}

			                                                      
			if err := exec.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: exitHeight + protocol.VoluntaryExitFreezeBlocks - 1}}, sv); err != nil {
				t.Fatal(err)
			}
			for _, addr := range []string{legacyKicked, recordKicked, voluntary} {
				if _, exists, _ := sv.Get(keys.KeyMinerExitRecord(addr)); !exists {
					t.Fatalf("miner %s unlocked before voluntary freeze boundary", addr)
				}
				if tryAddTx(addr) {
					t.Fatalf("MinerTx ADD admitted frozen miner %s before voluntary freeze boundary", addr)
				}
			}

			                                                                                           
			                                                                            
			hVol := exitHeight + protocol.VoluntaryExitFreezeBlocks
			if err := exec.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: hVol}}, sv); err != nil {
				t.Fatal(err)
			}
			if _, exists, _ := sv.Get(keys.KeyMinerExitRecord(voluntary)); exists {
				t.Fatal("voluntary miner was NOT unlocked at VoluntaryExitFreezeBlocks=100")
			}
			if tracker.IsRegistered(voluntary) {
				t.Fatal("voluntary miner remained registered in liveness tracker after unlock")
			}
			if bal := GetBalance(sv, voluntary, assetid.FB); bal.MinerLockedBalance != "0" {
				t.Fatalf("voluntary miner locked balance not released: %+v", bal)
			}
			for _, kickedAddr := range []string{legacyKicked, recordKicked} {
				if _, exists, _ := sv.Get(keys.KeyMinerExitRecord(kickedAddr)); !exists {
					t.Fatalf("kicked miner %s unlocked prematurely at voluntary boundary %d", kickedAddr, hVol)
				}
				if tryAddTx(kickedAddr) {
					t.Fatalf("MinerTx ADD allowed kicked miner %s rejoin at %d", kickedAddr, hVol)
				}
			}
			                                                                                            
			if _, err := tracker.RegisterMinerAtHeight(store, legacyKicked, protocol.MinMinerStakeRaw, hVol); err == nil {
				t.Fatalf("RegisterMinerAtHeight allowed kicked miner rejoin at voluntary boundary %d < %d", hVol, exitHeight+tc.kickedFreeze)
			}

			                                                     
			hBeforeKicked := exitHeight + tc.kickedFreeze - 1
			if err := exec.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: hBeforeKicked}}, sv); err != nil {
				t.Fatal(err)
			}
			for _, kickedAddr := range []string{legacyKicked, recordKicked} {
				if _, exists, _ := sv.Get(keys.KeyMinerExitRecord(kickedAddr)); !exists {
					t.Fatalf("kicked miner %s unlocked 1 block early at %d", kickedAddr, hBeforeKicked)
				}
			}
			if _, err := tracker.RegisterMinerAtHeight(store, legacyKicked, protocol.MinMinerStakeRaw, hBeforeKicked); err == nil {
				t.Fatalf("RegisterMinerAtHeight allowed kicked miner rejoin 1 block early at %d", hBeforeKicked)
			}

			                                                                                     
			hKicked := exitHeight + tc.kickedFreeze
			if err := exec.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: hKicked}}, sv); err != nil {
				t.Fatal(err)
			}
			for _, kickedAddr := range []string{legacyKicked, recordKicked} {
				if _, exists, _ := sv.Get(keys.KeyMinerExitRecord(kickedAddr)); exists {
					t.Fatalf("kicked miner %s failed to unlock at exact boundary %d", kickedAddr, hKicked)
				}
				if tracker.IsRegistered(kickedAddr) {
					t.Fatalf("kicked miner %s still registered in tracker after unlock at %d", kickedAddr, hKicked)
				}
				if _, err := tracker.RegisterMinerAtHeight(store, kickedAddr, protocol.MinMinerStakeRaw, hKicked); err != nil {
					t.Fatalf("kicked miner %s failed to rejoin at %d after unlock: %v", kickedAddr, hKicked, err)
				}
			}
		})
	}
}
