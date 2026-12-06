package db

import (
	"bytes"
	"dex/config"
	"dex/keys"
	"dex/pb"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

                                                                        
                                                                           
type BlockHeaderSummary struct {
	Height            uint64
	BlockHash         string
	TxsHash           string
	Miner             string
	TxCount           int32
	AccumulatedReward string
	Window            int32
	StateRoot         []byte
}

func blockHeaderSummaryFromBlock(b *pb.Block) (BlockHeaderSummary, bool) {
	if b == nil || b.Header == nil {
		return BlockHeaderSummary{}, false
	}
	return BlockHeaderSummary{
		Height:            b.Header.Height,
		BlockHash:         b.BlockHash,
		TxsHash:           b.Header.TxsHash,
		Miner:             b.Header.Miner,
		TxCount:           int32(len(b.Body)),
		AccumulatedReward: b.AccumulatedReward,
		Window:            b.Header.Window,
		StateRoot:         bytes.Clone(b.Header.StateRoot),
	}, true
}

                                                                            
                                                                                
func decodeBlockHeaderSummary(raw []byte) (BlockHeaderSummary, error) {
	var (
		summary   BlockHeaderSummary
		header    pb.BlockHeader
		hasHeader bool
		txCount   int32
		mergeOpts = proto.UnmarshalOptions{Merge: true}
	)
	for len(raw) > 0 {
		num, typ, n := protowire.ConsumeTag(raw)
		if n < 0 {
			return BlockHeaderSummary{}, protowire.ParseError(n)
		}
		raw = raw[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(raw)
			if m < 0 {
				return BlockHeaderSummary{}, protowire.ParseError(m)
			}
			summary.BlockHash = string(v)
			raw = raw[m:]
		case num == 2 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(raw)
			if m < 0 {
				return BlockHeaderSummary{}, protowire.ParseError(m)
			}
			if err := mergeOpts.Unmarshal(v, &header); err != nil {
				return BlockHeaderSummary{}, err
			}
			hasHeader = true
			raw = raw[m:]
		case num == 3 && typ == protowire.BytesType:
			_, m := protowire.ConsumeBytes(raw)
			if m < 0 {
				return BlockHeaderSummary{}, protowire.ParseError(m)
			}
			txCount++
			raw = raw[m:]
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(raw)
			if m < 0 {
				return BlockHeaderSummary{}, protowire.ParseError(m)
			}
			summary.AccumulatedReward = string(v)
			raw = raw[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, raw)
			if m < 0 {
				return BlockHeaderSummary{}, protowire.ParseError(m)
			}
			raw = raw[m:]
		}
	}
	if !hasHeader {
		return BlockHeaderSummary{}, fmt.Errorf("block missing header")
	}
	summary.Height = header.Height
	summary.TxsHash = header.TxsHash
	summary.Miner = header.Miner
	summary.TxCount = txCount
	summary.Window = header.Window
	summary.StateRoot = bytes.Clone(header.StateRoot)
	return summary, nil
}

                                                                                 
                                                                              
                                                                              
                                
func (mgr *Manager) ReadBlockSummariesByIDs(blockIDs []string) (map[string]BlockHeaderSummary, error) {
	out := make(map[string]BlockHeaderSummary, len(blockIDs))
	if mgr == nil || len(blockIDs) == 0 {
		return out, nil
	}
	uniq := make(map[string]struct{}, len(blockIDs))
	for _, id := range blockIDs {
		if id != "" {
			uniq[id] = struct{}{}
		}
	}
	if len(uniq) == 0 {
		return out, nil
	}

	mgr.cachedBlocksMu.RLock()
	for _, b := range mgr.cachedBlocks {
		if b == nil {
			continue
		}
		if _, want := uniq[b.BlockHash]; want {
			if summary, ok := blockHeaderSummaryFromBlock(b); ok {
				out[b.BlockHash] = summary
				delete(uniq, b.BlockHash)
			}
		}
	}
	mgr.cachedBlocksMu.RUnlock()
	if len(uniq) == 0 {
		return out, nil
	}

	type idKey struct {
		id, key string
	}
	missing := make([]idKey, 0, len(uniq))
	for id := range uniq {
		missing = append(missing, idKey{id: id, key: keys.KeyBlockData(id)})
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i].key < missing[j].key })

	archiveDB, err := mgr.dbForStorageClass(keys.StorageArchive)
	if err != nil {
		return nil, err
	}
	snap := archiveDB.NewSnapshot()
	defer snap.Close()
	iter, err := snap.NewIter(nil)
	if err != nil {
		return nil, err
	}
	defer iter.Close()

	for _, item := range missing {
		target := []byte(item.key)
		if !iter.SeekGE(target) {
			break
		}
		if !bytes.Equal(iter.Key(), target) {
			continue
		}
		summary, decErr := decodeBlockHeaderSummary(iter.Value())
		if decErr != nil || summary.BlockHash != item.id {
			continue
		}
		out[item.id] = summary
	}
	if err := iter.Error(); err != nil {
		return nil, err
	}
	return out, nil
}

