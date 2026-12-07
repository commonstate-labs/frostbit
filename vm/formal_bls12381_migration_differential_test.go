package vm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/certchain"
	"dex/config"
	"dex/db"
	"dex/formal/itftrace"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

const (
	blsModelStProbation int64 = 1
	blsModelStActive    int64 = 2
	blsModelStFrozen    int64 = 3

	blsModelAlgoBN256    int64 = 1
	blsModelAlgoBLS12381 int64 = 2

	blsModelOpInit         int64 = 0
	blsModelOpBindKey      int64 = 1
	blsModelOpProduceBlock int64 = 2
	blsModelOpSubmitCert   int64 = 3
	blsModelOpDeepSync     int64 = 4
	blsModelOpStartupCheck int64 = 5

	blsModelReceiptReal       int64 = 0
	blsModelReceiptMissing    int64 = 1
	blsModelReceiptWrongChain int64 = 2
)

type bls12381ModelMiner struct {
	Status          int64
	Weight          int64
	Stake           int64
	InitStake       int64
	BN256PK         int64
	BLS12381PK      int64
	Kicked          bool
	FrozenByCutover bool
}

type bls12381ModelCert struct {
	Height       int64
	Version      int64
	SignerAlgo   int64
	NextSetAlgo  int64
	Signers      []int64
	TotalWeight  int64
	SignedWeight int64
	NextMiners   []int64
}

type bls12381ModelState struct {
	ChainID          int64
	HPhaseA          int64
	HCut             int64
	CertInterval     int64
	Height           int64
	LastCertHeight   int64
	CutoverCommitted bool
	CutoverOutcome   int64
	TotalSlashed     int64
	ChurnUsed        int64
	ReceiptPresent   bool
	TraceStep        int64
	LastOp           int64
	LastArg1         int64
	LastArg2         int64
	LastAccepted     bool
	Miners           map[int64]bls12381ModelMiner
	Certs            map[int64]bls12381ModelCert
}

