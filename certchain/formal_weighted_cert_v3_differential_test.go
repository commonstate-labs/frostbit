package certchain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"testing"

	"dex/formal/itftrace"
	"dex/interfaces"
	"dex/pb"
	"dex/protocol"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

type formalCertRecordModel struct {
	Present      bool
	Height       int64
	Branch       int64
	Version      int64
	Signers      map[int64]struct{}
	SignedWeight int64
	NextActive   map[int64]struct{}
	NextWeights  map[int64]int64
}

type formalCertV3ModelState struct {
	Height             int64
	Active             map[int64]struct{}
	Weights            map[int64]int64
	PendingNextActive  map[int64]struct{}
	PendingNextWeights map[int64]int64
	Committee          map[int64]struct{}
	Byzantine          map[int64]struct{}
	CertA              formalCertRecordModel
	CertB              formalCertRecordModel
	LastRejected       bool
	DiffCount          int64
}

func decodeFormalCertRecord(raw json.RawMessage) (formalCertRecordModel, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return formalCertRecordModel{}, err
	}
	sub := itftrace.State{Values: fields}
	var out formalCertRecordModel
	var err error
	if out.Present, err = sub.Bool("present"); err != nil {
		return out, err
	}
	if out.Height, err = sub.Int("height"); err != nil {
		return out, err
	}
	if out.Branch, err = sub.Int("branch"); err != nil {
		return out, err
	}
	if out.Version, err = sub.Int("version"); err != nil {
		return out, err
	}
	if out.Signers, err = sub.SetInts("signers"); err != nil {
		return out, err
	}
	if out.SignedWeight, err = sub.Int("signedWeight"); err != nil {
		return out, err
	}
	if out.NextActive, err = sub.SetInts("nextActive"); err != nil {
		return out, err
	}
	if out.NextWeights, err = sub.MapIntInt("nextWeights"); err != nil {
		return out, err
	}
	return out, nil
}

func decodeFormalCertV3State(s itftrace.State) (formalCertV3ModelState, error) {
	var out formalCertV3ModelState
	var err error
	if out.Height, err = s.Int("height"); err != nil {
		return out, err
	}
	if out.Active, err = s.SetInts("active"); err != nil {
		return out, err
	}
	if out.Weights, err = s.MapIntInt("weights"); err != nil {
		return out, err
	}
	if out.PendingNextActive, err = s.SetInts("pendingNextActive"); err != nil {
		return out, err
	}
	if out.PendingNextWeights, err = s.MapIntInt("pendingNextWeights"); err != nil {
		return out, err
	}
	if out.Committee, err = s.SetInts("committee"); err != nil {
		return out, err
	}
	if out.Byzantine, err = s.SetInts("byzantine"); err != nil {
		return out, err
	}
	rawA, err := s.Raw("certA")
	if err != nil {
		return out, err
	}
	if out.CertA, err = decodeFormalCertRecord(rawA); err != nil {
		return out, err
	}
	rawB, err := s.Raw("certB")
	if err != nil {
		return out, err
	}
	if out.CertB, err = decodeFormalCertRecord(rawB); err != nil {
		return out, err
	}
	if out.LastRejected, err = s.Bool("lastRejected"); err != nil {
		return out, err
	}
	if out.DiffCount, err = s.Int("diffCount"); err != nil {
		return out, err
	}
	return out, nil
}

type formalMemCertStore struct {
	kv map[string][]byte
}

func newFormalMemCertStore() *formalMemCertStore {
	return &formalMemCertStore{kv: make(map[string][]byte)}
}

func (s *formalMemCertStore) Get(key string) ([]byte, error) {
	v, ok := s.kv[key]
	if !ok {
		return nil, fmt.Errorf("not found: %s", key)
	}
	return append([]byte(nil), v...), nil
}

func (s *formalMemCertStore) EnqueueSet(key, value string) {
	s.kv[key] = []byte(value)
}

func (s *formalMemCertStore) Scan(prefix string) (map[string][]byte, error) {
	out := make(map[string][]byte)
	for k, v := range s.kv {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			out[k] = append([]byte(nil), v...)
		}
	}
	return out, nil
}

