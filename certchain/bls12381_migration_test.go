package certchain

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"fmt"
	"sort"
	"testing"

	"dex/interfaces"
	"dex/pb"
	"dex/protocol"
	"dex/utils"

	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
	"google.golang.org/protobuf/proto"
)

type dualKeyMiner struct {
	priv        *ecdsa.PrivateKey
	idx         uint32
	addr        string
	weight      uint64
	bnPub       []byte
	bls12381Pub []byte
}

func makeDualKeyMiners(tb testing.TB, n int) []dualKeyMiner {
	tb.Helper()
	out := make([]dualKeyMiner, n)
	for i := 0; i < n; i++ {
		priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			tb.Fatalf("ecdsa keygen: %v", err)
		}
		bnPoint, err := utils.GetPublicKey(priv)
		if err != nil {
			tb.Fatalf("bn256 pub: %v", err)
		}
		bnRaw, err := utils.SerializePublicKey(bnPoint)
		if err != nil {
			tb.Fatalf("bn256 serialize: %v", err)
		}
		bls12381Raw, err := utils.GetBLS12381PublicKey(priv)
		if err != nil {
			tb.Fatalf("bls12381 pub: %v", err)
		}
		out[i] = dualKeyMiner{
			priv:        priv,
			idx:         uint32(i),
			addr:        fmt.Sprintf("0x%040x", i+1),
			weight:      uint64(1 + (i % int(protocol.MaxConsensusWeight))),
			bnPub:       bnRaw,
			bls12381Pub: bls12381Raw,
		}
	}
	return out
}

func (m dualKeyMiner) pubKeyForAlgo(algo pb.SignAlgo) []byte {
	if algo == pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
		return append([]byte(nil), m.bls12381Pub...)
	}
	return append([]byte(nil), m.bnPub...)
}

func dualMinerSetMap(miners []dualKeyMiner, algo pb.SignAlgo) map[uint32]*MinerSnapshot {
	out := make(map[uint32]*MinerSnapshot, len(miners))
	for _, m := range miners {
		out[m.idx] = &MinerSnapshot{
			Index:           m.idx,
			Address:         m.addr,
			PubKey:          m.pubKeyForAlgo(algo),
			EffectiveWeight: m.weight,
		}
	}
	return out
}

func dualBootstrapSnapshots(miners []dualKeyMiner, algo pb.SignAlgo) []MinerSnapshot {
	out := make([]MinerSnapshot, 0, len(miners))
	for _, m := range miners {
		out = append(out, MinerSnapshot{
			Index:           m.idx,
			Address:         m.addr,
			PubKey:          m.pubKeyForAlgo(algo),
			EffectiveWeight: m.weight,
		})
	}
	return out
}

func dualActiveInterfaces(miners []dualKeyMiner, algo pb.SignAlgo) []interfaces.CertMinerSnapshot {
	out := make([]interfaces.CertMinerSnapshot, 0, len(miners))
	for _, m := range miners {
		out = append(out, interfaces.CertMinerSnapshot{
			Index:           m.idx,
			Address:         m.addr,
			PublicKey:       m.pubKeyForAlgo(algo),
			EffectiveWeight: m.weight,
		})
	}
	return out
}

