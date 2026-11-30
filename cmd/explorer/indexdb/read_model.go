package indexdb

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"dex/keys"
	"dex/pb"
	"dex/queryevents"

	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/proto"
)

const MaxBlockDirtyEntries = 4096

var rechargeFinalizedMarker = []byte("RECHARGE_FINALIZED")

                                                                               
                                                                            
type BlockDirtySet struct {
	Height            uint64
	FullRefresh       bool
	Addresses         map[string]struct{}
	SpotPairs         map[string]struct{}
	FuturePairs       map[string]struct{}
	CandidateTokens   map[string]struct{}
	HasWithdrawChange bool
	HasWitnessChange  bool
	HasDKGChange      bool
}

func (d *BlockDirtySet) Merge(other *BlockDirtySet) {
	if d == nil || other == nil {
		return
	}
	if other.Height > d.Height {
		d.Height = other.Height
	}
	d.HasWithdrawChange = d.HasWithdrawChange || other.HasWithdrawChange
	d.HasWitnessChange = d.HasWitnessChange || other.HasWitnessChange
	d.HasDKGChange = d.HasDKGChange || other.HasDKGChange
	if other.FullRefresh {
		d.FullRefresh = true
	}
	if d.FullRefresh {
		d.Addresses, d.SpotPairs, d.FuturePairs, d.CandidateTokens = nil, nil, nil, nil
		return
	}
	d.mergeSet(&d.Addresses, other.Addresses)
	d.mergeSet(&d.SpotPairs, other.SpotPairs)
	d.mergeSet(&d.FuturePairs, other.FuturePairs)
	d.mergeSet(&d.CandidateTokens, other.CandidateTokens)
}

func (d *BlockDirtySet) mergeSet(dst *map[string]struct{}, src map[string]struct{}) {
	if d.FullRefresh || len(src) == 0 {
		return
	}
	if *dst == nil {
		*dst = make(map[string]struct{}, min(len(src), MaxBlockDirtyEntries))
	}
	for k := range src {
		(*dst)[k] = struct{}{}
		if len(*dst) > MaxBlockDirtyEntries {
			d.FullRefresh = true
			d.Addresses, d.SpotPairs, d.FuturePairs, d.CandidateTokens = nil, nil, nil, nil
			return
		}
	}
}

func (d *BlockDirtySet) addTo(dst *map[string]struct{}, value string) {
	if d == nil || d.FullRefresh || value == "" {
		return
	}
	if *dst == nil {
		*dst = make(map[string]struct{})
	}
	(*dst)[value] = struct{}{}
	if len(*dst) > MaxBlockDirtyEntries {
		d.FullRefresh = true
		d.Addresses, d.SpotPairs, d.FuturePairs, d.CandidateTokens = nil, nil, nil, nil
	}
}

func (d *BlockDirtySet) addAddress(addr string)        { d.addTo(&d.Addresses, addr) }
func (d *BlockDirtySet) addSpotPair(pair string)        { d.addTo(&d.SpotPairs, pair) }
func (d *BlockDirtySet) addFuturePair(pair string)      { d.addTo(&d.FuturePairs, pair) }
func (d *BlockDirtySet) addCandidateToken(token string) { d.addTo(&d.CandidateTokens, token) }

