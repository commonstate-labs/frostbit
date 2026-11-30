package indexdb

import (
	"dex/assetid"
	"dex/db"
	"dex/keys"
	"dex/pb"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strconv"
	"time"

	"google.golang.org/protobuf/proto"
)

type TxRecord struct {
	TxID           string `json:"tx_id"`
	TxType         string `json:"tx_type"`
	FromAddress    string `json:"from_address"`
	ToAddress      string `json:"to_address,omitempty"`
	Value          string `json:"value,omitempty"`
	Status         string `json:"status"`
	Fee            string `json:"fee,omitempty"`
	Nonce          uint64 `json:"nonce,omitempty"`
	Height         uint64 `json:"height"`
	TxIndex        int    `json:"tx_index"`
	FBBalanceAfter string `json:"fb_balance_after,omitempty"`
}

func (idb *IndexDB) SetNodeDB(nodeDB *db.Manager) {
	idb.mu.Lock()
	defer idb.mu.Unlock()
	idb.nodeDB = nodeDB
}

func (idb *IndexDB) IndexBlock(block *pb.Block) error {
	_, err := idb.indexBlock(block, nil, 0, 0)
	return err
}

                                                                              
                                                                              
                                                                         
                                                                          
func (idb *IndexDB) IndexBlockWithReadModel(block *pb.Block, readModel *pb.BlockReadModel) error {
	_, err := idb.IndexBlockWithReadModelDirty(block, readModel, 0)
	return err
}

                                                                             
                                                                        
func (idb *IndexDB) IndexBlockAfterGap(block *pb.Block, model *pb.BlockReadModel, gapStart uint64) error {
	if model == nil || gapStart < 2 || block.GetHeader().GetHeight() <= gapStart || block.GetHeader().GetPrevBlockHash() == "" {
		return fmt.Errorf("invalid gap start %d for segment head %d", gapStart, block.GetHeader().GetHeight())
	}
	_, err := idb.IndexBlockWithReadModelDirty(block, model, gapStart)
	return err
}

                                                                                
                                                                              
func (idb *IndexDB) IndexBlockWithReadModelDirty(block *pb.Block, model *pb.BlockReadModel, gapStart uint64) (*BlockDirtySet, error) {
	return idb.IndexBlockWithReadModelDirtyObserved(block, model, gapStart, 0)
}

                                                                                
                                                                              
func (idb *IndexDB) IndexBlockWithReadModelDirtyObserved(block *pb.Block, model *pb.BlockReadModel, gapStart uint64, observedAtMs int64) (*BlockDirtySet, error) {
	if model == nil {
		return nil, fmt.Errorf("cannot advance finalized Explorer index without a read model")
	}
	if gapStart != 0 && (gapStart < 2 || block.GetHeader().GetHeight() <= gapStart || block.GetHeader().GetPrevBlockHash() == "") {
		return nil, fmt.Errorf("invalid gap start %d for segment head %d", gapStart, block.GetHeader().GetHeight())
	}
	return idb.indexBlock(block, model, gapStart, observedAtMs)
}