func signCertDigestForAlgo(tb testing.TB, m dualKeyMiner, digest []byte, algo pb.SignAlgo, dst []byte) []byte {
	tb.Helper()
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2:
		sig, err := utils.BLSSignWithCache(m.priv, string(digest))
		if err != nil {
			tb.Fatalf("bn256 sign: %v", err)
		}
		return sig
	case pb.SignAlgo_SIGN_ALGO_BLS12381_G2:
		if len(dst) == 0 {
			dst = utils.DSTBLS12381CertChain
		}
		sig, err := utils.BLS12381Sign(m.priv, digest, dst)
		if err != nil {
			tb.Fatalf("bls12381 sign: %v", err)
		}
		return sig
	default:
		tb.Fatalf("unsupported algo %v", algo)
		return nil
	}
}

                                                                                                                          
func buildCustomCert(
	tb testing.TB,
	height, prev uint64,
	version uint32,
	signerAlgo pb.SignAlgo,
	dst []byte,
	currentSet, nextSet map[uint32]*MinerSnapshot,
	signers []dualKeyMiner,
) *pb.CheckpointCertificate {
	tb.Helper()
	chainID := pb.GetDefaultChainID()
	committee, _, err := SelectTopStakeCommitteeForAlgo(currentSet, signerAlgo)
	if err != nil {
		tb.Fatalf("SelectTopStakeCommitteeForAlgo: %v", err)
	}
	diffs := DiffMinerSets(currentSet, nextSet)
	nextRoot, err := ValidatorSetRootForVersion(chainID, version, nextSet)
	if err != nil {
		tb.Fatalf("ValidatorSetRootForVersion: %v", err)
	}
	blockHash := []byte(fmt.Sprintf("blk-%d", height))
	stateRoot := []byte(fmt.Sprintf("root-%d", height))
	digest, err := ComputeCertDigestStrict(CertDigestInput{
		ChainID:              chainID,
		Height:               height,
		BlockHash:            blockHash,
		StateRoot:            stateRoot,
		PrevCheckpoint:       prev,
		MinerCount:           uint32(len(currentSet)),
		CommitteeVersion:     version,
		CommitteeSize:        uint32(len(committee)),
		NextValidatorSetRoot: nextRoot,
		Diffs:                diffs,
	})
	if err != nil {
		tb.Fatalf("ComputeCertDigestStrict: %v", err)
	}
	sorted := append([]dualKeyMiner(nil), signers...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].idx < sorted[j].idx })
	maxIdx := sorted[len(sorted)-1].idx
	bitmap := make([]byte, int(maxIdx/8)+1)
	sigs := make([][]byte, 0, len(sorted))
	for _, s := range sorted {
		bitmap[s.idx/8] |= 1 << (s.idx % 8)
		sigs = append(sigs, signCertDigestForAlgo(tb, s, digest, signerAlgo, dst))
	}
	var aggSig []byte
	switch signerAlgo {
	case pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2:
		aggSig, err = utils.AggregateBLS(sigs)
	case pb.SignAlgo_SIGN_ALGO_BLS12381_G2:
		aggSig, err = utils.AggregateBLS12381Signatures(sigs)
	default:
		tb.Fatalf("unsupported signerAlgo %v", signerAlgo)
	}
	if err != nil {
		tb.Fatalf("aggregate sigs: %v", err)
	}
	return &pb.CheckpointCertificate{
		Height:               height,
		BlockHash:            blockHash,
		StateRoot:            stateRoot,
		Diffs:                minerDiffsToPB(diffs),
		Bitmap:               bitmap,
		AggSig:               aggSig,
		PrevCheckpoint:       prev,
		MinerCount:           uint32(len(currentSet)),
		SignerCount:          int32(len(sorted)),
		ChainId:              chainID,
		CommitteeVersion:     version,
		CommitteeSize:        uint32(len(committee)),
		NextValidatorSetRoot: nextRoot,
	}
}

func submitSignsUntilAssembled(t *testing.T, tr *Tracker, height uint64, signers []dualKeyMiner, digest []byte, algo pb.SignAlgo) *pb.CheckpointCertificate {
	t.Helper()
	for _, m := range signers {
		if raw, ok := tr.GetCertificate(height); ok && len(raw) > 0 {
			break
		}
		sig := signCertDigestForAlgo(t, m, digest, algo, utils.DSTBLS12381CertChain)
		if err := tr.ProcessCertSign(height, m.addr, sig, digest); err != nil {
			t.Fatalf("ProcessCertSign(%d, %s): %v", height, m.addr, err)
		}
	}
	return mustParseTrackerCert(t, tr, height)
}

func mustParseTrackerCert(t *testing.T, tr *Tracker, height uint64) *pb.CheckpointCertificate {
	t.Helper()
	raw, ok := tr.GetCertificate(height)
	if !ok || len(raw) == 0 {
		t.Fatalf("missing assembled certificate at height %d", height)
	}
	cert, err := ParseCertificate(raw)
	if err != nil {
		t.Fatalf("ParseCertificate(%d): %v", height, err)
	}
	return cert
}

                                                                                                               
                                                                                          