func recordTxDirty(dirty *BlockDirtySet, tx *pb.AnyTx) {
	if dirty == nil || tx == nil {
		return
	}
	if base := tx.GetBase(); base != nil {
		dirty.addAddress(base.FromAddress)
	}
	switch c := tx.GetContent().(type) {
	case *pb.AnyTx_Transaction:
		dirty.addAddress(c.Transaction.To)
	case *pb.AnyTx_MintTokenTx:
		dirty.addAddress(c.MintTokenTx.To)
	case *pb.AnyTx_FreezeTx:
		dirty.addAddress(c.FreezeTx.TargetAddr)
	case *pb.AnyTx_TransferOwnershipTx:
		dirty.addAddress(c.TransferOwnershipTx.NewOwner)
	case *pb.AnyTx_MinerTx:
		dirty.addAddress(c.MinerTx.RewardAddress)
	case *pb.AnyTx_SetReferrerTx:
		dirty.addAddress(c.SetReferrerTx.ReferrerAddress)
	case *pb.AnyTx_OrderTx:
		if c.OrderTx.BaseToken != "" && c.OrderTx.QuoteToken != "" {
			dirty.addSpotPair(c.OrderTx.BaseToken + "_" + c.OrderTx.QuoteToken)
		}
	case *pb.AnyTx_FutureOrderTx:
		dirty.addFuturePair(c.FutureOrderTx.Pair)
	case *pb.AnyTx_FrostWithdrawRequestTx, *pb.AnyTx_FrostWithdrawClaimTx, *pb.AnyTx_FrostWithdrawSignedTx, *pb.AnyTx_FrostWithdrawCancelTx:
		dirty.HasWithdrawChange = true
	case *pb.AnyTx_FrostGuardianSignatureTx:
		dirty.HasWithdrawChange = true
		dirty.HasDKGChange = true
	case *pb.AnyTx_WitnessRequestTx:
		dirty.HasWitnessChange = true
		dirty.addAddress(c.WitnessRequestTx.ReceiverAddress)
	case *pb.AnyTx_WitnessStakeTx, *pb.AnyTx_WitnessVoteTx, *pb.AnyTx_WitnessChallengeTx, *pb.AnyTx_ArbitrationVoteTx, *pb.AnyTx_WitnessClaimRewardTx, *pb.AnyTx_WitnessClaimStakeTx:
		dirty.HasWitnessChange = true
	case *pb.AnyTx_FrostVaultDkgCommitTx, *pb.AnyTx_FrostVaultDkgShareTx, *pb.AnyTx_FrostVaultDkgComplaintTx, *pb.AnyTx_FrostVaultDkgRevealTx, *pb.AnyTx_FrostVaultDkgValidationSignedTx, *pb.AnyTx_FrostVaultTransitionSignedTx:
		dirty.HasDKGChange = true
	}
}

func extractPipeTag(s, tag string) string {
	idx := strings.Index(s, tag)
	if idx < 0 || (idx > 0 && s[idx-1] != '|') {
		return ""
	}
	rest := s[idx+len(tag):]
	if end := strings.IndexByte(rest, '|'); end >= 0 {
		return rest[:end]
	}
	return rest
}

func recordMutationDirty(dirty *BlockDirtySet, m *pb.ReadModelMutation) {
	if dirty == nil || m == nil {
		return
	}
	key := m.Key
	switch {
	case strings.HasPrefix(key, keys.KeyBalanceFamilyPrefix()):
		if id, err := parseHolderStateIdentity(key, keys.KeyBalanceFamilyPrefix()); err == nil {
			dirty.addAddress(id.owner)
		}
	case strings.HasPrefix(key, keys.KeyAssetClaimTotalFamilyPrefix()):
		if id, err := parseHolderStateIdentity(key, keys.KeyAssetClaimTotalFamilyPrefix()); err == nil {
			dirty.addAddress(id.owner)
		}
	case strings.HasPrefix(key, keys.KeySpotAccountOrderFamilyPrefix()):
		rest := strings.TrimPrefix(key, keys.KeySpotAccountOrderFamilyPrefix())
		dirty.addAddress(extractPipeTag(rest, "owner:"))
		dirty.addSpotPair(extractPipeTag(rest, "pair:"))
	case strings.HasPrefix(key, keys.KeyFutureAccountOrderFamilyPrefix()):
		rest := strings.TrimPrefix(key, keys.KeyFutureAccountOrderFamilyPrefix())
		dirty.addAddress(extractPipeTag(rest, "owner:"))
		dirty.addFuturePair(extractPipeTag(rest, "pair:"))
	case strings.HasPrefix(key, keys.KeyFuturePositionHistoryPrefix()):
		rest := strings.TrimPrefix(key, keys.KeyFuturePositionHistoryPrefix())
		if strings.HasPrefix(rest, "index|") {
			dirty.addAddress(extractPipeTag(rest, "owner:"))
			dirty.addFuturePair(extractPipeTag(rest, "pair:"))
		}
	case strings.HasPrefix(key, keys.KeyUserActivityFamilyPrefix()):
		rest := strings.TrimPrefix(key, keys.KeyUserActivityFamilyPrefix())
		if strings.HasPrefix(rest, "kind|") {
			dirty.addAddress(extractPipeTag(rest, "owner:"))
			switch extractPipeTag(rest, "kind:") {
			case "RECHARGE_FINALIZED", "RECHARGE_REJECTED":
				dirty.HasWitnessChange = true
			case "DKG_DISQUALIFIED", "TRANSITION_JOIN":
				dirty.HasDKGChange = true
			}
		} else if seqSep := strings.LastIndexByte(rest, '_'); seqSep > 0 {
			if heightSep := strings.LastIndexByte(rest[:seqSep], '_'); heightSep > 0 {
				dirty.addAddress(rest[:heightSep])
			}
			if m.Op == pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT && bytes.Contains(m.Value, rechargeFinalizedMarker) {
				var act struct {
					Kind  string `json:"kind"`
					Token string `json:"token"`
				}
				if json.Unmarshal(m.Value, &act) == nil && act.Kind == "RECHARGE_FINALIZED" && act.Token != "" {
					dirty.HasWitnessChange = true
					dirty.addCandidateToken(act.Token)
				}
			}
		}
	case strings.HasPrefix(key, queryevents.SpotMarketFillPrefix):
		dirty.addSpotPair(strings.TrimPrefix(key, queryevents.SpotMarketFillPrefix))
	case strings.HasPrefix(key, queryevents.FutureMarketFillPrefix):
		dirty.addFuturePair(strings.TrimPrefix(key, queryevents.FutureMarketFillPrefix))
	case strings.HasPrefix(key, queryevents.StateEventPrefix):
		rest := strings.TrimPrefix(key, queryevents.StateEventPrefix)
		switch {
		case strings.HasPrefix(rest, "withdraw/"), strings.HasPrefix(rest, "refund/"):
			dirty.HasWithdrawChange = true
			if len(m.Value) > 0 {
				var ev struct {
					Owner string `json:"owner"`
				}
				if json.Unmarshal(m.Value, &ev) == nil {
					dirty.addAddress(ev.Owner)
				}
			}
		case strings.HasPrefix(rest, "deposit/"):
			dirty.HasWitnessChange = true
			if sep := strings.LastIndexByte(rest, '/'); sep >= 0 && sep+1 < len(rest) {
				dirty.addAddress(rest[sep+1:])
			}
		}
	}
}

                                                                          
                                                                             
                                                                     
type ReadModelCoverage struct {
	SchemaVersion uint32 `json:"schema_version"`
	BaseHeight    uint64 `json:"base_height"`
	TipHeight     uint64 `json:"tip_height"`
}