func (idb *IndexDB) indexBlock(block *pb.Block, readModel *pb.BlockReadModel, gapStart uint64, observedAtMs int64) (*BlockDirtySet, error) {
	start := time.Now()
	if block == nil {
		if readModel != nil {
			return nil, fmt.Errorf("cannot index read model without block")
		}
		return nil, nil
	}
	if block.Header == nil {
		return nil, fmt.Errorf("cannot index block without header")
	}
	height := block.Header.Height
	if readModel != nil {
		if err := validateBlockReadModel(block, readModel); err != nil {
			return nil, err
		}
	}

	validated := time.Now()
	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	locked := time.Now()

	                                                                             
	                                                                           
	                                                                             
	                                                 
	existingManifestRaw, err := idb.Get(KeyHeightManifest(height))
	if err != nil {
		return nil, err
	}
	if existingManifestRaw != "" {
		existingHash, hashErr := idb.GetBlockHash(height)
		if hashErr != nil {
			return nil, hashErr
		}
		if existingHash != "" && block.BlockHash != "" && existingHash != block.BlockHash {
			return nil, fmt.Errorf("height %d is already indexed with a different block hash", height)
		}
		if readModel != nil {
			var existingManifest heightManifest
			if err := json.Unmarshal([]byte(existingManifestRaw), &existingManifest); err != nil {
				return nil, fmt.Errorf("decode height %d manifest: %w", height, err)
			}
			digest := readModelDigestHex(readModel)
			if existingManifest.ReadModelSchemaVersion != readModel.SchemaVersion || existingManifest.ReadModelDigest != digest {
				return nil, fmt.Errorf("height %d is already indexed with a different read model", height)
			}
			if gapStart != 0 && existingManifest.GapStart != gapStart {
				return nil, fmt.Errorf("height %d replayed with different gap start", height)
			}
		}
		return nil, nil
	}
	                                                                          
	                                                                    
	existingHash, err := idb.GetBlockHash(height)
	if err != nil {
		return nil, err
	}
	if existingHash != "" {
		if block.BlockHash != "" && existingHash != block.BlockHash {
			return nil, fmt.Errorf("height %d is already indexed with a different block hash", height)
		}
		if readModel != nil {
			return nil, fmt.Errorf("height %d has a legacy index without a read-model manifest", height)
		}
		return nil, nil
	}
	batch := idb.NewBatch()
	defer batch.Close()
	batch.gapStart = gapStart
	dirty := &BlockDirtySet{Height: height, FullRefresh: gapStart != 0}
	dirty.addAddress(keys.MinerAddress(block.Header.Miner))
	txCapacity := len(block.Body)
	manifestKeyCapacity := txCapacity*6 + 1
	if readModel != nil {
		manifestKeyCapacity += len(readModel.Mutations)
	}
	addressIncrements := make(map[string]int, txCapacity)
	manifest := &heightManifest{
		GapStart:      gapStart,
		Keys:          make([]string, 0, manifestKeyCapacity),
		TxIDs:         make([]string, 0, txCapacity),
		AddressDeltas: make(map[string]int, txCapacity),
		txIDSet:       make(map[string]struct{}, txCapacity),
	}
	prepared := time.Now()
	references, refWork, err := idb.readBlockTransactionReferences(block.Body)
	if err != nil {
		return nil, err
	}

	refsRead := time.Now()
	var issueTxIDs map[string]struct{}
	for i, tx := range block.Body {
		if tx == nil {
			continue
		}
		recordTxDirty(dirty, tx)
		if _, ok := tx.GetContent().(*pb.AnyTx_IssueTokenTx); ok {
			if txID := tx.GetTxId(); txID != "" {
				if readModel == nil {
					dirty.addCandidateToken(txID)
				} else {
					if issueTxIDs == nil {
						issueTxIDs = make(map[string]struct{}, 1)
					}
					issueTxIDs[txID] = struct{}{}
				}
			}
		}
		if err := idb.indexTransaction(batch, addressIncrements, manifest, references, tx, height, i); err != nil {
			return nil, fmt.Errorf("failed to index tx at height %d index %d: %w", height, i, err)
		}
	}
	rowsWritten := time.Now()
	if err := idb.flushAddressIncrements(batch, addressIncrements); err != nil {
		return nil, err
	}
	countsWritten := time.Now()
	if readModel != nil {
		history, err := idb.GetHistoryMetadata()
		if err != nil {
			return nil, err
		}
		if err = idb.advanceReadModelCoverage(batch, readModel, history); err != nil {
			return nil, err
		}
		manifest.ReadModelSchemaVersion = readModel.SchemaVersion
		manifest.ReadModelDigest = readModelDigestHex(readModel)
		if err := idb.SpotDepth().applyBlock(batch, readModel); err != nil {
			return nil, fmt.Errorf("spot depth projection: %w", err)
		}
		if err := idb.FutureDepth().applyBlock(batch, readModel); err != nil {
			return nil, fmt.Errorf("futures depth projection: %w", err)
		}
		if err := idb.applyReadModelMutations(batch, manifest, readModel, gapStart != 0 || (history != nil && history.GapCount != 0), dirty, observedAtMs, issueTxIDs); err != nil {
			return nil, err
		}
	}
	modelWritten := time.Now()
	if block.BlockHash != "" {
		if idb.notifications {
			if err := idb.indexNotifications(batch, block, readModel); err != nil {
				return nil, err
			}
		}
		if err := batch.Set(KeyBlockHash(height), block.BlockHash); err != nil {
			return nil, err
		}
		manifest.add(KeyBlockHash(height))
	}
	notified := time.Now()
	if _, err := idb.applyHolderBlock(batch, block, readModel); err != nil {
		return nil, fmt.Errorf("%w at height %d: %v", ErrInvalidHolderProjection, height, err)
	}
	holdersWritten := time.Now()
	if _, err := idb.applyAssetTransactions(batch, block, readModel); err != nil {
		return nil, fmt.Errorf("asset transaction cache at height %d: %w", height, err)
	}
	assetsWritten := time.Now()
	if _, err := idb.applyMinerEarnings(batch, block, readModel); err != nil {
		return nil, fmt.Errorf("miner earnings at height %d: %w", height, err)
	}
	earningsWritten := time.Now()
	for address, delta := range addressIncrements {
		manifest.AddressDeltas[address] = delta
	}
	manifestRaw, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	if err := batch.Set(KeyHeightManifest(height), string(manifestRaw)); err != nil {
		return nil, err
	}
	if err := batch.Set(KeySyncHeight, strconv.FormatUint(height, 10)); err != nil {
		return nil, err
	}
	manifestWritten := time.Now()
	batchBytes, batchOps := batch.batch.Len(), batch.batch.Count()
	err = batch.Commit()
	end := time.Now()
	if err == nil && end.Sub(manifestWritten) >= 3*time.Second {
		stats := batch.batch.CommitStats()
		log.Printf("[IndexCommitTiming] height=%d total_ms=%d memtable_stall_ms=%d l0_stall_ms=%d wal_rotation_ms=%d semaphore_ms=%d commit_wait_ms=%d",
			height, stats.TotalDuration.Milliseconds(), stats.MemTableWriteStallDuration.Milliseconds(), stats.L0ReadAmpWriteStallDuration.Milliseconds(),
			stats.WALRotationDuration.Milliseconds(), stats.SemaphoreWaitDuration.Milliseconds(), stats.CommitWaitDuration.Milliseconds())
	}
	if err == nil && (end.Sub(start) >= time.Second || height%20 == 0) {
		log.Printf("[IndexBlockTiming] height=%d txs=%d mutations=%d addresses=%d ref_seeks=%d count_reads=%d notification_reads=%d batch_bytes=%d batch_ops=%d total_ms=%d validate_ms=%d lock_ms=%d setup_ms=%d refs_ms=%d rows_ms=%d counts_ms=%d model_ms=%d notifications_ms=%d holders_ms=%d assets_ms=%d earnings_ms=%d manifest_ms=%d commit_ms=%d",
			height, len(block.Body), len(readModel.GetMutations()), len(addressIncrements), refWork.Seeks, batch.addressCountReads, batch.notificationGroupReads, batchBytes, batchOps, end.Sub(start).Milliseconds(),
			validated.Sub(start).Milliseconds(), locked.Sub(validated).Milliseconds(), prepared.Sub(locked).Milliseconds(),
			refsRead.Sub(prepared).Milliseconds(), rowsWritten.Sub(refsRead).Milliseconds(), countsWritten.Sub(rowsWritten).Milliseconds(),
			modelWritten.Sub(countsWritten).Milliseconds(), notified.Sub(modelWritten).Milliseconds(), holdersWritten.Sub(notified).Milliseconds(),
			assetsWritten.Sub(holdersWritten).Milliseconds(), earningsWritten.Sub(assetsWritten).Milliseconds(), manifestWritten.Sub(earningsWritten).Milliseconds(),
			end.Sub(manifestWritten).Milliseconds())
	}
	if err != nil {
		return nil, err
	}
	return dirty, nil
}