func TestDiffMinerSetsAndApplyCutoverPublicKeyReplacement(t *testing.T) {
	all := makeDualKeyMiners(t, 6)
	                                       
	prev := dualMinerSetMap(all[:5], pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
	                                                                                                                                 
	nextMiners := []dualKeyMiner{all[0], all[2], all[3], all[4], all[5]}
	next := dualMinerSetMap(nextMiners, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)

	diffs := DiffMinerSets(prev, next)
	if len(diffs) != 6 {
		t.Fatalf("expected 6 diff entries (1 leave + 4 retained key replacements + 1 join), got %d", len(diffs))
	}
	byIdx := make(map[uint32]MinerDiffEntry, len(diffs))
	for _, d := range diffs {
		byIdx[d.Index] = d
	}
	if d, ok := byIdx[1]; !ok || d.Joined {
		t.Fatalf("exited miner 1 must have Joined=false diff, got %+v", d)
	}
	for _, retainedIdx := range []uint32{0, 2, 3, 4} {
		d, ok := byIdx[retainedIdx]
		if !ok || !d.Joined || len(d.PubKey) != utils.BLS12381PublicKeySize || !bytes.Equal(d.PubKey, all[retainedIdx].bls12381Pub) {
			t.Fatalf("retained miner %d must emit Joined=true 96B BLS12-381 replacement diff, got %+v", retainedIdx, d)
		}
	}
	if d, ok := byIdx[5]; !ok || !d.Joined || !bytes.Equal(d.PubKey, all[5].bls12381Pub) {
		t.Fatalf("newly joined miner 5 diff mismatch: %+v", d)
	}

	applied, _ := cloneMinerSet(prev)
	if err := applyMinerDiffsForAlgo(applied, diffs, pb.SignAlgo_SIGN_ALGO_BLS12381_G2); err != nil {
		t.Fatalf("applyMinerDiffsForAlgo: %v", err)
	}
	if err := ValidateMinerSetForAlgo(applied, pb.SignAlgo_SIGN_ALGO_BLS12381_G2); err != nil {
		t.Fatalf("ValidateMinerSetForAlgo after cutover diff failed: %v", err)
	}
	if len(applied) != 5 || applied[1] != nil {
		t.Fatalf("unexpected applied set size=%d has1=%v", len(applied), applied[1] != nil)
	}
	for _, m := range nextMiners {
		got := applied[m.idx]
		if got == nil || !bytes.Equal(got.PubKey, m.bls12381Pub) || got.EffectiveWeight != m.weight {
			t.Fatalf("applied miner %d mismatch: got=%+v", m.idx, got)
		}
	}
	chainID := pb.GetDefaultChainID()
	rApplied, err := ValidatorSetRootForVersion(chainID, CommitteeVersionBLS12381V4, applied)
	if err != nil {
		t.Fatal(err)
	}
	rNext, err := ValidatorSetRootForVersion(chainID, CommitteeVersionBLS12381V4, next)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rApplied, rNext) {
		t.Fatal("V4 ValidatorSetRoot mismatch between applied and target next set")
	}
}

