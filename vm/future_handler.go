package vm

import (
	"dex/db"
	"dex/future"
	"dex/keys"
	oracleconsensus "dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"
	"encoding/binary"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
)

                                                                                 

                                                             

                                                                                             
type svPositionStore struct {
	sv              StateView
	height          uint64
	positionCache   map[string]*future.Position
	ownerCache      map[string][]*future.Position
	ownerPairCache  map[string]*future.Position
	ownerPairMisses map[string]struct{}
	pairOpenCache   map[string][]*future.Position
	cacheSnap       int
	cacheRevision   uint64
}

func isMultiPositionV11(sv StateView, height uint64) bool {
	if sv == nil {
		return false
	}
	if height == 0 {
		height = executionHeightFromView(sv)
	}
	return protocol.V11Active(networkChainIDFromView(sv), height)
}

func (s *svPositionStore) multiPosActive() bool {
	return isMultiPositionV11(s.sv, s.height)
}

func loadFuturePosMeta(sv StateView, owner, pair string, side future.Side) (lastSeq, openCount uint64, exists bool, err error) {
	data, ok, err := sv.Get(keys.KeyFuturePosMeta(owner, pair, int32(side)))
	if err != nil || !ok || len(data) == 0 {
		return 0, 0, false, err
	}
	if len(data) != 16 {
		return 0, 0, true, fmt.Errorf("malformed future pos meta for %s/%s/%d: %d bytes", owner, pair, side, len(data))
	}
	return binary.BigEndian.Uint64(data[:8]), binary.BigEndian.Uint64(data[8:16]), true, nil
}

func saveFuturePosMeta(sv StateView, owner, pair string, side future.Side, lastSeq, openCount uint64) {
	buf := make([]byte, 16)
	binary.BigEndian.PutUint64(buf[:8], lastSeq)
	binary.BigEndian.PutUint64(buf[8:16], openCount)
	sv.Set(keys.KeyFuturePosMeta(owner, pair, int32(side)), buf)
}

func cloneFuturePosition(pos *future.Position) *future.Position {
	if pos == nil {
		return nil
	}
	out := *pos
	if pos.EntryPrice != nil {
		out.EntryPrice = new(big.Int).Set(pos.EntryPrice)
	}
	if pos.EntryNotionalNumerator != nil {
		out.EntryNotionalNumerator = new(big.Int).Set(pos.EntryNotionalNumerator)
	}
	if pos.Quantity != nil {
		out.Quantity = new(big.Int).Set(pos.Quantity)
	}
	if pos.Margin != nil {
		out.Margin = new(big.Int).Set(pos.Margin)
	}
	if pos.MarginBasisAmount != nil {
		out.MarginBasisAmount = new(big.Int).Set(pos.MarginBasisAmount)
	}
	if pos.MarginBasisClosed != nil {
		out.MarginBasisClosed = new(big.Int).Set(pos.MarginBasisClosed)
	}
	if pos.LastCumulativeFunding != nil {
		out.LastCumulativeFunding = new(big.Int).Set(pos.LastCumulativeFunding)
	}
	if pos.FirstCumulativeFunding != nil {
		out.FirstCumulativeFunding = new(big.Int).Set(pos.FirstCumulativeFunding)
	}
	if pos.InitialMargin != nil {
		out.InitialMargin = new(big.Int).Set(pos.InitialMargin)
	}
	if pos.RealizedPnL != nil {
		out.RealizedPnL = new(big.Int).Set(pos.RealizedPnL)
	}
	if pos.ADLWithheldPnL != nil {
		out.ADLWithheldPnL = new(big.Int).Set(pos.ADLWithheldPnL)
	}
	if pos.ClosedQty != nil {
		out.ClosedQty = new(big.Int).Set(pos.ClosedQty)
	}
	if pos.ExitNotional != nil {
		out.ExitNotional = new(big.Int).Set(pos.ExitNotional)
	}
	if pos.ClosePnLRemainder != nil {
		out.ClosePnLRemainder = new(big.Int).Set(pos.ClosePnLRemainder)
	}
	if pos.MaxQuantity != nil {
		out.MaxQuantity = new(big.Int).Set(pos.MaxQuantity)
	}
	if pos.SettledFunding != nil {
		out.SettledFunding = new(big.Int).Set(pos.SettledFunding)
	}
	if pos.LastSettledFunding != nil {
		out.LastSettledFunding = new(big.Int).Set(pos.LastSettledFunding)
	}
	return &out
}

func cloneFuturePositions(in []*future.Position) []*future.Position {
	out := make([]*future.Position, 0, len(in))
	for _, pos := range in {
		out = append(out, cloneFuturePosition(pos))
	}
	return out
}

func futureOwnerPairSideCacheKey(owner, pair string, side future.Side) string {
	return owner + "\x00" + pair + "\x00" + strconv.Itoa(int(side))
}

func (s *svPositionStore) resetCaches() {
	s.positionCache = nil
	s.ownerCache = nil
	s.ownerPairCache = nil
	s.ownerPairMisses = nil
	s.pairOpenCache = nil
	if s.sv != nil {
		s.cacheSnap = s.sv.Snapshot()
		s.cacheRevision = s.sv.Revision()
	}
}

func (s *svPositionStore) ensureCacheFresh() {
	if s.sv == nil {
		return
	}
	snap := s.sv.Snapshot()
	revision := s.sv.Revision()
	                                                                        
	                                                                          
	                                              
	if s.positionCache == nil && s.ownerCache == nil && s.ownerPairCache == nil &&
		s.ownerPairMisses == nil && s.pairOpenCache == nil {
		s.cacheSnap = snap
		s.cacheRevision = revision
		return
	}
	if snap < s.cacheSnap || revision < s.cacheRevision {
		s.resetCaches()
		return
	}
	                                                                       
	                                                                       
	                                                                            
	                                                                            
	                                  
	if revision-s.cacheRevision != uint64(snap-s.cacheSnap) {
		s.resetCaches()
		return
	}
	if s.cacheSnap != snap {
		changed := stateViewChangedKeysSince(s.sv, s.cacheSnap)
		if changed == nil {
			                                                                                   
			                                                                     
			s.resetCaches()
			return
		}
		for key := range changed {
			if futurePositionCacheKeyTouched(key) {
				s.resetCaches()
				return
			}
		}
		s.cacheSnap = snap
		s.cacheRevision = revision
	}
}

func futurePositionCacheKeyTouched(key string) bool {
	return strings.HasPrefix(key, keys.KeyFuturePositionPrefix()) ||
		strings.HasPrefix(key, "v1_future_owner_") ||
		strings.HasPrefix(key, "v1_future_pair_pos_") ||
		strings.HasPrefix(key, keys.KeyFuturePosFIFOGlobalPrefix()) ||
		strings.HasPrefix(key, keys.KeyFuturePosMetaPrefix())
}

