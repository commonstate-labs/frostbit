package certchain

import (
	"bytes"
	"dex/interfaces"
	"dex/pb"
	"dex/utils"
	"testing"

	"go.dedis.ch/kyber/v3"
	"google.golang.org/protobuf/proto"
)

func assembleWeightedCert(t *testing.T, height, prev uint64, blockHash, stateRoot []byte, current map[uint32]*MinerSnapshot, diffs []MinerDiffEntry, signers []minerKey) *pb.CheckpointCertificate {
	t.Helper()
	committee, _, err := SelectTopStakeCommittee(current)
	if err != nil {
		t.Fatal(err)
	}
	next, _ := cloneMinerSet(current)
	if err := applyMinerDiffs(next, diffs); err != nil {
		t.Fatal(err)
	}
	nextRoot, err := ValidatorSetRoot(pb.GetDefaultChainID(), next)
	if err != nil {
		t.Fatal(err)
	}
	digest := ComputeCertDigest(CertDigestInput{
		ChainID:              pb.GetDefaultChainID(),
		Height:               height,
		BlockHash:            blockHash,
		StateRoot:            stateRoot,
		PrevCheckpoint:       prev,
		MinerCount:           uint32(len(current)),
		CommitteeVersion:     CommitteeVersionWeightedTopStakeV3,
		CommitteeSize:        uint32(len(committee)),
		NextValidatorSetRoot: nextRoot,
		Diffs:                diffs,
	})
	var maxIdx uint32
	for _, s := range signers {
		if s.idx > maxIdx {
			maxIdx = s.idx
		}
	}
	bitmap := make([]byte, maxIdx/8+1)
	sigs := make([][]byte, 0, len(signers))
	pubs := make([]kyber.Point, 0, len(signers))
	for _, s := range signers {
		sig, err := utils.BLSSignWithCache(s.priv, string(digest))
		if err != nil {
			t.Fatal(err)
		}
		sigs = append(sigs, sig)
		pubs = append(pubs, s.pub)
		bitmap[s.idx/8] |= 1 << (s.idx % 8)
	}
	agg, err := utils.AggregateBLS(sigs)
	if err != nil {
		t.Fatal(err)
	}
	return &pb.CheckpointCertificate{
		Height:               height,
		BlockHash:            blockHash,
		StateRoot:            stateRoot,
		Diffs:                minerDiffsToPB(diffs),
		Bitmap:               bitmap,
		AggSig:               agg,
		PrevCheckpoint:       prev,
		MinerCount:           uint32(len(current)),
		SignerCount:          int32(len(signers)),
		ChainId:              pb.GetDefaultChainID(),
		CommitteeVersion:     CommitteeVersionWeightedTopStakeV3,
		CommitteeSize:        uint32(len(committee)),
		NextValidatorSetRoot: nextRoot,
	}
}

func TestCertChainV3WeightedQuorum7HeavyVs12Light(t *testing.T) {
	                                                                                                        
	all := makeMiners(t, 19)
	genesis := make(map[uint32]*MinerSnapshot, 19)
	bootstrap := make([]MinerSnapshot, 0, 19)
	active := make([]interfaces.CertMinerSnapshot, 0, 19)
	for i, mk := range all {
		raw, err := utils.SerializePublicKey(mk.pub)
		if err != nil {
			t.Fatal(err)
		}
		w := uint64(1)
		if i < 7 {
			w = 10
		}
		snap := MinerSnapshot{Index: mk.idx, Address: mk.addr, PubKey: raw, EffectiveWeight: w}
		genesis[mk.idx] = &snap
		bootstrap = append(bootstrap, snap)
		active = append(active, interfaces.CertMinerSnapshot{
			Index: mk.idx, Address: mk.addr, PublicKey: append([]byte(nil), raw...), EffectiveWeight: w,
		})
	}

	                                                                                                 
	store := newMemoryCertStore()
	tr := NewTracker(Config{CheckpointInterval: 5, Quorum: 0.667})
	tr.SetStore(store)
	if err := tr.UpdateMinerSet(bootstrap); err != nil {
		t.Fatal(err)
	}
	tr.OnCheckpointExecuted(5, []byte("blk-5"), []byte("root-5"), active)
	digest, ok := tr.GetPendingCertDigest(5)
	if !ok {
		t.Fatal("missing pending cert digest at 5")
	}
	                                                    
	for i := 0; i < 5; i++ {
		sig, err := utils.BLSSignWithCache(all[i].priv, string(digest))
		if err != nil {
			t.Fatal(err)
		}
		if err := tr.ProcessCertSign(5, all[i].addr, sig, digest); err != nil {
			t.Fatal(err)
		}
	}
	if _, exists := tr.GetCertificate(5); exists {
		t.Fatal("assembled cert prematurely at weight 50 < 55")
	}
	                                                                                            
	sig5, err := utils.BLSSignWithCache(all[5].priv, string(digest))
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.ProcessCertSign(5, all[5].addr, sig5, digest); err != nil {
		t.Fatal(err)
	}
	rawCert, exists := tr.GetCertificate(5)
	if !exists {
		t.Fatal("failed to assemble V3 cert at weight 60 >= 55")
	}
	var cert pb.CheckpointCertificate
	if err := proto.Unmarshal(rawCert, &cert); err != nil {
		t.Fatal(err)
	}
	if cert.CommitteeVersion != CommitteeVersionWeightedTopStakeV3 {
		t.Fatalf("CommitteeVersion=%d want %d", cert.CommitteeVersion, CommitteeVersionWeightedTopStakeV3)
	}
	h, root, err := VerifyCertChain(genesis, []*pb.CheckpointCertificate{&cert}, 0.667, 5)
	if err != nil || h != 5 || !bytes.Equal(root, []byte("root-5")) {
		t.Fatalf("VerifyCertChain failed: h=%d root=%q err=%v", h, root, err)
	}

	                                                                             
	lightCert := assembleWeightedCert(t, 5, 0, []byte("blk-5"), []byte("root-5"), genesis, nil, all[7:])
	if _, _, err := VerifyCertChain(genesis, []*pb.CheckpointCertificate{lightCert}, 0.667, 5); err == nil {
		t.Fatal("accepted V3 cert signed only by 12 light miners (weight 12 < 55)")
	}
}

func TestCertChainV3RejectsVersionDowngradeAndOverMaxDiffWeight(t *testing.T) {
	miners := makeMiners(t, 4)
	genesis := minerSetMap(miners[:3])
	valid := assembleCert(t, 5, 0, []byte("blk-5"), []byte("root-5"), nil, miners[:3])

	                                       
	for _, oldVer := range []uint32{1, 2} {
		downgraded := proto.Clone(valid).(*pb.CheckpointCertificate)
		downgraded.CommitteeVersion = oldVer
		if _, _, err := VerifyCertChain(genesis, []*pb.CheckpointCertificate{downgraded}, 0.667, 5); err == nil {
			t.Fatalf("accepted downgraded committee version %d", oldVer)
		}
	}

	                                                         
	pub3, err := utils.SerializePublicKey(miners[3].pub)
	if err != nil {
		t.Fatal(err)
	}
	for _, badWeight := range []uint64{0, 11, 100} {
		clone, _ := cloneMinerSet(genesis)
		err := applyMinerDiffs(clone, []MinerDiffEntry{{
			Index: 3, Joined: true, Address: miners[3].addr, PubKey: pub3, EffectiveWeight: badWeight,
		}})
		if err == nil {
			t.Fatalf("applyMinerDiffs accepted out-of-bounds weight %d", badWeight)
		}
	}
}