func mergeHeightBlockIDs(existingRaw []byte, blockID string) ([]byte, error) {
	var blockIDs []string
	if len(existingRaw) > 0 {
		_ = json.Unmarshal(existingRaw, &blockIDs)
	}
	for _, id := range blockIDs {
		if id == blockID {
			return json.Marshal(blockIDs)
		}
	}
	return json.Marshal(append(blockIDs, blockID))
}

func (mgr *Manager) cacheFinalizedBlock(block *pb.Block) {
	if block == nil {
		return
	}
	mgr.cachedBlocksMu.Lock()
	defer mgr.cachedBlocksMu.Unlock()
	for i, v := range mgr.cachedBlocks {
		if v != nil && v.BlockHash == block.BlockHash {
			mgr.cachedBlocks[i] = block
			return
		}
	}
	cfg := mgr.cfg
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	if len(mgr.cachedBlocks) >= cfg.Database.BlockCacheSize {
		mgr.cachedBlocks = mgr.cachedBlocks[1:]
	}
	mgr.cachedBlocks = append(mgr.cachedBlocks, block)
}

                                                                       
                                                                              
                                           
func (mgr *Manager) PersistFinalizedBlockPayload(block *pb.Block) (int, error) {
	if mgr == nil || block == nil || block.Header == nil || block.BlockHash == "" {
		return 0, fmt.Errorf("invalid finalized block payload")
	}
	data, err := ProtoMarshal(block)
	if err != nil {
		return 0, err
	}
	archiveDB, err := mgr.dbForStorageClass(keys.StorageArchive)
	if err != nil {
		return 0, err
	}
	if err := archiveDB.Set([]byte(keys.KeyBlockData(block.BlockHash)), data, pebble.Sync); err != nil {
		return 0, err
	}
	return len(data), nil
}

                                                                              
                                                                  
func (mgr *Manager) DeleteUncommittedBlockPayload(blockID string) error {
	if mgr == nil || blockID == "" {
		return nil
	}
	archiveDB, err := mgr.dbForStorageClass(keys.StorageArchive)
	if err != nil {
		return err
	}
	return archiveDB.Delete([]byte(keys.KeyBlockData(blockID)), pebble.NoSync)
}

                                                                                
                                                                                     
func (mgr *Manager) SaveBlockIndexes(block *pb.Block) error {
	if mgr == nil || block == nil || block.Header == nil || block.BlockHash == "" {
		return fmt.Errorf("invalid block for index save")
	}
	heightKey := keys.KeyHeightBlocks(block.Header.Height)
	existingIDs, _ := mgr.Read(heightKey)
	idsData, err := mergeHeightBlockIDs([]byte(existingIDs), block.BlockHash)
	if err != nil {
		return err
	}
	mgr.EnqueueSet(heightKey, string(idsData))
	mgr.EnqueueSet(keys.KeyBlockIDToHeight(block.BlockHash), strconv.FormatUint(block.Header.Height, 10))
	mgr.EnqueueSet(keys.KeyLatestHeight(), strconv.FormatUint(block.Header.Height, 10))
	mgr.cacheFinalizedBlock(block)
	return nil
}

                                                                                
                                                     