func (idb *IndexDB) indexTransaction(batch *IndexBatch, addressIncrements map[string]int, manifest *heightManifest, references map[string]transactionReference, tx *pb.AnyTx, height uint64, txIndex int) error {
	record := extractTxRecord(tx, height, txIndex)
	if record == nil || record.TxID == "" {
		return nil
	}
	if manifest.addTxID(record.TxID) {
		refKey := KeyTxDetailRef(record.TxID)
		reference, ok := references[record.TxID]
		if !ok {
			return fmt.Errorf("transaction reference workset omitted %s", record.TxID)
		}
		refRaw := reference.raw
		refs := 0
		if refRaw != "" {
			var err error
			refs, err = strconv.Atoi(refRaw)
			if err != nil || refs <= 0 {
				return fmt.Errorf("invalid transaction detail refcount for %s: %q", record.TxID, refRaw)
			}
		}
		if refs == 0 {
			                                                                   
			                                                                     
			                                                                     
			                                                           
			idb.mu.RLock()
			ndb := idb.nodeDB
			idb.mu.RUnlock()
			if ndb != nil {
				fbKey := fmt.Sprintf("v1_vmtx_fbbal_%s", record.TxID)
				if data, err := ndb.Get(fbKey); err == nil && data != nil && len(data) > 0 {
					record.FBBalanceAfter = string(data)
				}
			}
			data, err := json.Marshal(record)
			if err != nil {
				return err
			}
			if err := batch.SetBytes(KeyTxDetail(record.TxID), data); err != nil {
				return err
			}
			if !idb.notifications {
				if err := indexTransferActivity(batch, manifest, tx, height, txIndex); err != nil {
					return err
				}
			}
		} else {
			                                                                       
			                                                                         
			                                                                            
			if !reference.hasDetail {
				return fmt.Errorf("transaction detail %s is missing for refcount %d", record.TxID, refs)
			}
		}
		if err := batch.Set(refKey, strconv.Itoa(refs+1)); err != nil {
			return err
		}
	}

	if record.FromAddress != "" {
		if err := idb.indexAddressTx(batch, addressIncrements, manifest, record.FromAddress, record.TxType, height, txIndex, record.TxID); err != nil {
			return err
		}
	}
	if record.ToAddress != "" && record.ToAddress != record.FromAddress {
		if err := idb.indexAddressTx(batch, addressIncrements, manifest, record.ToAddress, record.TxType, height, txIndex, record.TxID); err != nil {
			return err
		}
	}
	if err := batch.Set(KeyTxTypeTx(record.TxType, height, txIndex), record.TxID); err != nil {
		return err
	}
	manifest.add(KeyTxTypeTx(record.TxType, height, txIndex))
	if err := batch.Set(KeyBlockTx(height, txIndex), record.TxID); err != nil {
		return err
	}
	manifest.add(KeyBlockTx(height, txIndex))
	return nil
}