func replacePositionInSlice(in []*future.Position, pos *future.Position, keep func(*future.Position) bool) []*future.Position {
	out := in[:0]
	replaced := false
	for _, existing := range in {
		if existing == nil || existing.ID == pos.ID {
			if !replaced && keep(pos) {
				out = append(out, cloneFuturePosition(pos))
				replaced = true
			}
			continue
		}
		out = append(out, existing)
	}
	if !replaced && keep(pos) {
		out = append(out, cloneFuturePosition(pos))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func removePositionFromSlice(in []*future.Position, positionID string) []*future.Position {
	out := in[:0]
	for _, pos := range in {
		if pos != nil && pos.ID != positionID {
			out = append(out, pos)
		}
	}
	return out
}

func futureBigIntIsZero(v *big.Int) bool {
	return v == nil || v.Sign() == 0
}

func futurePositionColdHistoryCandidate(pos *future.Position) bool {
	return pos != nil && pos.Status != future.StatusOpen && futureBigIntIsZero(pos.Quantity) && futureBigIntIsZero(pos.Margin)
}

func (s *svPositionStore) cacheSetPosition(pos *future.Position) {
	if pos == nil {
		return
	}
	if s.positionCache == nil {
		s.positionCache = make(map[string]*future.Position)
	}
	s.positionCache[pos.ID] = cloneFuturePosition(pos)

	if s.ownerCache != nil {
		if positions, ok := s.ownerCache[pos.Owner]; ok {
			s.ownerCache[pos.Owner] = replacePositionInSlice(positions, pos, func(*future.Position) bool { return true })
		}
	}

	ownerPairKey := futureOwnerPairSideCacheKey(pos.Owner, pos.Pair, pos.Side)
	if s.ownerPairMisses != nil {
		delete(s.ownerPairMisses, ownerPairKey)
	}
	if s.ownerPairCache != nil {
		if pos.Status == future.StatusOpen {
			s.ownerPairCache[ownerPairKey] = cloneFuturePosition(pos)
		} else {
			delete(s.ownerPairCache, ownerPairKey)
		}
	}

	if s.pairOpenCache != nil {
		if positions, ok := s.pairOpenCache[pos.Pair]; ok {
			s.pairOpenCache[pos.Pair] = replacePositionInSlice(positions, pos, func(p *future.Position) bool {
				return p.Status == future.StatusOpen
			})
		}
	}
	if s.sv != nil {
		s.cacheSnap = s.sv.Snapshot()
		s.cacheRevision = s.sv.Revision()
	}
}

func (s *svPositionStore) cacheDeletePosition(pos *future.Position) {
	if pos == nil {
		return
	}
	if s.positionCache != nil {
		delete(s.positionCache, pos.ID)
	}
	if s.ownerCache != nil {
		if positions, ok := s.ownerCache[pos.Owner]; ok {
			s.ownerCache[pos.Owner] = removePositionFromSlice(positions, pos.ID)
		}
	}
	ownerPairKey := futureOwnerPairSideCacheKey(pos.Owner, pos.Pair, pos.Side)
	if s.ownerPairCache != nil {
		delete(s.ownerPairCache, ownerPairKey)
	}
	if s.ownerPairMisses != nil {
		delete(s.ownerPairMisses, ownerPairKey)
	}
	if s.pairOpenCache != nil {
		if positions, ok := s.pairOpenCache[pos.Pair]; ok {
			s.pairOpenCache[pos.Pair] = removePositionFromSlice(positions, pos.ID)
		}
	}
	if s.sv != nil {
		s.cacheSnap = s.sv.Snapshot()
		s.cacheRevision = s.sv.Revision()
	}
}

func (s *svPositionStore) AllocatePositionID(owner, pair string, side future.Side, height uint64) (string, error) {
	key := keys.KeyFuturePositionIDSequence(owner, pair, int32(side))
	data, exists, err := s.sv.Get(key)
	if err != nil {
		return "", err
	}

	ordinal := uint64(1)
	if exists {
		if len(data) != 16 {
			return "", fmt.Errorf("malformed future position ID sequence for %s/%s/%d: %d bytes", owner, pair, side, len(data))
		}
		lastHeight := binary.BigEndian.Uint64(data[:8])
		lastOrdinal := binary.BigEndian.Uint64(data[8:])
		if lastOrdinal == 0 {
			return "", fmt.Errorf("malformed future position ID sequence for %s/%s/%d: zero ordinal", owner, pair, side)
		}
		if lastHeight > height {
			return "", fmt.Errorf("future position ID sequence height regression for %s/%s/%d: last=%d current=%d", owner, pair, side, lastHeight, height)
		}
		if lastHeight == height {
			if lastOrdinal == ^uint64(0) {
				return "", fmt.Errorf("future position ID sequence overflow for %s/%s/%d at height %d", owner, pair, side, height)
			}
			ordinal = lastOrdinal + 1
		}
	}

	base := fmt.Sprintf("%s_%s_%d_%d", owner, pair, side, height)
	positionID := base
	if ordinal > 1 {
		positionID = fmt.Sprintf("%s_%d", base, ordinal)
	}
	                                                                           
	                                                                      
	if _, occupied, err := s.sv.Get(keys.KeyFuturePosition(positionID)); err != nil {
		return "", fmt.Errorf("check future position ID collision %s: %w", positionID, err)
	} else if occupied {
		return "", fmt.Errorf("future position ID collision: %s", positionID)
	}

	encoded := make([]byte, 16)
	binary.BigEndian.PutUint64(encoded[:8], height)
	binary.BigEndian.PutUint64(encoded[8:], ordinal)
	s.sv.Set(key, encoded)
	return positionID, nil
}

func (s *svPositionStore) AllocateMultiPositionID(owner, pair string, side future.Side, height uint64) (string, uint64, error) {
	lastSeq, openCount, _, err := loadFuturePosMeta(s.sv, owner, pair, side)
	if err != nil {
		return "", 0, err
	}
	if lastSeq == ^uint64(0) {
		return "", 0, fmt.Errorf("future position fifo_seq overflow for %s/%s/%d", owner, pair, side)
	}
	nextSeq := lastSeq + 1
	positionID := fmt.Sprintf("%s_%s_%d_%d_s%d", owner, pair, side, height, nextSeq)
	if _, occupied, err := s.sv.Get(keys.KeyFuturePosition(positionID)); err != nil {
		return "", 0, fmt.Errorf("check future multi position ID collision %s: %w", positionID, err)
	} else if occupied {
		return "", 0, fmt.Errorf("future multi position ID collision: %s", positionID)
	}
	saveFuturePosMeta(s.sv, owner, pair, side, nextSeq, openCount)
	return positionID, nextSeq, nil
}

func (s *svPositionStore) GetOpenPositionCount(owner, pair string, side future.Side) (uint64, error) {
	_, openCount, exists, err := loadFuturePosMeta(s.sv, owner, pair, side)
	if err != nil {
		return 0, err
	}
	if exists {
		return openCount, nil
	}
	return 0, nil
}

func (s *svPositionStore) GetOpenPositionsFIFO(owner, pair string, side future.Side, targetQty *big.Int) ([]*future.Position, error) {
	s.ensureCacheFresh()
	_, openCount, exists, err := loadFuturePosMeta(s.sv, owner, pair, side)
	if err != nil {
		return nil, err
	}
	if !exists || openCount == 0 {
		return nil, nil
	}
	prefix := keys.KeyFuturePosFIFOPrefix(owner, pair, int32(side))
	pageSize := 128
	if targetQty != nil && targetQty.Sign() > 0 {
		pageSize = 32
	}
	cursor := ""
	accumQty := new(big.Int)
	var result []*future.Position
	for {
		entries, err := scanStateViewOrderedAfter(s.sv, prefix, cursor, pageSize, false)
		if err != nil {
			return nil, err
		}
		if len(entries) == 0 {
			break
		}
		missingKeys := make([]string, 0, len(entries))
		posIDs := make([]string, 0, len(entries))
		for _, kv := range entries {
			pid := string(kv.Value)
			if pid == "" {
				continue
			}
			posIDs = append(posIDs, pid)
			if s.positionCache == nil || s.positionCache[pid] == nil {
				missingKeys = append(missingKeys, keys.KeyFuturePosition(pid))
			}
		}
		var fetched map[string][]byte
		if len(missingKeys) > 0 {
			fetched, err = getStateMany(s.sv, missingKeys)
			if err != nil {
				return nil, err
			}
		}
		for _, pid := range posIDs {
			var pos *future.Position
			if s.positionCache != nil && s.positionCache[pid] != nil {
				pos = cloneFuturePosition(s.positionCache[pid])
			} else if raw := fetched[keys.KeyFuturePosition(pid)]; len(raw) > 0 {
				var ps pb.FuturePositionState
				if uerr := proto.Unmarshal(raw, &ps); uerr != nil {
					return nil, fmt.Errorf("decode fifo future position %s: %w", pid, uerr)
				}
				pos = protoToPosition(&ps)
				if s.positionCache == nil {
					s.positionCache = make(map[string]*future.Position)
				}
				s.positionCache[pid] = cloneFuturePosition(pos)
			}
			if pos == nil || pos.Status != future.StatusOpen || pos.Pair != pair || pos.Side != side {
				continue
			}
			result = append(result, pos)
			if pos.Quantity != nil {
				accumQty.Add(accumQty, pos.Quantity)
			}
			if targetQty != nil && targetQty.Sign() > 0 && accumQty.Cmp(targetQty) >= 0 {
				return result, nil
			}
		}
		if len(entries) < pageSize {
			break
		}
		lastKey := entries[len(entries)-1].Key
		if lastKey == "" || lastKey == cursor {
			break
		}
		cursor = lastKey
	}
	return result, nil
}

func (s *svPositionStore) GetPosition(positionID string) (*future.Position, error) {
	s.ensureCacheFresh()
	if s.positionCache != nil {
		if pos, ok := s.positionCache[positionID]; ok {
			return cloneFuturePosition(pos), nil
		}
	}
	key := keys.KeyFuturePosition(positionID)
	data, exists, err := s.sv.Get(key)
	if err != nil {
		return nil, fmt.Errorf("read future position %s: %w", positionID, err)
	}
	if !exists || len(data) == 0 {
		return nil, nil
	}
	var ps pb.FuturePositionState
	if err := proto.Unmarshal(data, &ps); err != nil {
		return nil, err
	}
	pos := protoToPosition(&ps)
	if s.positionCache == nil {
		s.positionCache = make(map[string]*future.Position)
	}
	s.positionCache[positionID] = cloneFuturePosition(pos)
	return pos, nil
}

func loadFutureMarketOI(sv StateView, pair string) (*big.Int, *big.Int, bool, error) {
	raw, exists, err := sv.Get(keys.KeyFutureMarketOI(pair))
	if err != nil || !exists || len(raw) == 0 {
		return new(big.Int), new(big.Int), false, err
	}
	var oi pb.FutureMarketOI
	if err := proto.Unmarshal(raw, &oi); err != nil {
		return nil, nil, true, fmt.Errorf("decode future market OI %s: %w", pair, err)
	}
	longQ, _ := parseBigIntOrZero(oi.LongQty)
	shortQ, _ := parseBigIntOrZero(oi.ShortQty)
	return longQ, shortQ, true, nil
}

func saveFutureMarketOI(sv StateView, pair string, longQ, shortQ *big.Int) error {
	if longQ == nil || longQ.Sign() < 0 {
		longQ = new(big.Int)
	}
	if shortQ == nil || shortQ.Sign() < 0 {
		shortQ = new(big.Int)
	}
	raw, err := proto.Marshal(&pb.FutureMarketOI{LongQty: longQ.String(), ShortQty: shortQ.String()})
	if err != nil {
		return err
	}
	sv.Set(keys.KeyFutureMarketOI(pair), raw)
	return nil
}

                                                                                                     
                                                                          
func adjustFutureMarketOI(sv StateView, pair string, side future.Side, delta *big.Int) error {
	if sv == nil || pair == "" || delta == nil || delta.Sign() == 0 {
		return nil
	}
	longQ, shortQ, exists, err := loadFutureMarketOI(sv, pair)
	if err != nil || !exists {
		return err
	}
	if side == future.Long {
		longQ.Add(longQ, delta)
		if longQ.Sign() < 0 {
			longQ.SetInt64(0)
		}
	} else {
		shortQ.Add(shortQ, delta)
		if shortQ.Sign() < 0 {
			shortQ.SetInt64(0)
		}
	}
	return saveFutureMarketOI(sv, pair, longQ, shortQ)
}

func (s *svPositionStore) SetPosition(pos *future.Position) error {
	                                                                            
	                                                                             
	                                                      
	s.ensureCacheFresh()
	oldPos, err := s.GetPosition(pos.ID)
	if err != nil {
		return fmt.Errorf("read previous future position %s: %w", pos.ID, err)
	}
	oldOpenQty := new(big.Int)
	if oldPos != nil && oldPos.Status == future.StatusOpen && oldPos.Quantity != nil {
		oldOpenQty.Set(oldPos.Quantity)
	}
	newOpenQty := new(big.Int)
	if pos.Status == future.StatusOpen && pos.Quantity != nil {
		newOpenQty.Set(pos.Quantity)
	}
	oiDelta := new(big.Int).Sub(newOpenQty, oldOpenQty) // safe-math-ok: 有符号持仓量增量，由 updateFutureMarketOI 钳位非负

	wasOpen := oldPos != nil && oldPos.Status == future.StatusOpen
	nowOpen := pos.Status == future.StatusOpen && !futurePositionColdHistoryCandidate(pos)
	trackMulti := s.multiPosActive() || pos.FifoSeq > 0 || (oldPos != nil && oldPos.FifoSeq > 0)
	if !trackMulti && wasOpen != nowOpen {
		if _, _, metaExists, _ := loadFuturePosMeta(s.sv, pos.Owner, pos.Pair, pos.Side); metaExists {
			trackMulti = true
		}
	}
	updateMultiIndex := func() error {
		if !trackMulti || wasOpen == nowOpen {
			                                                                                         
			return nil
		}
		lastSeq, openCount, _, metaErr := loadFuturePosMeta(s.sv, pos.Owner, pos.Pair, pos.Side)
		if metaErr != nil {
			return metaErr
		}
		if !wasOpen && nowOpen {
			if pos.FifoSeq > lastSeq {
				lastSeq = pos.FifoSeq
			}
			s.sv.Set(keys.KeyFuturePosFIFO(pos.Owner, pos.Pair, int32(pos.Side), pos.FifoSeq), []byte(pos.ID))
			saveFuturePosMeta(s.sv, pos.Owner, pos.Pair, pos.Side, lastSeq, openCount+1)
		} else if wasOpen && !nowOpen {
			s.sv.Del(keys.KeyFuturePosFIFO(oldPos.Owner, oldPos.Pair, int32(oldPos.Side), oldPos.FifoSeq))
			if openCount > 0 {
				openCount--
			}
			saveFuturePosMeta(s.sv, oldPos.Owner, oldPos.Pair, oldPos.Side, lastSeq, openCount)
		}
		return nil
	}

	ps := positionToProto(pos)
	data, err := proto.Marshal(ps)
	if err != nil {
		return err
	}
	if futurePositionColdHistoryCandidate(pos) {
		s.sv.Set(keys.KeyFuturePositionHistory(pos.ID), data)
		s.sv.Del(keys.KeyFuturePosition(pos.ID))
		s.sv.Del(keys.KeyFutureOwnerPosition(pos.Owner, pos.ID))
		s.sv.Del(keys.KeyFuturePairPosition(pos.Pair, pos.ID))
		ownerPairSideKey := keys.KeyFutureOwnerPairSidePosition(pos.Owner, pos.Pair, int32(pos.Side))
		if !trackMulti {
			s.sv.Del(ownerPairSideKey)
		} else if curID, ok, _ := s.sv.Get(ownerPairSideKey); ok && string(curID) == pos.ID {
			s.sv.Del(ownerPairSideKey)
		}
		if err := updateMultiIndex(); err != nil {
			return err
		}
		if err := clearFuturePositionRentClaim(s.sv, pos); err != nil {
			return err
		}
		if err := adjustFutureMarketOI(s.sv, pos.Pair, pos.Side, oiDelta); err != nil {
			return err
		}
		s.cacheDeletePosition(pos)
		return nil
	}
	                                                                             
	                                                                          
	                                                                        
	                                                                             
	                            
	s.sv.Set(keys.KeyFuturePosition(pos.ID), data)
	s.sv.Set(keys.KeyFutureOwnerPosition(pos.Owner, pos.ID), data)
	ownerPairSideKey := keys.KeyFutureOwnerPairSidePosition(pos.Owner, pos.Pair, int32(pos.Side))
	if pos.Status == future.StatusOpen {
		s.sv.Set(keys.KeyFuturePairPosition(pos.Pair, pos.ID), data)
		if !trackMulti {
			s.sv.Set(ownerPairSideKey, []byte(pos.ID))
		}
	} else {
		s.sv.Del(keys.KeyFuturePairPosition(pos.Pair, pos.ID))
		if !trackMulti {
			s.sv.Del(ownerPairSideKey)
		} else if curID, ok, _ := s.sv.Get(ownerPairSideKey); ok && string(curID) == pos.ID {
			s.sv.Del(ownerPairSideKey)
		}
	}
	if err := updateMultiIndex(); err != nil {
		return err
	}
	if err := syncFuturePositionRentClaim(s.sv, pos); err != nil {
		return err
	}
	if err := adjustFutureMarketOI(s.sv, pos.Pair, pos.Side, oiDelta); err != nil {
		return err
	}
	s.cacheSetPosition(pos)
	return nil
}

func (s *svPositionStore) DeletePosition(positionID string) error {
	pos, err := s.GetPosition(positionID)
	if err != nil || pos == nil {
		return err
	}
	if err := clearFuturePositionRentClaim(s.sv, pos); err != nil {
		return err
	}
	if pos.Status == future.StatusOpen && pos.Quantity != nil && pos.Quantity.Sign() > 0 {
		if err := adjustFutureMarketOI(s.sv, pos.Pair, pos.Side, new(big.Int).Neg(pos.Quantity)); err != nil {
			return err
		}
	}
	if pos.Status == future.StatusOpen {
		lastSeq, openCount, metaExists, metaErr := loadFuturePosMeta(s.sv, pos.Owner, pos.Pair, pos.Side)
		if metaErr != nil {
			return metaErr
		}
		if s.multiPosActive() || metaExists || pos.FifoSeq > 0 {
			s.sv.Del(keys.KeyFuturePosFIFO(pos.Owner, pos.Pair, int32(pos.Side), pos.FifoSeq))
			if openCount > 0 {
				openCount--
			}
			saveFuturePosMeta(s.sv, pos.Owner, pos.Pair, pos.Side, lastSeq, openCount)
		}
	}
	s.sv.Del(keys.KeyFuturePosition(positionID))
	s.sv.Del(keys.KeyFutureOwnerPosition(pos.Owner, positionID))
	s.sv.Del(keys.KeyFuturePairPosition(pos.Pair, positionID))
	ownerPairSideKey := keys.KeyFutureOwnerPairSidePosition(pos.Owner, pos.Pair, int32(pos.Side))
	if !s.multiPosActive() {
		s.sv.Del(ownerPairSideKey)
	} else if curID, ok, _ := s.sv.Get(ownerPairSideKey); ok && string(curID) == positionID {
		s.sv.Del(ownerPairSideKey)
	}
	s.cacheDeletePosition(pos)
	return nil
}

func (s *svPositionStore) GetPositionsByOwner(owner string) ([]*future.Position, error) {
	s.ensureCacheFresh()
	if s.ownerCache != nil {
		if positions, ok := s.ownerCache[owner]; ok {
			return cloneFuturePositions(positions), nil
		}
	}
	prefix := keys.KeyFutureOwnerPositionPrefix(owner)
	kvs, err := s.sv.Scan(prefix)
	if err != nil {
		return nil, err
	}
	sortedKeys := make([]string, 0, len(kvs))
	for k := range kvs {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)

	var result []*future.Position
	for _, k := range sortedKeys {
		if len(kvs[k]) == 0 {
			return nil, fmt.Errorf("decode future owner position index %s: empty value", k)
		}
		var ps pb.FuturePositionState
		if err := proto.Unmarshal(kvs[k], &ps); err != nil {
			return nil, fmt.Errorf("decode future owner position index %s: %w", k, err)
		}
		result = append(result, protoToPosition(&ps))
	}
	if s.ownerCache == nil {
		s.ownerCache = make(map[string][]*future.Position)
	}
	s.ownerCache[owner] = cloneFuturePositions(result)
	return result, nil
}

func (s *svPositionStore) GetPositionByOwnerAndPairSide(owner, pair string, side future.Side) (*future.Position, error) {
	s.ensureCacheFresh()
	if s.multiPosActive() {
		                                                                                                     
		list, err := s.GetOpenPositionsFIFO(owner, pair, side, big.NewInt(1))
		if err != nil || len(list) == 0 {
			return nil, err
		}
		return list[0], nil
	}
	cacheKey := futureOwnerPairSideCacheKey(owner, pair, side)
	if s.ownerPairCache != nil {
		if pos, ok := s.ownerPairCache[cacheKey]; ok {
			return cloneFuturePosition(pos), nil
		}
	}
	if s.ownerPairMisses != nil {
		if _, ok := s.ownerPairMisses[cacheKey]; ok {
			return nil, nil
		}
	}
	data, exists, err := s.sv.Get(keys.KeyFutureOwnerPairSidePosition(owner, pair, int32(side)))
	if err != nil {
		return nil, err
	}
	if exists && len(data) > 0 {
		pos, err := s.GetPosition(string(data))
		if err != nil {
			return nil, err
		}
		if pos != nil && pos.Pair == pair && pos.Side == side && pos.Status == future.StatusOpen {
			if s.ownerPairCache == nil {
				s.ownerPairCache = make(map[string]*future.Position)
			}
			s.ownerPairCache[cacheKey] = cloneFuturePosition(pos)
			return pos, nil
		}
	}
	if s.ownerPairMisses == nil {
		s.ownerPairMisses = make(map[string]struct{})
	}
	s.ownerPairMisses[cacheKey] = struct{}{}
	return nil, nil
}

func (s *svPositionStore) GetAllOpenPositions(pair string) ([]*future.Position, error) {
	s.ensureCacheFresh()
	if s.pairOpenCache != nil {
		if positions, ok := s.pairOpenCache[pair]; ok {
			return cloneFuturePositions(positions), nil
		}
	}
	prefix := keys.KeyFuturePairPositionPrefix(pair)
	kvs, err := s.sv.Scan(prefix)
	if err != nil {
		return nil, err
	}
	sortedKeys := make([]string, 0, len(kvs))
	for k := range kvs {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)

	var result []*future.Position
	for _, k := range sortedKeys {
		if len(kvs[k]) == 0 {
			return nil, fmt.Errorf("decode future pair position index %s: empty value", k)
		}
		var ps pb.FuturePositionState
		if err := proto.Unmarshal(kvs[k], &ps); err != nil {
			return nil, fmt.Errorf("decode future pair position index %s: %w", k, err)
		}
		                                                                         
		                                                                       
		                                                                         
		                                                          
		if ps.Pair != pair || future.PositionStatus(ps.Status) != future.StatusOpen {
			continue
		}
		pos := protoToPosition(&ps)
		if s.positionCache == nil {
			s.positionCache = make(map[string]*future.Position)
		}
		s.positionCache[pos.ID] = cloneFuturePosition(pos)
		result = append(result, pos)
	}
	if s.pairOpenCache == nil {
		s.pairOpenCache = make(map[string][]*future.Position)
	}
	s.pairOpenCache[pair] = cloneFuturePositions(result)
	return result, nil
}

                                                                    
type svInsuranceFund struct{ sv StateView }

func (s *svInsuranceFund) GetBalance(pair string) (*big.Int, error) {
	key := keys.KeyFutureInsuranceFund(pair)
	data, exists, err := s.sv.Get(key)
	if err != nil {
		return nil, fmt.Errorf("read future insurance balance for %s: %w", pair, err)
	}
	if !exists || len(data) == 0 {
		return new(big.Int), nil
	}
	return new(big.Int).SetBytes(data), nil
}

func (s *svInsuranceFund) SetBalance(pair string, amount *big.Int) error {
	s.sv.Set(keys.KeyFutureInsuranceFund(pair), amount.Bytes())
	return nil
}

func (s *svInsuranceFund) GetShortfall(pair string) (*big.Int, error) {
	data, exists, err := s.sv.Get(keys.KeyFutureInsuranceShortfall(pair))
	if err != nil {
		return nil, fmt.Errorf("read future insurance shortfall for %s: %w", pair, err)
	}
	if !exists || len(data) == 0 {
		return new(big.Int), nil
	}
	return new(big.Int).SetBytes(data), nil
}

func (s *svInsuranceFund) AddShortfall(pair string, amount *big.Int) error {
	if amount == nil || amount.Sign() <= 0 {
		return nil
	}
	cur, err := s.GetShortfall(pair)
	if err != nil {
		return err
	}
	s.sv.Set(keys.KeyFutureInsuranceShortfall(pair), new(big.Int).Add(cur, amount).Bytes()) // safe-math-ok: 累计未偿风险缺口是非负统计量，不计入资产余额或铸币
	return nil
}

                                                                      
  
                                                     
                                                                                               
                                                          
                                                                                            
                                                                                          
  
                                                                                                 
                                                                                                
                                                       
type svBalanceAccessor struct {
	sv     StateView
	height uint64
}

func (s *svBalanceAccessor) GetAvailableBalance(owner, token string) (*big.Int, error) {
	tb, err := getBalanceStrict(s.sv, owner, token)
	if err != nil {
		return nil, err
	}
	bal, err := parseBucketField(tb, BucketAvailable)
	if err != nil {
		return nil, fmt.Errorf("parse available balance for %s/%s: %w", owner, token, err)
	}
	return bal, nil
}

func (s *svBalanceAccessor) DeductBalance(owner, token string, amount *big.Int) error {
	return NewLedger(s.sv).Move(MoveRequest{
		Account: owner, Token: token, Amount: amount,
		From: BucketAvailable, To: BucketMargin,
		Reason: "future_margin_deposit",
		Height: s.height,
	})
}

func (s *svBalanceAccessor) AddBalance(owner, token string, amount *big.Int) error {
	return NewLedger(s.sv).Move(MoveRequest{
		Account: owner, Token: token, Amount: amount,
		From: BucketMargin, To: BucketAvailable,
		Reason: "future_margin_withdraw",
		Height: s.height,
	})
}

                                                                       
type svMarkPriceProvider struct{ sv StateView }

func (s *svMarkPriceProvider) GetMarkPrice(pair string) (*big.Int, error) {
	key := keys.KeyFutureMarkPrice(pair)
	data, exists, err := s.sv.Get(key)
	if err != nil || !exists || len(data) == 0 {
		return nil, fmt.Errorf("no mark price for pair: %s", pair)
	}
	return new(big.Int).SetBytes(data), nil
}

                                                                                     
                                                                
func (s *svMarkPriceProvider) GetSettleMarkPrice(pair string) (*big.Int, error) {
	data, exists, err := s.sv.Get(keys.KeyFutureSettleMarkPrice(pair))
	if err != nil {
		return nil, fmt.Errorf("read settle mark price for %s: %w", pair, err)
	}
	if exists && len(data) > 0 {
		return new(big.Int).SetBytes(data), nil
	}
	return s.GetMarkPrice(pair)
}

                                                                                 
type svCumulativeFundingStore struct{ sv StateView }

                                                                         
                                                                               
                                                                              
                     
                                                                                                                 
func (s *svCumulativeFundingStore) loadFutureCumFunding(pair string) (*pb.FutureCumulativeFunding, error) {
	data, exists, err := s.sv.Get(keys.KeyFutureCumulativeFunding(pair))
	if err != nil {
		return nil, fmt.Errorf("read cumulative funding for %s: %w", pair, err)
	}
	if !exists || len(data) == 0 {
		return nil, nil
	}
	var cf pb.FutureCumulativeFunding
	if err := proto.Unmarshal(data, &cf); err != nil {
		return nil, fmt.Errorf("decode cumulative funding for %s: %w", pair, err)
	}
	return &cf, nil
}

func parseBigOrEmpty(s string) *big.Int {
	if s == "" {
		return new(big.Int)
	}
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return new(big.Int)
	}
	return v
}

func (s *svCumulativeFundingStore) GetCumulativeFunding(pair string) (*big.Int, *big.Int, error) {
	                                                                              
	                                                                            
	                                               
	cf, err := s.loadFutureCumFunding(pair)
	if err != nil {
		return nil, nil, err
	}
	if cf == nil {
		return new(big.Int), new(big.Int), nil
	}
	return parseBigOrEmpty(cf.CumulativeLong), parseBigOrEmpty(cf.CumulativeShort), nil
}

func (s *svCumulativeFundingStore) SetCumulativeFunding(pair string, cumLong, cumShort *big.Int) error {
	                                                                                           
	                                                      
	cf, err := s.loadFutureCumFunding(pair)
	if err != nil {
		return err
	}
	if cf == nil {
		cf = &pb.FutureCumulativeFunding{Pair: pair}
	}
	cf.CumulativeLong = cumLong.String()
	cf.CumulativeShort = cumShort.String()
	data, err := proto.Marshal(cf)
	if err != nil {
		return err
	}
	s.sv.Set(keys.KeyFutureCumulativeFunding(pair), data)
	return nil
}

func (s *svCumulativeFundingStore) GetPrevCumulativeFunding(pair string) (*big.Int, *big.Int, error) {
	cf, err := s.loadFutureCumFunding(pair)
	if err != nil {
		return nil, nil, err
	}
	if cf == nil {
		return new(big.Int), new(big.Int), nil
	}
	return parseBigOrEmpty(cf.PrevCumulativeLong), parseBigOrEmpty(cf.PrevCumulativeShort), nil
}

func (s *svCumulativeFundingStore) SetPrevCumulativeFunding(pair string, prevLong, prevShort *big.Int) error {
	cf, err := s.loadFutureCumFunding(pair)
	if err != nil {
		return err
	}
	if cf == nil {
		cf = &pb.FutureCumulativeFunding{Pair: pair}
	}
	cf.PrevCumulativeLong = prevLong.String()
	cf.PrevCumulativeShort = prevShort.String()
	data, err := proto.Marshal(cf)
	if err != nil {
		return err
	}
	s.sv.Set(keys.KeyFutureCumulativeFunding(pair), data)
	return nil
}

                                                  

func bigToString(v *big.Int) string {
	if v == nil {
		return "0"
	}
	return v.String()
}

func nonZeroBigToString(v *big.Int) string {
	if v == nil || v.Sign() == 0 {
		return ""
	}
	return v.String()
}

func protoToPosition(ps *pb.FuturePositionState) *future.Position {
	return &future.Position{
		ID: ps.PositionId, Owner: ps.Owner, Pair: ps.Pair,
		Side:                   future.Side(ps.Side),
		EntryPrice:             parseBigOrZero(ps.EntryPrice),
		EntryNotionalNumerator: parseBigOrZero(ps.EntryNotionalNumerator),
		Quantity:               parseBigOrZero(ps.Quantity),
		Margin:                 parseBigOrZero(ps.Margin),
		MarginBasisAmount:      parseBigOrZero(ps.MarginBasisAmount),
		MarginBasisClosed:      parseBigOrZero(ps.MarginBasisClosed),
		Status:                 future.PositionStatus(ps.Status),
		OpenHeight:             ps.OpenHeight,
		LastCumulativeFunding:  parseBigOrZero(ps.LastCumulativeFunding),
		FirstCumulativeFunding: parseBigOrZero(ps.FirstCumulativeFunding),
		SettledFunding:         parseBigOrZero(ps.SettledFunding),
		LastSettledFunding:     parseBigOrZero(ps.LastSettledFunding),
		RealizedPnL:            parseBigOrZero(ps.RealizedPnl),
		ADLWithheldPnL:         parseBigOrZero(ps.AdlWithheldPnl),
		ClosedQty:              parseBigOrZero(ps.ClosedQty),
		ExitNotional:           parseBigOrZero(ps.ExitNotional),
		ClosePnLRemainder:      parseBigOrZero(ps.ClosePnlRemainder),
		MaxQuantity:            parseBigOrZero(ps.MaxQuantity),
		InitialMargin:          parseBigOrZero(ps.InitialMargin),
		CloseHeight:            ps.CloseHeight,
		FifoSeq:                ps.FifoSeq,
	}
}

func positionToProto(pos *future.Position) *pb.FuturePositionState {
	return &pb.FuturePositionState{
		PositionId: pos.ID, Owner: pos.Owner, Pair: pos.Pair,
		Side:                   int32(pos.Side),
		EntryPrice:             bigToString(pos.EntryPrice),
		EntryNotionalNumerator: nonZeroBigToString(pos.EntryNotionalNumerator),
		Quantity:               bigToString(pos.Quantity),
		Margin:                 bigToString(pos.Margin),
		MarginBasisAmount:      nonZeroBigToString(pos.MarginBasisAmount),
		MarginBasisClosed:      nonZeroBigToString(pos.MarginBasisClosed),
		Status:                 int32(pos.Status),
		OpenHeight:             pos.OpenHeight,
		LastCumulativeFunding:  bigToString(pos.LastCumulativeFunding),
		FirstCumulativeFunding: bigToString(pos.FirstCumulativeFunding),
		SettledFunding:         bigToString(pos.SettledFunding),
		LastSettledFunding:     bigToString(pos.LastSettledFunding),
		RealizedPnl:            bigToString(pos.RealizedPnL),
		AdlWithheldPnl:         bigToString(pos.ADLWithheldPnL),
		ClosedQty:              bigToString(pos.ClosedQty),
		ExitNotional:           bigToString(pos.ExitNotional),
		ClosePnlRemainder:      nonZeroBigToString(pos.ClosePnLRemainder),
		MaxQuantity:            bigToString(pos.MaxQuantity),
		InitialMargin:          bigToString(pos.InitialMargin),
		CloseHeight:            pos.CloseHeight,
		FifoSeq:                pos.FifoSeq,
	}
}

                                                                        
  
                                                                                                            
                                                                                                               
                                                                                              
                                                                                        
                                                                                                               
  
            
                                                                                           
                                                                                                             
                                                                           
const (
	                                                                                             
	FutureLiqScanLimit = 10000
	                                                                           
	                                                                          
	FutureLiqScanBuffer = 1000
)

                                                                     
type svLiquidationIndex struct{ sv StateView }

func sideTag(s future.Side) string {
	if s == future.Long {
		return "long"
	}
	return "short"
}

func (s *svLiquidationIndex) Upsert(positionID, pair string, side future.Side, liqPrice *big.Int) error {
	tag := sideTag(side)
	priceKey, err := db.PriceToKey128(liqPrice.String())
	if err != nil {
		return err
	}

	                                                       
	refKey := keys.KeyFutureLiqPosRef(positionID)
	if oldKey, exists, _ := s.sv.Get(refKey); exists && len(oldKey) > 0 {
		s.sv.Del(string(oldKey))
	}

	                  
	newKey := keys.KeyFutureLiqIndex(tag, pair, priceKey, positionID)
	s.sv.Set(newKey, []byte(positionID))

	                     
	s.sv.Set(refKey, []byte(newKey))
	return nil
}

func (s *svLiquidationIndex) Remove(positionID, pair string, side future.Side, _ *big.Int) error {
	refKey := keys.KeyFutureLiqPosRef(positionID)
	if oldKey, exists, _ := s.sv.Get(refKey); exists && len(oldKey) > 0 {
		s.sv.Del(string(oldKey))
	}
	s.sv.Del(refKey)
	return nil
}

                                                                                     
                           
                                                                            
                                                                                            
                                                                                          
                                                       
  
                                                                                                 
                                                                                              
                                                                                         
func (s *svLiquidationIndex) FindLongsAtRisk(pair string, markPrice *big.Int) ([]string, error) {
	ids, _, err := s.findLongsAtRiskWithLimit(pair, markPrice, FutureLiqScanLimit, FutureLiqScanBuffer)
	return ids, err
}

func (s *svLiquidationIndex) findLongsAtRiskWithLimit(pair string, markPrice *big.Int, limit, bufferLimit int) ([]string, bool, error) {
	return s.findSideAtRiskWithLimit("long", pair, markPrice, limit, bufferLimit, true)
}

                                                                        
func (s *svLiquidationIndex) FindShortsAtRisk(pair string, markPrice *big.Int) ([]string, error) {
	ids, _, err := s.findShortsAtRiskWithLimit(pair, markPrice, FutureLiqScanLimit, FutureLiqScanBuffer)
	return ids, err
}

func (s *svLiquidationIndex) findShortsAtRiskWithLimit(pair string, markPrice *big.Int, limit, bufferLimit int) ([]string, bool, error) {
	return s.findSideAtRiskWithLimit("short", pair, markPrice, limit, bufferLimit, false)
}

func (s *svLiquidationIndex) findAtRiskPositionsWithTruncation(pair string, markPrice *big.Int, limit, bufferLimit int) ([]string, bool, error) {
	longs, longTrunc, err := s.findLongsAtRiskWithLimit(pair, markPrice, limit, bufferLimit)
	if err != nil {
		return nil, false, err
	}
	shorts, shortTrunc, err := s.findShortsAtRiskWithLimit(pair, markPrice, limit, bufferLimit)
	if err != nil {
		return nil, false, err
	}
	return append(longs, shorts...), longTrunc || shortTrunc, nil
}

func (s *svLiquidationIndex) findSideAtRiskWithLimit(tag, pair string, markPrice *big.Int, limit, bufferLimit int, reverse bool) ([]string, bool, error) {
	if limit <= 0 {
		limit = FutureLiqScanLimit
	}
	if bufferLimit < 0 {
		bufferLimit = 0
	}
	prefix := keys.KeyFutureLiqIndexPrefix(tag, pair)
	markKey, err := db.PriceToKey128(markPrice.String())
	if err != nil {
		return nil, false, err
	}

	scanCount := limit + bufferLimit
	if bufferLimit == 0 {
		scanCount = limit + 1
	}
	entries, err := scanStateViewOrdered(s.sv, prefix, scanCount, reverse)
	if err != nil {
		return nil, false, err
	}

	var atRisk, buffer []string
	truncated := false
	for _, entry := range entries {
		afterPrefix := entry.Key[len(prefix):]
		if len(afterPrefix) < 67 {
			continue
		}
		liqPrice67 := afterPrefix[:67]
		isAtRisk := (reverse && liqPrice67 >= markKey) || (!reverse && liqPrice67 <= markKey)
		if isAtRisk {
			if len(atRisk) >= limit {
				truncated = true
				break
			}
			atRisk = append(atRisk, string(entry.Value))
			continue
		}
		if len(buffer) >= bufferLimit {
			break
		}
		buffer = append(buffer, string(entry.Value))
	}
	return append(atRisk, buffer...), truncated, nil
}

                                                          

                                                                                    
                                                                     
                                                
func newFutureEngine(sv StateView, height uint64) *future.Engine {
	eng := future.NewEngine(
		&svPositionStore{sv: sv, height: height},
		&svInsuranceFund{sv: sv},
		&svBalanceAccessor{sv: sv, height: height},
		&svMarkPriceProvider{sv: sv},
		&svCumulativeFundingStore{sv: sv},
		&svLiquidationIndex{sv: sv},
	)
	eng.SetMarketConfigLoader(func(pair string) (*future.MarketConfig, error) {
		return loadFutureMarketConfigAt(sv, pair, height)
	})
	eng.SetCurrentHeight(height)
	eng.SetMultiPositionMode(isMultiPositionV11(sv, height))
	return eng
}

                                                                                             
                                                                                                
                                                                                                
func newFutureEngineWithActivity(sv StateView, height uint64) *future.Engine {
	eng := newFutureEngine(sv, height)
	eng.OnFundingSettled = func(owner, token, pair string, delta *big.Int) {
		if owner == "" || delta == nil || delta.Sign() == 0 {
			return
		}
		recordUserActivity(sv, owner, &UserActivityRecord{
			Kind: ActKindFundingSettle, Height: height,
			Amount: delta.String(), Token: token,
			Ref: pair,
		})
	}
	eng.OnFundingLiquidated = func(pair string, liq *future.LiquidationResult, adl *future.ADLResult) {
		if adl != nil {
			writeFutureADLActivities(sv, pair, height, []future.ADLResult{*adl})
		}
		if liq != nil {
			writeMarkPriceLiquidationRecords(sv, pair, height, []future.LiquidationResult{*liq})
		}
	}
	return eng
}

                                                                                           
func ensureFutureMarket(sv StateView, pair string, height uint64) error {
	ov, hasCache := sv.(*overlayStateView)
	if hasCache {
		if _, hit := ov.cachedFutureMarket(pair); hit {
			return nil
		}
	}
	key := keys.KeyFutureMarketConfig(pair)
	if existing, exists, err := sv.Get(key); err != nil {
		return fmt.Errorf("read future market config for %s: %w", pair, err)
	} else if exists {
		if identity, decodeErr := protocol.DecodeMarketIdentity(pair, existing); decodeErr == nil {
			if hasCache {
				gp := EffectiveGovParamsAt(sv, height)
				ov.rememberFutureMarket(pair, future.MarketConfig{
					Pair:                     pair,
					BaseToken:                identity.BaseToken,
					QuoteToken:               identity.QuoteToken,
					MaxLeverage:              gp.FutureDefaultMaxLeverage,
					MaintenanceMarginRateBps: gp.FutureDefaultMaintenanceMarginRateBPS,
				})
			}
			return nil
		}
		return fmt.Errorf("decode future market config for %s", pair)
	}
	identity, exists, err := readSpotMarketIdentity(sv, pair)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("canonical spot market is not registered for %s", pair)
	}
	canonical, err := loadCanonicalMarketAssets(sv, identity.BaseToken, identity.QuoteToken)
	if err != nil {
		return err
	}
	if identity != canonical {
		return fmt.Errorf("noncanonical spot market direction: use %s / %s", canonical.BaseToken, canonical.QuoteToken)
	}
	encoded, err := protocol.EncodeMarketIdentity(identity.BaseToken, identity.QuoteToken)
	if err != nil {
		return fmt.Errorf("encode future market config for %s: %w", pair, err)
	}
	sv.Set(key, encoded)
	heightBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(heightBytes, height)
	sv.Set(keys.KeyFutureFundingHeight(pair), heightBytes)
	scheduleFutureFundingDue(sv, pair, height+EffectiveGovParamsAt(sv, height).FutureFundingIntervalBlocks)
	return nil
}

                                       

                                                                                   
type FutureOrderTxHandler struct{}