func (mgr *Manager) PersistFinalizedBlockIndexesSync(blocks []*pb.Block, latestHeight uint64) error {
	if mgr == nil {
		return fmt.Errorf("db manager is nil")
	}
	archiveDB, err := mgr.dbForStorageClass(keys.StorageArchive)
	if err != nil {
		return err
	}
	batch := archiveDB.NewBatch()
	defer batch.Close()
	for _, block := range blocks {
		if block == nil || block.Header == nil || block.BlockHash == "" {
			return fmt.Errorf("invalid block for archive index persistence")
		}
		heightKey := []byte(keys.KeyHeightBlocks(block.Header.Height))
		var existing []byte
		if raw, closer, getErr := archiveDB.Get(heightKey); getErr == nil {
			existing = append(existing, raw...)
			_ = closer.Close()
		} else if !errors.Is(getErr, pebble.ErrNotFound) {
			return getErr
		}
		idsData, err := mergeHeightBlockIDs(existing, block.BlockHash)
		if err != nil {
			return err
		}
		if err := batch.Set(heightKey, idsData, nil); err != nil {
			return err
		}
		if err := batch.Set([]byte(keys.KeyBlockIDToHeight(block.BlockHash)), []byte(strconv.FormatUint(block.Header.Height, 10)), nil); err != nil {
			return err
		}
	}
	if err := batch.Set([]byte(keys.KeyLatestHeight()), []byte(strconv.FormatUint(latestHeight, 10)), nil); err != nil {
		return err
	}
	if err := batch.Commit(pebble.Sync); err != nil {
		return err
	}
	for _, block := range blocks {
		mgr.cacheFinalizedBlock(block)
	}
	return nil
}

                                                                                           
func (mgr *Manager) HasArchiveLatestBlockHeight() bool {
	if mgr == nil {
		return false
	}
	archiveDB, err := mgr.dbForStorageClass(keys.StorageArchive)
	if err != nil {
		return false
	}
	_, closer, err := archiveDB.Get([]byte(keys.KeyLatestHeight()))
	if err != nil {
		return false
	}
	_ = closer.Close()
	return true
}

                                                    
  
                                                                     
                                                                         
                                                                     
  
                                                                
func (mgr *Manager) SaveBlock(block *pb.Block) error {
	mgr.Logger.Debug("Saving new block_%d with ID %s", block.Header.Height, block.BlockHash)

	                                                   
	blockKey := keys.KeyBlockData(block.BlockHash)
	data, err := ProtoMarshal(block)
	if err != nil {
		return err
	}
	mgr.EnqueueSet(blockKey, string(data))

	                                   
	return mgr.SaveBlockIndexes(block)
}

                                                                           
func (mgr *Manager) GetBlock(height uint64) (*pb.Block, error) {
	                                                               
	blocks, err := mgr.GetBlocksByHeight(height)
	if err != nil || len(blocks) == 0 {
		return nil, fmt.Errorf("no blocks at height %d", height)
	}
	return blocks[0], nil
}

