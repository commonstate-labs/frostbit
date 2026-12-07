package certchain

import (
	"bytes"
	"dex/interfaces"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/cockroachdb/pebble"
	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
	"go.dedis.ch/kyber/v3"
	"google.golang.org/protobuf/proto"
)

                                                 
                                                                                             
                                                                                                        
                                                                                                
type NodeLocalStore interface {
	Get(key string) ([]byte, error)
	EnqueueSet(key, value string)
	Scan(prefix string) (map[string][]byte, error)
}

                                                                                                
type Store = NodeLocalStore

                                                      
type pendingCert struct {
	Height               uint64
	BlockHash            []byte
	StateRoot            []byte
	Diffs                []MinerDiffEntry
	PrevCheckpoint       uint64
	MinerCount           uint32
	ChainID              uint64
	CommitteeVersion     uint32
	CommitteeSize        uint32
	NextValidatorSetRoot []byte
	Digest               []byte                                       
	Signatures           map[uint32][]byte                           
	MinerSet             map[uint32]*MinerSnapshot
	AddrIndex            map[string]uint32
	                                                                                                               
	Certified bool
}

type collectedCertSign struct {
	BlockHeight      uint64
	CheckpointHeight uint64
	FromAddress      string
	BLSSignature     []byte
	TxDigest         []byte
}

                                                                                                         
                                                                             
type CertDigestReadyCallback func(checkpointHeight uint64, digest []byte, signerIndex uint32, isActiveMiner bool)

const (
	certSignRetryIntervalBlocks uint64 = 10
	certSignRetryBatchLimit            = 4
)

                                        
type Tracker struct {
	mu  sync.RWMutex
	cfg Config
	db  NodeLocalStore

	                                                                                    
	prevMinerSet map[uint32]*MinerSnapshot
	addrIndex    map[string]uint32                                               
	                                                                                                      
	genesisMinerSet map[uint32]*MinerSnapshot

	                                                                                                                
	                                                      
	pending         *pendingCert
	pendingByHeight map[uint64]*pendingCert
	collectedSigns  []collectedCertSign

	               
	lastCheckpoint    uint64
	lastAssembledCert uint64

	                                                             
	onDigestReady CertDigestReadyCallback
	                                                                                 
	nextSignRetryHeight uint64
	localAddress        string                                                       
}

                                     
func NewTracker(cfg Config) *Tracker {
	return &Tracker{
		cfg:             cfg,
		prevMinerSet:    make(map[uint32]*MinerSnapshot),
		addrIndex:       make(map[string]uint32),
		genesisMinerSet: make(map[uint32]*MinerSnapshot),
		pendingByHeight: make(map[uint64]*pendingCert),
	}
}

                                                                              
func (t *Tracker) SetOnDigestReady(addr string, cb CertDigestReadyCallback) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.localAddress = addr
	t.onDigestReady = cb
	t.scheduleLocalCertSignsLocked(t.lastCheckpoint, true)
}

                                                                         
func (t *Tracker) SetStore(store NodeLocalStore) {
	t.mu.Lock()
	t.db = store
	t.mu.Unlock()
	t.loadFromDB()
}

                                                         

func (t *Tracker) ReloadFromDB() {
	t.mu.Lock()
	t.prevMinerSet = make(map[uint32]*MinerSnapshot)
	t.addrIndex = make(map[string]uint32)
	t.genesisMinerSet = make(map[uint32]*MinerSnapshot)
	t.pending = nil
	t.pendingByHeight = make(map[uint64]*pendingCert)
	t.collectedSigns = nil
	t.lastCheckpoint = 0
	t.lastAssembledCert = 0
	t.nextSignRetryHeight = 0
	t.mu.Unlock()
	t.loadFromDB()
}

                                                                           
                                                                         
                                                                          
                                                                            
func (t *Tracker) ReloadFromDBChecked() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.db == nil {
		return fmt.Errorf("certificate recovery store unavailable")
	}
	staged := NewTracker(t.cfg)
	staged.db = t.db
	if err := staged.loadFromDBMode(true); err != nil {
		return err
	}
	t.prevMinerSet, t.addrIndex, t.genesisMinerSet = staged.prevMinerSet, staged.addrIndex, staged.genesisMinerSet
	t.pending, t.pendingByHeight, t.collectedSigns = staged.pending, staged.pendingByHeight, nil
	t.lastCheckpoint, t.lastAssembledCert, t.nextSignRetryHeight = staged.lastCheckpoint, staged.lastAssembledCert, 0
	return nil
}

                                                                                                             
func (t *Tracker) OnFinalizedHeight(height uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.scheduleLocalCertSignsLocked(height, false)
}

func (t *Tracker) IsCheckpointHeight(height uint64) bool {
	return height > 0 && height%t.cfg.CheckpointInterval == 0
}

func (t *Tracker) GetCheckpointInterval() uint64 {
	return t.cfg.CheckpointInterval
}

func (t *Tracker) GetPrevMinerPubKeys() map[uint32][]byte {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make(map[uint32][]byte, len(t.prevMinerSet))
	for idx, m := range t.prevMinerSet {
		out[idx] = m.PubKey
	}
	return out
}

func (t *Tracker) GetGenesisMinerPubKeys() map[uint32][]byte {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make(map[uint32][]byte, len(t.genesisMinerSet))
	for idx, m := range t.genesisMinerSet {
		if m != nil {
			out[idx] = append([]byte(nil), m.PubKey...)
		}
	}
	return out
}

                                                                                
func (t *Tracker) GetGenesisMinerSet() map[uint32]*MinerSnapshot {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out, _ := cloneMinerSet(t.genesisMinerSet)
	return out
}

                                                                                                                    
func (t *Tracker) GetMinerPubKeyByIndex(index uint32) ([]byte, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if m, ok := t.prevMinerSet[index]; ok {
		return m.PubKey, true
	}
	return nil, false
}

func pendingSignedWeight(pending *pendingCert) (signed, total uint64) {
	if pending == nil {
		return 0, 0
	}
	total = committeeTotalWeight(pending.MinerSet)
	for idx := range pending.Signatures {
		if m := pending.MinerSet[idx]; m != nil {
			signed += m.EffectiveWeight
		}
	}
	return signed, total
}

