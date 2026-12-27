package txpool

import (
	"bytes"
	"dex/assetid"
	"dex/db"
	frostruntime "dex/frost/runtime"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	statedb "dex/stateDB"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"time"

	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/proto"
)

var ErrPendingAdmission = errors.New("txpool admission rejected")

const (
	guardianAdmissionBucket        = "__frost_guardian__"
	oracleAdmissionFutureRounds    = uint64(3)                                             
	oracleMaxPendingRoundsPerOwner = 4                                                                                
)

                                                                                                         
type pendingAdmission struct {
	market            bool
	previewTicket     string
	owner             string
	nonce             uint64
	fee               *big.Int
	bytes             int64
	expires           time.Time
	lastBroadcast     time.Time
	accountNonce      bool
	localProtocol     bool
	oracleReport      bool
	oracleRound       uint64
	certSign          bool
	certHeight        uint64
	guardianIntentKey string
}

type pendingAccount struct {
	txs          map[string]*pendingAdmission
	nonces       map[uint64]string
	oracleRounds map[uint64]string                                                     
	certCount    int
	fees         big.Int
	bytes        int64
	version      uint64
}

type txpoolOracleMetaCache struct {
	valid    bool
	chainID  uint64
	height   uint64
	interval uint64
}

type admissionState struct {
	nonce           uint64
	balance         *big.Int
	isMiner         bool
	minerIndex      uint32
	minerIndexValid bool
}

type txpoolGovCache struct {
	valid   bool
	chainID uint64
	height  uint64
	params  protocol.EffectiveGovParams
	raw     *pb.GovParams
}

func (p *TxPool) effectiveGovParamsAt(height uint64) (protocol.EffectiveGovParams, *pb.GovParams) {
	chainID := pb.GetDefaultChainID()
	if p == nil || p.dbManager == nil || !protocol.GovActive(chainID, height) {
		return protocol.DefaultEffectiveGovParams(chainID, height), nil
	}
	p.govCacheMu.RLock()
	if p.govCache.valid && p.govCache.chainID == chainID && p.govCache.height == height {
		params, raw := p.govCache.params, p.govCache.raw
		p.govCacheMu.RUnlock()
		return params, raw
	}
	p.govCacheMu.RUnlock()

	def := protocol.DefaultEffectiveGovParams(chainID, height)
	rawBytes, err := p.dbManager.Get(keys.KeyGovParams())
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) || errors.Is(err, statedb.ErrNotFound) {
			p.govCacheMu.Lock()
			p.govCache = txpoolGovCache{valid: true, chainID: chainID, height: height, params: def}
			p.govCacheMu.Unlock()
		}
		return def, nil
	}
	if len(rawBytes) == 0 {
		p.govCacheMu.Lock()
		p.govCache = txpoolGovCache{valid: true, chainID: chainID, height: height, params: def}
		p.govCacheMu.Unlock()
		return def, nil
	}
	var gp pb.GovParams
	if err := proto.Unmarshal(rawBytes, &gp); err != nil {
		return def, nil
	}
	kvs := make([]protocol.GovParamKV, 0, len(gp.Entries))
	for _, ch := range gp.Entries {
		if ch == nil {
			continue
		}
		v, parseErr := protocol.ParseStrictUint64Decimal(ch.Value)
		if parseErr != nil {
			return def, nil
		}
		kvs = append(kvs, protocol.GovParamKV{Key: ch.Key, Value: v})
	}
	eff, err := protocol.ApplyGovOverrides(chainID, height, kvs)
	if err != nil {
		return def, nil
	}
	p.govCacheMu.Lock()
	p.govCache = txpoolGovCache{valid: true, chainID: chainID, height: height, params: eff, raw: &gp}
	p.govCacheMu.Unlock()
	return eff, &gp
}

func (p *TxPool) nextAdmissionHeight() uint64 {
	if p == nil || p.dbManager == nil {
		return 0
	}
	h := p.dbManager.GetCurrentHeight()
	if h < ^uint64(0) {
		h++
	}
	return h
}

type admissionRentStore struct{ manager *db.Manager }

