package db

import (
	"bytes"
	"dex/config"
	"dex/keys"
	"dex/pb"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"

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

                                                    
  
                                                                     
                                                                         
                                                                     
  
                                                                
func (mgr *Manager) SaveBlock(block *pb.Block) error {
	mgr.Logger.Debug("Saving new block_%d with ID %s", block.Header.Height, block.BlockHash)

	                                                   
	blockKey := keys.KeyBlockData(block.BlockHash)
	data, err := ProtoMarshal(block)
	if err != nil {
		return err
	}
	mgr.EnqueueSet(blockKey, string(data))

	                                            
	heightKey := keys.KeyHeightBlocks(block.Header.Height)
	existingIDs, _ := mgr.Read(heightKey)

	var blockIDs []string
	if existingIDs != "" {
		                          
		json.Unmarshal([]byte(existingIDs), &blockIDs)
	}

	                                  
	found := false
	for _, id := range blockIDs {
		if id == block.BlockHash {
			found = true
			break
		}
	}
	if !found {
		blockIDs = append(blockIDs, block.BlockHash)
	}

	idsData, _ := json.Marshal(blockIDs)
	mgr.EnqueueSet(heightKey, string(idsData))

	                       
	idKey := keys.KeyBlockIDToHeight(block.BlockHash)
	mgr.EnqueueSet(idKey, strconv.FormatUint(block.Header.Height, 10))

	                              
	mgr.EnqueueSet(keys.KeyLatestHeight(), strconv.FormatUint(block.Header.Height, 10))

	                        
	                        
	mgr.cachedBlocksMu.Lock()
	cacheFound := false
	for i, v := range mgr.cachedBlocks {
		if v != nil && v.BlockHash == block.BlockHash {
			mgr.cachedBlocks[i] = block
			cacheFound = true
			break
		}
	}
	if !cacheFound {
		cfg := mgr.cfg
		if cfg == nil {
			cfg = config.DefaultConfig()
		}
		if len(mgr.cachedBlocks) >= cfg.Database.BlockCacheSize {
			mgr.cachedBlocks = mgr.cachedBlocks[1:]
		}
		mgr.cachedBlocks = append(mgr.cachedBlocks, block)
	}
	mgr.cachedBlocksMu.Unlock()

	return nil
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
	if err != nil {
		return 0, err
	}
	height, err := strconv.ParseUint(val, 10, 64)
	if err != nil {
		return 0, err
	}
	return height, nil
}

                                                                                        
func (mgr *Manager) GetCurrentHeight() uint64 {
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