func (t *Tracker) refreshLatestPendingLocked() {
	t.pending = nil
	for _, p := range t.pendingByHeight {
		if p == nil {
			continue
		}
		if t.pending == nil || p.Height > t.pending.Height {
			t.pending = p
		}
	}
}

                                                                                        
func (t *Tracker) scheduleLocalCertSignsLocked(height uint64, force bool) {
	if t.onDigestReady == nil || t.localAddress == "" || (!force && height < t.nextSignRetryHeight) {
		return
	}
	t.nextSignRetryHeight = height + certSignRetryIntervalBlocks
	heights := make([]uint64, 0, len(t.pendingByHeight))
	for h := range t.pendingByHeight {
		heights = append(heights, h)
	}
	sort.Slice(heights, func(i, j int) bool { return heights[i] < heights[j] })
	scheduled := 0
	for _, h := range heights {
		pending := t.pendingByHeight[h]
		if pending == nil || pending.Certified {
			continue
		}
		signerIndex, ok := pending.AddrIndex[t.localAddress]
		if !ok {
			continue
		}
		if _, signed := pending.Signatures[signerIndex]; signed {
			continue
		}
		digest := append([]byte(nil), pending.Digest...)
		cb := t.onDigestReady
		go cb(pending.Height, digest, signerIndex, true)
		scheduled++
		if scheduled == certSignRetryBatchLimit {
			break
		}
	}
}

                                                                               
func (t *Tracker) GetPendingMinerByAddress(height uint64, address string) ([]byte, uint32, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	pending := t.pendingByHeight[height]
	if pending == nil || pending.Certified {
		return nil, 0, false
	}
	index, ok := pending.AddrIndex[address]
	if !ok || pending.MinerSet[index] == nil {
		return nil, 0, false
	}
	return append([]byte(nil), pending.MinerSet[index].PubKey...), index, true
}