func (s admissionRentStore) Get(key string) ([]byte, bool, error) {
	if s.manager == nil {
		return nil, false, nil
	}
	data, err := s.manager.Get(key)
	if errors.Is(err, pebble.ErrNotFound) || errors.Is(err, statedb.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func (s admissionRentStore) Scan(prefix string, limit int) (map[string][]byte, error) {
	out := make(map[string][]byte)
	if s.manager == nil {
		return out, nil
	}
	rows, err := s.manager.ScanByPrefix(prefix, limit)
	if err != nil {
		return nil, err
	}
	for key, value := range rows {
		out[key] = []byte(value)
	}
	return out, nil
}

func (p *TxPool) readAdmissionState(owner string) (admissionState, error) {
	state := admissionState{balance: new(big.Int)}
	if owner == "" || owner == guardianAdmissionBucket {
		return state, nil
	}
	raw, err := p.dbManager.Get(keys.KeyAccount(owner))
	if err != nil && !errors.Is(err, pebble.ErrNotFound) && !errors.Is(err, statedb.ErrNotFound) {
		return state, err
	}
	if len(raw) > 0 {
		var account pb.Account
		if err := proto.Unmarshal(raw, &account); err != nil {
			return state, err
		}
		state.nonce = account.Nonce
		state.isMiner = account.IsMiner
		state.minerIndex = uint32(account.Index)
		state.minerIndexValid = uint64(state.minerIndex) == account.Index
	}
	raw, err = p.dbManager.Get(keys.KeyBalance(owner, assetid.FB))
	if err != nil && !errors.Is(err, pebble.ErrNotFound) && !errors.Is(err, statedb.ErrNotFound) {
		return state, err
	}
	if len(raw) > 0 {
		var record pb.TokenBalanceRecord
		if err := proto.Unmarshal(raw, &record); err != nil {
			return state, err
		}
		if record.Balance != nil && record.Balance.Balance != "" {
			if _, ok := state.balance.SetString(record.Balance.Balance, 10); !ok || state.balance.Sign() < 0 {
				return state, fmt.Errorf("invalid FB balance")
			}
		}
	}
	if rent.IsRentManagedAccount(owner) {
		                                                                       
		                                                                        
		                                                                          
		projectionHeight := p.nextAdmissionHeight()
		gp, rawGP := p.effectiveGovParamsAt(projectionHeight)
		rentPolicy := rent.DefaultPolicy()
		rentPolicy.ExemptMin = new(big.Int).SetUint64(gp.RentExemptMinRaw)
		rentPolicy.RentPerBlock = new(big.Int).SetUint64(gp.RentPerBlockRaw)
		rentPolicy.ActivationFee = new(big.Int).SetUint64(gp.RentActivationFeeRaw)
		if rawGP != nil && len(rawGP.RentRateSchedule) > 0 {
			pts := make([]rent.RentRatePoint, 0, len(rawGP.RentRateSchedule))
			for _, pt := range rawGP.RentRateSchedule {
				if pt == nil {
					continue
				}
				rate, ok1 := new(big.Int).SetString(pt.RatePerBlock, 10)
				cum, ok2 := new(big.Int).SetString(pt.CumulativeRent, 10)
				if !ok1 || !ok2 || rate.Sign() < 0 || cum.Sign() < 0 {
					pts = nil
					break
				}
				pts = append(pts, rent.RentRatePoint{EffectiveHeight: pt.EffectiveHeight, RatePerBlock: rate, CumulativeRent: cum})
			}
			rentPolicy.RateSchedule = pts
		}
		projection, err := rent.NewService(admissionRentStore{manager: p.dbManager}, rent.WithClaimMarkerFastPath()).ProjectRent(
			owner, projectionHeight, rentPolicy,
		)
		if err != nil {
			return state, err
		}
		if _, ok := state.balance.SetString(projection.SpendableFB, 10); !ok || state.balance.Sign() < 0 {
			return state, fmt.Errorf("invalid projected spendable FB")
		}
	}
	return state, nil
}

                                                                                                                        
func (p *TxPool) admitPendingLocked(tx *pb.AnyTx, state admissionState, now time.Time) (*pendingAdmission, error) {
	base := tx.GetBase()
	if base == nil {
		return nil, fmt.Errorf("%w: missing base message", ErrPendingAdmission)
	}
	var entry *pendingAdmission
	var fee *big.Int
	if guardianTx := tx.GetFrostGuardianSignatureTx(); guardianTx != nil {
		intentKey := keys.KeyFrostGuardianSignature(guardianTx.Chain, guardianTx.VaultId, guardianTx.KeyEpoch, guardianTx.JobId, guardianTx.TemplateHash)
		if p.pendingGuardianIntents[intentKey] != "" {
			return nil, fmt.Errorf("%w: guardian signature already pending", ErrPendingAdmission)
		}
		fee = new(big.Int)
		entry = &pendingAdmission{
			owner:             guardianAdmissionBucket,
			fee:               fee,
			bytes:             int64(proto.Size(tx)),
			expires:           now.Add(p.cfg.TxPool.TxExpirationTime),
			lastBroadcast:     now,
			guardianIntentKey: intentKey,
		}
	} else {
		if base.FromAddress == "" {
			return nil, fmt.Errorf("%w: missing sender", ErrPendingAdmission)
		}
		var ok bool
		fee, ok = new(big.Int).SetString(base.Fee, 10)
		gp, _ := p.effectiveGovParamsAt(p.nextAdmissionHeight())
		minFee := new(big.Int).SetUint64(gp.MinRuntimeFeeRaw)
		if !ok || fee.Cmp(minFee) < 0 {
			return nil, fmt.Errorf("%w: invalid runtime fee", ErrPendingAdmission)
		}
		entry = &pendingAdmission{owner: base.FromAddress, nonce: base.Nonce, fee: fee, bytes: int64(proto.Size(tx)), expires: now.Add(p.cfg.TxPool.TxExpirationTime), lastBroadcast: now, accountNonce: pb.TxRequiresAccountNonce(tx)}
		entry.localProtocol = !entry.accountNonce && p.address != "" && base.FromAddress == p.address
		if rtx := tx.GetOracleReportTx(); rtx != nil {
			entry.oracleReport = true
			entry.oracleRound = rtx.Round
		}
		if csTx := tx.GetCertSignTx(); csTx != nil {
			entry.certSign, entry.certHeight = true, csTx.CheckpointHeight
		}
		if entry.accountNonce && (base.Nonce < state.nonce || base.Nonce-state.nonce > p.cfg.TxPool.MaxFutureNonceGap || base.Nonce == ^uint64(0)) {
			return nil, fmt.Errorf("%w: nonce outside pending window", ErrPendingAdmission)
		}
	}
	limit := p.MaxPendingLimit()
	reserve := limit / 10
	if reserve > 256 {
		reserve = 256
	}
	count := p.pendingAnyTxCache.Len()
	if limit > 0 && (count >= limit || (!entry.localProtocol && count-p.localProtocolPending >= limit-reserve)) {
		return nil, fmt.Errorf("txpool pending is full (%d/%d)", count, limit)
	}
	byteLimit := p.cfg.TxPool.MaxPendingBytes
	if !entry.localProtocol {
		byteLimit -= byteLimit / 10
	}
	if entry.bytes > byteLimit-p.pendingBytes {
		return nil, fmt.Errorf("%w: pending byte budget full", ErrPendingAdmission)
	}
	account := p.pendingAccounts[entry.owner]
	if account != nil {
		if entry.accountNonce {
			if _, exists := account.nonces[entry.nonce]; exists {
				return nil, fmt.Errorf("%w: account nonce already pending", ErrPendingAdmission)
			}
		}
		if entry.oracleReport && account.oracleRounds != nil {
			if _, exists := account.oracleRounds[entry.oracleRound]; exists {
				return nil, fmt.Errorf("%w: oracle report round already pending", ErrPendingAdmission)
			}
			                                                                                   
			if len(account.oracleRounds) >= oracleMaxPendingRoundsPerOwner {
				return nil, fmt.Errorf("%w: oracle report pending window full", ErrPendingAdmission)
			}
		}
		if !entry.localProtocol && (len(account.txs) >= p.cfg.TxPool.MaxPendingPerAccount || entry.bytes > p.cfg.TxPool.MaxPendingAccountBytes-account.bytes) {
			return nil, fmt.Errorf("%w: account pending budget full", ErrPendingAdmission)
		}
	}
	if !entry.localProtocol && entry.bytes > p.cfg.TxPool.MaxPendingAccountBytes {
		return nil, fmt.Errorf("%w: account byte budget full", ErrPendingAdmission)
	}
	if entry.guardianIntentKey == "" {
		required := new(big.Int).Set(fee)
		if account != nil && !entry.localProtocol {
			required.Add(required, &account.fees)
		}
		if required.Cmp(state.balance) > 0 {
			return nil, fmt.Errorf("%w: insufficient available FB for pending fees", ErrPendingAdmission)
		}
	}
	return entry, nil
}

func (p *TxPool) trackAdmissionLocked(txID string, entry *pendingAdmission) {
	if entry.market {
		p.marketOrders++
	}
	if p.marketOrders > 0 {
		p.marketRevision.Add(1)
	}
	account := p.pendingAccounts[entry.owner]
	if account == nil {
		account = &pendingAccount{txs: make(map[string]*pendingAdmission), nonces: make(map[uint64]string)}
		p.pendingAccounts[entry.owner] = account
	}
	account.txs[txID] = entry
	account.version++
	if entry.accountNonce {
		account.nonces[entry.nonce] = txID
	}
	if entry.oracleReport {
		if account.oracleRounds == nil {
			account.oracleRounds = make(map[uint64]string, oracleMaxPendingRoundsPerOwner)
		}
		account.oracleRounds[entry.oracleRound] = txID
	}
	if entry.certSign {
		account.certCount++
	}
	account.fees.Add(&account.fees, entry.fee)
	account.bytes += entry.bytes
	p.pendingAdmissions[txID] = entry
	p.pendingBytes += entry.bytes
	if entry.localProtocol {
		p.localProtocolPending++
	}
	if entry.guardianIntentKey != "" {
		p.pendingGuardianIntents[entry.guardianIntentKey] = txID
	}
}

                                                                                                      
func (p *TxPool) removePendingLocked(txID string) {
	p.pendingAnyTxCache.Remove(txID)
	p.untrackExecutionGuardUnlocked(txID)
	if len(txID) >= 18 {
		p.shortPendingAnyTxCache.Remove(txID[2:18])
	}
	entry := p.pendingAdmissions[txID]
	if entry == nil {
		return
	}
	delete(p.pendingAdmissions, txID)
	if p.marketOrders > 0 {
		p.marketRevision.Add(1)
	}
	if entry.market {
		p.marketOrders--
	}
	p.pendingBytes -= entry.bytes
	if entry.localProtocol {
		p.localProtocolPending--
	}
	if entry.guardianIntentKey != "" && p.pendingGuardianIntents[entry.guardianIntentKey] == txID {
		delete(p.pendingGuardianIntents, entry.guardianIntentKey)
	}
	account := p.pendingAccounts[entry.owner]
	account.version++
	delete(account.txs, txID)
	if entry.accountNonce {
		delete(account.nonces, entry.nonce)
	}
	if entry.oracleReport && account.oracleRounds != nil && account.oracleRounds[entry.oracleRound] == txID {
		delete(account.oracleRounds, entry.oracleRound)
	}
	if entry.certSign {
		account.certCount--
	}
	account.fees.Sub(&account.fees, entry.fee)
	account.bytes -= entry.bytes
	if len(account.txs) == 0 {
		delete(p.pendingAccounts, entry.owner)
	}
}

func oracleRoundOutOfWindow(round, expected uint64) bool {
	return round < expected || round-expected > oracleAdmissionFutureRounds
}

                                                                                             
func (p *TxPool) prunePendingAccount(owner string, state admissionState, now time.Time, oracleRoundReady bool, expectedOracleRound uint64) {
	p.mu.RLock()
	account := p.pendingAccounts[owner]
	if account == nil {
		p.mu.RUnlock()
		return
	}
	ids := make([]string, 0, len(account.txs))
	version := account.version
	entries := make(map[string]*pendingAdmission, len(account.txs))
	for id, entry := range account.txs {
		ids = append(ids, id)
		entries[id] = entry
	}
	p.mu.RUnlock()
	sort.Slice(ids, func(i, j int) bool {
		a, b := entries[ids[i]], entries[ids[j]]
		if a.localProtocol != b.localProtocol {
			return a.localProtocol
		}
		if a.oracleReport != b.oracleReport {
			return a.oracleReport
		}
		if a.oracleReport && a.oracleRound != b.oracleRound {
			return a.oracleRound < b.oracleRound
		}
		if a.nonce != b.nonce {
			return a.nonce < b.nonce
		}
		return ids[i] < ids[j]
	})
	fees := new(big.Int)
	for _, id := range ids {
		entry := entries[id]
		invalid := !now.Before(entry.expires) ||
			(entry.accountNonce && (entry.nonce < state.nonce || entry.nonce-state.nonce > p.cfg.TxPool.MaxFutureNonceGap)) ||
			(entry.oracleReport && oracleRoundReady && oracleRoundOutOfWindow(entry.oracleRound, expectedOracleRound)) ||
			(entry.certSign && p.isCertCheckpointCertified(entry.certHeight))
		if entry.guardianIntentKey != "" {
			if p.isGuardianSignatureCommitted(entry.guardianIntentKey) {
				invalid = true
			}
		} else {
			required := new(big.Int).Add(fees, entry.fee)
			if entry.localProtocol {
				required.Set(entry.fee)
			}
			if required.Cmp(state.balance) > 0 {
				invalid = true
			}
		}
		if !invalid {
			fees.Add(fees, entry.fee)
			continue
		}
		pLock := p.pendingPersistenceLock(id)
		pLock.Lock()
		p.mu.Lock()
		                                                                      
		                                                                         
		if p.pendingAccounts[owner] != account || account.version != version {
			p.mu.Unlock()
			pLock.Unlock()
			return
		}
		removed := p.pendingAdmissions[id] == entry
		if removed {
			p.removePendingLocked(id)
			version = account.version
		}
		p.mu.Unlock()
		if removed {
			_ = p.dbManager.DeletePendingAnyTx(id)
		}
		pLock.Unlock()
	}
}

                                                                                                              
func (p *TxPool) OracleRoundInterval(chainID uint64) uint64 {
	return p.oracleRoundIntervalAt(chainID, p.nextAdmissionHeight())
}

                                                                                                                                      
func (p *TxPool) oracleRoundIntervalAt(chainID, height uint64) uint64 {
	def := protocol.ProductionOracleRoundIntervalBlocks
	if chainID == protocol.Local20ChainID {
		def = protocol.Local20OracleRoundIntervalBlocks
	}
	if p == nil || p.dbManager == nil {
		return def
	}
	p.govCacheMu.RLock()
	if p.oracleMetaCache.valid && p.oracleMetaCache.chainID == chainID && p.oracleMetaCache.height == height {
		iv := p.oracleMetaCache.interval
		p.govCacheMu.RUnlock()
		return iv
	}
	p.govCacheMu.RUnlock()

	iv := def
	cacheable := false
	raw, err := p.dbManager.Get(keys.KeyOracleMeta())
	if err == nil {
		cacheable = true
		if len(raw) > 0 {
			var cfg pb.OracleGlobalConfig
			if proto.Unmarshal(raw, &cfg) == nil && cfg.RoundIntervalBlocks > 0 {
				iv = cfg.RoundIntervalBlocks
			}
		}
	} else if errors.Is(err, pebble.ErrNotFound) || errors.Is(err, statedb.ErrNotFound) {
		cacheable = true
	}
	if cacheable {
		p.govCacheMu.Lock()
		p.oracleMetaCache = txpoolOracleMetaCache{valid: true, chainID: chainID, height: height, interval: iv}
		p.govCacheMu.Unlock()
	}
	return iv
}

func (p *TxPool) expectedOracleRoundAt(chainID uint64) (uint64, bool) {
	if p == nil || p.dbManager == nil || chainID == 0 {
		return 0, false
	}
	nextHeight := p.nextAdmissionHeight()
	if !protocol.V11Active(chainID, nextHeight) {
		return 0, false
	}
	return protocol.OracleRoundForHeight(nextHeight, p.oracleRoundIntervalAt(chainID, nextHeight)), true
}

func (p *TxPool) isOracleReportStale(anyTx *pb.AnyTx) bool {
	rtx := anyTx.GetOracleReportTx()
	if rtx == nil {
		return false
	}
	expected, ok := p.expectedOracleRoundAt(rtx.GetBase().GetChainId())
	return ok && rtx.Round < expected
}

                                                                                                                             
func (p *TxPool) verifyOracleReportMiner(owner string, state admissionState) error {
	if !state.isMiner || !state.minerIndexValid {
		return fmt.Errorf("%w: oracle reporter is not a miner", ErrPendingAdmission)
	}
	raw, err := p.dbManager.Get(keys.KeyLivenessMiner(state.minerIndex))
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) || errors.Is(err, statedb.ErrNotFound) {
			return fmt.Errorf("%w: oracle reporter liveness record not found", ErrPendingAdmission)
		}
		return err
	}
	if len(raw) == 0 {
		return fmt.Errorf("%w: oracle reporter liveness record empty", ErrPendingAdmission)
	}
	var info liveness.MinerInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return fmt.Errorf("%w: decode oracle reporter liveness record: %v", ErrPendingAdmission, err)
	}
	if info.Address != owner || liveness.CappedActiveMaturedStake(&info) == 0 {
		return fmt.Errorf("%w: oracle reporter must be Active with positive MaturedStake", ErrPendingAdmission)
	}
	return nil
}

                                                                                                                                               
func (p *TxPool) verifyOracleReportAdmission(anyTx *pb.AnyTx) error {
	rtx := anyTx.GetOracleReportTx()
	if rtx == nil || p == nil || p.dbManager == nil {
		return nil
	}
	chainID := rtx.GetBase().GetChainId()
	if chainID == 0 {
		return nil
	}
	nextHeight := p.nextAdmissionHeight()
	if !protocol.V11Active(chainID, nextHeight) {
		return fmt.Errorf("%w: v1.1 oracle report is not active", ErrPendingAdmission)
	}
	expected := protocol.OracleRoundForHeight(nextHeight, p.oracleRoundIntervalAt(chainID, nextHeight))
	if rtx.Round < expected {
		return fmt.Errorf("%w: stale oracle report round %d < expected %d", ErrPendingAdmission, rtx.Round, expected)
	}
	if rtx.Round-expected > oracleAdmissionFutureRounds {
		return fmt.Errorf("%w: future oracle report round %d > expected %d+%d", ErrPendingAdmission, rtx.Round, expected, oracleAdmissionFutureRounds)
	}
	return nil
}