func (h *FutureOrderTxHandler) Kind() string            { return "future_order" }
func (h *FutureOrderTxHandler) Apply(_ *pb.AnyTx) error { return ErrNotImplemented }

func (h *FutureOrderTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	ftx := tx.GetFutureOrderTx()
	if ftx == nil {
		return nil, nil, fmt.Errorf("not a FutureOrderTx")
	}
	base := ftx.Base
	from := base.FromAddress
	pair := ftx.Pair
	chainID := networkChainIDFromView(sv)
	v11Active := protocol.V11Active(chainID, base.ExecutedHeight)

	var (
		oracleMkt *pb.OracleMarket
		oracleRT  *pb.OracleMarketRuntimeState
	)
	if v11Active {
		mkt, exists, mErr := loadOracleMarket(sv, pair)
		if mErr != nil {
			return nil, failedReceipt(base, mErr.Error()), mErr
		}
		if !exists || mkt == nil {
			err := fmt.Errorf("perpetual market %s is not registered via governance", pair)
			return nil, failedReceipt(base, err.Error()), err
		}
		oracleMkt = mkt
		if mkt.LegacyUnpermissioned {
			if !ftx.IsClose {
				err := fmt.Errorf("legacy perpetual market %s is reduce-only", pair)
				return nil, failedReceipt(base, err.Error()), err
			}
			spotPrice, spotExists, readErr := sv.Get(keys.KeySpotLastPrice(pair))
			if readErr != nil {
				err := fmt.Errorf("read spot market price for %s: %w", pair, readErr)
				return nil, failedReceipt(base, err.Error()), err
			}
			if !spotExists || new(big.Int).SetBytes(spotPrice).Sign() <= 0 {
				err := fmt.Errorf("no spot market for pair: %s", pair)
				return nil, failedReceipt(base, err.Error()), err
			}
		} else {
			if mkt.Status != pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE &&
				mkt.Status != pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY {
				err := fmt.Errorf("perpetual market %s is not tradable (status=%v)", pair, mkt.Status)
				return nil, failedReceipt(base, err.Error()), err
			}
			rt, _, rtErr := loadOracleMarketRuntime(sv, pair)
			if rtErr != nil {
				return nil, failedReceipt(base, rtErr.Error()), rtErr
			}
			oracleRT = rt
			perms := oracleconsensus.DeriveMarketPermissions(mkt, rt)
			if !ftx.IsClose {
				if !perms.CanOpenNewRisk {
					reason := pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START
					if rt != nil {
						reason = rt.Protection
					}
					err := fmt.Errorf("perpetual market %s blocks new risk (status=%v protection=%v)", pair, mkt.Status, reason)
					return nil, failedReceipt(base, err.Error()), err
				}
			} else {
				if !perms.CanClosePosition {
					err := fmt.Errorf("perpetual market %s cannot close position", pair)
					return nil, failedReceipt(base, err.Error()), err
				}
				                                                                                  
				if !perms.CanOpenNewRisk && mkt.Status != pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY && ftx.IsMarket {
					err := fmt.Errorf("perpetual market %s is in protection mode: only limit reduce-only close is allowed", pair)
					return nil, failedReceipt(base, err.Error()), err
				}
			}
			spotPrice, spotExists, readErr := sv.Get(keys.KeySpotLastPrice(pair))
			if readErr != nil {
				err := fmt.Errorf("read oracle reference price for %s: %w", pair, readErr)
				return nil, failedReceipt(base, err.Error()), err
			}
			if !spotExists || new(big.Int).SetBytes(spotPrice).Sign() <= 0 {
				if mp := readPosBig(sv, keys.KeyFutureMarkPrice(pair)); mp == nil {
					err := fmt.Errorf("no oracle reference price for pair: %s", pair)
					return nil, failedReceipt(base, err.Error()), err
				}
			}
		}
	} else {
		                                                                           
		spotPrice, spotExists, readErr := sv.Get(keys.KeySpotLastPrice(pair))
		if readErr != nil {
			err := fmt.Errorf("read spot market price for %s: %w", pair, readErr)
			return nil, failedReceipt(base, err.Error()), err
		}
		if !spotExists || new(big.Int).SetBytes(spotPrice).Sign() <= 0 {
			err := fmt.Errorf("no spot market for pair: %s", pair)
			return nil, failedReceipt(base, err.Error()), err
		}

		                                                                     
		if err := ensureFutureMarket(sv, pair, base.ExecutedHeight); err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
	}

	                                          
	                                                                              
	side := future.Side(ftx.Side)
	if side != future.Long && side != future.Short {
		err := fmt.Errorf("invalid side: %d", ftx.Side)
		return nil, failedReceipt(base, err.Error()), err
	}

	qty, ok := new(big.Int).SetString(ftx.Quantity, 10)
	if !ok || qty.Sign() <= 0 {
		err := fmt.Errorf("invalid quantity: %s", ftx.Quantity)
		return nil, failedReceipt(base, err.Error()), err
	}
	var price *big.Int
	if !ftx.IsMarket {
		var pOk bool
		price, pOk = new(big.Int).SetString(ftx.Price, 10)
		if !pOk || price.Sign() <= 0 {
			err := fmt.Errorf("invalid price: %s", ftx.Price)
			return nil, failedReceipt(base, err.Error()), err
		}
	} else {
		mp := &svMarkPriceProvider{sv: sv}
		markPrice, err := mp.GetMarkPrice(pair)
		if err != nil || markPrice == nil || markPrice.Sign() <= 0 {
			err := fmt.Errorf("no mark price available for market order: %s", pair)
			return nil, failedReceipt(base, err.Error()), err
		}
		                                                                                                              
		price = new(big.Int).Set(markPrice)
	}

	matchEng := NewFutureMatchEngine(sv, base.ExecutedHeight)
	cfg, cfgErr := matchEng.eng.GetMarketConfig(pair)
	if cfgErr != nil || cfg == nil || cfg.QuoteToken == "" {
		if cfgErr == nil {
			cfgErr = fmt.Errorf("missing quote token")
		}
		err := fmt.Errorf("load future market config for %s: %w", pair, cfgErr)
		return nil, failedReceipt(base, err.Error()), err
	}
	quoteToken := cfg.QuoteToken

	                                                                                                 
	if IsFrozen(sv, from, quoteToken) {
		return nil, failedReceipt(base, "account is frozen for token: "+quoteToken), fmt.Errorf("account is frozen for token: %s", quoteToken)
	}

	if ftx.IsClose {
		res, err := matchEng.CloseOrder(
			from, pair, quoteToken, side, qty, price, ftx.Leverage,
			ftx.IsMarket, ftx.MaxSlippageBps, ftx.ClosePositionId, base,
		)
		if err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		receipt := &Receipt{
			TxID: base.TxId, Status: "SUCCEED", BlockHeight: base.ExecutedHeight,
			Logs: []string{fmt.Sprintf(
				"future_close: pair=%s side=%d requested=%s matched=%s remain=%s notional=%s realized_pnl=%s pnl_shortfall=%s fully_closed=%t",
				pair, side, qty, res.MatchedQty, res.RemainQty, res.Notional,
				res.RealizedPnL, res.PnLShortfall, res.FullyClosed,
			)},
		}
		receipt.Events = append(receipt.Events, res.Events...)
		return nil, receipt, nil
	}

	                                                                                 
	if oracleMkt != nil && !oracleMkt.LegacyUnpermissioned {
		effMaxLev := oracleMkt.MaxLeverage
		effOiCap, _ := oracleconsensus.ParsePositiveBigInt(oracleMkt.OiCap)
		if oracleRT != nil && oracleRT.SessionMode == pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED && oracleMkt.Schedule != nil {
			if oracleMkt.Schedule.ClosedMaxLeverage > 0 && oracleMkt.Schedule.ClosedMaxLeverage < effMaxLev {
				effMaxLev = oracleMkt.Schedule.ClosedMaxLeverage
			}
			if closedCap, ok := oracleconsensus.ParsePositiveBigInt(oracleMkt.Schedule.ClosedOiCap); ok {
				if effOiCap == nil || closedCap.Cmp(effOiCap) < 0 {
					effOiCap = closedCap
				}
			}
		}
		if effMaxLev > 0 && ftx.Leverage > effMaxLev {
			err := fmt.Errorf("leverage %d exceeds market limit %d", ftx.Leverage, effMaxLev)
			return nil, failedReceipt(base, err.Error()), err
		}
		if effOiCap != nil {
			longQ, shortQ, _, oiErr := loadFutureMarketOI(sv, pair)
			if oiErr != nil {
				return nil, failedReceipt(base, oiErr.Error()), oiErr
			}
			sideQ := longQ
			if side == future.Short {
				sideQ = shortQ
			}
			totalSideQ, addErr := SafeAdd(sideQ, qty)
			if addErr != nil {
				return nil, failedReceipt(base, addErr.Error()), addErr
			}
			projNotional := oracleconsensus.MulDivHalfUp(totalSideQ, price, oracleconsensus.ContractQtyScale)
			if projNotional != nil && projNotional.Cmp(effOiCap) > 0 {
				err := fmt.Errorf("order exceeds market open interest cap: projected=%s cap=%s", projNotional, effOiCap)
				return nil, failedReceipt(base, err.Error()), err
			}
		}
	}
	                                                                                                                                          
	if v11Active {
		sameCount, cntErr := (&svPositionStore{sv: sv, height: base.ExecutedHeight}).GetOpenPositionCount(from, pair, side)
		if cntErr != nil {
			return nil, failedReceipt(base, cntErr.Error()), cntErr
		}
		if sameCount >= protocol.MaxOpenFuturePositionsPerMarket {
			err := fmt.Errorf("open position limit reached for %s on %s: count=%d max=%d", from, pair, sameCount, protocol.MaxOpenFuturePositionsPerMarket)
			return nil, failedReceipt(base, err.Error()), err
		}
	}
	if err := matchEng.eng.ValidateOpenOrder(pair, qty, price, ftx.Leverage); err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	requiredMargin := future.CalcRequiredMargin(qty, price, ftx.Leverage)

	ba := &svBalanceAccessor{sv: sv, height: base.ExecutedHeight}
	if err := ba.DeductBalance(from, quoteToken, requiredMargin); err != nil {
		err = fmt.Errorf("insufficient margin: %w", err)
		return nil, failedReceipt(base, err.Error()), err
	}

	res, err := matchEng.OpenOrder(from, pair, quoteToken, side, qty, price, ftx.Leverage, ftx.IsMarket, ftx.MaxSlippageBps, requiredMargin, base)
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}

	                                                                                                                         
	unusedMargin := res.RemainingMargin
	if unusedMargin == nil {
		unusedMargin = new(big.Int)
	}
	if res.Status == pb.FutureOrderStatus_FUTURE_ORDER_OPEN && !ftx.IsMarket {
		if unusedMargin.Sign() > 0 {
			if err := NewLedger(sv).Move(MoveRequest{
				Account: from, Token: quoteToken, Amount: unusedMargin,
				From: BucketMargin, To: BucketOrderFrozen,
				Reason: "future_order_margin_freeze",
				Height: base.ExecutedHeight, Ref: base.TxId,
			}); err != nil {
				return nil, failedReceipt(base, err.Error()), err
			}
		}
		allocation, err := newFutureReservedMarginAllocation(unusedMargin, res.RemainQty, price, ftx.Leverage)
		if err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		if v11Active && res.OpenedPositionID != "" {
			allocation.OpenedPositionID = res.OpenedPositionID
		}
		                                                                       
		                                                                      
		                                                                           
		                                   
		sv.Set(keys.KeyFutureOrderReservedMargin(base.TxId), encodeFutureReservedMarginAllocation(allocation))
	} else if unusedMargin.Sign() > 0 {
		if err := ba.AddBalance(from, quoteToken, unusedMargin); err != nil {
			refundErr := fmt.Errorf("refund unused future order margin: %w", err)
			return nil, failedReceipt(base, refundErr.Error()), refundErr
		}
	}

	receipt := &Receipt{
		TxID: base.TxId, Status: "SUCCEED", BlockHeight: base.ExecutedHeight,
		Logs: []string{fmt.Sprintf("future_order: pair=%s side=%d qty=%s price=%s", pair, side, qty, price)},
	}
	if res.MatchedQty.Sign() > 0 {
		receipt.AppendEvent(EventPositionOpened, map[string]string{
			"pair":        pair,
			"owner":       from,
			"side":        side.String(),
			"quantity":    res.MatchedQty.String(),
			"notional":    res.MatchedQuote.String(),
			"leverage":    strconv.FormatUint(ftx.Leverage, 10),
			"status":      res.Status.String(),
			"open_height": strconv.FormatUint(base.ExecutedHeight, 10),
		})
	}
	receipt.Events = append(receipt.Events, res.Events...)
	return nil, receipt, nil
}

                                           
type FutureAddMarginTxHandler struct{}