func (t *Tracker) GetPendingCertDigest(height uint64) ([]byte, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	pending := t.pendingByHeight[height]
	if pending == nil || pending.Certified || len(pending.Digest) == 0 {
		return nil, false
	}
	return append([]byte(nil), pending.Digest...), true
}

                                                                                 
func (t *Tracker) OnCheckpointExecuted(height uint64, blockHash, stateRoot []byte, activeMiners []interfaces.CertMinerSnapshot) {
	nextSet, err := minerSetFromInterfaces(activeMiners)
	if err != nil {
		logs.Error("[CertChain] checkpoint %d rejected invalid Active set: %v", height, err)
		return
	}
	chainID := pb.GetDefaultChainID()
	expectedVersion := protocol.CertExpectedCommitteeVersion(chainID, height)
	signerAlgo := protocol.CertSignerSignAlgo(chainID, height)
	nextAlgo := protocol.CertNextSetSignAlgo(chainID, height)
	if signerAlgo != nextAlgo {
		if err := ValidateMinerSetForAlgo(nextSet, nextAlgo); err != nil {
			logs.Error("[CertChain] checkpoint %d rejected cutover Active set: %v", height, err)
			return
		}
	}
	nextRoot, err := ValidatorSetRootForVersion(chainID, expectedVersion, nextSet)
	if err != nil {
		logs.Error("[CertChain] checkpoint %d failed to commit Active set: %v", height, err)
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.tryAssembleReadyLocked()
	if len(t.prevMinerSet) == 0 {
		logs.Error("[CertChain] checkpoint %d has no previous Active-set trust anchor", height)
		return
	}

	previousFullSet, _ := cloneMinerSet(t.prevMinerSet)
	committee, committeeAddrIndex, err := SelectTopStakeCommitteeForAlgo(previousFullSet, signerAlgo)
	if err != nil || len(committee) == 0 {
		logs.Error("[CertChain] checkpoint %d cannot derive signing committee: %v", height, err)
		return
	}
	diffs := DiffMinerSets(previousFullSet, nextSet)
	if err := validateMinerDiffPublicKeysForAlgo(diffs, nextAlgo); err != nil {
		logs.Error("[CertChain] checkpoint %d rejected invalid changed BLS key: %v", height, err)
		return
	}
	prevCP := uint64(0)
	if t.cfg.CheckpointInterval > 0 && height >= t.cfg.CheckpointInterval {
		prevCP = height - t.cfg.CheckpointInterval
	}
	minerCount := uint32(len(previousFullSet))
	committeeSize := uint32(len(committee))
	digest, err := ComputeCertDigestStrict(CertDigestInput{
		ChainID:              chainID,
		Height:               height,
		BlockHash:            blockHash,
		StateRoot:            stateRoot,
		PrevCheckpoint:       prevCP,
		MinerCount:           minerCount,
		CommitteeVersion:     expectedVersion,
		CommitteeSize:        committeeSize,
		NextValidatorSetRoot: nextRoot,
		Diffs:                diffs,
	})
	if err != nil {
		logs.Error("[CertChain] checkpoint %d failed to compute digest: %v", height, err)
		return
	}

	t.pending = &pendingCert{
		ChainID:              chainID,
		Height:               height,
		BlockHash:            append([]byte(nil), blockHash...),
		StateRoot:            append([]byte(nil), stateRoot...),
		Diffs:                diffs,
		PrevCheckpoint:       prevCP,
		MinerCount:           minerCount,
		CommitteeVersion:     expectedVersion,
		CommitteeSize:        committeeSize,
		NextValidatorSetRoot: append([]byte(nil), nextRoot...),
		Digest:               digest,
		Signatures:           make(map[uint32][]byte),
		MinerSet:             committee,
		AddrIndex:            committeeAddrIndex,
	}
	t.pendingByHeight[height] = t.pending
	t.lastCheckpoint = height
	t.persistGlobal()
	t.persistPending(t.pending)

	                                                                             
	t.persistMinerSetSnapshot(height, previousFullSet)
	t.prevMinerSet, t.addrIndex = cloneMinerSet(nextSet)

	totalWeight := committeeTotalWeight(committee)
	logs.Info("[CertChain] Checkpoint %d executed: ver=%d Active=%d committee=%d totalWeight=%d quorumWeight=%d nextRoot=%x digest=%x...",
		height, expectedVersion, len(previousFullSet), len(committee), totalWeight, WeightedQuorumThreshold(totalWeight), nextRoot[:8], digest[:8])
	if t.onDigestReady != nil && t.localAddress != "" {
		t.scheduleLocalCertSignsLocked(height, true)
	}
}

func (t *Tracker) CollectCertSignTx(blockHeight uint64, checkpointHeight uint64, fromAddress string, blsSig []byte, txDigest []byte) {
	if checkpointHeight == 0 || fromAddress == "" || len(blsSig) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.collectedSigns = append(t.collectedSigns, collectedCertSign{
		BlockHeight:      blockHeight,
		CheckpointHeight: checkpointHeight,
		FromAddress:      fromAddress,
		BLSSignature:     append([]byte(nil), blsSig...),
		TxDigest:         append([]byte(nil), txDigest...),
	})
}

                                                                                                      
func (t *Tracker) ProcessCollectedCertSigns(fromHeight uint64, toHeight uint64) {
	if fromHeight > toHeight {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.collectedSigns) == 0 {
		return
	}

	remaining := t.collectedSigns[:0]
	for _, item := range t.collectedSigns {
		if item.BlockHeight < fromHeight {
			continue
		}
		if item.BlockHeight > toHeight {
			remaining = append(remaining, item)
			continue
		}
		if item.CheckpointHeight > t.lastCheckpoint {
			remaining = append(remaining, item)
			continue
		}
		if _, ok := t.pendingByHeight[item.CheckpointHeight]; !ok {
			logs.Debug("[CertChain] Replay buffered CertSignTx skipped: block=%d cp=%d no pending checkpoint",
				item.BlockHeight, item.CheckpointHeight)
			continue
		}
		if err := t.processCertSignLocked(item.CheckpointHeight, item.FromAddress, item.BLSSignature, item.TxDigest); err != nil {
			if strings.Contains(err.Error(), "digest mismatch") {
				logs.Warn("[CertChain] Replay buffered CertSignTx DIGEST MISMATCH: block=%d cp=%d from=%s err=%v",
					item.BlockHeight, item.CheckpointHeight, item.FromAddress, err)
			} else {
				logs.Debug("[CertChain] Replay buffered CertSignTx failed: block=%d cp=%d from=%s err=%v",
					item.BlockHeight, item.CheckpointHeight, item.FromAddress, err)
			}
		}
	}
	t.collectedSigns = append([]collectedCertSign(nil), remaining...)
	t.tryAssembleReadyLocked()
}

                                                                    
                                                                                                         
                                                                                       
func (t *Tracker) ProcessCertSign(checkpointHeight uint64, fromAddress string, blsSig []byte, txDigest []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.processCertSignLocked(checkpointHeight, fromAddress, blsSig, txDigest)
}

func (t *Tracker) processCertSignLocked(checkpointHeight uint64, fromAddress string, blsSig []byte, txDigest []byte) error {
	                    
	pending := t.pendingByHeight[checkpointHeight]
	if pending == nil {
		return fmt.Errorf("no pending cert for height %d", checkpointHeight)
	}
	if pending.Certified {
		return nil
	}

	                                                                          
	idx, ok := pending.AddrIndex[fromAddress]
	if !ok {
		return fmt.Errorf("address %s not in prev miner set", fromAddress)
	}
	miner := pending.MinerSet[idx]
	if miner == nil {
		return fmt.Errorf("miner index %d missing in pending miner set", idx)
	}

	            
	if _, exists := pending.Signatures[miner.Index]; exists {
		return nil                      
	}

	                                                                       
	if len(pending.Digest) == 0 {
		return fmt.Errorf("pending digest is empty for checkpoint %d", checkpointHeight)
	}
	if len(txDigest) > 0 && !bytes.Equal(txDigest, pending.Digest) {
		return fmt.Errorf("digest mismatch for cp=%d signer=%s: tx=%x.. pending=%x..",
			checkpointHeight, fromAddress, txDigest[:min(8, len(txDigest))], pending.Digest[:min(8, len(pending.Digest))])
	}

	                                                                                                                              
	signerAlgo := protocol.CertSignerSignAlgo(pending.ChainID, checkpointHeight)
	if err := verifySingleCertSignature(signerAlgo, miner.PubKey, pending.Digest, blsSig); err != nil {
		return fmt.Errorf("BLS verify failed for %s (index %d): %w", fromAddress, miner.Index, err)
	}

	                  
	sigCopy := append([]byte(nil), blsSig...)
	pending.Signatures[miner.Index] = sigCopy
	t.persistSignature(checkpointHeight, miner.Index, sigCopy)

	signedWeight, totalWeight := pendingSignedWeight(pending)
	threshold := WeightedQuorumThreshold(totalWeight)
	logs.Debug("[CertChain] Cert sign accepted: checkpoint=%d signer=%s(idx=%d,w=%d) weight=%d/%d (quorum=%d) signers=%d/%d",
		checkpointHeight, fromAddress, miner.Index, miner.EffectiveWeight, signedWeight, totalWeight, threshold, len(pending.Signatures), len(pending.MinerSet))
	if signedWeight >= threshold {
		t.tryAssembleReadyLocked()
	}

	return nil
}

                                                                            
func (t *Tracker) GetPrevMinerByAddress(addr string) ([]byte, uint32, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	idx, ok := t.addrIndex[addr]
	if !ok {
		return nil, 0, false
	}
	m := t.prevMinerSet[idx]
	return m.PubKey, m.Index, true
}

                                                                           
func (t *Tracker) GetCertificate(height uint64) ([]byte, bool) {
	if t.db == nil {
		return nil, false
	}
	data, err := t.db.Get(keys.KeyCertCertificate(height))
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}

                                                                              
                                                                             
func (t *Tracker) UpdateMinerSet(miners []MinerSnapshot) error {
	input := make(map[uint32]*MinerSnapshot, len(miners))
	for i := range miners {
		m := miners[i]
		if _, exists := input[m.Index]; exists {
			return fmt.Errorf("duplicate miner index %d during bootstrap", m.Index)
		}
		input[m.Index] = &MinerSnapshot{
			Index:           m.Index,
			Address:         m.Address,
			PubKey:          append([]byte(nil), m.PubKey...),
			EffectiveWeight: m.EffectiveWeight,
		}
	}
	genesisAlgo := protocol.CertGenesisSignAlgo(pb.GetDefaultChainID())
	if err := ValidateMinerSetForAlgo(input, genesisAlgo); err != nil {
		return fmt.Errorf("invalid bootstrap Active set: %w", err)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.lastCheckpoint != 0 || len(t.genesisMinerSet) != 0 {
		return fmt.Errorf("genesis certificate Active set is already initialized")
	}
	t.prevMinerSet, t.addrIndex = cloneMinerSet(input)
	t.genesisMinerSet, _ = cloneMinerSet(t.prevMinerSet)
	t.persistMinerSetSnapshot(0, t.genesisMinerSet)
	return nil
}

                                   

func (t *Tracker) canAssembleLocked(pending *pendingCert) bool {
	if pending == nil || pending.Certified || t.cfg.CheckpointInterval == 0 ||
		pending.Height != pending.PrevCheckpoint+t.cfg.CheckpointInterval {
		return false
	}
	if pending.PrevCheckpoint == 0 || pending.PrevCheckpoint == t.lastAssembledCert {
		return true
	}
	if prev := t.pendingByHeight[pending.PrevCheckpoint]; prev != nil && prev.Certified {
		return true
	}
	raw, ok := t.GetCertificate(pending.PrevCheckpoint)
	if !ok {
		return false
	}
	cert, err := ParseCertificate(raw)
	return err == nil && cert.Height == pending.PrevCheckpoint
}

func (t *Tracker) tryAssembleReadyLocked() {
	heights := make([]uint64, 0, len(t.pendingByHeight))
	for h := range t.pendingByHeight {
		heights = append(heights, h)
	}
	sort.Slice(heights, func(i, j int) bool { return heights[i] < heights[j] })
	for _, h := range heights {
		if pending := t.pendingByHeight[h]; pending != nil {
			t.tryAssembleLocked(pending)
		}
	}
}

func (t *Tracker) tryAssembleLocked(pending *pendingCert) {
	signedWeight, totalWeight := pendingSignedWeight(pending)
	if !t.canAssembleLocked(pending) || signedWeight < WeightedQuorumThreshold(totalWeight) {
		return
	}

	                               
	allIndexes := make([]uint32, 0, len(pending.Signatures))
	for idx := range pending.Signatures {
		allIndexes = append(allIndexes, idx)
	}
	sort.Slice(allIndexes, func(i, j int) bool { return allIndexes[i] < allIndexes[j] })

	                                       
	maxIdx := allIndexes[len(allIndexes)-1]
	bitmapLen := int(maxIdx/8) + 1
	bitmap := make([]byte, bitmapLen)
	for _, idx := range allIndexes {
		bitmap[idx/8] |= 1 << (idx % 8)
	}

	                                                                     
	signerAlgo := protocol.CertSignerSignAlgo(pending.ChainID, pending.Height)
	aggSig, err := aggregateAndVerifyCertSignatures(signerAlgo, pending, allIndexes)
	if err != nil {
		logs.Error("[CertChain] Failed to aggregate/verify signatures at height %d: %v", pending.Height, err)
		return
	}

	                                       
	pbDiffs := minerDiffsToPB(pending.Diffs)
	cert := &pb.CheckpointCertificate{
		Height:               pending.Height,
		BlockHash:            pending.BlockHash,
		StateRoot:            pending.StateRoot,
		Diffs:                pbDiffs,
		Bitmap:               bitmap,
		AggSig:               aggSig,
		PrevCheckpoint:       pending.PrevCheckpoint,
		MinerCount:           pending.MinerCount,
		SignerCount:          int32(len(allIndexes)),
		ChainId:              pending.ChainID,
		CommitteeVersion:     pending.CommitteeVersion,
		CommitteeSize:        pending.CommitteeSize,
		NextValidatorSetRoot: append([]byte(nil), pending.NextValidatorSetRoot...),
	}
	data, _ := proto.Marshal(cert)

	                  
	if t.db != nil {
		t.db.EnqueueSet(keys.KeyCertCertificate(pending.Height), string(data))
	}

	if pending.Height > t.lastAssembledCert {
		t.lastAssembledCert = pending.Height
	}
	t.persistGlobal()

	logs.Info("[CertChain] ✅ Certificate assembled for height %d (%d/%d signers, aggSig=%d bytes)",
		pending.Height, len(allIndexes), len(pending.MinerSet), len(aggSig))

	delete(t.pendingByHeight, pending.Height)
	for height, candidate := range t.pendingByHeight {
		if candidate != nil && candidate.Certified && height <= pending.PrevCheckpoint {
			delete(t.pendingByHeight, height)
		}
	}
	if t.pending != nil && t.pending.Height == pending.Height {
		t.refreshLatestPendingLocked()
	}
}

                                

func (t *Tracker) persistSignature(cpHeight uint64, signerIndex uint32, sig []byte) {
	if t.db == nil {
		return
	}
	t.db.EnqueueSet(keys.KeyCertSignature(cpHeight, signerIndex), string(sig))
}

func (t *Tracker) persistMinerSetSnapshot(cpHeight uint64, miners map[uint32]*MinerSnapshot) {
	if t.db == nil {
		return
	}
	indexes := make([]uint32, 0, len(miners))
	for idx := range miners {
		indexes = append(indexes, idx)
	}
	sort.Slice(indexes, func(i, j int) bool { return indexes[i] < indexes[j] })

	list := &pb.CertMinerSnapshotList{Miners: make([]*pb.CertMinerSnapshot, 0, len(indexes))}
	for _, idx := range indexes {
		m := miners[idx]
		if m == nil {
			continue
		}
		list.Miners = append(list.Miners, &pb.CertMinerSnapshot{
			Index:           m.Index,
			Address:         m.Address,
			PubKey:          m.PubKey,
			EffectiveWeight: m.EffectiveWeight,
		})
	}
	data, _ := proto.Marshal(list)
	t.db.EnqueueSet(keys.KeyCertMinerSet(cpHeight), string(data))
}

func (t *Tracker) loadMinerSetSnapshot(cpHeight uint64) (map[uint32]*MinerSnapshot, map[string]uint32) {
	miners, addresses, _ := t.loadMinerSetSnapshotMode(cpHeight, false)
	return miners, addresses
}

func (t *Tracker) loadMinerSetSnapshotMode(cpHeight uint64, strict bool) (map[uint32]*MinerSnapshot, map[string]uint32, error) {
	miners := make(map[uint32]*MinerSnapshot)
	addrIndex := make(map[string]uint32)
	if t.db == nil {
		return miners, addrIndex, nil
	}
	data, err := t.db.Get(keys.KeyCertMinerSet(cpHeight))
	if strict && err != nil && !errors.Is(err, pebble.ErrNotFound) {
		return nil, nil, fmt.Errorf("read certificate miner set %d: %w", cpHeight, err)
	}
	if err != nil || len(data) == 0 {
		return miners, addrIndex, nil
	}
	var list pb.CertMinerSnapshotList
	if err := proto.Unmarshal(data, &list); err != nil {
		if strict {
			return nil, nil, fmt.Errorf("decode certificate miner set %d: %w", cpHeight, err)
		}
		return miners, addrIndex, nil
	}
	for _, m := range list.Miners {
		if m == nil {
			if strict {
				return nil, nil, fmt.Errorf("nil miner in certificate snapshot %d", cpHeight)
			}
			continue
		}
		if strict {
			if _, exists := miners[m.Index]; exists {
				return nil, nil, fmt.Errorf("duplicate miner index in certificate snapshot %d", cpHeight)
			}
			if _, exists := addrIndex[m.Address]; exists {
				return nil, nil, fmt.Errorf("duplicate miner address in certificate snapshot %d", cpHeight)
			}
		}
		miners[m.Index] = &MinerSnapshot{
			Index:           m.Index,
			Address:         m.Address,
			PubKey:          append([]byte(nil), m.PubKey...),
			EffectiveWeight: m.EffectiveWeight,
		}
		addrIndex[m.Address] = m.Index
	}
	algo := minerSetSnapshotAlgo(pb.GetDefaultChainID(), cpHeight)
	if err := ValidateMinerSetForAlgo(miners, algo); err != nil {
		if strict {
			return nil, nil, fmt.Errorf("invalid certificate miner snapshot %d: %w", cpHeight, err)
		}
		logs.Warn("[CertChain] ignored invalid miner-set snapshot height=%d: %v", cpHeight, err)
		return map[uint32]*MinerSnapshot{}, map[string]uint32{}, nil
	}
	return miners, addrIndex, nil
}

func minerSetSnapshotAlgo(chainID, cpHeight uint64) pb.SignAlgo {
	if cpHeight == 0 {
		return protocol.CertGenesisSignAlgo(chainID)
	}
	return protocol.CertSignerSignAlgo(chainID, cpHeight)
}

func verifySingleCertSignature(algo pb.SignAlgo, pubKeyBytes, digest, sig []byte) error {
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2:
		pubKey, err := utils.DeserializePublicKey(pubKeyBytes)
		if err != nil {
			return fmt.Errorf("deserialize BN256 pubkey: %w", err)
		}
		return utils.BLSVerifySignature(pubKey, string(digest), sig)
	case pb.SignAlgo_SIGN_ALGO_BLS12381_G2:
		return utils.BLS12381Verify(pubKeyBytes, digest, sig, utils.DSTBLS12381CertChain)
	default:
		return fmt.Errorf("unsupported certificate BLS algorithm: %v", algo)
	}
}

func aggregateAndVerifyCertSignatures(algo pb.SignAlgo, pending *pendingCert, allIndexes []uint32) ([]byte, error) {
	sigs := make([][]byte, 0, len(allIndexes))
	for _, idx := range allIndexes {
		sigs = append(sigs, pending.Signatures[idx])
	}
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2:
		pubKeys := make([]kyber.Point, 0, len(allIndexes))
		for _, idx := range allIndexes {
			miner := pending.MinerSet[idx]
			if miner == nil {
				return nil, fmt.Errorf("missing miner %d in pending committee", idx)
			}
			pk, err := utils.DeserializePublicKey(miner.PubKey)
			if err != nil {
				return nil, fmt.Errorf("deserialize BN256 pubkey %d: %w", idx, err)
			}
			pubKeys = append(pubKeys, pk)
		}
		aggSig, err := utils.AggregateBLS(sigs)
		if err != nil {
			return nil, fmt.Errorf("aggregate BN256 signatures: %w", err)
		}
		if err := utils.BLSAggregateVerify(pubKeys, pending.Digest, aggSig); err != nil {
			return nil, fmt.Errorf("verify BN256 aggregate signature: %w", err)
		}
		return aggSig, nil
	case pb.SignAlgo_SIGN_ALGO_BLS12381_G2:
		points := make([]bls12381.G2Affine, 0, len(allIndexes))
		for _, idx := range allIndexes {
			miner := pending.MinerSet[idx]
			if miner == nil {
				return nil, fmt.Errorf("missing miner %d in pending committee", idx)
			}
			pt, err := utils.DecodeCanonicalBLS12381PublicKey(miner.PubKey)
			if err != nil {
				return nil, fmt.Errorf("decode BLS12-381 pubkey %d: %w", idx, err)
			}
			points = append(points, pt)
		}
		aggSig, err := utils.AggregateBLS12381Signatures(sigs)
		if err != nil {
			return nil, fmt.Errorf("aggregate BLS12-381 signatures: %w", err)
		}
		if err := utils.BLS12381AggregateVerifyPoints(points, pending.Digest, aggSig, utils.DSTBLS12381CertChain); err != nil {
			return nil, fmt.Errorf("verify BLS12-381 aggregate signature: %w", err)
		}
		return aggSig, nil
	default:
		return nil, fmt.Errorf("unsupported certificate BLS algorithm: %v", algo)
	}
}