func buildSignedV3Cert(
	t *testing.T,
	height, prevHeight uint64,
	blockHash, stateRoot []byte,
	version uint32,
	currentSet, nextSet map[uint32]*MinerSnapshot,
	allKeys []minerKey,
	signerIDs []uint32,
) *pb.CheckpointCertificate {
	t.Helper()
	chainID := pb.GetDefaultChainID()
	committee, _, err := SelectTopStakeCommittee(currentSet)
	if err != nil {
		t.Fatalf("SelectTopStakeCommittee: %v", err)
	}
	diffs := DiffMinerSets(currentSet, nextSet)
	nextRoot, err := ValidatorSetRoot(chainID, nextSet)
	if err != nil {
		t.Fatalf("ValidatorSetRoot: %v", err)
	}
	digest := ComputeCertDigest(CertDigestInput{
		ChainID:              chainID,
		Height:               height,
		BlockHash:            blockHash,
		StateRoot:            stateRoot,
		PrevCheckpoint:       prevHeight,
		MinerCount:           uint32(len(currentSet)),
		CommitteeVersion:     version,
		CommitteeSize:        uint32(len(committee)),
		NextValidatorSetRoot: nextRoot,
		Diffs:                diffs,
	})
	sortedSigners := append([]uint32(nil), signerIDs...)
	sort.Slice(sortedSigners, func(i, j int) bool { return sortedSigners[i] < sortedSigners[j] })
	maxIdx := sortedSigners[len(sortedSigners)-1]
	bitmap := make([]byte, int(maxIdx/8)+1)
	sigs := make([][]byte, 0, len(sortedSigners))
	for _, idx := range sortedSigners {
		bitmap[idx/8] |= 1 << (idx % 8)
		sig, err := utils.BLSSignWithCache(allKeys[idx].priv, string(digest))
		if err != nil {
			t.Fatalf("BLSSign miner %d: %v", idx, err)
		}
		sigs = append(sigs, sig)
	}
	aggSig, err := utils.AggregateBLS(sigs)
	if err != nil {
		t.Fatalf("AggregateBLS: %v", err)
	}
	return &pb.CheckpointCertificate{
		Height:               height,
		BlockHash:            append([]byte(nil), blockHash...),
		StateRoot:            append([]byte(nil), stateRoot...),
		Diffs:                minerDiffsToPB(diffs),
		Bitmap:               bitmap,
		AggSig:               aggSig,
		PrevCheckpoint:       prevHeight,
		MinerCount:           uint32(len(currentSet)),
		SignerCount:          int32(len(sortedSigners)),
		ChainId:              chainID,
		CommitteeVersion:     version,
		CommitteeSize:        uint32(len(committee)),
		NextValidatorSetRoot: nextRoot,
	}
}

func makeMinerSetFromModel(t *testing.T, allKeys []minerKey, active map[int64]struct{}, weights map[int64]int64) map[uint32]*MinerSnapshot {
	t.Helper()
	out := make(map[uint32]*MinerSnapshot, len(active))
	for id := range active {
		idx := uint32(id)
		pub, err := utils.SerializePublicKey(allKeys[idx].pub)
		if err != nil {
			t.Fatalf("serialize pubkey %d: %v", idx, err)
		}
		out[idx] = &MinerSnapshot{
			Index:           idx,
			Address:         allKeys[idx].addr,
			PubKey:          pub,
			EffectiveWeight: uint64(weights[id]),
		}
	}
	return out
}

func TestFormalConsensusHardeningCertV3ITF(t *testing.T) {
	cases := []struct {
		name string
		env  string
	}{
		{name: "diff-upsert-and-v2-reject", env: "DEX_FORMAL_ITF_WEIGHTED_CERTCHAIN_V3"},
		{name: "strict-integer-quorum-boundary", env: "DEX_FORMAL_ITF_WEIGHTED_CERTCHAIN_BOUNDARY"},
	}
	if os.Getenv(cases[0].env) == "" {
		t.Skip("certchain V3 ITF env vars are set by formal/formal_consensus_security_hardening.ps1")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.env)
			if path == "" {
				t.Fatalf("missing required ITF env %s", tc.env)
			}
			replayFormalCertV3ITF(t, path)
		})
	}
}