func requireFuturePositionOwner(sv StateView, positionID, owner string) (*future.Position, error) {
	if positionID == "" {
		return nil, fmt.Errorf("missing position_id")
	}
	pos, err := (&svPositionStore{sv: sv}).GetPosition(positionID)
	if err != nil {
		return nil, err
	}
	if pos == nil || pos.Status != future.StatusOpen {
		return nil, fmt.Errorf("position not found or not open: %s", positionID)
	}
	if pos.Owner != owner {
		return nil, fmt.Errorf("position owner mismatch: position=%s owner=%s tx_from=%s", positionID, pos.Owner, owner)
	}
	return pos, nil
}

func (h *FutureAddMarginTxHandler) Kind() string            { return "future_add_margin" }
func (h *FutureAddMarginTxHandler) Apply(_ *pb.AnyTx) error { return ErrNotImplemented }

func (h *FutureAddMarginTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	ftx := tx.GetFutureAddMarginTx()
	if ftx == nil {
		return nil, nil, fmt.Errorf("not a FutureAddMarginTx")
	}
	amount, ok := new(big.Int).SetString(ftx.Amount, 10)
	if !ok || amount.Sign() <= 0 {
		err := fmt.Errorf("invalid amount: %s", ftx.Amount)
		return nil, failedReceipt(ftx.Base, err.Error()), err
	}
	pos, err := (&svPositionStore{sv: sv}).GetPosition(ftx.PositionId)
	if err != nil || pos == nil || pos.Status != future.StatusOpen {
		err = fmt.Errorf("position not found or not open: %s", ftx.PositionId)
		return nil, failedReceipt(ftx.Base, err.Error()), err
	}
	payer := pos.Owner
	if pos.Owner != ftx.Base.FromAddress {
		_, canTakeover, takeoverErr := canOwnerTakeoverClosingSession(sv, ftx.Base.FromAddress, pos.Owner)
		if takeoverErr != nil {
			return nil, failedReceipt(ftx.Base, takeoverErr.Error()), takeoverErr
		}
		if !canTakeover {
			err = fmt.Errorf("position owner mismatch: position=%s owner=%s tx_from=%s", ftx.PositionId, pos.Owner, ftx.Base.FromAddress)
			return nil, failedReceipt(ftx.Base, err.Error()), err
		}
		payer = ftx.Base.FromAddress
	}

	eng := newFutureEngineWithActivity(sv, ftx.Base.ExecutedHeight)
	if err := eng.AddMarginFrom(payer, ftx.PositionId, amount); err != nil {
		return nil, failedReceipt(ftx.Base, err.Error()), err
	}

	receipt := &Receipt{
		TxID: ftx.Base.TxId, Status: "SUCCEED",
		BlockHeight: ftx.Base.ExecutedHeight,
		Logs:        []string{fmt.Sprintf("future_add_margin: pos=%s amount=%s", ftx.PositionId, amount)},
	}
	return nil, receipt, nil
}

                                              
type FutureRemoveMarginTxHandler struct{}