func (t *Tracker) loadCheckpointRecord(height uint64) *pb.CheckpointCertificate {
	record, _ := t.loadCheckpointRecordMode(height, false)
	return record
}

func (t *Tracker) loadCheckpointRecordMode(height uint64, strict bool) (*pb.CheckpointCertificate, error) {
	if t.db == nil || height == 0 {
		return nil, nil
	}
	for _, key := range []string{keys.KeyCertCertificate(height), keys.KeyCertPendingCheckpoint(height), keys.KeyCertPending()} {
		data, err := t.db.Get(key)
		if strict && err != nil && !errors.Is(err, pebble.ErrNotFound) {
			return nil, fmt.Errorf("read checkpoint record %q: %w", key, err)
		}
		if err != nil || len(data) == 0 {
			continue
		}
		var record pb.CheckpointCertificate
		if err := proto.Unmarshal(data, &record); err != nil {
			if strict {
				return nil, fmt.Errorf("decode checkpoint record %q: %w", key, err)
			}
		} else if record.Height == height {
			return &record, nil
		} else if strict && key != keys.KeyCertPending() {
			return nil, fmt.Errorf("checkpoint record %q has height %d, expected %d", key, record.Height, height)
		}
	}
	return nil, nil
}

func (t *Tracker) persistPending(pending *pendingCert) {
	if t.db == nil || pending == nil {
		return
	}
	pbDiffs := minerDiffsToPB(pending.Diffs)
	meta := &pb.CheckpointCertificate{
		Height:               pending.Height,
		BlockHash:            pending.BlockHash,
		StateRoot:            pending.StateRoot,
		Diffs:                pbDiffs,
		PrevCheckpoint:       pending.PrevCheckpoint,
		MinerCount:           pending.MinerCount,
		ChainId:              pending.ChainID,
		CommitteeVersion:     pending.CommitteeVersion,
		CommitteeSize:        pending.CommitteeSize,
		NextValidatorSetRoot: append([]byte(nil), pending.NextValidatorSetRoot...),
	}
	data, _ := proto.Marshal(meta)
	t.db.EnqueueSet(keys.KeyCertPendingCheckpoint(pending.Height), string(data))
	if pending.Height == t.lastCheckpoint {
		t.db.EnqueueSet(keys.KeyCertPending(), string(data))
	}
}

                                                                
                                                                                                                      