func validateBlockReadModel(block *pb.Block, model *pb.BlockReadModel) error {
	if block == nil || block.Header == nil {
		return fmt.Errorf("cannot validate read model for incomplete block")
	}
	if err := pb.VerifyBlockReadModel(model, block.Header.Height, block.BlockHash); err != nil {
		return err
	}
	if model.ParentId != block.Header.PrevBlockHash {
		return fmt.Errorf("block read model parent %q does not match %q", model.ParentId, block.Header.PrevBlockHash)
	}
	for i, mutation := range model.Mutations {
		switch mutation.Op {
		case pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT,
			pb.ReadModelMutationOp_READ_MODEL_MUTATION_DELETE:
		default:
			return fmt.Errorf("unsupported read model mutation op %d at %d", mutation.Op, i)
		}
		switch mutation.Retention {
		case pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED,
			pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT:
		default:
			return fmt.Errorf("unsupported read model retention %d at %d", mutation.Retention, i)
		}
		if expected, compact := compactReadModelRetention(mutation.Key); compact && mutation.Retention != expected {
			return fmt.Errorf("read model key %q has retention %d, want %d", mutation.Key, mutation.Retention, expected)
		}
	}
	return nil
}

                                                                           
                                                                             
                                                                           
                                                                             
                                                                                
                                                                              
                    
func (idb *IndexDB) applyReadModelMutations(batch *IndexBatch, manifest *heightManifest, model *pb.BlockReadModel, segmented bool, dirty *BlockDirtySet, observedAtMs int64, issueTxIDs map[string]struct{}) error {
	if batch == nil || manifest == nil || model == nil {
		return fmt.Errorf("cannot apply incomplete read model batch")
	}
	var owned map[string]heightOwnedKey
	var klineTrades []klineTrade
	ownerHeight := strconv.FormatUint(model.Height, 10)
	for _, mutation := range model.Mutations {
		if strings.HasPrefix(mutation.Key, spotTradeRecordFamilyPrefix) || strings.HasPrefix(mutation.Key, futureTradeRecordFamilyPrefix) {
			if mutation.Op == pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT {
				market := KLineMarketSpot
				if strings.HasPrefix(mutation.Key, futureTradeRecordFamilyPrefix) {
					market = KLineMarketFuture
				}
				var tr pb.TradeRecord
				if err := proto.Unmarshal(mutation.Value, &tr); err != nil {
					return fmt.Errorf("decode %s trade %q for kline: %w", market, mutation.Key, err)
				}
				klineTrades = append(klineTrades, klineTrade{market: market, record: &tr})
				if market == KLineMarketFuture {
					dirty.addFuturePair(tr.Pair)
				} else {
					dirty.addSpotPair(tr.Pair)
				}
			}
			continue                                                                        
		}
		if len(issueTxIDs) > 0 && mutation.Op == pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT && strings.HasPrefix(mutation.Key, queryevents.ReceiptPrefix) {
			var receipt queryevents.Receipt
			if json.Unmarshal(mutation.Value, &receipt) == nil && receipt.Status == "SUCCEED" {
				if _, ok := issueTxIDs[receipt.TxID]; ok {
					dirty.addCandidateToken(receipt.TxID)
				}
			}
		}
		recordMutationDirty(dirty, mutation)
		if strings.HasPrefix(mutation.Key, queryevents.SpotMarketFillPrefix) || strings.HasPrefix(mutation.Key, queryevents.FutureMarketFillPrefix) {
			continue                                                
		}
		if mutation.Key == minerEarningsProjectionKey {
			                                                                   
			                                                               
			continue
		}
		if idb.notifications && notificationSourceKey(mutation.Key) {
			continue
		}
		_, compactRetention := compactReadModelRetention(mutation.Key)
		writeKey := mutation.Key
		if segmented && isOpenOrderKey(writeKey) {
			                                                               
			                                                    
			if mutation.Op == pb.ReadModelMutationOp_READ_MODEL_MUTATION_DELETE {
				if err := batch.Delete(writeKey); err != nil {
					return err
				}
			}
			writeKey = segmentOpenPrefix + writeKey
		}
		ownerKey := KeyReadModelOwner(mutation.Key)
		switch mutation.Op {
		case pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT:
			if err := batch.SetBytes(writeKey, mutation.Value); err != nil {
				return err
			}
			if compactRetention {
				if mutation.Retention == pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED {
					manifest.add(mutation.Key)
				}
				continue
			}
			if err := batch.Set(ownerKey, ownerHeight); err != nil {
				return err
			}
			if mutation.Retention == pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED {
				if owned == nil {
					owned = make(map[string]heightOwnedKey)
				}
				owned[mutation.Key] = heightOwnedKey{Key: mutation.Key, OwnerHeight: model.Height}
			} else if owned != nil {
				delete(owned, mutation.Key)
			}
		case pb.ReadModelMutationOp_READ_MODEL_MUTATION_DELETE:
			if err := batch.Delete(writeKey); err != nil {
				return err
			}
			if !compactRetention {
				if err := batch.Delete(ownerKey); err != nil {
					return err
				}
			}
			if owned != nil {
				delete(owned, mutation.Key)
			}
		}
	}

	keys := make([]string, 0, len(owned))
	for key := range owned {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		manifest.OwnedKeys = append(manifest.OwnedKeys, owned[key])
	}
	return idb.applyBlockKLines(batch, model.Height, observedAtMs, klineTrades)
}