func (h *FutureRemoveMarginTxHandler) Kind() string            { return "future_remove_margin" }
func (h *FutureRemoveMarginTxHandler) Apply(_ *pb.AnyTx) error { return ErrNotImplemented }

func (h *FutureRemoveMarginTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	ftx := tx.GetFutureRemoveMarginTx()
	if ftx == nil {
		return nil, nil, fmt.Errorf("not a FutureRemoveMarginTx")
	}
	amount, ok := new(big.Int).SetString(ftx.Amount, 10)
	if !ok || amount.Sign() <= 0 {
		err := fmt.Errorf("invalid amount: %s", ftx.Amount)
		return nil, failedReceipt(ftx.Base, err.Error()), err
	}
	if _, err := requireFuturePositionOwner(sv, ftx.PositionId, ftx.Base.FromAddress); err != nil {
		return nil, failedReceipt(ftx.Base, err.Error()), err
	}

	eng := newFutureEngineWithActivity(sv, ftx.Base.ExecutedHeight)
	if sid, ok := protocol.SessionIDFromAddress(ftx.Base.FromAddress); ok {
		rec, exists, loadErr := loadSessionRecord(sv, sid)
		if loadErr != nil || !exists || rec == nil {
			err := fmt.Errorf("session record not found: %s", sid)
			if loadErr != nil {
				err = fmt.Errorf("load session record %s: %w", sid, loadErr)
			}
			return nil, failedReceipt(ftx.Base, err.Error()), err
		}
		if rec.MaxLeverage == 0 {
			err := fmt.Errorf("session is spot-only (max_leverage=0)")
			return nil, failedReceipt(ftx.Base, err.Error()), err
		}
		if err := eng.RemoveMarginWithMaxLeverage(ftx.PositionId, amount, rec.MaxLeverage); err != nil {
			return nil, failedReceipt(ftx.Base, err.Error()), err
		}
	} else if err := eng.RemoveMargin(ftx.PositionId, amount); err != nil {
		return nil, failedReceipt(ftx.Base, err.Error()), err
	}

	receipt := &Receipt{
		TxID: ftx.Base.TxId, Status: "SUCCEED",
		BlockHeight: ftx.Base.ExecutedHeight,
		Logs:        []string{fmt.Sprintf("future_remove_margin: pos=%s amount=%s", ftx.PositionId, amount)},
	}
	return nil, receipt, nil
}

                                                               
type FutureOrderCancelTxHandler struct{}