func (mgr *Manager) GetBlocksByHeight(height uint64) ([]*pb.Block, error) {
	                                         
	heightKey := keys.KeyHeightBlocks(height)
	idsStr, err := mgr.Read(heightKey)
	if err != nil {
		return nil, err
	}

	var blockIDs []string
	if err := json.Unmarshal([]byte(idsStr), &blockIDs); err != nil {
		return nil, err
	}

	                        
	var blocks []*pb.Block
	for _, id := range blockIDs {
		block, err := mgr.GetBlockByID(id)
		if err == nil && block != nil {
			blocks = append(blocks, block)
		}
	}

	return blocks, nil
}

                                                         
func (mgr *Manager) GetBlockByID(blockID string) (*pb.Block, error) {
	                     
	mgr.cachedBlocksMu.RLock()
	for _, b := range mgr.cachedBlocks {
		if b != nil && b.BlockHash == blockID {
			mgr.cachedBlocksMu.RUnlock()
			return b, nil
		}
	}
	mgr.cachedBlocksMu.RUnlock()

	                                          
	blockKey := keys.KeyBlockData(blockID)
	val, err := mgr.Read(blockKey)
	if err != nil {
		return nil, fmt.Errorf("block %s not found", blockID)
	}

	block := &pb.Block{}

	if err := ProtoUnmarshal([]byte(val), block); err != nil {
		return nil, err
	}

	return block, nil
}

                                                        
func (mgr *Manager) getBlockByIDFallback(blockID string) (*pb.Block, error) {
	                     
	latestHeight, err := mgr.GetLatestBlockHeight()
	if err != nil {
		return nil, fmt.Errorf("failed to get latest height: %v", err)
	}

	                                                                                       
	for h := latestHeight; h > 0; h-- {
		block, err := mgr.GetBlock(h)
		if err != nil {
			continue                            
		}
		if block.BlockHash == blockID {
			                                                            
			idKey := keys.KeyBlockIDToHeight(blockID)
			mgr.EnqueueSet(idKey, strconv.FormatUint(h, 10))
			return block, nil
		}
	}

	                     
	genesis, err := mgr.GetBlock(0)
	if err == nil && genesis.BlockHash == blockID {
		return genesis, nil
	}

	return nil, fmt.Errorf("block with ID %s not found", blockID)
}

                                                                           
                                                                               
func (mgr *Manager) GetLatestBlockHeight() (uint64, error) {
	latestKey := keys.KeyLatestHeight()
	val, err := mgr.Read(latestKey)
	if errors.Is(err, pebble.ErrNotFound) {
		if runtimeDB, dbErr := mgr.dbForStorageClass(keys.StorageRuntime); dbErr == nil {
			if raw, closer, getErr := runtimeDB.Get([]byte(latestKey)); getErr == nil {
				val = string(raw)
				_ = closer.Close()
				err = nil
			}
		}
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(val), 10, 64)
}

                                                                                                                                      
                                                       
func (mgr *Manager) GetCurrentHeight() uint64 {
	if h, ok, err := mgr.GetFinalizedStateHeight(); err == nil && ok {
		return h
	}
	height, err := mgr.GetLatestBlockHeight()
	if err != nil {
		return 0
	}
	return height
}

                                             
func (mgr *Manager) GetBlocksByRange(fromHeight, toHeight uint64) ([]*pb.Block, error) {
	if fromHeight > toHeight {
		return nil, fmt.Errorf("invalid range: from %d to %d", fromHeight, toHeight)
	}

	blocks := make([]*pb.Block, 0, toHeight-fromHeight+1)
	for h := fromHeight; h <= toHeight; h++ {
		block, err := mgr.GetBlock(h)
		if err != nil {
			                           
			mgr.Logger.Debug("[GetBlocksByRange] Skip height %d: %v", h, err)
			continue
		}
		blocks = append(blocks, block)
	}

	return blocks, nil
}

                                                  
func (mgr *Manager) BlockExists(blockID string) bool {
	                     
	mgr.cachedBlocksMu.RLock()
	for _, b := range mgr.cachedBlocks {
		if b != nil && b.BlockHash == blockID {
			mgr.cachedBlocksMu.RUnlock()
			return true
		}
	}
	mgr.cachedBlocksMu.RUnlock()

	                                   
	idKey := keys.KeyBlockIDToHeight(blockID)
	_, err := mgr.Read(idKey)
	return err == nil
}