func (p *TxPool) verifySessionAdmission(anyTx *pb.AnyTx) error {
	if p == nil || p.dbManager == nil || anyTx == nil || anyTx.GetBase() == nil {
		return fmt.Errorf("%w: state reader unavailable for session tx", ErrPendingAdmission)
	}
	base := anyTx.GetBase()
	sid, ok := protocol.SessionIDFromAddress(base.FromAddress)
	if !ok {
		return nil
	}
	nextHeight := p.nextAdmissionHeight()
	if base.ChainId != 0 && !protocol.V11Active(base.ChainId, nextHeight) {
		return fmt.Errorf("%w: v1.1 session key is not active", ErrPendingAdmission)
	}
	if !protocol.IsSessionAllowedTxKind(anyTx.GetKind()) {
		return fmt.Errorf("%w: forbidden tx kind for session key", ErrPendingAdmission)
	}
	raw, err := p.dbManager.Get(keys.KeySession(sid))
	if err != nil || len(raw) == 0 {
		return fmt.Errorf("%w: session not found", ErrPendingAdmission)
	}
	var rec pb.SessionRecord
	if err := proto.Unmarshal(raw, &rec); err != nil {
		return fmt.Errorf("%w: corrupt session record", ErrPendingAdmission)
	}
	if rec.Status != pb.SessionStatus_SESSION_STATUS_ACTIVE || nextHeight > rec.ExpiresAtHeight {
		return fmt.Errorf("%w: session is inactive or expired", ErrPendingAdmission)
	}
	if base.PublicKeys == nil || len(base.PublicKeys.Keys) != 1 || !bytes.Equal(base.PublicKeys.Keys[int32(rec.SessionAlgo)], rec.SessionPublicKey) {
		return fmt.Errorf("%w: session public key mismatch", ErrPendingAdmission)
	}
	return nil
}