func TestCertDigestAndValidatorSetRootVersionDomainSeparation(t *testing.T) {
	all := makeDualKeyMiners(t, 3)
	set := dualMinerSetMap(all, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
	chainID := pb.GetDefaultChainID()

	r3, err := ValidatorSetRootForVersion(chainID, CommitteeVersionWeightedTopStakeV3, set)
	if err != nil {
		t.Fatal(err)
	}
	r3Compat, err := ValidatorSetRoot(chainID, set)
	if err != nil || !bytes.Equal(r3, r3Compat) {
		t.Fatalf("ValidatorSetRoot compatibility mismatch: err=%v", err)
	}
	r4, err := ValidatorSetRootForVersion(chainID, CommitteeVersionBLS12381V4, set)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(r3, r4) {
		t.Fatal("V3 and V4 ValidatorSetRoot must use distinct domains")
	}
	for _, badVer := range []uint32{0, 1, 2, 5} {
		if _, err := ValidatorSetRootForVersion(chainID, badVer, set); err == nil {
			t.Fatalf("ValidatorSetRootForVersion accepted unsupported version %d", badVer)
		}
	}

	in3 := CertDigestInput{
		ChainID:              chainID,
		Height:               20,
		BlockHash:            []byte("blk-20"),
		StateRoot:            []byte("root-20"),
		PrevCheckpoint:       0,
		MinerCount:           3,
		CommitteeVersion:     CommitteeVersionWeightedTopStakeV3,
		CommitteeSize:        3,
		NextValidatorSetRoot: r3,
	}
	in4 := in3
	in4.CommitteeVersion = CommitteeVersionBLS12381V4
	d3, err := ComputeCertDigestStrict(in3)
	if err != nil {
		t.Fatal(err)
	}
	d4, err := ComputeCertDigestStrict(in4)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(d3, d4) {
		t.Fatal("V3 and V4 cert digests must differ")
	}
	for _, badVer := range []uint32{0, 1, 2, 5} {
		badIn := in3
		badIn.CommitteeVersion = badVer
		if _, err := ComputeCertDigestStrict(badIn); err == nil {
			t.Fatalf("ComputeCertDigestStrict accepted unsupported version %d", badVer)
		}
		if got := ComputeCertDigest(badIn); got != nil {
			t.Fatalf("ComputeCertDigest must fail-closed (nil) for unsupported version %d", badVer)
		}
	}
	if err := ValidateMinerSetForAlgo(set, pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX); err == nil {
		t.Fatal("ValidateMinerSetForAlgo accepted unsupported algorithm")
	}
	if _, _, err := SelectTopStakeCommitteeForAlgo(set, pb.SignAlgo_SIGN_ALGO_UNSPECIFIED); err == nil {
		t.Fatal("SelectTopStakeCommitteeForAlgo accepted unsupported algorithm")
	}
}

                                                                   
                                                                                                                     
                                                                                                                                        
func TestBLS12381OnlineUpgradeFullLifecycle(t *testing.T) {
	chainID := pb.GetDefaultChainID()
	restore := protocol.SetBLS12381ScheduleForTest(chainID, 20, 40)
	defer restore()

	const interval uint64 = 20
	all := makeDualKeyMiners(t, 7)
	genesisMiners := all[:6]                                                                   
	retainedAfter40 := []dualKeyMiner{all[0], all[1], all[2], all[3]}                                                         
	after60 := []dualKeyMiner{all[0], all[1], all[2], all[3], all[6]}                               

	store := &recoveryCertStore{memoryCertStore: newMemoryCertStore()}
	tr := NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
	tr.SetStore(store)
	if err := tr.UpdateMinerSet(dualBootstrapSnapshots(genesisMiners, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)); err != nil {
		t.Fatalf("UpdateMinerSet(BN256 genesis): %v", err)
	}

	                                                                 
	tr.OnCheckpointExecuted(20, []byte("blk-20"), []byte("root-20"), dualActiveInterfaces(genesisMiners, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2))
	digest20, ok := tr.GetPendingCertDigest(20)
	if !ok {
		t.Fatal("missing pending digest at height 20")
	}
	cert20 := submitSignsUntilAssembled(t, tr, 20, genesisMiners, digest20, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
	if cert20.CommitteeVersion != CommitteeVersionWeightedTopStakeV3 {
		t.Fatalf("cert 20 version=%d want V3", cert20.CommitteeVersion)
	}

	                                                                                                
	tr.OnCheckpointExecuted(40, []byte("blk-40"), []byte("root-40"), dualActiveInterfaces(retainedAfter40, pb.SignAlgo_SIGN_ALGO_BLS12381_G2))
	digest40, ok := tr.GetPendingCertDigest(40)
	if !ok {
		t.Fatal("missing pending digest at cutover height 40")
	}
	                                                                                                           
	for _, m := range genesisMiners[:2] {
		sig := signCertDigestForAlgo(t, m, digest40, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, nil)
		if err := tr.ProcessCertSign(40, m.addr, sig, digest40); err != nil {
			t.Fatalf("ProcessCertSign(40 partial, %s): %v", m.addr, err)
		}
	}
	if _, assembled := tr.GetCertificate(40); assembled {
		t.Fatal("cert 40 should not assemble with only 2 partial signers")
	}

	                                                           
	restarted40 := NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
	restarted40.db = store
	if err := restarted40.ReloadFromDBChecked(); err != nil {
		t.Fatalf("ReloadFromDBChecked at cutover 40: %v", err)
	}
	if got := restarted40.GetPrevMinerPubKeys(); len(got) != 4 {
		t.Fatalf("restarted prevMinerSet size=%d want 4", len(got))
	} else {
		for _, m := range retainedAfter40 {
			if !bytes.Equal(got[m.idx], m.bls12381Pub) {
				t.Fatalf("restarted prevMinerSet[%d] did not switch to 96B BLS12-381 key", m.idx)
			}
		}
	}
	                                                                                                            
	tr = NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
	tr.SetStore(store)
	cert40 := submitSignsUntilAssembled(t, tr, 40, genesisMiners[2:], digest40, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
	if cert40.CommitteeVersion != CommitteeVersionBLS12381V4 {
		t.Fatalf("cert 40 version=%d want V4", cert40.CommitteeVersion)
	}

	                                                                                        
	tr.OnCheckpointExecuted(60, []byte("blk-60"), []byte("root-60"), dualActiveInterfaces(after60, pb.SignAlgo_SIGN_ALGO_BLS12381_G2))
	digest60, ok := tr.GetPendingCertDigest(60)
	if !ok {
		t.Fatal("missing pending digest at height 60")
	}
	                                                                                     
	sig60First := signCertDigestForAlgo(t, retainedAfter40[0], digest60, pb.SignAlgo_SIGN_ALGO_BLS12381_G2, utils.DSTBLS12381CertChain)
	if err := tr.ProcessCertSign(60, retainedAfter40[0].addr, sig60First, digest60); err != nil {
		t.Fatalf("ProcessCertSign(60 first): %v", err)
	}
	restarted60 := NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
	restarted60.db = store
	if err := restarted60.ReloadFromDBChecked(); err != nil {
		t.Fatalf("ReloadFromDBChecked at height 60: %v", err)
	}
	restarted60.mu.RLock()
	p60 := restarted60.pendingByHeight[60]
	sigCnt60 := 0
	if p60 != nil {
		sigCnt60 = len(p60.Signatures)
	}
	restarted60.mu.RUnlock()
	if sigCnt60 != 1 {
		t.Fatalf("restarted pending[60] restored %d BLS12-381 sigs, want 1", sigCnt60)
	}
	tr = NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
	tr.SetStore(store)
	cert60 := submitSignsUntilAssembled(t, tr, 60, retainedAfter40[1:], digest60, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)
	if cert60.CommitteeVersion != CommitteeVersionBLS12381V4 || len(cert60.AggSig) != utils.BLS12381SignatureSize {
		t.Fatalf("cert 60 mismatch: ver=%d aggSigLen=%d", cert60.CommitteeVersion, len(cert60.AggSig))
	}

	                                                                           
	tr.OnCheckpointExecuted(80, []byte("blk-80"), []byte("root-80"), dualActiveInterfaces(after60, pb.SignAlgo_SIGN_ALGO_BLS12381_G2))
	digest80, ok := tr.GetPendingCertDigest(80)
	if !ok {
		t.Fatal("missing pending digest at height 80")
	}
	cert80 := submitSignsUntilAssembled(t, tr, 80, after60, digest80, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)

	                                                         
	genesisMap := dualMinerSetMap(genesisMiners, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
	fullChain := []*pb.CheckpointCertificate{cert20, cert40, cert60, cert80}
	gotH, gotRoot, err := VerifyCertChain(genesisMap, fullChain, 0.667, interval)
	if err != nil || gotH != 80 || !bytes.Equal(gotRoot, []byte("root-80")) {
		t.Fatalf("VerifyCertChain full upgrade chain failed: h=%d root=%q err=%v", gotH, gotRoot, err)
	}

	                                                                                                                                
	anchors := []struct {
		name           string
		prefix         []*pb.CheckpointCertificate
		wantPrevLen    int
		wantPrevAlgo   pb.SignAlgo
		nextHeight     uint64
		nextSigners    []dualKeyMiner
		nextActive     []dualKeyMiner
		nextSignerAlgo pb.SignAlgo
		nextSetAlgo    pb.SignAlgo
	}{
		{
			name:           "anchor_20_pre_cutover",
			prefix:         []*pb.CheckpointCertificate{cert20},
			wantPrevLen:    6,
			wantPrevAlgo:   pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2,
			nextHeight:     40,
			nextSigners:    genesisMiners,
			nextActive:     retainedAfter40,
			nextSignerAlgo: pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2,
			nextSetAlgo:    pb.SignAlgo_SIGN_ALGO_BLS12381_G2,
		},
		{
			name:           "anchor_40_exact_cutover",
			prefix:         []*pb.CheckpointCertificate{cert20, cert40},
			wantPrevLen:    4,
			wantPrevAlgo:   pb.SignAlgo_SIGN_ALGO_BLS12381_G2,
			nextHeight:     60,
			nextSigners:    retainedAfter40,
			nextActive:     after60,
			nextSignerAlgo: pb.SignAlgo_SIGN_ALGO_BLS12381_G2,
			nextSetAlgo:    pb.SignAlgo_SIGN_ALGO_BLS12381_G2,
		},
		{
			name:           "anchor_60_post_cutover",
			prefix:         []*pb.CheckpointCertificate{cert20, cert40, cert60},
			wantPrevLen:    5,
			wantPrevAlgo:   pb.SignAlgo_SIGN_ALGO_BLS12381_G2,
			nextHeight:     80,
			nextSigners:    after60,
			nextActive:     after60,
			nextSignerAlgo: pb.SignAlgo_SIGN_ALGO_BLS12381_G2,
			nextSetAlgo:    pb.SignAlgo_SIGN_ALGO_BLS12381_G2,
		},
	}
	for _, tc := range anchors {
		t.Run(tc.name, func(t *testing.T) {
			syncStore := &recoveryCertStore{memoryCertStore: newMemoryCertStore()}
			syncTr := NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
			syncTr.SetStore(syncStore)
			if err := syncTr.UpdateMinerSet(dualBootstrapSnapshots(genesisMiners, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)); err != nil {
				t.Fatal(err)
			}
			rawCerts := make([][]byte, len(tc.prefix))
			for i, c := range tc.prefix {
				rawCerts[i] = mustMarshalSignedCert(t, c)
			}
			PersistCerts(syncStore, &DownloadAndVerifyResult{Certs: tc.prefix, RawCerts: rawCerts})
			if err := syncTr.SyncPendingFromCertificateChain(tc.prefix); err != nil {
				t.Fatalf("SyncPendingFromCertificateChain: %v", err)
			}
			if got := syncTr.GetPrevMinerPubKeys(); len(got) != tc.wantPrevLen {
				t.Fatalf("synced prevMinerSet len=%d want %d", len(got), tc.wantPrevLen)
			} else {
				for idx, pk := range got {
					if err := validateMinerPublicKeyForAlgo(pk, tc.wantPrevAlgo); err != nil {
						t.Fatalf("synced prevMinerSet[%d] invalid for %v: %v", idx, tc.wantPrevAlgo, err)
					}
				}
			}
			                     
			checked := NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
			checked.db = syncStore
			if err := checked.ReloadFromDBChecked(); err != nil {
				t.Fatalf("ReloadFromDBChecked after sync: %v", err)
			}
			                                          
			checked.OnCheckpointExecuted(
				tc.nextHeight,
				[]byte(fmt.Sprintf("blk-%d", tc.nextHeight)),
				[]byte(fmt.Sprintf("root-%d", tc.nextHeight)),
				dualActiveInterfaces(tc.nextActive, tc.nextSetAlgo),
			)
			nextDigest, ok := checked.GetPendingCertDigest(tc.nextHeight)
			if !ok {
				t.Fatalf("missing pending digest at height %d after sync", tc.nextHeight)
			}
			nextCert := submitSignsUntilAssembled(t, checked, tc.nextHeight, tc.nextSigners, nextDigest, tc.nextSignerAlgo)
			verifyList := append(append([]*pb.CheckpointCertificate(nil), tc.prefix...), nextCert)
			h, _, err := VerifyCertChain(genesisMap, verifyList, 0.667, interval)
			if err != nil || h != tc.nextHeight {
				t.Fatalf("VerifyCertChain after sync+advance failed: h=%d err=%v", h, err)
			}
		})
	}
}

                                                                                                                               
func TestBLS12381NativeGenesisNoOffByOne(t *testing.T) {
	chainID := pb.GetDefaultChainID()
	restore := protocol.SetBLS12381ScheduleForTest(chainID, 1, 1)
	defer restore()

	all := makeDualKeyMiners(t, 4)

	                                                                     
	bnTracker := NewTracker(Config{CheckpointInterval: 20, Quorum: 0.667})
	if err := bnTracker.UpdateMinerSet(dualBootstrapSnapshots(all, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)); err == nil {
		t.Fatal("native BLS12-381 genesis accepted BN256 bootstrap miner set")
	}

	for _, interval := range []uint64{20, 1} {
		t.Run(fmt.Sprintf("interval_%d", interval), func(t *testing.T) {
			store := &recoveryCertStore{memoryCertStore: newMemoryCertStore()}
			tr := NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
			tr.SetStore(store)
			if err := tr.UpdateMinerSet(dualBootstrapSnapshots(all, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)); err != nil {
				t.Fatalf("UpdateMinerSet(BLS12-381 genesis): %v", err)
			}

			var chain []*pb.CheckpointCertificate
			for step := uint64(1); step <= 3; step++ {
				h := step * interval
				tr.OnCheckpointExecuted(
					h,
					[]byte(fmt.Sprintf("blk-%d", h)),
					[]byte(fmt.Sprintf("root-%d", h)),
					dualActiveInterfaces(all, pb.SignAlgo_SIGN_ALGO_BLS12381_G2),
				)
				digest, ok := tr.GetPendingCertDigest(h)
				if !ok {
					t.Fatalf("missing pending digest at height %d", h)
				}
				cert := submitSignsUntilAssembled(t, tr, h, all, digest, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)
				if cert.CommitteeVersion != CommitteeVersionBLS12381V4 || len(cert.AggSig) != utils.BLS12381SignatureSize {
					t.Fatalf("height %d cert expected V4 48B aggSig, got ver=%d len=%d", h, cert.CommitteeVersion, len(cert.AggSig))
				}
				chain = append(chain, cert)
			}

			genesisMap := dualMinerSetMap(all, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)
			gotH, _, err := VerifyCertChain(genesisMap, chain, 0.667, interval)
			if err != nil || gotH != 3*interval {
				t.Fatalf("VerifyCertChain native genesis (interval=%d) failed: h=%d err=%v", interval, gotH, err)
			}

			                                                               
			syncStore := &recoveryCertStore{memoryCertStore: newMemoryCertStore()}
			syncTr := NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
			syncTr.SetStore(syncStore)
			if err := syncTr.UpdateMinerSet(dualBootstrapSnapshots(all, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)); err != nil {
				t.Fatal(err)
			}
			raws := make([][]byte, len(chain))
			for i, c := range chain {
				raws[i] = mustMarshalSignedCert(t, c)
			}
			PersistCerts(syncStore, &DownloadAndVerifyResult{Certs: chain, RawCerts: raws})
			if err := syncTr.SyncPendingFromCertificateChain(chain[:2]); err != nil {
				t.Fatalf("SyncPendingFromCertificateChain: %v", err)
			}
			reloaded := NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
			reloaded.db = syncStore
			if err := reloaded.ReloadFromDBChecked(); err != nil {
				t.Fatalf("ReloadFromDBChecked: %v", err)
			}
		})
	}
}

                                                      
func TestBLS12381NegativeSecurityMatrix(t *testing.T) {
	chainID := pb.GetDefaultChainID()
	restore := protocol.SetBLS12381ScheduleForTest(chainID, 20, 40)
	defer restore()

	const interval uint64 = 20
	all := makeDualKeyMiners(t, 4)
	bnSet := dualMinerSetMap(all, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
	blsSet := dualMinerSetMap(all, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)

	valid20 := buildCustomCert(t, 20, 0, CommitteeVersionWeightedTopStakeV3, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, nil, bnSet, bnSet, all)
	valid40 := buildCustomCert(t, 40, 20, CommitteeVersionBLS12381V4, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, nil, bnSet, blsSet, all)
	valid60 := buildCustomCert(t, 60, 40, CommitteeVersionBLS12381V4, pb.SignAlgo_SIGN_ALGO_BLS12381_G2, utils.DSTBLS12381CertChain, blsSet, blsSet, all)

	                           
	if _, _, err := VerifyCertChain(bnSet, []*pb.CheckpointCertificate{valid20, valid40, valid60}, 0.667, interval); err != nil {
		t.Fatalf("baseline chain failed: %v", err)
	}

	t.Run("reject_V4_before_H_cut", func(t *testing.T) {
		forgedV4At20 := buildCustomCert(t, 20, 0, CommitteeVersionBLS12381V4, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, nil, bnSet, bnSet, all)
		if _, _, err := VerifyCertChain(bnSet, []*pb.CheckpointCertificate{forgedV4At20}, 0.667, interval); err == nil {
			t.Fatal("accepted V4 certificate before H_cut")
		}
	})

	t.Run("reject_V3_downgrade_at_and_after_H_cut", func(t *testing.T) {
		forgedV3At40 := buildCustomCert(t, 40, 20, CommitteeVersionWeightedTopStakeV3, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, nil, bnSet, blsSet, all)
		if _, _, err := VerifyCertChain(bnSet, []*pb.CheckpointCertificate{valid20, forgedV3At40}, 0.667, interval); err == nil {
			t.Fatal("accepted downgraded V3 certificate at H_cut=40")
		}
		forgedV3At60 := buildCustomCert(t, 60, 40, CommitteeVersionWeightedTopStakeV3, pb.SignAlgo_SIGN_ALGO_BLS12381_G2, utils.DSTBLS12381CertChain, blsSet, blsSet, all)
		if _, _, err := VerifyCertChain(bnSet, []*pb.CheckpointCertificate{valid20, valid40, forgedV3At60}, 0.667, interval); err == nil {
			t.Fatal("accepted downgraded V3 certificate after H_cut=60")
		}
	})

	t.Run("reject_cutover_missing_one_retained_miner_conversion", func(t *testing.T) {
		                                                                                                                                                                    
		mixedSet, _ := cloneMinerSet(blsSet)
		mixedSet[3].PubKey = append([]byte(nil), all[3].bnPub...)
		badCutover := buildCustomCert(t, 40, 20, CommitteeVersionBLS12381V4, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, nil, bnSet, mixedSet, all)
		if _, _, err := VerifyCertChain(bnSet, []*pb.CheckpointCertificate{valid20, badCutover}, 0.667, interval); err == nil {
			t.Fatal("VerifyCertChain accepted cutover cert with 1 leftover BN256 public key")
		}
		                                                                          
		tr := NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
		if err := tr.UpdateMinerSet(dualBootstrapSnapshots(all, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)); err != nil {
			t.Fatal(err)
		}
		tr.OnCheckpointExecuted(20, []byte("blk-20"), []byte("root-20"), dualActiveInterfaces(all, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2))
		mixedActive := dualActiveInterfaces(all, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)
		mixedActive[3].PublicKey = append([]byte(nil), all[3].bnPub...)
		tr.OnCheckpointExecuted(40, []byte("blk-40"), []byte("root-40"), mixedActive)
		if _, ok := tr.GetPendingCertDigest(40); ok {
			t.Fatal("Tracker.OnCheckpointExecuted accepted cutover Active set with residual BN256 pubkey")
		}
	})

	t.Run("reject_cross_DST_signatures", func(t *testing.T) {
		wrongDSTs := []struct {
			name string
			dst  []byte
		}{
			{"PoP", utils.DSTBLS12381PoP},
			{"VRF", utils.DSTBLS12381VRF},
			{"BlockProposer", utils.DSTBLS12381BlockProposer},
		}
		for _, tc := range wrongDSTs {
			t.Run(tc.name, func(t *testing.T) {
				forged60 := buildCustomCert(t, 60, 40, CommitteeVersionBLS12381V4, pb.SignAlgo_SIGN_ALGO_BLS12381_G2, tc.dst, blsSet, blsSet, all)
				if _, _, err := VerifyCertChain(bnSet, []*pb.CheckpointCertificate{valid20, valid40, forged60}, 0.667, interval); err == nil {
					t.Fatalf("VerifyCertChain accepted cross-DST %s signature as CertChain", tc.name)
				}
			})
		}
		                                                        
		tr := NewTracker(Config{CheckpointInterval: interval, Quorum: 0.667})
		if err := tr.UpdateMinerSet(dualBootstrapSnapshots(all, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)); err != nil {
			t.Fatal(err)
		}
		tr.OnCheckpointExecuted(20, []byte("blk-20"), []byte("root-20"), dualActiveInterfaces(all, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2))
		tr.OnCheckpointExecuted(40, []byte("blk-40"), []byte("root-40"), dualActiveInterfaces(all, pb.SignAlgo_SIGN_ALGO_BLS12381_G2))
		tr.OnCheckpointExecuted(60, []byte("blk-60"), []byte("root-60"), dualActiveInterfaces(all, pb.SignAlgo_SIGN_ALGO_BLS12381_G2))
		digest60, ok := tr.GetPendingCertDigest(60)
		if !ok {
			t.Fatal("missing pending digest 60")
		}
		for _, tc := range wrongDSTs {
			badSig := signCertDigestForAlgo(t, all[0], digest60, pb.SignAlgo_SIGN_ALGO_BLS12381_G2, tc.dst)
			if err := tr.ProcessCertSign(60, all[0].addr, badSig, digest60); err == nil {
				t.Fatalf("Tracker.ProcessCertSign accepted cross-DST %s signature", tc.name)
			}
		}
	})

	t.Run("reject_invalid_G2_pubkeys_and_G1_signatures", func(t *testing.T) {
		var infG2 bls12381.G2Affine
		infG2.SetInfinity()
		infG2Bytes := infG2.Bytes()
		uncompressedG2 := append([]byte(nil), all[0].bls12381Pub...)
		uncompressedG2[0] &^= 0x80                   
		badPubs := [][]byte{
			infG2Bytes[:],
			uncompressedG2,
			all[0].bnPub,                                   
			make([]byte, utils.BLS12381PublicKeySize),
		}
		for i, badPK := range badPubs {
			badSet, _ := cloneMinerSet(blsSet)
			badSet[0].PubKey = append([]byte(nil), badPK...)
			if err := ValidateMinerSetForAlgo(badSet, pb.SignAlgo_SIGN_ALGO_BLS12381_G2); err == nil {
				t.Fatalf("ValidateMinerSetForAlgo accepted invalid G2 pubkey case %d", i)
			}
		}

		var infG1 bls12381.G1Affine
		infG1.SetInfinity()
		infG1Bytes := infG1.Bytes()
		flippedSig := append([]byte(nil), valid60.AggSig...)
		flippedSig[len(flippedSig)-1] ^= 0x01
		badSigs := [][]byte{
			infG1Bytes[:],
			make([]byte, utils.BLS12381SignatureSize),
			valid20.AggSig,                                
			flippedSig,
			valid60.AggSig[:47],
		}
		for i, badSig := range badSigs {
			tampered := proto.Clone(valid60).(*pb.CheckpointCertificate)
			tampered.AggSig = append([]byte(nil), badSig...)
			if _, _, err := VerifyCertChain(bnSet, []*pb.CheckpointCertificate{valid20, valid40, tampered}, 0.667, interval); err == nil {
				t.Fatalf("VerifyCertChain accepted invalid BLS12-381 G1 aggSig case %d", i)
			}
		}
	})

	t.Run("reject_unaligned_schedule", func(t *testing.T) {
		unalignedRestore := protocol.SetBLS12381ScheduleForTest(chainID, 20, 30)
		defer unalignedRestore()
		if _, _, err := VerifyCertChain(bnSet, []*pb.CheckpointCertificate{valid20}, 0.667, interval); err == nil {
			t.Fatal("VerifyCertChain accepted unaligned H_cut=30 for interval=20")
		}
	})
}

func BenchmarkVerifyCertChainBLS12381(b *testing.B) {
	chainID := pb.GetDefaultChainID()
	restore := protocol.SetBLS12381ScheduleForTest(chainID, 1, 1)
	defer restore()

	const interval uint64 = 20
	all := makeDualKeyMiners(b, 100)
	for _, size := range []int{4, 20, 67, 100} {
		b.Run(fmt.Sprintf("S=%d", size), func(b *testing.B) {
			miners := all[:size]
			genesisSet := dualMinerSetMap(miners, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)
			                                                                                                             
			const chainLen = 10
			certs := make([]*pb.CheckpointCertificate, chainLen)
			for i := 0; i < chainLen; i++ {
				h := uint64(i+1) * interval
				prev := uint64(i) * interval
				certs[i] = buildCustomCert(b, h, prev, CommitteeVersionBLS12381V4, pb.SignAlgo_SIGN_ALGO_BLS12381_G2, utils.DSTBLS12381CertChain, genesisSet, genesisSet, miners)
			}
			single := certs[:1]

			b.Run("single_cert_with_genesis", func(b *testing.B) {
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, _, err := VerifyCertChain(genesisSet, single, 0.667, interval); err != nil {
						b.Fatal(err)
					}
				}
			})

			b.Run("chain_10_certs_amortized", func(b *testing.B) {
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, _, err := VerifyCertChain(genesisSet, certs, 0.667, interval); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*chainLen)/1e6, "ms/cert")
			})
		})
	}
}