func (idb *IndexDB) indexAddressTx(batch *IndexBatch, addressIncrements map[string]int, manifest *heightManifest, address, txType string, height uint64, txIndex int, txID string) error {
	key := KeyAddressTx(address, height, txIndex)
	                                                                           
	                                                                          
	                                       
	if err := batch.Set(key, txID); err != nil {
		return err
	}
	manifest.add(key)
	if txType != "" {
		typeKey := KeyAddressTypeTx(address, txType, height, txIndex)
		if err := batch.Set(typeKey, txID); err != nil {
			return err
		}
		manifest.add(typeKey)
	}
	addressIncrements[address]++
	return nil
}

func (idb *IndexDB) flushAddressIncrements(batch *IndexBatch, increments map[string]int) error {
	addresses := make([]string, 0, len(increments))
	for address := range increments {
		addresses = append(addresses, address)
	}
	sort.Strings(addresses)
	for _, address := range addresses {
		delta := increments[address]
		key := KeyAddressCount(address)
		count := 0
		if idb.mayHaveIndexKey(key) {
			batch.addressCountReads++
			val, err := idb.Get(key)
			if err != nil {
				return err
			}
			if val != "" {
				count, err = strconv.Atoi(val)
				if err != nil {
					return fmt.Errorf("invalid address transaction count for %s: %w", address, err)
				}
			}
		}
		if err := batch.Set(key, strconv.Itoa(count+delta)); err != nil {
			return err
		}
	}
	return nil
}