func replayFormalCertV3ITF(t *testing.T, path string) {
	t.Helper()
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatalf("load ITF %s: %v", path, err)
	}
	if len(trace.States) < 2 {
		t.Fatalf("trace %s has too few states: %d", path, len(trace.States))
	}

	const interval uint64 = 10
	allKeys := makeMiners(t, 5)
	prev, err := decodeFormalCertV3State(trace.States[0])
	if err != nil {
		t.Fatalf("decode state[0]: %v", err)
	}
	genesisSet := makeMinerSetFromModel(t, allKeys, prev.Active, prev.Weights)
	if err := validateMinerSet(genesisSet); err != nil {
		t.Fatalf("genesis miner set invalid: %v", err)
	}

	                                                                                                
	assertTopKOrderAgrees := func(step int, active map[int64]struct{}, weights map[int64]int64, modelComm map[int64]struct{}) {
		set := makeMinerSetFromModel(t, allKeys, active, weights)
		ordered := make([]*MinerSnapshot, 0, len(set))
		for _, m := range set {
			ordered = append(ordered, m)
		}
		sort.Slice(ordered, func(i, j int) bool {
			if ordered[i].EffectiveWeight != ordered[j].EffectiveWeight {
				return ordered[i].EffectiveWeight > ordered[j].EffectiveWeight
			}
			return ordered[i].Index < ordered[j].Index
		})
		capSize := 4
		if len(ordered) < capSize {
			capSize = len(ordered)
		}
		if len(modelComm) != capSize {
			t.Fatalf("step %d: model committee size=%d want=%d", step, len(modelComm), capSize)
		}
		for _, m := range ordered[:capSize] {
			if _, ok := modelComm[int64(m.Index)]; !ok {
				t.Fatalf("step %d: top-ranked miner %d (w=%d) missing from model committee", step, m.Index, m.EffectiveWeight)
			}
		}
	}
	assertTopKOrderAgrees(0, prev.Active, prev.Weights, prev.Committee)

	var acceptedChain []*pb.CheckpointCertificate

	for i := 1; i < len(trace.States); i++ {
		cur, err := decodeFormalCertV3State(trace.States[i])
		if err != nil {
			t.Fatalf("decode state[%d]: %v", i, err)
		}
		assertTopKOrderAgrees(i, cur.Active, cur.Weights, cur.Committee)

		curSet := makeMinerSetFromModel(t, allKeys, cur.Active, cur.Weights)
		nextSet := makeMinerSetFromModel(t, allKeys, cur.PendingNextActive, cur.PendingNextWeights)

		                                                                                                                   
		if cur.DiffCount > prev.DiffCount {
			diffs := DiffMinerSets(curSet, nextSet)
			if len(diffs) == 0 {
				t.Fatalf("step %d: matured stake upsert produced empty DiffMinerSets", i)
			}
			applied, _ := cloneMinerSet(curSet)
			if err := applyMinerDiffs(applied, diffs); err != nil {
				t.Fatalf("step %d: applyMinerDiffs failed: %v", i, err)
			}
			r1, err := ValidatorSetRoot(pb.GetDefaultChainID(), applied)
			if err != nil {
				t.Fatalf("step %d: ValidatorSetRoot(applied): %v", i, err)
			}
			r2, err := ValidatorSetRoot(pb.GetDefaultChainID(), nextSet)
			if err != nil {
				t.Fatalf("step %d: ValidatorSetRoot(nextSet): %v", i, err)
			}
			if !bytes.Equal(r1, r2) {
				t.Fatalf("step %d: ValidatorSetRoot mismatch after DiffMinerSets upsert", i)
			}
		}

		                                                                                      
		                                                                              
		if cur.LastRejected && !prev.LastRejected {
			cpHeight := uint64(cur.Height) * interval
			prevCP := cpHeight - interval
			                                                                                
			allIdx := make([]uint32, 0, len(curSet))
			for idx := range curSet {
				allIdx = append(allIdx, idx)
			}
			v2Cert := buildSignedV3Cert(t, cpHeight, prevCP, []byte("blk"), []byte("root"), 2, curSet, nextSet, allKeys, allIdx)
			if _, _, err := VerifyCertChain(genesisSet, append(append([]*pb.CheckpointCertificate(nil), acceptedChain...), v2Cert), 0.667, interval); err == nil {
				t.Fatalf("step %d: VerifyCertChain accepted V2 downgrade certificate", i)
			}
			                                                                                            
			if len(curSet) == 3 && committeeTotalWeight(curSet) == 5 {
				subQuorumCert := buildSignedV3Cert(t, cpHeight, prevCP, []byte("blk"), []byte("root"), CommitteeVersionWeightedTopStakeV3, curSet, nextSet, allKeys, []uint32{0, 2})
				if _, _, err := VerifyCertChain(genesisSet, append(append([]*pb.CheckpointCertificate(nil), acceptedChain...), subQuorumCert), 0.667, interval); err == nil {
					t.Fatalf("step %d: VerifyCertChain accepted weight-3 cert under W=5 (threshold must be 4)", i)
				}
			}
		}

		                                                                                                                 
		if cur.CertA.Present && !prev.CertA.Present {
			cpHeight := uint64(cur.Height) * interval
			prevCP := cpHeight - interval
			signers := make([]uint32, 0, len(cur.CertA.Signers))
			var goSignedWeight uint64
			for sid := range cur.CertA.Signers {
				idx := uint32(sid)
				signers = append(signers, idx)
				goSignedWeight += curSet[idx].EffectiveWeight
			}
			if int64(goSignedWeight) != cur.CertA.SignedWeight {
				t.Fatalf("step %d: signedWeight=%d want=%d", i, goSignedWeight, cur.CertA.SignedWeight)
			}
			                                                                                
			                                                                                        
			                                                                                                      
			prodTotalW := committeeTotalWeight(curSet)
			prodThreshold := WeightedQuorumThreshold(prodTotalW)
			verifySigners := append([]uint32(nil), signers...)
			verifyWeight := goSignedWeight
			if verifyWeight < prodThreshold {
				                                                                                       
				                                                                                     
				                                                     
				subCert := buildSignedV3Cert(t, cpHeight, prevCP, []byte(fmt.Sprintf("blk-%d", cpHeight)), []byte(fmt.Sprintf("root-%d", cpHeight)), CommitteeVersionWeightedTopStakeV3, curSet, nextSet, allKeys, signers)
				if _, _, err := VerifyCertChain(genesisSet, append(append([]*pb.CheckpointCertificate(nil), acceptedChain...), subCert), 0.667, interval); err == nil {
					t.Fatalf("step %d: VerifyCertChain accepted signedWeight=%d < prodThreshold=%d", i, verifyWeight, prodThreshold)
				}
				for idx, m := range curSet {
					present := false
					for _, s := range verifySigners {
						if s == idx {
							present = true
							break
						}
					}
					if !present {
						verifySigners = append(verifySigners, idx)
						verifyWeight += m.EffectiveWeight
						if verifyWeight >= prodThreshold {
							break
						}
					}
				}
			}
			cert := buildSignedV3Cert(
				t,
				cpHeight,
				prevCP,
				[]byte(fmt.Sprintf("blk-%d", cpHeight)),
				[]byte(fmt.Sprintf("root-%d", cpHeight)),
				CommitteeVersionWeightedTopStakeV3,
				curSet,
				nextSet,
				allKeys,
				verifySigners,
			)
			acceptedChain = append(acceptedChain, cert)
			gotH, _, err := VerifyCertChain(genesisSet, acceptedChain, 0.667, interval)
			if err != nil {
				t.Fatalf("step %d: VerifyCertChain rejected valid V3 chain: %v", i, err)
			}
			if gotH != cpHeight {
				t.Fatalf("step %d: verified height=%d want=%d", i, gotH, cpHeight)
			}
		}

		prev = cur
	}
}

                                                                         
                                                                                  
                                                                                  
func TestFormalConsensusHardeningCertV3WeightBoundsAndTop100Cutoff(t *testing.T) {
	                                              
	weightCases := []struct {
		stake uint64
		want  uint64
	}{
		{0, 1},
		{1, 1},
		{protocol.MinMinerStakeRaw - 1, 1},
		{protocol.MinMinerStakeRaw, 1},
		{2 * protocol.MinMinerStakeRaw, 2},
		{9 * protocol.MinMinerStakeRaw, 9},
		{10 * protocol.MinMinerStakeRaw, 10},
		{11 * protocol.MinMinerStakeRaw, 10},
		{^uint64(0), 10},
	}
	for _, tc := range weightCases {
		if got := protocol.ConsensusWeight(tc.stake); got != tc.want {
			t.Fatalf("ConsensusWeight(%d)=%d want=%d", tc.stake, got, tc.want)
		}
	}

	                                                                                                               
	keys := makeMiners(t, 3)
	base := minerSetMap(keys)
	zeroSet, _ := cloneMinerSet(base)
	zeroSet[0].EffectiveWeight = 0
	if err := validateMinerSetStructure(zeroSet); err == nil {
		t.Fatal("validateMinerSetStructure accepted weight 0")
	}
	overSet, _ := cloneMinerSet(base)
	overSet[0].EffectiveWeight = protocol.MaxConsensusWeight + 1
	if err := validateMinerSetStructure(overSet); err == nil {
		t.Fatalf("validateMinerSetStructure accepted out-of-bounds weight %d", overSet[0].EffectiveWeight)
	}
	if _, _, err := SelectTopStakeCommittee(overSet); err == nil {
		t.Fatal("SelectTopStakeCommittee accepted weight > 10")
	}
	if err := applyMinerDiffs(base, []MinerDiffEntry{{
		Index: 0, Joined: true, Address: base[0].Address, PubKey: base[0].PubKey, EffectiveWeight: 11,
	}}); err == nil {
		t.Fatal("applyMinerDiffs accepted forged upsert weight 11")
	}

	                                                                                        
	const totalMiners = 105
	allKeys := makeMiners(t, totalMiners)
	genSet := make(map[uint32]*MinerSnapshot, totalMiners)
	for i := 0; i < totalMiners; i++ {
		pub, err := utils.SerializePublicKey(allKeys[i].pub)
		if err != nil {
			t.Fatal(err)
		}
		w := uint64(5)
		if i == 99 {
			w = 2            
		} else if i >= 100 {
			w = 1                         
		}
		genSet[uint32(i)] = &MinerSnapshot{
			Index:           uint32(i),
			Address:         fmt.Sprintf("miner-%03d", i),
			PubKey:          pub,
			EffectiveWeight: w,
		}
	}
	comm1, _, err := SelectTopStakeCommittee(genSet)
	if err != nil {
		t.Fatal(err)
	}
	if len(comm1) != MaxCommitteeSize || comm1[99] == nil || comm1[100] != nil {
		t.Fatalf("initial Top-100 cutoff mismatch: len=%d has99=%v has100=%v", len(comm1), comm1[99] != nil, comm1[100] != nil)
	}

	                                                                                    
	nextSet, _ := cloneMinerSet(genSet)
	nextSet[100].EffectiveWeight = protocol.ConsensusWeight(50 * protocol.MinMinerStakeRaw)
	if nextSet[100].EffectiveWeight != 10 {
		t.Fatalf("expected clamped weight 10, got %d", nextSet[100].EffectiveWeight)
	}
	comm1Signers := make([]uint32, 0, 70)
	for i := uint32(0); i < 70; i++ {
		comm1Signers = append(comm1Signers, i)
	}
	cert10 := buildSignedV3Cert(t, 10, 0, []byte("blk-10"), []byte("root-10"), CommitteeVersionWeightedTopStakeV3, genSet, nextSet, allKeys, comm1Signers)
	comm2, _, err := SelectTopStakeCommittee(nextSet)
	if err != nil {
		t.Fatal(err)
	}
	if len(comm2) != MaxCommitteeSize || comm2[100] == nil || comm2[99] != nil {
		t.Fatalf("post-upsert Top-100 cutoff mismatch: len=%d has100=%v has99=%v", len(comm2), comm2[100] != nil, comm2[99] != nil)
	}
	comm2Signers := make([]uint32, 0, 70)
	comm2Signers = append(comm2Signers, 100)
	for i := uint32(0); i < 69; i++ {
		comm2Signers = append(comm2Signers, i)
	}
	cert20 := buildSignedV3Cert(t, 20, 10, []byte("blk-20"), []byte("root-20"), CommitteeVersionWeightedTopStakeV3, nextSet, nextSet, allKeys, comm2Signers)
	gotH, _, err := VerifyCertChain(genSet, []*pb.CheckpointCertificate{cert10, cert20}, 0.667, 10)
	if err != nil || gotH != 20 {
		t.Fatalf("VerifyCertChain over Top-100 upsert failed: height=%d err=%v", gotH, err)
	}
}

                                                                                 
                                                                               
                                                                  
func TestFormalConsensusHardeningCertV3ThresholdIntersectionAndNoDowngrade(t *testing.T) {
	                                                                                                  
	for w := uint64(1); w <= 1000; w++ {
		thr := WeightedQuorumThreshold(w)
		if thr*3 <= w*2 {
			t.Fatalf("W=%d threshold=%d violates strict >2/3 (3*T <= 2*W)", w, thr)
		}
		if (thr-1)*3 > w*2 {
			t.Fatalf("W=%d threshold=%d is not minimal (3*(T-1) > 2*W)", w, thr)
		}
		maxByz := (w - 1) / 3
		if 2*thr-w <= maxByz {
			t.Fatalf("W=%d threshold=%d breaks honest quorum intersection under byz=%d", w, thr, maxByz)
		}
	}

	                                                                                    
	                                                                                      
	                                                                                 
	keys := makeMiners(t, 3)
	weights := []uint64{2, 2, 1}
	genSet := make(map[uint32]*MinerSnapshot, 3)
	bootstrap := make([]MinerSnapshot, 0, 3)
	active := make([]interfaces.CertMinerSnapshot, 0, 3)
	for i := 0; i < 3; i++ {
		pub, err := utils.SerializePublicKey(keys[i].pub)
		if err != nil {
			t.Fatal(err)
		}
		snap := MinerSnapshot{Index: uint32(i), Address: keys[i].addr, PubKey: pub, EffectiveWeight: weights[i]}
		genSet[uint32(i)] = &snap
		bootstrap = append(bootstrap, snap)
		active = append(active, interfaces.CertMinerSnapshot{
			Index: uint32(i), Address: keys[i].addr, PublicKey: pub, EffectiveWeight: weights[i],
		})
	}

	store := newFormalMemCertStore()
	tracker := NewTracker(Config{CheckpointInterval: 10, Quorum: 0.667})
	tracker.SetStore(store)
	if err := tracker.UpdateMinerSet(bootstrap); err != nil {
		t.Fatal(err)
	}
	tracker.OnCheckpointExecuted(10, []byte("blk-10"), []byte("root-10"), active)
	digest, ok := tracker.GetPendingCertDigest(10)
	if !ok {
		t.Fatal("missing pending cert digest at height 10")
	}

	sig0, err := utils.BLSSignWithCache(keys[0].priv, string(digest))
	if err != nil {
		t.Fatal(err)
	}
	sig2, err := utils.BLSSignWithCache(keys[2].priv, string(digest))
	if err != nil {
		t.Fatal(err)
	}
	if err := tracker.ProcessCertSign(10, keys[0].addr, sig0, digest); err != nil {
		t.Fatal(err)
	}
	if err := tracker.ProcessCertSign(10, keys[2].addr, sig2, digest); err != nil {
		t.Fatal(err)
	}
	                                                                            
	if raw, found := tracker.GetCertificate(10); found && len(raw) > 0 {
		t.Fatal("Tracker assembled certificate at weight 3 < WeightedQuorumThreshold(5)=4")
	}
	                                                           
	subCert := buildSignedV3Cert(t, 10, 0, []byte("blk-10"), []byte("root-10"), CommitteeVersionWeightedTopStakeV3, genSet, genSet, keys, []uint32{0, 2})
	if _, _, err := VerifyCertChain(genSet, []*pb.CheckpointCertificate{subCert}, 0.667, 10); err == nil {
		t.Fatal("VerifyCertChain accepted weight-3 cert under W=5")
	}

	                                                                                       
	sig1, err := utils.BLSSignWithCache(keys[1].priv, string(digest))
	if err != nil {
		t.Fatal(err)
	}
	if err := tracker.ProcessCertSign(10, keys[1].addr, sig1, digest); err != nil {
		t.Fatal(err)
	}
	rawCert, found := tracker.GetCertificate(10)
	if !found || len(rawCert) == 0 {
		t.Fatal("Tracker failed to assemble V3 cert after reaching weighted quorum")
	}
	var assembled pb.CheckpointCertificate
	if err := proto.Unmarshal(rawCert, &assembled); err != nil {
		t.Fatal(err)
	}
	if assembled.CommitteeVersion != CommitteeVersionWeightedTopStakeV3 {
		t.Fatalf("assembled CommitteeVersion=%d want=%d", assembled.CommitteeVersion, CommitteeVersionWeightedTopStakeV3)
	}
	if _, _, err := VerifyCertChain(genSet, []*pb.CheckpointCertificate{&assembled}, 0.667, 10); err != nil {
		t.Fatalf("VerifyCertChain rejected Tracker-assembled V3 cert: %v", err)
	}

	                                                                               
	for _, badVer := range []uint32{1, 2} {
		downgraded := buildSignedV3Cert(t, 10, 0, []byte("blk-10"), []byte("root-10"), badVer, genSet, genSet, keys, []uint32{0, 1})
		if _, _, err := VerifyCertChain(genSet, []*pb.CheckpointCertificate{downgraded}, 0.667, 10); err == nil {
			t.Fatalf("VerifyCertChain accepted downgraded CommitteeVersion=%d", badVer)
		}
	}
}