func (h *FutureOrderCancelTxHandler) Kind() string            { return "future_order_cancel" }
func (h *FutureOrderCancelTxHandler) Apply(_ *pb.AnyTx) error { return ErrNotImplemented }

func cancelFutureOpenOrderState(sv StateView, state *pb.FutureOrderState, height uint64, reason string) (*big.Int, string, error) {
	if state == nil || state.OrderId == "" {
		return nil, "", fmt.Errorf("missing order state")
	}
	if state.Status != pb.FutureOrderStatus_FUTURE_ORDER_OPEN {
		return nil, "", fmt.Errorf("order not open, status=%d", state.Status)
	}
	if state.IsClose {
		return nil, "", fmt.Errorf("close order cannot be cancelled")
	}
	owner := state.OwnerAddress
	if owner == "" {
		owner = state.Owner
	}
	if owner == "" {
		return nil, "", fmt.Errorf("missing order owner")
	}
	amountBI, ok := new(big.Int).SetString(state.Amount, 10)
	if !ok {
		return nil, "", fmt.Errorf("invalid amount")
	}
	filledBI := parseFutureOrderBigInt(state.FilledBase)
	remainQty := new(big.Int).Sub(amountBI, filledBI) // safe-math-ok: 紧随其后拒绝无正剩余量；实际解冻金额经过 Ledger.Move
	if remainQty.Sign() <= 0 {
		return nil, "", fmt.Errorf("no unfilled quantity")
	}
	priceBI, ok := new(big.Int).SetString(state.Price, 10)
	if !ok {
		return nil, "", fmt.Errorf("invalid price")
	}

	cfg, cfgErr := loadFutureMarketConfig(sv, state.Pair)
	if cfgErr != nil || cfg == nil || cfg.QuoteToken == "" {
		if cfgErr == nil {
			cfgErr = fmt.Errorf("missing quote token")
		}
		return nil, "", fmt.Errorf("load future market config for %s: %w", state.Pair, cfgErr)
	}
	quoteToken := cfg.QuoteToken
	refundMargin := future.CalcRequiredMargin(remainQty, priceBI, state.Leverage)
	reservedKey := keys.KeyFutureOrderReservedMargin(state.OrderId)
	reservedData, exists, getErr := sv.Get(reservedKey)
	if getErr != nil {
		return nil, "", getErr
	}
	if exists {
		decodedMargin, decodeErr := futureReservedMarginAmount(reservedData)
		if decodeErr != nil {
			return nil, "", fmt.Errorf("decode future reserved margin for cancel: %w", decodeErr)
		}
		refundMargin = decodedMargin
	}
	if refundMargin.Sign() > 0 {
		if reason == "" {
			reason = "future_order_margin_unfreeze"
		}
		if err := NewLedger(sv).Move(MoveRequest{
			Account: owner, Token: quoteToken, Amount: refundMargin,
			From: BucketOrderFrozen, To: BucketAvailable,
			Reason: reason, Height: height, Ref: state.OrderId,
		}); err != nil {
			return nil, "", err
		}
	}
	sv.Del(reservedKey)

	cancelled := proto.Clone(state).(*pb.FutureOrderState)
	cancelled.Status = pb.FutureOrderStatus_FUTURE_ORDER_CANCELLED
	if err := writeFutureOrderSnapshot(sv, cancelled, state); err != nil {
		return nil, "", err
	}
	return refundMargin, quoteToken, nil
}