func (idb *IndexDB) GetSyncHeight() (uint64, error) {
	val, err := idb.Get(KeySyncHeight)
	if err != nil {
		return 0, err
	}
	if val == "" {
		return 0, nil
	}
	return strconv.ParseUint(val, 10, 64)
}

func (idb *IndexDB) SetSyncHeight(height uint64) error {
	return idb.Set(KeySyncHeight, strconv.FormatUint(height, 10))
}

func (idb *IndexDB) GetBlockHash(height uint64) (string, error) {
	return idb.Get(KeyBlockHash(height))
}

func (idb *IndexDB) SetSyncNode(node string) error {
	return idb.Set(KeySyncNode, node)
}

func (idb *IndexDB) GetSyncNode() (string, error) {
	return idb.Get(KeySyncNode)
}

func (idb *IndexDB) GetAddressTxCount(address string) (int, error) {
	val, err := idb.Get(KeyAddressCount(address))
	if err != nil || val == "" {
		return 0, err
	}
	return strconv.Atoi(val)
}

func CollectBlockAddresses(block *pb.Block) map[string]struct{} {
	addressSet := make(map[string]struct{})
	if block == nil {
		return addressSet
	}
	for _, tx := range block.Body {
		if tx == nil {
			continue
		}
		if base := tx.GetBase(); base != nil && base.FromAddress != "" {
			addressSet[base.FromAddress] = struct{}{}
		}
		if to, _ := extractToAndValue(tx); to != "" {
			addressSet[to] = struct{}{}
		}
	}
	return addressSet
}

func (idb *IndexDB) SnapshotBalancesForHeight(addressSet map[string]struct{}, height uint64) {
	idb.mu.RLock()
	nodeDB := idb.nodeDB
	idb.mu.RUnlock()
	if nodeDB == nil || len(addressSet) == 0 {
		return
	}

	batch := idb.NewBatch()
	defer batch.Close()
	wrote := false
	addresses := make([]string, 0, len(addressSet))
	for addr := range addressSet {
		addresses = append(addresses, addr)
	}
	sort.Strings(addresses)
	for _, addr := range addresses {
		balJSON := idb.queryFBBalanceJSON(nodeDB, addr)
		if balJSON == "" {
			continue
		}
		if err := batch.Set(KeyBalanceSnapshot(addr, height), balJSON); err != nil {
			log.Printf("[indexdb] failed to save balance snapshot for %s at height %d: %v", addr, height, err)
			continue
		}
		wrote = true
	}
	if wrote {
		if err := batch.Commit(); err != nil {
			log.Printf("[indexdb] failed to commit balance snapshots at height %d: %v", height, err)
		}
	}
}

type BalanceSnapshot struct {
	Balance       string `json:"balance"`
	MinerLocked   string `json:"miner_locked,omitempty"`
	WitnessLocked string `json:"witness_locked,omitempty"`
	OrderFrozen   string `json:"order_frozen,omitempty"`
	LiquidLocked  string `json:"liquid_locked,omitempty"`
}

func (idb *IndexDB) queryFBBalanceJSON(nodeDB *db.Manager, addr string) string {
	data, err := nodeDB.Get(keys.KeyBalance(addr, assetid.FB))
	if err != nil || data == nil || len(data) == 0 {
		return ""
	}
	var record pb.TokenBalanceRecord
	if err := proto.Unmarshal(data, &record); err != nil || record.Balance == nil {
		return ""
	}
	snap := BalanceSnapshot{
		Balance:       record.Balance.Balance,
		MinerLocked:   record.Balance.MinerLockedBalance,
		WitnessLocked: record.Balance.WitnessLockedBalance,
		OrderFrozen:   record.Balance.OrderFrozenBalance,
		LiquidLocked:  record.Balance.LiquidLockedBalance,
	}
	jsonData, err := json.Marshal(snap)
	if err != nil {
		return ""
	}
	return string(jsonData)
}