func (p *TxPool) verifyGuardianSignatureAdmission(anyTx *pb.AnyTx, guardianTx *pb.FrostGuardianSignatureTx) error {
	if p == nil || p.dbManager == nil {
		return fmt.Errorf("%w: state reader unavailable for guardian signature", ErrPendingAdmission)
	}
	reader := txpoolGuardianStateReader{db: p.dbManager, chainID: anyTx.GetBase().GetChainId()}
	if _, err := frostruntime.VerifyCanonicalGuardianSignatureTx(reader, guardianTx); err != nil {
		return fmt.Errorf("%w: %v", ErrPendingAdmission, err)
	}
	return nil
}

func (p *TxPool) refreshLastAssembledCert() {
	if p == nil || p.dbManager == nil {
		return
	}
	raw, err := p.dbManager.Get(keys.KeyCertGlobal())
	if err != nil || len(raw) == 0 {
		return
	}
	var g pb.CertGlobalState
	if proto.Unmarshal(raw, &g) != nil || g.LastAssembledCert == 0 {
		return
	}
	for {
		cur := p.lastAssembledCert.Load()
		if g.LastAssembledCert <= cur || p.lastAssembledCert.CompareAndSwap(cur, g.LastAssembledCert) {
			return
		}
	}
}

                                                                                                                                            
func (p *TxPool) isCertCheckpointCertified(cpHeight uint64) bool {
	if p == nil || cpHeight == 0 {
		return false
	}
	if p.lastAssembledCert.Load() >= cpHeight {
		return true
	}
	if p.dbManager == nil {
		return false
	}
	raw, err := p.dbManager.Get(keys.KeyCertCertificate(cpHeight))
	return err == nil && len(raw) > 0
}