func isOpenOrderKey(key string) bool {
	return (strings.HasPrefix(key, keys.KeySpotAccountOrderFamilyPrefix()) || strings.HasPrefix(key, keys.KeyFutureAccountOrderFamilyPrefix())) && strings.Contains(key, "|status:open|")
}

                                                                              
                                                                        
                                                                       
                                                                          
               
func compactReadModelRetention(key string) (pb.ReadModelRetention, bool) {
	switch {
	case strings.HasPrefix(key, keys.KeyBalanceFamilyPrefix()),
		strings.HasPrefix(key, keys.KeyAssetClaimTotalFamilyPrefix()),
		key == keys.KeyHolderProjectionVersion():
		return pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT, true
	case strings.HasPrefix(key, keys.KeyUserActivityFamilyPrefix()),
		strings.HasPrefix(key, keys.KeyFuturePositionHistoryPrefix()),
		strings.HasPrefix(key, spotTradeRecordFamilyPrefix),
		strings.HasPrefix(key, futureTradeRecordFamilyPrefix):
		return pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED, true
	case strings.HasPrefix(key, keys.KeySpotAccountOrderFamilyPrefix()),
		strings.HasPrefix(key, keys.KeyFutureAccountOrderFamilyPrefix()):
		if strings.Contains(key, "|status:open|") {
			return pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT, true
		}
		return pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED, true
	default:
		return 0, false
	}
}

                                                                            
                                                                            
                                                            
func (idb *IndexDB) GetReadModelCoverage() (*ReadModelCoverage, error) {
	return readModelCoverage(idb.db)
}