func (t *Tracker) SyncGlobalState(lastCheckpoint, lastAssembledCert uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	updated := false
	if lastCheckpoint > t.lastCheckpoint {
		t.lastCheckpoint = lastCheckpoint
		updated = true
	}
	if lastAssembledCert > t.lastAssembledCert {
		t.lastAssembledCert = lastAssembledCert
		updated = true
	}
	if updated {
		t.persistGlobal()
		logs.Info("[CertChain] Tracker state synced: lastCheckpoint=%d, lastAssembledCert=%d", t.lastCheckpoint, t.lastAssembledCert)
	}
}

                                                                              
func (t *Tracker) SyncPendingFromCertificate(cert *pb.CheckpointCertificate) {
	if cert == nil || cert.Height == 0 {
		return
	}
	chainID := pb.GetDefaultChainID()
	expectedVersion := protocol.CertExpectedCommitteeVersion(chainID, cert.Height)
	if cert.ChainId != chainID || cert.CommitteeVersion != expectedVersion {
		logs.Error("[CertChain] cannot restore certified pending height=%d: invalid chain/version (%d/V%d)", cert.Height, cert.ChainId, cert.CommitteeVersion)
		return
	}
	signerAlgo := protocol.CertSignerSignAlgo(chainID, cert.Height)
	nextAlgo := protocol.CertNextSetSignAlgo(chainID, cert.Height)
	digest, err := certDigestFromCertStrict(cert)
	if err != nil {
		logs.Error("[CertChain] cannot restore certified pending height=%d: %v", cert.Height, err)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	fullSignerSet, _ := cloneMinerSet(t.prevMinerSet)
	committee, addrIndex, err := SelectTopStakeCommitteeForAlgo(fullSignerSet, signerAlgo)
	if err != nil || len(committee) == 0 {
		logs.Error("[CertChain] cannot restore certified pending height=%d: derive committee: %v", cert.Height, err)
		return
	}
	diffs, err := minerDiffsFromPB(cert.Diffs)
	if err != nil {
		logs.Error("[CertChain] cannot restore certified pending height=%d: %v", cert.Height, err)
		return
	}
	nextSet, _ := cloneMinerSet(fullSignerSet)
	if err := applyMinerDiffsForAlgo(nextSet, diffs, nextAlgo); err != nil {
		logs.Error("[CertChain] cannot restore certified pending height=%d: %v", cert.Height, err)
		return
	}
	if signerAlgo != nextAlgo {
		if err := ValidateMinerSetForAlgo(nextSet, nextAlgo); err != nil {
			logs.Error("[CertChain] cannot restore certified pending height=%d: cutover Active set invalid: %v", cert.Height, err)
			return
		}
	}
	nextRoot, err := ValidatorSetRootForVersion(cert.ChainId, cert.CommitteeVersion, nextSet)
	if err != nil || !bytes.Equal(nextRoot, cert.NextValidatorSetRoot) {
		logs.Error("[CertChain] cannot restore certified pending height=%d: next Active-set root mismatch", cert.Height)
		return
	}
	t.pending = &pendingCert{
		ChainID:              cert.ChainId,
		Height:               cert.Height,
		BlockHash:            append([]byte(nil), cert.BlockHash...),
		StateRoot:            append([]byte(nil), cert.StateRoot...),
		Diffs:                diffs,
		PrevCheckpoint:       cert.PrevCheckpoint,
		MinerCount:           cert.MinerCount,
		CommitteeVersion:     cert.CommitteeVersion,
		CommitteeSize:        cert.CommitteeSize,
		NextValidatorSetRoot: append([]byte(nil), cert.NextValidatorSetRoot...),
		Digest:               digest,
		Signatures:           make(map[uint32][]byte),
		MinerSet:             committee,
		AddrIndex:            addrIndex,
		Certified:            true,
	}
	t.pendingByHeight = map[uint64]*pendingCert{cert.Height: t.pending}
	t.collectedSigns = nil
	t.lastCheckpoint = cert.Height
	t.lastAssembledCert = cert.PrevCheckpoint
	t.prevMinerSet, t.addrIndex = cloneMinerSet(nextSet)
	t.persistGlobal()
	t.persistPending(t.pending)
	t.persistMinerSetSnapshot(cert.Height, fullSignerSet)
}

func (t *Tracker) SyncPendingFromCertificateChain(certs []*pb.CheckpointCertificate) error {
	if len(certs) == 0 {
		return fmt.Errorf("empty verified certificate chain")
	}
	t.mu.RLock()
	genesis, _ := cloneMinerSet(t.genesisMinerSet)
	interval := t.cfg.CheckpointInterval
	quorum := t.cfg.Quorum
	t.mu.RUnlock()
	if len(genesis) == 0 {
		return fmt.Errorf("genesis miner set unavailable")
	}
	if _, _, err := VerifyCertChain(genesis, certs, quorum, interval); err != nil {
		return fmt.Errorf("certificate chain revalidation failed: %w", err)
	}

	chainID := pb.GetDefaultChainID()
	current, _ := cloneMinerSet(genesis)
	var signerFullSet map[uint32]*MinerSnapshot
	var signerCommittee map[uint32]*MinerSnapshot
	var signerAddrIndex map[string]uint32
	for _, cert := range certs {
		signerAlgo := protocol.CertSignerSignAlgo(chainID, cert.Height)
		nextAlgo := protocol.CertNextSetSignAlgo(chainID, cert.Height)
		signerFullSet, _ = cloneMinerSet(current)
		var err error
		signerCommittee, signerAddrIndex, err = SelectTopStakeCommitteeForAlgo(signerFullSet, signerAlgo)
		if err != nil {
			return fmt.Errorf("derive committee at height %d: %w", cert.Height, err)
		}
		if err := applyCertificateDiffsForAlgo(current, cert.Diffs, nextAlgo); err != nil {
			return fmt.Errorf("replay Active set at height %d: %w", cert.Height, err)
		}
		if signerAlgo != nextAlgo {
			if err := ValidateMinerSetForAlgo(current, nextAlgo); err != nil {
				return fmt.Errorf("validate cutover Active set at height %d: %w", cert.Height, err)
			}
		}
	}
	last := certs[len(certs)-1]
	diffs, err := minerDiffsFromPB(last.Diffs)
	if err != nil {
		return err
	}
	lastDigest, err := certDigestFromCertStrict(last)
	if err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.prevMinerSet, t.addrIndex = cloneMinerSet(current)
	t.pending = &pendingCert{
		ChainID:              last.ChainId,
		Height:               last.Height,
		BlockHash:            append([]byte(nil), last.BlockHash...),
		StateRoot:            append([]byte(nil), last.StateRoot...),
		Diffs:                diffs,
		PrevCheckpoint:       last.PrevCheckpoint,
		MinerCount:           last.MinerCount,
		CommitteeVersion:     last.CommitteeVersion,
		CommitteeSize:        last.CommitteeSize,
		NextValidatorSetRoot: append([]byte(nil), last.NextValidatorSetRoot...),
		Digest:               lastDigest,
		Signatures:           make(map[uint32][]byte),
		MinerSet:             signerCommittee,
		AddrIndex:            signerAddrIndex,
		Certified:            true,
	}
	t.pendingByHeight = map[uint64]*pendingCert{last.Height: t.pending}
	t.collectedSigns = nil
	t.lastCheckpoint = last.Height
	t.lastAssembledCert = last.PrevCheckpoint
	t.persistGlobal()
	t.persistPending(t.pending)
	t.persistMinerSetSnapshot(last.Height, signerFullSet)
	logs.Info("[CertChain] Tracker rebuilt from %d verified certs: checkpoint=%d nextActive=%d committee=%d",
		len(certs), last.Height, len(t.prevMinerSet), len(signerCommittee))
	return nil
}

func (t *Tracker) persistGlobal() {
	if t.db == nil {
		return
	}
	g := &pb.CertGlobalState{LastCheckpoint: t.lastCheckpoint, LastAssembledCert: t.lastAssembledCert}
	data, _ := proto.Marshal(g)
	t.db.EnqueueSet(keys.KeyCertGlobal(), string(data))
}

func (t *Tracker) restorePendingV2FromMetaLocked(meta *pb.CheckpointCertificate) *pendingCert {
	pending, _ := t.restorePendingV2FromMetaModeLocked(meta, false)
	return pending
}

func (t *Tracker) restorePendingV2FromMetaModeLocked(meta *pb.CheckpointCertificate, strict bool) (*pendingCert, error) {
	chainID := pb.GetDefaultChainID()
	expectedVersion := uint32(0)
	if meta != nil && meta.Height > 0 {
		expectedVersion = protocol.CertExpectedCommitteeVersion(chainID, meta.Height)
	}
	if meta == nil || meta.Height == 0 || meta.ChainId != chainID || meta.CommitteeVersion != expectedVersion {
		if strict {
			return nil, fmt.Errorf("invalid persisted pending certificate identity")
		}
		return nil, nil
	}
	if t.db == nil {
		if strict {
			return nil, fmt.Errorf("certificate recovery store unavailable")
		}
		return nil, nil
	}
	certified := false
	certificate, readErr := t.db.Get(keys.KeyCertCertificate(meta.Height))
	if strict && readErr != nil && !errors.Is(readErr, pebble.ErrNotFound) {
		return nil, fmt.Errorf("read certificate %d: %w", meta.Height, readErr)
	}
	if readErr == nil && len(certificate) > 0 {
		if strict {
			var record pb.CheckpointCertificate
			if err := proto.Unmarshal(certificate, &record); err != nil {
				return nil, fmt.Errorf("decode certificate %d: %w", meta.Height, err)
			}
			if record.Height != meta.Height {
				return nil, fmt.Errorf("certificate height mismatch at %d", meta.Height)
			}
		}
		if t.lastAssembledCert >= meta.Height {
			return nil, nil
		}
		certified = true
	}
	signerAlgo := protocol.CertSignerSignAlgo(chainID, meta.Height)
	nextAlgo := protocol.CertNextSetSignAlgo(chainID, meta.Height)
	fullSignerSet, _, err := t.loadMinerSetSnapshotMode(meta.Height, strict)
	if err != nil {
		return nil, err
	}
	if len(fullSignerSet) == 0 || meta.MinerCount != uint32(len(fullSignerSet)) {
		if strict {
			return nil, fmt.Errorf("pending certificate %d missing or mismatched signer set", meta.Height)
		}
		logs.Warn("[CertChain] ignored pending checkpoint %d: missing or mismatched full signer set", meta.Height)
		return nil, nil
	}
	committee, addrIndex, err := SelectTopStakeCommitteeForAlgo(fullSignerSet, signerAlgo)
	if err != nil || meta.CommitteeSize != uint32(len(committee)) {
		if strict {
			return nil, fmt.Errorf("pending certificate %d invalid committee metadata: %v", meta.Height, err)
		}
		logs.Warn("[CertChain] ignored pending checkpoint %d: invalid committee metadata", meta.Height)
		return nil, nil
	}
	diffs, err := minerDiffsFromPB(meta.Diffs)
	if err != nil {
		if strict {
			return nil, fmt.Errorf("pending certificate %d invalid diffs: %w", meta.Height, err)
		}
		logs.Warn("[CertChain] ignored pending checkpoint %d: %v", meta.Height, err)
		return nil, nil
	}
	nextSet, _ := cloneMinerSet(fullSignerSet)
	if err := applyMinerDiffsForAlgo(nextSet, diffs, nextAlgo); err != nil {
		if strict {
			return nil, fmt.Errorf("pending certificate %d invalid Active diff: %w", meta.Height, err)
		}
		logs.Warn("[CertChain] ignored pending checkpoint %d: bad Active diff: %v", meta.Height, err)
		return nil, nil
	}
	if signerAlgo != nextAlgo {
		if err := ValidateMinerSetForAlgo(nextSet, nextAlgo); err != nil {
			if strict {
				return nil, fmt.Errorf("pending certificate %d invalid cutover Active set: %w", meta.Height, err)
			}
			logs.Warn("[CertChain] ignored pending checkpoint %d: bad cutover Active set: %v", meta.Height, err)
			return nil, nil
		}
	}
	nextRoot, err := ValidatorSetRootForVersion(meta.ChainId, meta.CommitteeVersion, nextSet)
	if err != nil || !bytes.Equal(nextRoot, meta.NextValidatorSetRoot) {
		if strict {
			return nil, fmt.Errorf("pending certificate %d next Active root mismatch: %v", meta.Height, err)
		}
		logs.Warn("[CertChain] ignored pending checkpoint %d: next Active-set root mismatch", meta.Height)
		return nil, nil
	}
	digest, err := certDigestFromCertStrict(meta)
	if err != nil {
		if strict {
			return nil, fmt.Errorf("pending certificate %d digest: %w", meta.Height, err)
		}
		return nil, nil
	}
	pending := &pendingCert{
		ChainID:              meta.ChainId,
		Height:               meta.Height,
		BlockHash:            append([]byte(nil), meta.BlockHash...),
		StateRoot:            append([]byte(nil), meta.StateRoot...),
		Diffs:                diffs,
		PrevCheckpoint:       meta.PrevCheckpoint,
		MinerCount:           meta.MinerCount,
		CommitteeVersion:     meta.CommitteeVersion,
		CommitteeSize:        meta.CommitteeSize,
		NextValidatorSetRoot: append([]byte(nil), meta.NextValidatorSetRoot...),
		Digest:               digest,
		Signatures:           map[uint32][]byte{},
		MinerSet:             committee,
		AddrIndex:            addrIndex,
		Certified:            certified,
	}
	if sigs, scanErr := t.db.Scan(keys.KeyCertSignaturePrefix(meta.Height)); scanErr == nil {
		for k, v := range sigs {
			parts := strings.Split(k, "_")
			idx, parseErr := strconv.ParseUint(parts[len(parts)-1], 10, 32)
			if parseErr != nil {
				if strict {
					return nil, fmt.Errorf("invalid certificate signature key %q: %w", k, parseErr)
				}
				continue
			}
			miner := pending.MinerSet[uint32(idx)]
			if miner == nil {
				if strict {
					return nil, fmt.Errorf("unknown persisted certificate signer %d at %d", idx, meta.Height)
				}
				continue
			}
			if verifySingleCertSignature(signerAlgo, miner.PubKey, pending.Digest, v) == nil {
				pending.Signatures[uint32(idx)] = append([]byte(nil), v...)
			} else if strict {
				return nil, fmt.Errorf("invalid persisted certificate signature %q", k)
			}
		}
	} else if strict && !errors.Is(scanErr, pebble.ErrNotFound) {
		return nil, fmt.Errorf("scan certificate signatures %d: %w", meta.Height, scanErr)
	}
	return pending, nil
}

func (t *Tracker) loadFromDB() {
	_ = t.loadFromDBMode(false)
}

func (t *Tracker) loadFromDBMode(strict bool) error {
	if t.db == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	                                                            
	var err error
	t.genesisMinerSet, _, err = t.loadMinerSetSnapshotMode(0, strict)
	if err != nil {
		return err
	}
	if len(t.genesisMinerSet) == 0 && t.cfg.CheckpointInterval > 0 {
		                                                                                                   
		                                                                           
		t.genesisMinerSet, _, err = t.loadMinerSetSnapshotMode(t.cfg.CheckpointInterval, strict)
		if err != nil {
			return err
		}
		if len(t.genesisMinerSet) > 0 && !strict {
			t.persistMinerSetSnapshot(0, t.genesisMinerSet)
		}
	}

	                  
	if data, err := t.db.Get(keys.KeyCertGlobal()); err == nil && len(data) > 0 {
		var g pb.CertGlobalState
		if err := proto.Unmarshal(data, &g); err == nil {
			t.lastCheckpoint = g.LastCheckpoint
			t.lastAssembledCert = g.LastAssembledCert
		} else if strict {
			return fmt.Errorf("decode certificate global state: %w", err)
		}
	} else if strict && err != nil && !errors.Is(err, pebble.ErrNotFound) {
		return fmt.Errorf("read certificate global state: %w", err)
	}
	if t.lastCheckpoint == 0 && len(t.genesisMinerSet) > 0 {
		                                                                        
		                                                            
		t.prevMinerSet, t.addrIndex = cloneMinerSet(t.genesisMinerSet)
	}

	                                                             
	if t.lastCheckpoint > 0 {
		t.prevMinerSet, t.addrIndex, err = t.loadMinerSetSnapshotMode(t.lastCheckpoint, strict)
		if err != nil {
			return err
		}
		if strict && len(t.prevMinerSet) == 0 {
			return fmt.Errorf("checkpoint %d has no persisted signer set", t.lastCheckpoint)
		}
		                                                                                                                       
		                                                                                    
		record, err := t.loadCheckpointRecordMode(t.lastCheckpoint, strict)
		if err != nil {
			return err
		}
		if strict && record == nil {
			return fmt.Errorf("checkpoint %d has no persisted certificate or pending record", t.lastCheckpoint)
		}
		if record != nil {
			chainID := pb.GetDefaultChainID()
			signerAlgo := protocol.CertSignerSignAlgo(chainID, t.lastCheckpoint)
			nextAlgo := protocol.CertNextSetSignAlgo(chainID, t.lastCheckpoint)
			replayErr := applyCertificateDiffsForAlgo(t.prevMinerSet, record.Diffs, nextAlgo)
			if replayErr == nil && signerAlgo != nextAlgo {
				replayErr = ValidateMinerSetForAlgo(t.prevMinerSet, nextAlgo)
			}
			if replayErr != nil {
				if strict {
					return fmt.Errorf("replay checkpoint %d Active set: %w", t.lastCheckpoint, replayErr)
				}
				logs.Error("[CertChain] failed to replay checkpoint %d Active set: %v", t.lastCheckpoint, replayErr)
				t.prevMinerSet = make(map[uint32]*MinerSnapshot)
				t.addrIndex = make(map[string]uint32)
			} else {
				_, t.addrIndex = cloneMinerSet(t.prevMinerSet)
			}
		}
	}

	                                                                                                             
	t.pendingByHeight = make(map[uint64]*pendingCert)
	seenPending := make(map[uint64]struct{})
	if pendingMetas, err := t.db.Scan(keys.KeyCertPendingPrefix()); err == nil {
		keysSorted := make([]string, 0, len(pendingMetas))
		for k := range pendingMetas {
			keysSorted = append(keysSorted, k)
		}
		sort.Strings(keysSorted)
		for _, k := range keysSorted {
			var meta pb.CheckpointCertificate
			if err := proto.Unmarshal(pendingMetas[k], &meta); err != nil {
				if strict {
					return fmt.Errorf("decode pending certificate %q: %w", k, err)
				}
				continue
			}
			if meta.Height == 0 {
				if strict {
					return fmt.Errorf("invalid zero height pending certificate %q", k)
				}
				continue
			}
			if strict && k != keys.KeyCertPendingCheckpoint(meta.Height) {
				return fmt.Errorf("pending certificate key %q does not match height %d", k, meta.Height)
			}
			if _, seen := seenPending[meta.Height]; seen {
				continue
			}
			pending, err := t.restorePendingV2FromMetaModeLocked(&meta, strict)
			if err != nil {
				return err
			}
			if pending != nil {
				t.pendingByHeight[pending.Height] = pending
				seenPending[pending.Height] = struct{}{}
				logs.Info("[CertChain] Restored pending checkpoint %d with %d signatures", pending.Height, len(pending.Signatures))
			}
		}
	} else if strict && !errors.Is(err, pebble.ErrNotFound) {
		return fmt.Errorf("scan pending certificates: %w", err)
	}
	if metaData, err := t.db.Get(keys.KeyCertPending()); err == nil && len(metaData) > 0 {
		var meta pb.CheckpointCertificate
		if err := proto.Unmarshal(metaData, &meta); err != nil {
			if strict {
				return fmt.Errorf("decode legacy pending certificate: %w", err)
			}
		} else if meta.Height > 0 {
			if _, seen := seenPending[meta.Height]; !seen {
				pending, err := t.restorePendingV2FromMetaModeLocked(&meta, strict)
				if err != nil {
					return err
				}
				if pending != nil {
					t.pendingByHeight[pending.Height] = pending
					seenPending[pending.Height] = struct{}{}
					logs.Info("[CertChain] Restored pending checkpoint %d with %d signatures", pending.Height, len(pending.Signatures))
				}
			}
		} else if strict {
			return fmt.Errorf("invalid zero height legacy pending certificate")
		}
	} else if strict && err != nil && !errors.Is(err, pebble.ErrNotFound) {
		return fmt.Errorf("read legacy pending certificate: %w", err)
	}
	t.refreshLatestPendingLocked()
	if strict {
		return nil
	}
	t.tryAssembleReadyLocked()

	if t.lastCheckpoint > 0 {
		logs.Info("[CertChain] Restored from DB: lastCheckpoint=%d, lastAssembledCert=%d, prevMinerSet=%d",
			t.lastCheckpoint, t.lastAssembledCert, len(t.prevMinerSet))
	}
	t.scheduleLocalCertSignsLocked(t.lastCheckpoint, true)
	return nil
}