func (p *TxPool) isGuardianSignatureCommitted(stateKey string) bool {
	if p == nil || p.dbManager == nil || stateKey == "" {
		return false
	}
	raw, err := p.dbManager.Get(stateKey)
	return err == nil && len(raw) > 0
}

type txpoolGuardianStateReader struct {
	db      *db.Manager
	chainID uint64
}

func (r txpoolGuardianStateReader) NetworkChainID() uint64 { return r.chainID }

func (r txpoolGuardianStateReader) Get(key string) ([]byte, bool, error) {
	if r.db == nil {
		return nil, false, nil
	}
	raw, err := r.db.Get(key)
	if errors.Is(err, pebble.ErrNotFound) || errors.Is(err, statedb.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(raw) == 0 {
		return nil, false, nil
	}
	return raw, true, nil
}

func (r txpoolGuardianStateReader) GetMany(stateKeys []string) (map[string][]byte, error) {
	if r.db == nil || len(stateKeys) == 0 {
		return map[string][]byte{}, nil
	}
	return r.db.GetKVs(stateKeys)
}

func (r txpoolGuardianStateReader) Scan(prefix string, fn func(k string, v []byte) bool) error {
	if r.db == nil {
		return nil
	}
	rows, err := r.db.Scan(prefix)
	if err != nil {
		return err
	}
	ks := make([]string, 0, len(rows))
	for k := range rows {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	for _, k := range ks {
		if !fn(k, rows[k]) {
			break
		}
	}
	return nil
}

func (p *TxPool) tryMarkPendingRebroadcast(txID string, now time.Time, cooldown time.Duration) bool {
	if p == nil || txID == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	entry := p.pendingAdmissions[txID]
	if entry == nil || !now.Before(entry.expires) || (!entry.lastBroadcast.IsZero() && now.Sub(entry.lastBroadcast) < cooldown) {
		return false
	}
	entry.lastBroadcast = now
	return true
}

func (p *TxPool) nextStalledRebroadcastTx(owner string, nextNonce uint64, now time.Time, oracleRoundReady bool, expectedOracleRound uint64) *pb.AnyTx {
	p.mu.Lock()
	defer p.mu.Unlock()
	account := p.pendingAccounts[owner]
	if account == nil || len(account.txs) == 0 {
		return nil
	}
	var chosenID string
	var chosen *pendingAdmission
	if txID, ok := account.nonces[nextNonce]; ok {
		chosenID, chosen = txID, account.txs[txID]
	} else {
		for id, entry := range account.txs {
			if entry.accountNonce || !now.Before(entry.expires) || (!entry.lastBroadcast.IsZero() && now.Sub(entry.lastBroadcast) < pendingRebroadcastInterval) {
				continue
			}
			if entry.certSign && entry.certHeight <= p.lastAssembledCert.Load() {
				continue
			}
			if entry.oracleReport && oracleRoundReady && oracleRoundOutOfWindow(entry.oracleRound, expectedOracleRound) {
				continue
			}
			if chosen == nil ||
				(entry.oracleReport && chosen.oracleReport && entry.oracleRound < chosen.oracleRound) ||
				((!entry.oracleReport || !chosen.oracleReport || entry.oracleRound == chosen.oracleRound) && id < chosenID) {
				chosenID, chosen = id, entry
			}
		}
	}
	if chosen == nil || !now.Before(chosen.expires) || (!chosen.lastBroadcast.IsZero() && now.Sub(chosen.lastBroadcast) < pendingRebroadcastInterval) {
		return nil
	}
	raw, ok := p.pendingAnyTxCache.Peek(chosenID)
	tx, isTx := raw.(*pb.AnyTx)
	if !ok || !isTx || tx == nil || p.isExecutionGuardExpired(tx) {
		return nil
	}
	chosen.lastBroadcast = now
	return tx
}

func (p *TxPool) maintainPending(now time.Time) {
	p.mu.RLock()
	rebroadcast := p.rebroadcast
	owners := make([]string, 0, len(p.pendingAccounts))
	hasOracle := make(map[string]bool)
	hasCertSign := false
	for owner, acc := range p.pendingAccounts {
		owners = append(owners, owner)
		if acc != nil {
			if len(acc.oracleRounds) > 0 {
				hasOracle[owner] = true
			}
			if acc.certCount > 0 {
				hasCertSign = true
			}
		}
	}
	p.mu.RUnlock()
	sort.Strings(owners)
	                                                                                                  
	if len(owners) == 0 {
		p.maintenanceCursor = 0
		return
	}
	if hasCertSign {
		p.refreshLastAssembledCert()
	}
	var oracleRoundReady bool
	var expectedOracleRound uint64
	if len(hasOracle) > 0 {
		expectedOracleRound, oracleRoundReady = p.expectedOracleRoundAt(pb.GetDefaultChainID())
	}
	canRebroadcast := rebroadcast != nil && (p.syncPressure == nil || !p.syncPressure.SyncPressureState().CatchUp)
	count := min(64, len(owners))
	for i := 0; i < count; i++ {
		owner := owners[(p.maintenanceCursor+i)%len(owners)]
		state, err := p.readAdmissionState(owner)
		if err == nil {
			ownerOracleReady := oracleRoundReady && hasOracle[owner]
			p.prunePendingAccount(owner, state, now, ownerOracleReady, expectedOracleRound)
			if canRebroadcast {
				if tx := p.nextStalledRebroadcastTx(owner, state.nonce, now, ownerOracleReady, expectedOracleRound); tx != nil {
					if cs := tx.GetCertSignTx(); cs != nil && p.isCertCheckpointCertified(cs.CheckpointHeight) {
						continue
					}
					rebroadcast(tx)
				}
			}
		}
	}
	p.maintenanceCursor = (p.maintenanceCursor + count) % len(owners)
}

func (p *TxPool) runPendingMaintenance() {
	defer p.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopChan:
			return
		case now := <-ticker.C:
			p.maintainPending(now)
		}
	}
}