func (h *FutureOrderCancelTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	ftx := tx.GetFutureOrderCancelTx()
	if ftx == nil {
		return nil, nil, fmt.Errorf("not a FutureOrderCancelTx")
	}
	if ftx.OrderId == "" {
		return nil, failedReceipt(ftx.Base, "missing order_id"), fmt.Errorf("missing order_id")
	}
	from := ftx.Base.FromAddress

	data, exists, err := sv.Get(keys.KeyFutureOrderState(ftx.OrderId))
	if err != nil || !exists || len(data) == 0 {
		return nil, failedReceipt(ftx.Base, "order not found"), fmt.Errorf("order not found: %s", ftx.OrderId)
	}
	var state pb.FutureOrderState
	if err := proto.Unmarshal(data, &state); err != nil {
		return nil, failedReceipt(ftx.Base, "failed to parse order state"), err
	}
	if state.OwnerAddress != from {
		return nil, failedReceipt(ftx.Base, "only order creator can cancel"), fmt.Errorf("permission denied")
	}
	if state.Status != pb.FutureOrderStatus_FUTURE_ORDER_OPEN {
		return nil, failedReceipt(ftx.Base, "order not open"), fmt.Errorf("order not open, status=%d", state.Status)
	}
	if state.IsClose {
		return nil, failedReceipt(ftx.Base, "close order cannot be cancelled"), fmt.Errorf("close order cannot be cancelled")
	}
	amountBI := parseFutureOrderBigInt(state.Amount)
	filledBI := parseFutureOrderBigInt(state.FilledBase)
	remainQty := new(big.Int).Sub(amountBI, filledBI) // safe-math-ok: 紧随其后拒绝无正剩余量；实际解冻金额经过 Ledger.Move
	if remainQty.Sign() <= 0 {
		return nil, failedReceipt(ftx.Base, "no unfilled quantity"), fmt.Errorf("no unfilled quantity")
	}

	refundMargin, quoteToken, err := cancelFutureOpenOrderState(sv, &state, ftx.Base.ExecutedHeight, "future_order_margin_unfreeze")
	if err != nil {
		return nil, failedReceipt(ftx.Base, err.Error()), err
	}

	receipt := &Receipt{
		TxID: ftx.Base.TxId, Status: "SUCCEED",
		BlockHeight: ftx.Base.ExecutedHeight,
		Logs:        []string{fmt.Sprintf("future_order_cancel: order=%s refund=%s %s", state.OrderId, refundMargin, quoteToken)},
	}
	receipt.AppendEvent(EventOrderCancelled, map[string]string{
		"order_id":      state.OrderId,
		"owner":         from,
		"pair":          state.Pair,
		"remain_qty":    remainQty.String(),
		"refund_margin": refundMargin.String(),
		"token":         quoteToken,
	})
	return nil, receipt, nil
}