func decodeITFIntSet(raw json.RawMessage) ([]int64, error) {
	var enc struct {
		Values []json.RawMessage `json:"#set"`
	}
	if err := json.Unmarshal(raw, &enc); err != nil {
		return nil, err
	}
	out := make([]int64, 0, len(enc.Values))
	for _, item := range enc.Values {
		v, err := itftrace.DecodeBigInt(item)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

func decodeBLS12381ModelMiners(raw json.RawMessage) (map[int64]bls12381ModelMiner, error) {
	var enc struct {
		Pairs [][2]json.RawMessage `json:"#map"`
	}
	if err := json.Unmarshal(raw, &enc); err != nil {
		return nil, err
	}
	out := make(map[int64]bls12381ModelMiner, len(enc.Pairs))
	for _, pair := range enc.Pairs {
		k, err := itftrace.DecodeBigInt(pair[0])
		if err != nil {
			return nil, err
		}
		var rec map[string]json.RawMessage
		if err := json.Unmarshal(pair[1], &rec); err != nil {
			return nil, err
		}
		m := bls12381ModelMiner{}
		if m.Status, err = itftrace.DecodeBigInt(rec["status"]); err != nil {
			return nil, err
		}
		if m.Weight, err = itftrace.DecodeBigInt(rec["weight"]); err != nil {
			return nil, err
		}
		if m.Stake, err = itftrace.DecodeBigInt(rec["stake"]); err != nil {
			return nil, err
		}
		if m.InitStake, err = itftrace.DecodeBigInt(rec["initStake"]); err != nil {
			return nil, err
		}
		if m.BN256PK, err = itftrace.DecodeBigInt(rec["bn256PK"]); err != nil {
			return nil, err
		}
		if m.BLS12381PK, err = itftrace.DecodeBigInt(rec["bls12381PK"]); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(rec["kicked"], &m.Kicked); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(rec["frozenByCutover"], &m.FrozenByCutover); err != nil {
			return nil, err
		}
		out[k] = m
	}
	return out, nil
}

func decodeBLS12381ModelCerts(raw json.RawMessage) (map[int64]bls12381ModelCert, error) {
	var enc struct {
		Pairs [][2]json.RawMessage `json:"#map"`
	}
	if err := json.Unmarshal(raw, &enc); err != nil {
		return nil, err
	}
	out := make(map[int64]bls12381ModelCert, len(enc.Pairs))
	for _, pair := range enc.Pairs {
		k, err := itftrace.DecodeBigInt(pair[0])
		if err != nil {
			return nil, err
		}
		var rec map[string]json.RawMessage
		if err := json.Unmarshal(pair[1], &rec); err != nil {
			return nil, err
		}
		c := bls12381ModelCert{}
		if c.Height, err = itftrace.DecodeBigInt(rec["height"]); err != nil {
			return nil, err
		}
		if c.Version, err = itftrace.DecodeBigInt(rec["version"]); err != nil {
			return nil, err
		}
		if c.SignerAlgo, err = itftrace.DecodeBigInt(rec["signerAlgo"]); err != nil {
			return nil, err
		}
		if c.NextSetAlgo, err = itftrace.DecodeBigInt(rec["nextSetAlgo"]); err != nil {
			return nil, err
		}
		if c.Signers, err = decodeITFIntSet(rec["signers"]); err != nil {
			return nil, err
		}
		if c.TotalWeight, err = itftrace.DecodeBigInt(rec["totalWeight"]); err != nil {
			return nil, err
		}
		if c.SignedWeight, err = itftrace.DecodeBigInt(rec["signedWeight"]); err != nil {
			return nil, err
		}
		if c.NextMiners, err = decodeITFIntSet(rec["nextMiners"]); err != nil {
			return nil, err
		}
		out[k] = c
	}
	return out, nil
}

func loadBLS12381ITFTrace(path string) ([]bls12381ModelState, error) {
	tr, err := itftrace.Load(path)
	if err != nil {
		return nil, err
	}
	out := make([]bls12381ModelState, 0, len(tr.States))
	for i, st := range tr.States {
		var ms bls12381ModelState
		var err error
		if ms.ChainID, err = st.Int("chainID"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.HPhaseA, err = st.Int("hPhaseA"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.HCut, err = st.Int("hCut"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.CertInterval, err = st.Int("certInterval"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.Height, err = st.Int("height"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.LastCertHeight, err = st.Int("lastCertHeight"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.CutoverCommitted, err = st.Bool("cutoverCommitted"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.CutoverOutcome, err = st.Int("cutoverOutcome"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.TotalSlashed, err = st.Int("totalSlashed"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.ChurnUsed, err = st.Int("churnUsed"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.TraceStep, err = st.Int("traceStep"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.LastOp, err = st.Int("lastOp"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.LastArg1, err = st.Int("lastArg1"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.LastArg2, err = st.Int("lastArg2"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.LastAccepted, err = st.Bool("lastAccepted"); err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		rcptRaw, err := st.Raw("cutoverReceipt")
		if err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		var rcpt struct {
			Present bool `json:"present"`
		}
		if err := json.Unmarshal(rcptRaw, &rcpt); err != nil {
			return nil, fmt.Errorf("state %d cutoverReceipt: %w", i, err)
		}
		ms.ReceiptPresent = rcpt.Present
		minersRaw, err := st.Raw("miners")
		if err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.Miners, err = decodeBLS12381ModelMiners(minersRaw); err != nil {
			return nil, fmt.Errorf("state %d miners: %w", i, err)
		}
		certsRaw, err := st.Raw("certs")
		if err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		if ms.Certs, err = decodeBLS12381ModelCerts(certsRaw); err != nil {
			return nil, fmt.Errorf("state %d certs: %w", i, err)
		}
		out = append(out, ms)
	}
	return out, nil
}

type formalMemCertStore struct {
	data map[string][]byte
}

func newFormalMemCertStore() *formalMemCertStore {
	return &formalMemCertStore{data: make(map[string][]byte)}
}

func (s *formalMemCertStore) Get(key string) ([]byte, error) {
	v, ok := s.data[key]
	if !ok {
		return nil, fmt.Errorf("not found: %s", key)
	}
	return append([]byte(nil), v...), nil
}

func (s *formalMemCertStore) EnqueueSet(key, value string) {
	s.data[key] = []byte(value)
}

func (s *formalMemCertStore) Scan(prefix string) (map[string][]byte, error) {
	out := make(map[string][]byte)
	for k, v := range s.data {
		if strings.HasPrefix(k, prefix) {
			out[k] = append([]byte(nil), v...)
		}
	}
	return out, nil
}

type formalBLS12381DiffEnv struct {
	*blsMigrationEnv
	initialStakes []uint64
	initialBN256  [][]byte
	certInterval  uint64
	assembled     []*pb.CheckpointCertificate
	assembledMap  map[uint64]*pb.CheckpointCertificate
}

                                                                                
                                                                                
                                                                                
                                                                       
func newFormalBLS12381DiffEnv(t *testing.T, chainID, phaseA, cutover, certInterval, probationWindow uint64, nativeBLS12381 bool) *formalBLS12381DiffEnv {
	t.Helper()
	prevCID := pb.GetDefaultChainID()
	pb.SetDefaultChainID(chainID)
	restoreSched := protocol.SetBLS12381ScheduleForTest(chainID, phaseA, cutover)
	t.Cleanup(func() {
		restoreSched()
		pb.SetDefaultChainID(prevCID)
	})

	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Database.StateDB.CheckpointEvery = 1000000
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("bls-itf", 0), cfg)
	if err != nil {
		t.Fatalf("NewManagerWithConfig: %v", err)
	}
	t.Cleanup(func() { manager.Close() })
	manager.InitWriteQueue(4096, time.Hour)

	lcfg := liveness.DefaultConfig()
	lcfg.MinSamples = 2
	lcfg.MinReporters = 2
	lcfg.WindowFloor = int(probationWindow)
	lcfg.WindowCeil = int(probationWindow)
	lTr := liveness.NewTracker(lcfg)

	seed := NewStateView(nil, nil)
	weights := []uint64{4, 3, 2, 1, 1}
	miners := make([]*utils.KeyManager, 5)
	initialStakes := make([]uint64, 5)
	initialBN256 := make([][]byte, 5)
	totalSupply := new(big.Int)
	const initAvail uint64 = 100_000_000_000

	genesisSnaps := make([]certchain.MinerSnapshot, 0, 3)
	genesisMap := make(map[uint32]*certchain.MinerSnapshot, 3)

	for i := 0; i < 5; i++ {
		km := newMinerTestKey(t)
		miners[i] = km
		addr := km.GetAddress()
		bnPub, err := km.BLSPublicKeyBytes()
		if err != nil {
			t.Fatalf("bn256 pub: %v", err)
		}
		bls12381Pub := km.GetBLS12381PublicKeyBytes()
		stake := weights[i] * protocol.MinMinerStakeRaw
		initialStakes[i] = stake

		pubKeys := map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
		}
		var certPub []byte
		if nativeBLS12381 {
			if i != 3 {                                                                               
				pubKeys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)] = bls12381Pub
				seed.Set(keys.KeyMinerBLS12381PublicKeyOwner(bls12381Pub), []byte(addr))
			}
			certPub = bls12381Pub
		} else {
			pubKeys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)] = bnPub
			seed.Set(keys.KeyMinerBLSPublicKeyOwner(bnPub), []byte(addr))
			initialBN256[i] = append([]byte(nil), bnPub...)
			certPub = bnPub
		}
		acct := &pb.Account{
			Address:       addr,
			Index:         uint64(i),
			IsMiner:       true,
			Ip:            fmt.Sprintf("10.0.10.%d:6000", i+1),
			RewardAddress: addr,
			PublicKeys:    &pb.PublicKeys{Keys: pubKeys},
		}
		seed.Set(keys.KeyAccount(addr), mustMarshalProto(t, acct))
		seed.Set(keys.KeyIndexToAccount(uint64(i)), []byte(keys.KeyAccount(addr)))
		rent.MarkOwnerInitialized(seed, addr)
		SetBalance(seed, addr, assetid.FB, &pb.TokenBalance{
			Balance:            strconv.FormatUint(initAvail, 10),
			MinerLockedBalance: strconv.FormatUint(stake, 10),
		})
		totalSupply.Add(totalSupply, new(big.Int).SetUint64(initAvail+stake))

		joinH := uint64(0)
		if i >= 3 {
			joinH = 1                                        
		}
		idx, err := lTr.RegisterMinerAtHeight(seed, addr, stake, joinH)
		if err != nil {
			t.Fatalf("RegisterMinerAtHeight(%d): %v", i, err)
		}
		if idx != uint32(i) {
			t.Fatalf("unexpected miner index %d != %d", idx, i)
		}
		if i < 3 {
			w := protocol.ConsensusWeight(stake)
			genesisSnaps = append(genesisSnaps, certchain.MinerSnapshot{
				Index: idx, Address: addr, PubKey: append([]byte(nil), certPub...), EffectiveWeight: w,
			})
			genesisMap[idx] = &certchain.MinerSnapshot{
				Index: idx, Address: addr, PubKey: append([]byte(nil), certPub...), EffectiveWeight: w,
			}
		}
	}
	seed.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{
		Address: assetid.FB, TotalSupply: totalSupply.String(), Owner: "0x0", Type: pb.TokenType_TOKEN_SYSTEM,
	}))
	if receipt := protocol.TokenMetadataReceiptValue(chainID); receipt != "" {
		seed.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(receipt))
	}
	if _, err := manager.SyncStateUpdates(0, writeOpsAsInterfaces(seed.Diff())); err != nil {
		t.Fatalf("SyncStateUpdates(0): %v", err)
	}
	if err := manager.ForceFlush(); err != nil {
		t.Fatalf("ForceFlush(0): %v", err)
	}
	lTr.SetStore(manager)

	cTr := certchain.NewTracker(certchain.Config{CheckpointInterval: certInterval, Quorum: 0.667})
	cTr.SetStore(manager)
	if err := cTr.UpdateMinerSet(genesisSnaps); err != nil {
		t.Fatalf("UpdateMinerSet: %v", err)
	}

	reg := NewHandlerRegistry()
	if err := RegisterDefaultHandlers(reg); err != nil {
		t.Fatalf("RegisterDefaultHandlers: %v", err)
	}
	exec := NewExecutor(manager, reg, NewSpecExecLRU(8))
	exec.SetNetworkChainID(chainID)
	exec.LivenessTracker = lTr
	exec.CertChainTracker = cTr

	base := &blsMigrationEnv{
		t: t, chainID: chainID, manager: manager, exec: exec,
		livenessTr: lTr, certTr: cTr, miners: miners,
		nonces: make(map[string]uint64), lastBlockHash: "genesis",
		totalSupply: totalSupply, genesisCert: genesisMap,
	}
	return &formalBLS12381DiffEnv{
		blsMigrationEnv: base,
		initialStakes:   initialStakes,
		initialBN256:    initialBN256,
		certInterval:    certInterval,
		assembledMap:    make(map[uint64]*pb.CheckpointCertificate),
	}
}

func (e *formalBLS12381DiffEnv) assertMatchesModelState(stepIdx int, ms bls12381ModelState, checkPendingKeys map[int]bool) {
	e.t.Helper()
	if e.height != uint64(ms.Height) {
		e.t.Fatalf("step %d: height mismatch prod=%d model=%d", stepIdx, e.height, ms.Height)
	}
	for i := 0; i < 5; i++ {
		km := e.miners[i]
		addr := km.GetAddress()
		mm := ms.Miners[int64(i)]
		snap := e.livenessTr.GetMinerSnapshot(addr)
		if snap == nil {
			e.t.Fatalf("step %d: missing liveness snapshot for miner %d", stepIdx, i)
		}
		var wantState int
		switch mm.Status {
		case blsModelStProbation:
			wantState = int(liveness.StateProbation)
		case blsModelStActive:
			wantState = int(liveness.StateActive)
		case blsModelStFrozen:
			wantState = int(liveness.StateFrozen)
		default:
			e.t.Fatalf("step %d: unknown model status %d", stepIdx, mm.Status)
		}
		if snap.State != wantState {
			e.t.Fatalf("step %d miner %d: state prod=%d want=%d", stepIdx, i, snap.State, wantState)
		}
		if snap.Kicked != mm.Kicked {
			e.t.Fatalf("step %d miner %d: kicked prod=%v want=%v", stepIdx, i, snap.Kicked, mm.Kicked)
		}
		if snap.TotalSlashed != 0 {
			e.t.Fatalf("step %d miner %d: TotalSlashed=%d want 0 (INV-P1-09)", stepIdx, i, snap.TotalSlashed)
		}
		bal := e.readFBBalance(addr)
		if bal.MinerLockedBalance != strconv.FormatUint(e.initialStakes[i], 10) {
			e.t.Fatalf("step %d miner %d: locked stake mutated prod=%s want=%d", stepIdx, i, bal.MinerLockedBalance, e.initialStakes[i])
		}
		acct := e.readAccount(addr)
		if len(e.initialBN256[i]) > 0 {
			gotBN := acct.GetPublicKeys().GetKeys()[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)]
			if !bytes.Equal(gotBN, e.initialBN256[i]) {
				e.t.Fatalf("step %d miner %d: legacy BN256 key lost or altered (INV-P1-06)", stepIdx, i)
			}
		}
		if !checkPendingKeys[i] {
			wantHasBLS := mm.BLS12381PK != 0
			if hasCanonicalBLS12381Key(acct) != wantHasBLS {
				e.t.Fatalf("step %d miner %d: hasBLS12381 prod=%v want=%v", stepIdx, i, hasCanonicalBLS12381Key(acct), wantHasBLS)
			}
		}
	}
	_, used, _ := e.livenessTr.GetActivationChurnState()
	if int64(used) != ms.ChurnUsed {
		e.t.Fatalf("step %d: churnUsed prod=%d model=%d (INV-P1-10)", stepIdx, used, ms.ChurnUsed)
	}
	rawRcpt, rcptErr := e.manager.Get(keys.KeyBLS12381CutoverReceipt())
	hasRcpt := rcptErr == nil && len(rawRcpt) > 0
	if hasRcpt != ms.ReceiptPresent {
		e.t.Fatalf("step %d: cutoverReceipt present prod=%v model=%v", stepIdx, hasRcpt, ms.ReceiptPresent)
	}
	if hasRcpt && string(rawRcpt) != protocol.BLS12381CutoverReceiptValue(e.chainID) {
		e.t.Fatalf("step %d: cutoverReceipt value=%q want=%q", stepIdx, string(rawRcpt), protocol.BLS12381CutoverReceiptValue(e.chainID))
	}
}

func buildCustomCertForDiff(
	t *testing.T,
	chainID, height, prev uint64,
	version uint32,
	signerAlgo pb.SignAlgo,
	currentSet, nextSet map[uint32]*certchain.MinerSnapshot,
	signers []*utils.KeyManager,
	signerIdxs []uint32,
) *pb.CheckpointCertificate {
	t.Helper()
	committee, _, err := certchain.SelectTopStakeCommitteeForAlgo(currentSet, signerAlgo)
	if err != nil {
		t.Fatalf("SelectTopStakeCommitteeForAlgo: %v", err)
	}
	diffs := certchain.DiffMinerSets(currentSet, nextSet)
	nextRoot, err := certchain.ValidatorSetRootForVersion(chainID, version, nextSet)
	if err != nil {
		t.Fatalf("ValidatorSetRootForVersion: %v", err)
	}
	blockHash := []byte(fmt.Sprintf("blk-c%d-h%d", chainID, height))
	stateRoot := []byte(fmt.Sprintf("root-c%d-h%d", chainID, height))
	digest, err := certchain.ComputeCertDigestStrict(certchain.CertDigestInput{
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
		t.Fatalf("ComputeCertDigestStrict: %v", err)
	}
	var maxIdx uint32
	for _, idx := range signerIdxs {
		if idx > maxIdx {
			maxIdx = idx
		}
	}
	bitmap := make([]byte, int(maxIdx/8)+1)
	sigs := make([][]byte, 0, len(signers))
	for i, km := range signers {
		idx := signerIdxs[i]
		bitmap[idx/8] |= 1 << (idx % 8)
		var sig []byte
		if signerAlgo == pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
			sig, err = km.SignBLS12381(digest, utils.DSTBLS12381CertChain)
		} else {
			sig, err = km.SignBLS(digest)
		}
		if err != nil {
			t.Fatalf("sign cert h=%d idx=%d: %v", height, idx, err)
		}
		sigs = append(sigs, sig)
	}
	var aggSig []byte
	if signerAlgo == pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
		aggSig, err = utils.AggregateBLS12381Signatures(sigs)
	} else {
		aggSig, err = utils.AggregateBLS(sigs)
	}
	if err != nil {
		t.Fatalf("aggregate cert sigs h=%d: %v", height, err)
	}
	pbDiffs := make([]*pb.CertMinerDiffEntry, len(diffs))
	for i, d := range diffs {
		pbDiffs[i] = &pb.CertMinerDiffEntry{
			Index:           d.Index,
			Joined:          d.Joined,
			Address:         d.Address,
			PubKey:          append([]byte(nil), d.PubKey...),
			EffectiveWeight: d.EffectiveWeight,
		}
	}
	return &pb.CheckpointCertificate{
		Height:               height,
		BlockHash:            blockHash,
		StateRoot:            stateRoot,
		Diffs:                pbDiffs,
		Bitmap:               bitmap,
		AggSig:               aggSig,
		PrevCheckpoint:       prev,
		MinerCount:           uint32(len(currentSet)),
		SignerCount:          int32(len(signers)),
		ChainId:              chainID,
		CommitteeVersion:     version,
		CommitteeSize:        uint32(len(committee)),
		NextValidatorSetRoot: nextRoot,
	}
}

func (e *formalBLS12381DiffEnv) verifyDeepSyncAnchor(stepIdx int, anchorH uint64, wantAlgo pb.SignAlgo) {
	e.t.Helper()
	if anchorH == 0 {
		gotH, _, err := certchain.VerifyCertChain(e.genesisCert, e.assembled, 0.667, e.certInterval)
		if err != nil || gotH != e.assembled[len(e.assembled)-1].Height {
			e.t.Fatalf("step %d deep sync from genesis anchor 0 failed: gotH=%d err=%v", stepIdx, gotH, err)
		}
		return
	}
	var prefix []*pb.CheckpointCertificate
	var rawPrefix [][]byte
	for _, c := range e.assembled {
		if c.Height <= anchorH {
			prefix = append(prefix, c)
			raw, err := proto.Marshal(c)
			if err != nil {
				e.t.Fatal(err)
			}
			rawPrefix = append(rawPrefix, raw)
		}
	}
	if len(prefix) == 0 || prefix[len(prefix)-1].Height != anchorH {
		e.t.Fatalf("step %d missing prefix ending at anchor %d", stepIdx, anchorH)
	}
	store := newFormalMemCertStore()
	syncTr := certchain.NewTracker(certchain.Config{CheckpointInterval: e.certInterval, Quorum: 0.667})
	syncTr.SetStore(store)
	genList := make([]certchain.MinerSnapshot, 0, len(e.genesisCert))
	for _, m := range e.genesisCert {
		genList = append(genList, *m)
	}
	sort.Slice(genList, func(i, j int) bool { return genList[i].Index < genList[j].Index })
	if err := syncTr.UpdateMinerSet(genList); err != nil {
		e.t.Fatalf("step %d UpdateMinerSet: %v", stepIdx, err)
	}
	certchain.PersistCerts(store, &certchain.DownloadAndVerifyResult{Certs: prefix, RawCerts: rawPrefix})
	if err := syncTr.SyncPendingFromCertificateChain(prefix); err != nil {
		e.t.Fatalf("step %d SyncPendingFromCertificateChain(anchor=%d): %v", stepIdx, anchorH, err)
	}
	prevPubs := syncTr.GetPrevMinerPubKeys()
	if len(prevPubs) == 0 {
		e.t.Fatalf("step %d anchor %d yielded empty prevMinerSet", stepIdx, anchorH)
	}
	for idx, pk := range prevPubs {
		if wantAlgo == pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
			if _, err := utils.DecodeCanonicalBLS12381PublicKey(pk); err != nil {
				e.t.Fatalf("step %d anchor %d miner %d expected BLS12-381 key: %v", stepIdx, anchorH, idx, err)
			}
		} else {
			if _, err := utils.DeserializePublicKey(pk); err != nil {
				e.t.Fatalf("step %d anchor %d miner %d expected BN256 key: %v", stepIdx, anchorH, idx, err)
			}
		}
	}
	                                                                                       
	restarted := certchain.NewTracker(certchain.Config{CheckpointInterval: e.certInterval, Quorum: 0.667})
	restarted.SetStore(store)
	if err := restarted.ReloadFromDBChecked(); err != nil {
		e.t.Fatalf("step %d ReloadFromDBChecked(anchor=%d): %v", stepIdx, anchorH, err)
	}
	if _, _, err := certchain.VerifyCertChain(e.genesisCert, e.assembled, 0.667, e.certInterval); err != nil {
		e.t.Fatalf("step %d full VerifyCertChain after anchor %d failed: %v", stepIdx, anchorH, err)
	}
}

                                                                                
                                                                                  
                                                         
func TestFormalBLS12381MigrationITF(t *testing.T) {
	onlinePath := os.Getenv("DEX_FORMAL_ITF_BLS12381_ONLINE")
	if onlinePath == "" {
		t.Skip("DEX_FORMAL_ITF_BLS12381_ONLINE is set by formal/formal_bls12381_migration.ps1")
	}
	freshPath := os.Getenv("DEX_FORMAL_ITF_BLS12381_FRESH")
	if freshPath == "" {
		t.Fatal("DEX_FORMAL_ITF_BLS12381_FRESH must be set alongside DEX_FORMAL_ITF_BLS12381_ONLINE")
	}

	t.Run("OnlineUpgradeITF", func(t *testing.T) {
		states, err := loadBLS12381ITFTrace(onlinePath)
		if err != nil {
			t.Fatalf("load online ITF: %v", err)
		}
		if len(states) != 29 {
			t.Fatalf("expected 29 states in online ITF trace, got %d", len(states))
		}
		                                                                                       
		const chainID = protocol.Local20ChainID
		s0 := states[0]
		env := newFormalBLS12381DiffEnv(
			t, chainID,
			uint64(s0.HPhaseA), uint64(s0.HCut), uint64(s0.CertInterval),
			4,                                                                      
			false,
		)
		altKM := newMinerTestKey(t)                                               
		env.assertMatchesModelState(0, s0, nil)

		var (
			stagedSV     StateView
			stagedHeight uint64
			stagedTxs    []*pb.AnyTx
			stagedBound  = map[int]bool{}
		)
		ensureStagedSV := func(h uint64) StateView {
			if stagedSV == nil || stagedHeight != h {
				stagedSV = NewStateView(env.manager.Get, env.manager.Scan)
				stagedSV = bindMinerTxContextView(stagedSV, chainID, h)
				stagedHeight = h
			}
			return stagedSV
		}

		for i := 1; i < len(states); i++ {
			st := states[i]
			switch st.LastOp {
			case blsModelOpBindKey:
				mIdx := int(st.LastArg1)
				pkTag := st.LastArg2
				nextH := env.height + 1
				km := env.miners[mIdx]
				addr := km.GetAddress()

				var (
					pkBytes    []byte
					proofBytes []byte
				)
				switch {
				case pkTag == 299:
					                                                                    
					pkBytes = altKM.GetBLS12381PublicKeyBytes()
					dig := utils.MinerBLS12381PoPDigest(chainID, addr, km.PublicKeyBytes(), pkBytes)
					proofBytes, err = altKM.SignBLS12381(dig, utils.DSTBLS12381PoP)
				case pkTag == 200 && mIdx != 0:
					                                                                                 
					pkBytes = env.miners[0].GetBLS12381PublicKeyBytes()
					dig := utils.MinerBLS12381PoPDigest(chainID, addr, km.PublicKeyBytes(), pkBytes)
					proofBytes, err = env.miners[0].SignBLS12381(dig, utils.DSTBLS12381PoP)
				case i == 3:
					                           
					pkBytes = km.GetBLS12381PublicKeyBytes()
					dig := utils.MinerBLS12381PoPDigest(chainID, addr, km.PublicKeyBytes(), pkBytes)
					proofBytes, err = km.SignBLS12381(dig, utils.DSTBLS12381CertChain)
				default:
					pkBytes = km.GetBLS12381PublicKeyBytes()
					proofBytes, err = km.SignBLS12381PoP(chainID, addr)
				}
				if err != nil {
					t.Fatalf("step %d sign PoP: %v", i, err)
				}
				tx := env.buildMinerInfoTx(km, fmt.Sprintf("itf-online-bind-%d", i), "", pkBytes, proofBytes)
				tx.GetMinerInfoTx().Base.ExecutedHeight = nextH
				sv := ensureStagedSV(nextH)
				_, rc, dryErr := (&MinerInfoTxHandler{}).DryRun(tx, sv)
				gotAccepted := dryErr == nil && rc != nil && rc.Status == "SUCCEED"
				if gotAccepted != st.LastAccepted {
					t.Fatalf("step %d OP_BIND_KEY(m=%d,pk=%d,h=%d): prodAccepted=%v modelAccepted=%v err=%v",
						i, mIdx, pkTag, nextH, gotAccepted, st.LastAccepted, dryErr)
				}
				stagedTxs = append(stagedTxs, tx)
				if gotAccepted {
					stagedBound[mIdx] = true
				}
				env.assertMatchesModelState(i, st, stagedBound)

			case blsModelOpProduceBlock:
				targetH := uint64(st.LastArg1)
				algo := st.LastArg2
				if !st.LastAccepted {
					                                                                             
					wantBLS := protocol.BLS12381BlockCryptoActive(chainID, targetH)
					if algo == blsModelAlgoBN256 && !wantBLS {
						t.Fatalf("step %d: expected BLS12381BlockCryptoActive(h=%d)==true to block BN256", i, targetH)
					}
					env.assertMatchesModelState(i, st, stagedBound)
					continue
				}
				                                                 
				gotBlockBLS := protocol.BLS12381BlockCryptoActive(chainID, targetH)
				wantBlockBLS := algo == blsModelAlgoBLS12381
				if gotBlockBLS != wantBlockBLS {
					t.Fatalf("step %d h=%d: BLS12381BlockCryptoActive=%v want=%v", i, targetH, gotBlockBLS, wantBlockBLS)
				}
				proposerIdx := 0
				switch targetH {
				case 2:
					proposerIdx = 1
				case 3:
					proposerIdx = 2
				case 6, 8:
					proposerIdx = 4
				case 7:
					proposerIdx = 1
				}
				                                                                                            
				                                                                                          
				                                                            
				var sampled, online []uint32
				if targetH == 3 || targetH == 4 {
					sampled = []uint32{3, 4}
					online = []uint32{3, 4}
				}
				rcs := env.mustCommitBlock(env.miners[proposerIdx].GetAddress(), stagedTxs, sampled, nil, online)
				for _, tx := range stagedTxs {
					id := tx.GetMinerInfoTx().Base.TxId
					rc := rcs[id]
					if rc == nil {
						t.Fatalf("step %d missing receipt for %s", i, id)
					}
				}
				stagedSV = nil
				stagedTxs = nil
				stagedBound = map[int]bool{}
				env.assertMatchesModelState(i, st, nil)

			case blsModelOpSubmitCert:
				cpH := uint64(st.LastArg1)
				ver := uint32(st.LastArg2)
				if !st.LastAccepted {
					                                                                                 
					if gotVer := protocol.CertExpectedCommitteeVersion(chainID, cpH); gotVer != certchain.CommitteeVersionBLS12381V4 {
						t.Fatalf("step %d: expected V4 at H=%d, got V%d", i, cpH, gotVer)
					}
					forgedV3 := buildCustomCertForDiff(
						t, chainID, cpH, cpH-env.certInterval,
						ver, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2,
						env.genesisCert, env.genesisCert,
						[]*utils.KeyManager{env.miners[0], env.miners[1]},
						[]uint32{0, 1},
					)
					badChain := append(append([]*pb.CheckpointCertificate(nil), env.assembled...), forgedV3)
					if _, _, verifyErr := certchain.VerifyCertChain(env.genesisCert, badChain, 0.667, env.certInterval); verifyErr == nil {
						t.Fatalf("step %d: VerifyCertChain accepted downgraded V%d cert at H=%d", i, ver, cpH)
					}
					env.assertMatchesModelState(i, st, nil)
					continue
				}
				mc := st.Certs[int64(cpH)]
				digest, ok := env.certTr.GetPendingCertDigest(cpH)
				if !ok {
					t.Fatalf("step %d: missing pending cert digest at H=%d", i, cpH)
				}
				                                                                            
				                                                                                  
				orderedSigners := append([]int64(nil), mc.Signers...)
				sort.Slice(orderedSigners, func(a, b int) bool { return orderedSigners[a] > orderedSigners[b] })
				for _, signerID := range orderedSigners {
					km := env.miners[signerID]
					var sig []byte
					if mc.SignerAlgo == blsModelAlgoBLS12381 {
						sig, err = km.SignBLS12381(digest, utils.DSTBLS12381CertChain)
					} else {
						sig, err = km.SignBLS(digest)
					}
					if err != nil {
						t.Fatalf("step %d sign cert h=%d m=%d: %v", i, cpH, signerID, err)
					}
					if err := env.certTr.ProcessCertSign(cpH, km.GetAddress(), sig, digest); err != nil {
						t.Fatalf("step %d ProcessCertSign(h=%d, m=%d): %v", i, cpH, signerID, err)
					}
				}
				if err := env.manager.ForceFlush(); err != nil {
					t.Fatalf("step %d ForceFlush(cert H=%d): %v", i, cpH, err)
				}
				rawCert, ok := env.certTr.GetCertificate(cpH)
				if !ok {
					t.Fatalf("step %d: cert at H=%d was not assembled", i, cpH)
				}
				cert, err := certchain.ParseCertificate(rawCert)
				if err != nil {
					t.Fatalf("step %d ParseCertificate(h=%d): %v", i, cpH, err)
				}
				if cert.CommitteeVersion != uint32(mc.Version) {
					t.Fatalf("step %d cert H=%d version prod=%d model=%d", i, cpH, cert.CommitteeVersion, mc.Version)
				}
				if int(cert.SignerCount) != len(mc.Signers) {
					t.Fatalf("step %d cert H=%d signerCount prod=%d model=%d", i, cpH, cert.SignerCount, len(mc.Signers))
				}
				wantSigLen := utils.BLSSignatureSize
				if mc.SignerAlgo == blsModelAlgoBLS12381 {
					wantSigLen = utils.BLS12381SignatureSize
				}
				if len(cert.AggSig) != wantSigLen {
					t.Fatalf("step %d cert H=%d aggSig len prod=%d want=%d", i, cpH, len(cert.AggSig), wantSigLen)
				}
				env.assembled = append(env.assembled, cert)
				env.assembledMap[cpH] = cert
				gotH, _, err := certchain.VerifyCertChain(env.genesisCert, env.assembled, 0.667, env.certInterval)
				if err != nil || gotH != cpH {
					t.Fatalf("step %d VerifyCertChain up to H=%d failed: gotH=%d err=%v", i, cpH, gotH, err)
				}
				env.assertMatchesModelState(i, st, nil)

			case blsModelOpDeepSync:
				anchorH := uint64(st.LastArg1)
				wantAlgo := protocol.CertGenesisSignAlgo(chainID)
				if anchorH > 0 {
					wantAlgo = protocol.CertNextSetSignAlgo(chainID, anchorH)
				}
				env.verifyDeepSyncAnchor(i, anchorH, wantAlgo)
				env.assertMatchesModelState(i, st, nil)

			case blsModelOpStartupCheck:
				mode := st.LastArg2
				raw, getErr := env.manager.Get(keys.KeyBLS12381CutoverReceipt())
				want := protocol.BLS12381CutoverReceiptValue(chainID)
				var gotAllowed bool
				switch mode {
				case blsModelReceiptReal:
					gotAllowed = getErr == nil && string(raw) == want
				case blsModelReceiptMissing:
					gotAllowed = ("" == want)
				case blsModelReceiptWrongChain:
					wrong := fmt.Sprintf("chain=%d;height=%d;algo=bls12381_g2;cert_version=4", chainID+1, uint64(st.HCut))
					gotAllowed = (wrong == want)
				default:
					t.Fatalf("step %d unexpected startup mode %d", i, mode)
				}
				if gotAllowed != st.LastAccepted {
					t.Fatalf("step %d startup mode=%d prod=%v model=%v", i, mode, gotAllowed, st.LastAccepted)
				}
				env.assertMatchesModelState(i, st, nil)

			default:
				t.Fatalf("step %d unexpected op %d", i, st.LastOp)
			}
		}
	})

	t.Run("FreshGenesisITF", func(t *testing.T) {
		states, err := loadBLS12381ITFTrace(freshPath)
		if err != nil {
			t.Fatalf("load fresh genesis ITF: %v", err)
		}
		if len(states) != 13 {
			t.Fatalf("expected 13 states in fresh genesis ITF trace, got %d", len(states))
		}
		const chainID = protocol.Local20ChainID
		s0 := states[0]
		env := newFormalBLS12381DiffEnv(
			t, chainID,
			uint64(s0.HPhaseA), uint64(s0.HCut), uint64(s0.CertInterval),
			2,                                                                                    
			true,
		)
		env.assertMatchesModelState(0, s0, nil)

		for i := 1; i < len(states); i++ {
			st := states[i]
			switch st.LastOp {
			case blsModelOpProduceBlock:
				targetH := uint64(st.LastArg1)
				algo := st.LastArg2
				if !st.LastAccepted {
					if algo == blsModelAlgoBN256 && !protocol.BLS12381BlockCryptoActive(chainID, targetH) {
						t.Fatalf("step %d fresh genesis: H=%d must require BLS12-381", i, targetH)
					}
					env.assertMatchesModelState(i, st, nil)
					continue
				}
				if !protocol.BLS12381BlockCryptoActive(chainID, targetH) {
					t.Fatalf("step %d fresh genesis: expected BLS12381BlockCryptoActive(%d)==true", i, targetH)
				}
				proposerIdx := 0
				switch targetH {
				case 2:
					proposerIdx = 1
				case 3:
					proposerIdx = 2
				case 4:
					proposerIdx = 4
				}
				var sampled, online []uint32
				if targetH == 2 || targetH == 3 {
					sampled = []uint32{3, 4}
					online = []uint32{3, 4}
				}
				env.mustCommitBlock(env.miners[proposerIdx].GetAddress(), nil, sampled, nil, online)
				env.assertMatchesModelState(i, st, nil)

			case blsModelOpSubmitCert:
				cpH := uint64(st.LastArg1)
				ver := uint32(st.LastArg2)
				if !st.LastAccepted {
					forgedV3 := buildCustomCertForDiff(
						t, chainID, cpH, cpH-env.certInterval,
						ver, pb.SignAlgo_SIGN_ALGO_BLS12381_G2,
						env.genesisCert, env.genesisCert,
						[]*utils.KeyManager{env.miners[0], env.miners[1]},
						[]uint32{0, 1},
					)
					if _, _, verifyErr := certchain.VerifyCertChain(env.genesisCert, []*pb.CheckpointCertificate{forgedV3}, 0.667, env.certInterval); verifyErr == nil {
						t.Fatalf("step %d fresh genesis: VerifyCertChain accepted V%d downgrade at H=%d", i, ver, cpH)
					}
					env.assertMatchesModelState(i, st, nil)
					continue
				}
				mc := st.Certs[int64(cpH)]
				digest, ok := env.certTr.GetPendingCertDigest(cpH)
				if !ok {
					t.Fatalf("step %d fresh genesis: missing pending digest at H=%d", i, cpH)
				}
				orderedSigners := append([]int64(nil), mc.Signers...)
				sort.Slice(orderedSigners, func(a, b int) bool { return orderedSigners[a] > orderedSigners[b] })
				for _, signerID := range orderedSigners {
					km := env.miners[signerID]
					sig, err := km.SignBLS12381(digest, utils.DSTBLS12381CertChain)
					if err != nil {
						t.Fatalf("step %d sign fresh cert h=%d m=%d: %v", i, cpH, signerID, err)
					}
					if err := env.certTr.ProcessCertSign(cpH, km.GetAddress(), sig, digest); err != nil {
						t.Fatalf("step %d ProcessCertSign(h=%d, m=%d): %v", i, cpH, signerID, err)
					}
				}
				if err := env.manager.ForceFlush(); err != nil {
					t.Fatalf("step %d ForceFlush(cert H=%d): %v", i, cpH, err)
				}
				rawCert, ok := env.certTr.GetCertificate(cpH)
				if !ok {
					t.Fatalf("step %d fresh genesis cert H=%d not assembled", i, cpH)
				}
				cert, err := certchain.ParseCertificate(rawCert)
				if err != nil {
					t.Fatalf("step %d ParseCertificate(h=%d): %v", i, cpH, err)
				}
				if cert.CommitteeVersion != certchain.CommitteeVersionBLS12381V4 || len(cert.AggSig) != utils.BLS12381SignatureSize {
					t.Fatalf("step %d unexpected fresh cert H=%d: ver=%d sigLen=%d", i, cpH, cert.CommitteeVersion, len(cert.AggSig))
				}
				env.assembled = append(env.assembled, cert)
				env.assembledMap[cpH] = cert
				gotH, _, err := certchain.VerifyCertChain(env.genesisCert, env.assembled, 0.667, env.certInterval)
				if err != nil || gotH != cpH {
					t.Fatalf("step %d fresh VerifyCertChain up to H=%d failed: gotH=%d err=%v", i, cpH, gotH, err)
				}
				env.assertMatchesModelState(i, st, nil)

			case blsModelOpDeepSync:
				anchorH := uint64(st.LastArg1)
				env.verifyDeepSyncAnchor(i, anchorH, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)
				env.assertMatchesModelState(i, st, nil)

			case blsModelOpStartupCheck:
				mode := st.LastArg2
				raw, getErr := env.manager.Get(keys.KeyBLS12381CutoverReceipt())
				want := protocol.BLS12381CutoverReceiptValue(chainID)
				gotAllowed := mode == blsModelReceiptReal && getErr == nil && string(raw) == want
				if gotAllowed != st.LastAccepted {
					t.Fatalf("step %d fresh startup mode=%d prod=%v model=%v", i, mode, gotAllowed, st.LastAccepted)
				}
				env.assertMatchesModelState(i, st, nil)

			default:
				t.Fatalf("step %d fresh unexpected op %d", i, st.LastOp)
			}
		}
	})
}

type minerTxContextStateView struct {
	StateView
	chainID uint64
	height  uint64
}

func (v *minerTxContextStateView) NetworkChainID() uint64          { return v.chainID }
func (v *minerTxContextStateView) ExecutionHeight() (uint64, bool) { return v.height, true }

func bindMinerTxContextView(sv StateView, chainID, height uint64) StateView {
	return &minerTxContextStateView{StateView: sv, chainID: chainID, height: height}
}

                                                                               
                                                                          
                                                                              
func TestFormalBLS12381MigrationGuardsAndBoundaries(t *testing.T) {
	t.Run("PrePhaseARejectsBLS12381Fields", func(t *testing.T) {
		const chainID uint64 = 51961
		env := newBLSMigrationEnv(t, chainID, 10, 20, 10, 3, false, nil)
		m0 := env.miners[0]
		pop, err := m0.SignBLS12381PoP(chainID, m0.GetAddress())
		if err != nil {
			t.Fatal(err)
		}
		tx := env.buildMinerInfoTx(m0, "guard-pre-phaseA", "", m0.GetBLS12381PublicKeyBytes(), pop)
		rcs := env.mustCommitBlock(m0.GetAddress(), []*pb.AnyTx{tx}, nil, nil, nil)
		if rc := rcs["guard-pre-phaseA"]; rc == nil || rc.Status != "FAILED" {
			t.Fatalf("pre-Phase A MinerInfoTx with BLS12-381 must FAIL, got %+v", rc)
		}
		if hasCanonicalBLS12381Key(env.readAccount(m0.GetAddress())) {
			t.Fatal("pre-Phase A must not persist BLS12-381 key")
		}
	})

	t.Run("RegistrationPoPRequired", func(t *testing.T) {
		const chainID uint64 = 51962
		env := newBLSMigrationEnv(t, chainID, 2, 4, 2, 3, false, nil)
		m0 := env.miners[0]
		env.mustCommitBlock(m0.GetAddress(), nil, nil, nil, nil)       
		                                                                          
		dig := utils.MinerBLS12381PoPDigest(chainID, m0.GetAddress(), m0.PublicKeyBytes(), m0.GetBLS12381PublicKeyBytes())
		badPoP, err := m0.SignBLS12381(dig, utils.DSTBLS12381CertChain)
		if err != nil {
			t.Fatal(err)
		}
		tx := env.buildMinerInfoTx(m0, "guard-bad-pop", "", m0.GetBLS12381PublicKeyBytes(), badPoP)
		rcs := env.mustCommitBlock(m0.GetAddress(), []*pb.AnyTx{tx}, nil, nil, nil)
		if rc := rcs["guard-bad-pop"]; rc == nil || rc.Status != "FAILED" {
			t.Fatalf("invalid BLS12-381 PoP must FAIL, got %+v", rc)
		}
	})

	t.Run("RegistrationGlobalPKUniqueness", func(t *testing.T) {
		const chainID uint64 = 51963
		env := newBLSMigrationEnv(t, chainID, 2, 4, 2, 3, false, nil)
		m0, m1 := env.miners[0], env.miners[1]
		env.mustCommitBlock(m0.GetAddress(), nil, nil, nil, nil)       
		pop0, err := m0.SignBLS12381PoP(chainID, m0.GetAddress())
		if err != nil {
			t.Fatal(err)
		}
		dupDig := utils.MinerBLS12381PoPDigest(chainID, m1.GetAddress(), m1.PublicKeyBytes(), m0.GetBLS12381PublicKeyBytes())
		dupPoP, err := m0.SignBLS12381(dupDig, utils.DSTBLS12381PoP)
		if err != nil {
			t.Fatal(err)
		}
		rcs := env.mustCommitBlock(m0.GetAddress(), []*pb.AnyTx{
			env.buildMinerInfoTx(m0, "guard-uniq-0", "", m0.GetBLS12381PublicKeyBytes(), pop0),
			env.buildMinerInfoTx(m1, "guard-uniq-dup", "", m0.GetBLS12381PublicKeyBytes(), dupPoP),
		}, nil, nil, nil)
		if rc := rcs["guard-uniq-0"]; rc == nil || rc.Status != "SUCCEED" {
			t.Fatalf("first binding failed: %+v", rc)
		}
		if rc := rcs["guard-uniq-dup"]; rc == nil || rc.Status != "FAILED" {
			t.Fatalf("duplicate BLS12-381 PK across hot addresses must FAIL, got %+v", rc)
		}
	})

	t.Run("RegistrationPKImmutability", func(t *testing.T) {
		const chainID uint64 = 51964
		env := newBLSMigrationEnv(t, chainID, 2, 4, 2, 3, false, nil)
		m0 := env.miners[0]
		alt := newMinerTestKey(t)
		env.mustCommitBlock(m0.GetAddress(), nil, nil, nil, nil)       
		pop0, err := m0.SignBLS12381PoP(chainID, m0.GetAddress())
		if err != nil {
			t.Fatal(err)
		}
		owDig := utils.MinerBLS12381PoPDigest(chainID, m0.GetAddress(), m0.PublicKeyBytes(), alt.GetBLS12381PublicKeyBytes())
		owPoP, err := alt.SignBLS12381(owDig, utils.DSTBLS12381PoP)
		if err != nil {
			t.Fatal(err)
		}
		rcs := env.mustCommitBlock(m0.GetAddress(), []*pb.AnyTx{
			env.buildMinerInfoTx(m0, "guard-imm-0", "", m0.GetBLS12381PublicKeyBytes(), pop0),
			env.buildMinerInfoTx(m0, "guard-imm-overwrite", "", alt.GetBLS12381PublicKeyBytes(), owPoP),
		}, nil, nil, nil)
		if rc := rcs["guard-imm-0"]; rc == nil || rc.Status != "SUCCEED" {
			t.Fatalf("initial binding failed: %+v", rc)
		}
		if rc := rcs["guard-imm-overwrite"]; rc == nil || rc.Status != "FAILED" {
			t.Fatalf("overwriting bound BLS12-381 PK must FAIL, got %+v", rc)
		}
		got := env.readAccount(m0.GetAddress()).GetPublicKeys().GetKeys()[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)]
		if !bytes.Equal(got, m0.GetBLS12381PublicKeyBytes()) {
			t.Fatal("bound BLS12-381 PK was overwritten")
		}
	})

	t.Run("CutoverFailClosedAllUnmigrated", func(t *testing.T) {
		const chainID uint64 = 51965
		env := newBLSMigrationEnv(t, chainID, 2, 4, 2, 3, false, nil)
		proposer := env.miners[0].GetAddress()
		for env.height < 3 {
			env.mustCommitBlock(proposer, nil, nil, nil, nil)
		}
		if _, err := env.commitBlock(proposer, nil, nil, nil, nil); err == nil {
			t.Fatal("H == H_cut with 0 migrated Active miners must fail-closed")
		}
		if env.livenessTr.GetActiveCount() != 3 {
			t.Fatalf("aborted cutover altered Active count: %d", env.livenessTr.GetActiveCount())
		}
		if raw, err := env.manager.Get(keys.KeyBLS12381CutoverReceipt()); err == nil && len(raw) > 0 {
			t.Fatalf("aborted cutover wrote receipt %q", string(raw))
		}
	})

	t.Run("CutoverZeroSlashAndNonKickedFreeze", func(t *testing.T) {
		const chainID uint64 = 51966
		env := newBLSMigrationEnv(t, chainID, 2, 4, 2, 3, false, nil)
		m0, m1, m2 := env.miners[0], env.miners[1], env.miners[2]
		m2StakeBefore := env.readFBBalance(m2.GetAddress()).MinerLockedBalance
		env.mustCommitBlock(m0.GetAddress(), nil, nil, nil, nil)       
		pop0, _ := m0.SignBLS12381PoP(chainID, m0.GetAddress())
		pop1, _ := m1.SignBLS12381PoP(chainID, m1.GetAddress())
		env.mustCommitBlock(m0.GetAddress(), []*pb.AnyTx{
			env.buildMinerInfoTx(m0, "cut-b0", "", m0.GetBLS12381PublicKeyBytes(), pop0),
			env.buildMinerInfoTx(m1, "cut-b1", "", m1.GetBLS12381PublicKeyBytes(), pop1),
		}, nil, nil, nil)       
		env.mustCommitBlock(m0.GetAddress(), nil, nil, nil, nil)       
		env.mustCommitBlock(m0.GetAddress(), nil, nil, nil, nil)               
		snap2 := env.livenessTr.GetMinerSnapshot(m2.GetAddress())
		if snap2 == nil || snap2.State != int(liveness.StateFrozen) || snap2.Kicked || snap2.TotalSlashed != 0 {
			t.Fatalf("unmigrated m2 snapshot violated zero-slash non-kicked freeze: %+v", snap2)
		}
		if env.readFBBalance(m2.GetAddress()).MinerLockedBalance != m2StakeBefore {
			t.Fatal("unmigrated m2 stake was slashed during cutover")
		}
		exitRaw, err := env.manager.Get(keys.KeyMinerExitRecord(m2.GetAddress()))
		if err != nil {
			t.Fatalf("missing MinerExitRecord for m2: %v", err)
		}
		var rec pb.MinerExitRecord
		if err := proto.Unmarshal(exitRaw, &rec); err != nil || rec.Kicked {
			t.Fatalf("MinerExitRecord for cutover-frozen m2 must have Kicked=false: %+v err=%v", &rec, err)
		}
		rcptRaw, err := env.manager.Get(keys.KeyBLS12381CutoverReceipt())
		if err != nil || string(rcptRaw) != protocol.BLS12381CutoverReceiptValue(chainID) {
			t.Fatalf("cutover receipt missing or mismatched: got=%q err=%v", string(rcptRaw), err)
		}
	})

	t.Run("LivenessProbationValidatorBeforeChurnQuota", func(t *testing.T) {
		const chainID = protocol.Local20ChainID                                 
		lcfg := liveness.DefaultConfig()
		lcfg.MinSamples = 2
		lcfg.MinReporters = 2
		lcfg.WindowFloor = 3
		lcfg.WindowCeil = 3
		env := newBLSMigrationEnv(t, chainID, 2, 4, 2, 3, false, &lcfg)
		proposer := env.miners[0].GetAddress()
		stakeStr := strconv.FormatUint(protocol.MinMinerStakeRaw, 10)

		pNoKey, pOK1, pOK2 := newMinerTestKey(t), newMinerTestKey(t), newMinerTestKey(t)
		for _, km := range []*utils.KeyManager{pNoKey, pOK1, pOK2} {
			env.seedUser(km, 100_000_000_000)
		}
		                                                                                              
		env.mustCommitBlock(proposer, []*pb.AnyTx{
			env.buildMinerAddTx(pNoKey, "q-reg-0", stakeStr, "10.0.8.1:6000", true, false),
			env.buildMinerAddTx(pOK1, "q-reg-1", stakeStr, "10.0.8.2:6000", true, false),
			env.buildMinerAddTx(pOK2, "q-reg-2", stakeStr, "10.0.8.3:6000", true, false),
		}, nil, nil, nil)
		                                                                         
		var bindTxs []*pb.AnyTx
		for i, km := range append(append([]*utils.KeyManager(nil), env.miners...), pOK1, pOK2) {
			pop, _ := km.SignBLS12381PoP(chainID, km.GetAddress())
			bindTxs = append(bindTxs, env.buildMinerInfoTx(km, fmt.Sprintf("q-bind-%d", i), "", km.GetBLS12381PublicKeyBytes(), pop))
		}
		env.mustCommitBlock(proposer, bindTxs, nil, nil, nil)
		                                                                                             
		targets := []uint32{3, 4, 5}
		env.mustCommitBlock(env.miners[0].GetAddress(), nil, targets, nil, targets)
		env.mustCommitBlock(env.miners[1].GetAddress(), nil, targets, nil, targets)
		                                                                                          
		if env.livenessTr.GetMinerState(pNoKey.GetAddress()) != int(liveness.StateProbation) {
			t.Fatalf("unmigrated pNoKey must remain Probation, got %d", env.livenessTr.GetMinerState(pNoKey.GetAddress()))
		}
		if !env.livenessTr.IsActive(pOK1.GetAddress()) || !env.livenessTr.IsActive(pOK2.GetAddress()) {
			t.Fatalf("both migrated pOK1 & pOK2 must promote within Q=2 (pNoKey must not consume quota)")
		}
		_, used, quota := env.livenessTr.GetActivationChurnState()
		if used != 2 || quota != 2 {
			t.Fatalf("expected churn used=2 quota=2, got used=%d quota=%d", used, quota)
		}
	})

	t.Run("CertChainV4AntiDowngradeAndBridgeFullBLS12381", func(t *testing.T) {
		const (
			chainID  uint64 = 51967
			phaseA   uint64 = 2
			cutover  uint64 = 4
			interval uint64 = 2
		)
		prevCID := pb.GetDefaultChainID()
		pb.SetDefaultChainID(chainID)
		restore := protocol.SetBLS12381ScheduleForTest(chainID, phaseA, cutover)
		t.Cleanup(func() {
			restore()
			pb.SetDefaultChainID(prevCID)
		})

		kms := []*utils.KeyManager{newMinerTestKey(t), newMinerTestKey(t), newMinerTestKey(t)}
		bnSet := make(map[uint32]*certchain.MinerSnapshot, 3)
		blsSet := make(map[uint32]*certchain.MinerSnapshot, 3)
		mixedSet := make(map[uint32]*certchain.MinerSnapshot, 3)
		for i, km := range kms {
			bnPub, err := km.BLSPublicKeyBytes()
			if err != nil {
				t.Fatal(err)
			}
			blsPub := km.GetBLS12381PublicKeyBytes()
			w := uint64(4 - i)                   
			bnSet[uint32(i)] = &certchain.MinerSnapshot{Index: uint32(i), Address: km.GetAddress(), PubKey: bnPub, EffectiveWeight: w}
			blsSet[uint32(i)] = &certchain.MinerSnapshot{Index: uint32(i), Address: km.GetAddress(), PubKey: blsPub, EffectiveWeight: w}
			                                                                                              
			pk := blsPub
			if i == 2 {
				pk = bnPub
			}
			mixedSet[uint32(i)] = &certchain.MinerSnapshot{Index: uint32(i), Address: km.GetAddress(), PubKey: pk, EffectiveWeight: w}
		}

		cert2 := buildCustomCertForDiff(t, chainID, 2, 0, certchain.CommitteeVersionWeightedTopStakeV3,
			pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, bnSet, bnSet, kms[:2], []uint32{0, 1})

		                                                      
		validBridge4 := buildCustomCertForDiff(t, chainID, 4, 2, certchain.CommitteeVersionBLS12381V4,
			pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, bnSet, blsSet, kms[:2], []uint32{0, 1})
		if h, _, err := certchain.VerifyCertChain(bnSet, []*pb.CheckpointCertificate{cert2, validBridge4}, 0.667, interval); err != nil || h != 4 {
			t.Fatalf("valid Bridging V4 cert failed: h=%d err=%v", h, err)
		}

		                                                                                                                
		downgradedV3At4 := buildCustomCertForDiff(t, chainID, 4, 2, certchain.CommitteeVersionWeightedTopStakeV3,
			pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, bnSet, blsSet, kms[:2], []uint32{0, 1})
		if _, _, err := certchain.VerifyCertChain(bnSet, []*pb.CheckpointCertificate{cert2, downgradedV3At4}, 0.667, interval); err == nil {
			t.Fatal("VerifyCertChain accepted downgraded CommitteeVersion=3 at H == H_cut")
		}

		                                                                                                  
		                                                                                       
		residueBridge4 := buildCustomCertForDiff(t, chainID, 4, 2, certchain.CommitteeVersionBLS12381V4,
			pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, bnSet, mixedSet, kms[:2], []uint32{0, 1})
		if _, _, err := certchain.VerifyCertChain(bnSet, []*pb.CheckpointCertificate{cert2, residueBridge4}, 0.667, interval); err == nil {
			t.Fatal("VerifyCertChain accepted Bridging V4 cert with BN256 pubkey residue in nextMiners")
		}
	})

	t.Run("FreshGenesisInterval1NoOffByOne", func(t *testing.T) {
		const chainID uint64 = 51968
		restore := protocol.SetBLS12381ScheduleForTest(chainID, 1, 1)
		t.Cleanup(restore)
		if got := protocol.CertGenesisSignAlgo(chainID); got != pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
			t.Fatalf("CertGenesisSignAlgo(H_cut=1) = %v, want BLS12-381", got)
		}
		if got := protocol.CertSignerSignAlgo(chainID, 1); got != pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
			t.Fatalf("CertSignerSignAlgo(H_cut=1, H=1) = %v, want BLS12-381 (zero off-by-one)", got)
		}
		if got := protocol.CertExpectedCommitteeVersion(chainID, 1); got != certchain.CommitteeVersionBLS12381V4 {
			t.Fatalf("CertExpectedCommitteeVersion(H_cut=1, H=1) = %d, want 4", got)
		}
		if !protocol.BLS12381BlockCryptoActive(chainID, 1) {
			t.Fatal("BLS12381BlockCryptoActive(H_cut=1, H=1) must be true")
		}
		_ = time.Second                                         
	})
}