func readModelCoverage(reader pebble.Reader) (*ReadModelCoverage, error) {
	schemaRaw, err := getIndexValue(reader, KeyReadModelSchemaVersion)
	if err != nil {
		return nil, err
	}
	baseRaw, err := getIndexValue(reader, KeyReadModelBaseHeight)
	if err != nil {
		return nil, err
	}
	tipRaw, err := getIndexValue(reader, KeyReadModelTipHeight)
	if err != nil {
		return nil, err
	}
	if schemaRaw == "" && baseRaw == "" && tipRaw == "" {
		return nil, nil
	}
	if schemaRaw == "" || baseRaw == "" || tipRaw == "" {
		return nil, fmt.Errorf("incomplete read-model coverage metadata")
	}
	schema, err := strconv.ParseUint(schemaRaw, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("invalid read-model schema version: %w", err)
	}
	base, err := strconv.ParseUint(baseRaw, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid read-model base height: %w", err)
	}
	tip, err := strconv.ParseUint(tipRaw, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid read-model tip height: %w", err)
	}
	if uint32(schema) != pb.BlockReadModelSchemaVersion {
		return nil, fmt.Errorf("unsupported stored read-model schema %d", schema)
	}
	if base > tip {
		return nil, fmt.Errorf("invalid read-model coverage %d..%d", base, tip)
	}
	return &ReadModelCoverage{SchemaVersion: uint32(schema), BaseHeight: base, TipHeight: tip}, nil
}

func (idb *IndexDB) advanceReadModelCoverage(batch *IndexBatch, model *pb.BlockReadModel, history *HistoryMetadata) error {
	coverage, err := idb.GetReadModelCoverage()
	if err != nil {
		return err
	}
	if coverage == nil {
		if batch.gapStart != 0 {
			return fmt.Errorf("cannot append a gap without verified index coverage")
		}
		                                                                         
		                                                                        
		                                                                          
		syncRaw, err := idb.Get(KeySyncHeight)
		if err != nil {
			return err
		}
		if syncRaw != "" && syncRaw != "0" {
			return fmt.Errorf("cannot start read-model coverage on legacy sync height %s", syncRaw)
		}
		if err := batch.Set(KeyReadModelSchemaVersion, strconv.FormatUint(uint64(model.SchemaVersion), 10)); err != nil {
			return err
		}
		if err := batch.Set(KeyReadModelBaseHeight, strconv.FormatUint(model.Height, 10)); err != nil {
			return err
		}
		return batch.Set(KeyReadModelTipHeight, strconv.FormatUint(model.Height, 10))
	}
	if coverage.SchemaVersion != model.SchemaVersion {
		return fmt.Errorf("read-model schema changed from %d to %d", coverage.SchemaVersion, model.SchemaVersion)
	}
	syncHeight, err := idb.GetSyncHeight()
	if err != nil {
		return err
	}
	if syncHeight != coverage.TipHeight {
		return fmt.Errorf("generic sync height %d diverges from read-model tip %d", syncHeight, coverage.TipHeight)
	}
	next := model.Height
	if batch.gapStart != 0 {
		next = batch.gapStart
	}
	if coverage.TipHeight == ^uint64(0) || next != coverage.TipHeight+1 {
		return fmt.Errorf("non-contiguous read-model height %d after tip %d", model.Height, coverage.TipHeight)
	}
	if batch.gapStart != 0 {
		if history == nil {
			history = &HistoryMetadata{Version: HistoryMetadataVersion, BaseHeight: coverage.BaseHeight}
		}
		if err := recordHistoryGap(batch, history, batch.gapStart, model.Height-1, model.ParentId); err != nil {
			return err
		}
	}
	return batch.Set(KeyReadModelTipHeight, strconv.FormatUint(model.Height, 10))
}

func readModelDigestHex(model *pb.BlockReadModel) string {
	if model == nil {
		return ""
	}
	return hex.EncodeToString(model.PayloadHash)
}
