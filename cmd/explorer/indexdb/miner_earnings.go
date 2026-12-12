package indexdb

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"dex/assetid"
	"dex/keys"
	"dex/minerlifecycle"
	"dex/pb"
	"dex/queryevents"
	"github.com/cockroachdb/pebble"
)

const MinerEarningsRetention = 1000
const MinerEarningsPageMaximum = 100
const minerEarningsNamespace = "miner_earnings_v1_"
const minerEarningsMetadataKey = minerEarningsNamespace + "metadata"
const minerEarningsProjectionKey = queryevents.MinerEarningsKey

var ErrMinerEarningsUnavailable = errors.New("miner earnings index unavailable")
var ErrInvalidMinerEarningsQuery = errors.New("invalid miner earnings query")
var ErrInvalidMinerEarningsCursor = errors.New("invalid miner earnings cursor")

type minerEarningsMetadata struct {
	Version          int    `json:"version"`
	Generation       string `json:"generation"`
	SourceNode       string `json:"source_node"`
	FirstHeight      uint64 `json:"first_height"`
	IndexedHeight    uint64 `json:"indexed_height"`
	BlockID          string `json:"block_id"`
	MissingBlocks    uint64 `json:"missing_blocks"`
	GapTracking      bool   `json:"gap_tracking,omitempty"`
	UnknownThrough   uint64 `json:"unknown_through,omitempty"`
	LastMissingStart uint64 `json:"last_missing_start,omitempty"`
	LastMissingEnd   uint64 `json:"last_missing_end,omitempty"`
}

const minerMissingPrefix = minerEarningsNamespace + "gap/"

func recordMinerGap(batch *IndexBatch, meta *minerEarningsMetadata, start, end uint64) error {
	if start > end || start == 0 || end-start+1 > math.MaxUint64-meta.MissingBlocks {
		return fmt.Errorf("invalid miner earnings gap")
	}
	meta.MissingBlocks += end - start + 1
	if meta.LastMissingStart == 0 || meta.LastMissingEnd != start-1 {
		meta.LastMissingStart = start
	}
	meta.LastMissingEnd = end
	return batch.Set(gapKey(minerMissingPrefix, meta.LastMissingStart), strconv.FormatUint(end, 10))
}

                                                                             
                                                                                
type minerEarningsState struct {
	Produced           uint64 `json:"produced"`
	Rewards            uint64 `json:"rewards"`
	BlockPrunedHeight  uint64 `json:"block_pruned_height"`
	RewardPrunedHeight uint64 `json:"reward_pruned_height"`
}
type MinerAssetEarnings struct {
	AssetID       string `json:"asset_id"`
	BlockProposer string `json:"block_proposer"`
	BlockActive   string `json:"block_active"`
	SpotFee       string `json:"spot_fee"`
	Total         string `json:"total"`
}
type MinerProducedBlock struct {
	Height            string `json:"height"`
	BlockID           string `json:"block_id"`
	FBReward          string `json:"fb_reward"`
	RewardAddress     string `json:"reward_address"`
	SpotFeeAssetCount string `json:"spot_fee_asset_count"`
}
type MinerRewardRow struct {
	Height        string `json:"height"`
	BlockID       string `json:"block_id"`
	Kind          string `json:"kind"`
	AssetID       string `json:"asset_id"`
	Amount        string `json:"amount"`
	RewardAddress string `json:"reward_address"`
}
type MinerEarningsPage struct {
	SchemaVersion      int                `json:"schema_version"`
	Generation         string             `json:"generation"`
	SourceNode         string             `json:"source_node"`
	Address            string             `json:"address"`
	FirstHeight        string             `json:"first_height"`
	IndexedHeight      string             `json:"indexed_height"`
	IndexedBlockID     string             `json:"indexed_block_id"`
	Partial            bool               `json:"partial"`
	MissingBlocks      string             `json:"missing_blocks"`
	ProducedBlocks     string             `json:"produced_blocks"`
	RetentionLimit     int                `json:"retention_limit"`
	DetailAvailable    bool               `json:"detail_available"`
	DetailPruned       bool               `json:"detail_pruned"`
	RetainedFromHeight string             `json:"retained_from_height"`
	FB                 MinerAssetEarnings `json:"fb"`
	Items              []json.RawMessage  `json:"items"`
	HasMore            bool               `json:"has_more"`
	NextCursor         string             `json:"next_cursor"`
}
type minerEarningsCursor struct{ Generation, Miner, View, Height, Last string }
type MinerEarningsWork struct{ Rewards, Miners, Assets, Reads, ReadBatches, Writes, Evictions, Scanned int }

type MinerEarningsQueryWork struct{ PointReads, Scanned, Batches, BatchedReads int }

type MinerFBEarningsBatch struct {
	Generation     string            `json:"generation"`
	SourceNode     string            `json:"source_node"`
	FirstHeight    string            `json:"first_height"`
	IndexedHeight  string            `json:"indexed_height"`
	IndexedBlockID string            `json:"indexed_block_id"`
	Partial        bool              `json:"partial"`
	MissingBlocks  string            `json:"missing_blocks"`
	Totals         map[string]string `json:"totals"`
}

func minerStateKey(miner string) string    { return minerEarningsNamespace + "s/" + miner }
func minerAssetPrefix(miner string) string { return minerEarningsNamespace + "a/" + miner + "/" }
func minerAssetKey(miner, asset string) string {
	return minerAssetPrefix(miner) + hex.EncodeToString([]byte(asset))
}
func minerRowPrefix(kind, miner string) string {
	return minerEarningsNamespace + kind + "/" + miner + "/"
}
func minerRowKey(kind, miner string, seq uint64) string {
	return minerRowPrefix(kind, miner) + fmt.Sprintf("%020d", ^seq)
}
func minerHeightPrefix(miner string, height uint64) string {
	return minerRowPrefix("h", miner) + fmt.Sprintf("%020d/", height)
}
func minerHeightKey(miner string, height, seq uint64) string {
	return minerHeightPrefix(miner, height) + fmt.Sprintf("%020d", ^seq)
}
func canonicalMinerAmount(value string) (*big.Int, bool) {
	if len(value) == 0 || len(value) > 128 {
		return nil, false
	}
	n, ok := new(big.Int).SetString(value, 10)
	return n, ok && n.Sign() > 0 && n.String() == value
}

func decodeMinerProjection(block *pb.Block, model *pb.BlockReadModel) (*queryevents.MinerEarningsProjection, error) {
	if model == nil {
		return nil, nil
	}
	var found *queryevents.MinerEarningsProjection
	for _, mutation := range model.Mutations {
		if mutation.Key != minerEarningsProjectionKey {
			continue
		}
		if found != nil || mutation.Op != pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT || mutation.Retention != pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED {
			return nil, fmt.Errorf("invalid miner earnings marker")
		}
		var projection queryevents.MinerEarningsProjection
		d := json.NewDecoder(bytes.NewReader(mutation.Value))
		d.DisallowUnknownFields()
		if err := d.Decode(&projection); err != nil {
			return nil, fmt.Errorf("decode miner earnings: %w", err)
		}
		if d.Decode(new(any)) != io.EOF {
			return nil, fmt.Errorf("trailing miner earnings data")
		}
		if projection.Version != 1 || projection.Height != block.Header.Height || projection.BlockID != block.BlockHash || projection.Proposer != keys.MinerAddress(block.Header.Miner) || !minerlifecycle.ValidAddress(projection.Proposer) || projection.Rewards == nil {
			return nil, fmt.Errorf("miner earnings block identity mismatch")
		}
		if len(projection.Rewards) > 100000 {
			return nil, fmt.Errorf("miner earnings projection too large")
		}
		seen := make(map[string]bool, len(projection.Rewards))
		recipients := make(map[string]string)
		for _, reward := range projection.Rewards {
			if !minerlifecycle.ValidAddress(reward.Miner) || !minerlifecycle.ValidAddress(reward.RewardAddress) || !ValidHolderAssetID(reward.AssetID) {
				return nil, fmt.Errorf("invalid miner earnings identity")
			}
			if _, ok := canonicalMinerAmount(reward.Amount); !ok {
				return nil, fmt.Errorf("invalid miner earnings amount")
			}
			if previous, exists := recipients[reward.Miner]; exists && previous != reward.RewardAddress {
				return nil, fmt.Errorf("conflicting miner reward addresses")
			}
			recipients[reward.Miner] = reward.RewardAddress
			switch reward.Kind {
			case "BLOCK_PROPOSER":
				if reward.Miner != projection.Proposer || reward.AssetID != assetid.FB {
					return nil, fmt.Errorf("invalid proposer reward")
				}
			case "BLOCK_ACTIVE":
				if reward.Miner == projection.Proposer || reward.AssetID != assetid.FB {
					return nil, fmt.Errorf("invalid active reward")
				}
			case "SPOT_FEE":
				if reward.Miner != projection.Proposer {
					return nil, fmt.Errorf("invalid fee recipient")
				}
			default:
				return nil, fmt.Errorf("invalid miner reward kind")
			}
			identity := reward.Miner + "|" + reward.Kind + "|" + reward.AssetID
			if seen[identity] {
				return nil, fmt.Errorf("duplicate miner reward")
			}
			seen[identity] = true
		}
		found = &projection
	}
	return found, nil
}

                                                                              
                                                            
func minerReadMany(reader interface {
	NewIter(*pebble.IterOptions) (*pebble.Iterator, error)
}, wanted []string, work *MinerEarningsWork) (map[string][]byte, error) {
	result := make(map[string][]byte, len(wanted))
	if len(wanted) == 0 {
		return result, nil
	}
	sort.Strings(wanted)
	iter, err := reader.NewIter(&pebble.IterOptions{LowerBound: []byte(minerEarningsNamespace), UpperBound: prefixUpperBound([]byte(minerEarningsNamespace))})
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	work.ReadBatches++
	last := ""
	for _, key := range wanted {
		if key == last {
			continue
		}
		last = key
		work.Reads++
		if iter.SeekGE([]byte(key)) && string(iter.Key()) == key {
			result[key] = append([]byte(nil), iter.Value()...)
		}
	}
	return result, iter.Error()
}
func minerSetJSON(batch *IndexBatch, key string, value any, work *MinerEarningsWork) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	work.Writes++
	return batch.SetBytes(key, raw)
}

func (idb *IndexDB) applyMinerEarnings(batch *IndexBatch, block *pb.Block, model *pb.BlockReadModel) (MinerEarningsWork, error) {
	var work MinerEarningsWork
	projection, err := decodeMinerProjection(block, model)
	if err != nil {
		return work, err
	}
	if block.Header.Height == 0 {
		return work, nil
	}
	idb.mu.RLock()
	source := idb.holderSource
	idb.mu.RUnlock()
	raw, err := idb.Get(minerEarningsMetadataKey)
	work.Reads++
	if err != nil {
		return work, err
	}
	var meta minerEarningsMetadata
	if raw != "" {
		if err = json.Unmarshal([]byte(raw), &meta); err != nil {
			return work, err
		}
		if meta.Version != 1 {
			return work, ErrMinerEarningsUnavailable
		}
	}
	reset := raw == "" || meta.SourceNode != source
	if reset {
		if projection == nil {
			return work, nil
		}
		var nonce [16]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return work, err
		}
		meta = minerEarningsMetadata{Version: 1, Generation: hex.EncodeToString(nonce[:]), SourceNode: source, FirstHeight: block.Header.Height, IndexedHeight: block.Header.Height - 1}
		if err = batch.batch.DeleteRange([]byte(minerEarningsNamespace), prefixUpperBound([]byte(minerEarningsNamespace)), nil); err != nil {
			return work, err
		}
	}
	if !meta.GapTracking {
		if meta.MissingBlocks != 0 {
			meta.UnknownThrough = meta.IndexedHeight
		}
		meta.GapTracking = true
	}
	if batch.gapStart != 0 && !reset {
		if meta.IndexedHeight+1 != batch.gapStart {
			return work, fmt.Errorf("miner earnings gap start mismatch")
		}
		if err := recordMinerGap(batch, &meta, batch.gapStart, block.Header.Height-1); err != nil {
			return work, err
		}
	} else if block.Header.Height != meta.IndexedHeight+1 || (meta.BlockID != "" && meta.BlockID != block.Header.PrevBlockHash) {
		return work, fmt.Errorf("noncontiguous miner earnings history")
	}
	meta.IndexedHeight = block.Header.Height
	meta.BlockID = block.BlockHash
	if projection == nil {
		if err := recordMinerGap(batch, &meta, block.Header.Height, block.Header.Height); err != nil {
			return work, err
		}
		return work, minerSetJSON(batch, minerEarningsMetadataKey, meta, &work)
	}
	groups := make(map[string][]queryevents.MinerReward)
	groups[projection.Proposer] = nil
	wanted := make([]string, 0, len(projection.Rewards)*2+1)
	for _, reward := range projection.Rewards {
		groups[reward.Miner] = append(groups[reward.Miner], reward)
		wanted = append(wanted, minerAssetKey(reward.Miner, reward.AssetID))
	}
	miners := make([]string, 0, len(groups))
	for miner := range groups {
		miners = append(miners, miner)
		wanted = append(wanted, minerStateKey(miner))
	}
	sort.Strings(miners)
	work.Rewards = len(projection.Rewards)
	work.Miners = len(miners)
	values := map[string][]byte{}
	if !reset {
		values, err = minerReadMany(idb.db, wanted, &work)
		if err != nil {
			return work, err
		}
	}
	states := make(map[string]*minerEarningsState, len(miners))
	totals := map[string]*MinerAssetEarnings{}
	type expiredRow struct {
		miner, kind string
		seq         uint64
	}
	expired := map[string]expiredRow{}
	oldKeys := []string{}
	for _, miner := range miners {
		state := &minerEarningsState{}
		if raw := values[minerStateKey(miner)]; raw != nil {
			if err = json.Unmarshal(raw, state); err != nil {
				return work, err
			}
		}
		states[miner] = state
		rows := groups[miner]
		sort.Slice(rows, func(i, j int) bool {
			a, b := rows[i], rows[j]
			if a.Kind != b.Kind {
				return a.Kind < b.Kind
			}
			if a.AssetID != b.AssetID {
				return a.AssetID < b.AssetID
			}
			return a.RewardAddress < b.RewardAddress
		})
		if uint64(len(rows)) > math.MaxUint64-state.Rewards || (miner == projection.Proposer && state.Produced == math.MaxUint64) {
			return work, fmt.Errorf("miner earnings counter overflow")
		}
		oldRewards := state.Rewards
		state.Rewards += uint64(len(rows))
		oldFirst, expireThrough := uint64(1), uint64(0)
		if oldRewards > MinerEarningsRetention {
			oldFirst = oldRewards - MinerEarningsRetention + 1
		}
		if state.Rewards > MinerEarningsRetention {
			expireThrough = state.Rewards - MinerEarningsRetention
		}
		for seq := oldFirst; seq <= oldRewards && seq <= expireThrough; seq++ {
			key := minerRowKey("r", miner, seq)
			expired[key] = expiredRow{miner, "r", seq}
			oldKeys = append(oldKeys, key)
		}
		fbReward := "0"
		rewardAddress := ""
		feeAssets := 0
		for i, reward := range rows {
			key := minerAssetKey(miner, reward.AssetID)
			total := totals[key]
			if total == nil {
				total = &MinerAssetEarnings{AssetID: reward.AssetID, BlockProposer: "0", BlockActive: "0", SpotFee: "0", Total: "0"}
				if raw := values[key]; raw != nil {
					if err = json.Unmarshal(raw, total); err != nil {
						return work, err
					}
				}
				totals[key] = total
			}
			amount, _ := canonicalMinerAmount(reward.Amount)
			add := func(field *string) error {
				n, ok := new(big.Int).SetString(*field, 10)
				if !ok || n.Sign() < 0 || n.String() != *field {
					return fmt.Errorf("invalid stored miner earnings total")
				}
				*field = n.Add(n, amount).String()
				return nil
			}
			switch reward.Kind {
			case "BLOCK_PROPOSER":
				if err = add(&total.BlockProposer); err != nil {
					return work, err
				}
				fbReward = reward.Amount
				rewardAddress = reward.RewardAddress
			case "BLOCK_ACTIVE":
				if err = add(&total.BlockActive); err != nil {
					return work, err
				}
			case "SPOT_FEE":
				if err = add(&total.SpotFee); err != nil {
					return work, err
				}
				feeAssets++
				if rewardAddress == "" {
					rewardAddress = reward.RewardAddress
				}
			}
			if err = add(&total.Total); err != nil {
				return work, err
			}
			seq := oldRewards + uint64(i) + 1
			if state.Rewards > MinerEarningsRetention && seq <= state.Rewards-MinerEarningsRetention {
				state.RewardPrunedHeight = block.Header.Height
				continue
			}
			row := MinerRewardRow{strconv.FormatUint(block.Header.Height, 10), block.BlockHash, reward.Kind, reward.AssetID, reward.Amount, reward.RewardAddress}
			rowKey := minerRowKey("r", miner, seq)
			if err = minerSetJSON(batch, rowKey, row, &work); err != nil {
				return work, err
			}
			if err = batch.Set(minerHeightKey(miner, block.Header.Height, seq), rowKey); err != nil {
				return work, err
			}
			work.Writes++
		}
		if miner == projection.Proposer {
			state.Produced++
			if state.Produced > MinerEarningsRetention {
				seq := state.Produced - MinerEarningsRetention
				key := minerRowKey("b", miner, seq)
				expired[key] = expiredRow{miner, "b", seq}
				oldKeys = append(oldKeys, key)
			}
			row := MinerProducedBlock{strconv.FormatUint(block.Header.Height, 10), block.BlockHash, fbReward, rewardAddress, strconv.Itoa(feeAssets)}
			if err = minerSetJSON(batch, minerRowKey("b", miner, state.Produced), row, &work); err != nil {
				return work, err
			}
		}
	}
	oldValues := map[string][]byte{}
	if len(oldKeys) > 0 {
		oldValues, err = minerReadMany(idb.db, oldKeys, &work)
		if err != nil {
			return work, err
		}
	}
	for _, key := range oldKeys {
		ex := expired[key]
		raw := oldValues[key]
		if raw == nil {
			return work, fmt.Errorf("missing retained miner earnings row")
		}
		var old struct {
			Height string `json:"height"`
		}
		if err = json.Unmarshal(raw, &old); err != nil {
			return work, err
		}
		height, err := strconv.ParseUint(old.Height, 10, 64)
		if err != nil {
			return work, err
		}
		if ex.kind == "r" {
			states[ex.miner].RewardPrunedHeight = max(states[ex.miner].RewardPrunedHeight, height)
			if err = batch.Delete(minerHeightKey(ex.miner, height, ex.seq)); err != nil {
				return work, err
			}
			work.Writes++
		} else {
			states[ex.miner].BlockPrunedHeight = max(states[ex.miner].BlockPrunedHeight, height)
		}
		if err = batch.Delete(key); err != nil {
			return work, err
		}
		work.Writes++
		work.Evictions++
	}
	assetKeys := make([]string, 0, len(totals))
	for key := range totals {
		assetKeys = append(assetKeys, key)
	}
	sort.Strings(assetKeys)
	work.Assets = len(assetKeys)
	for _, key := range assetKeys {
		if err = minerSetJSON(batch, key, totals[key], &work); err != nil {
			return work, err
		}
	}
	for _, miner := range miners {
		if err = minerSetJSON(batch, minerStateKey(miner), states[miner], &work); err != nil {
			return work, err
		}
	}
	return work, minerSetJSON(batch, minerEarningsMetadataKey, meta, &work)
}

func (idb *IndexDB) GetMinerEarningsPage(ctx context.Context, miner, view, heightText, cursor string, limit int) (*MinerEarningsPage, error) {
	return idb.getMinerEarningsPage(ctx, miner, view, heightText, cursor, limit, &MinerEarningsQueryWork{})
}

func (idb *IndexDB) getMinerEarningsPage(ctx context.Context, miner, view, heightText, cursor string, limit int, queryWork *MinerEarningsQueryWork) (*MinerEarningsPage, error) {
	if !minerlifecycle.ValidAddress(miner) || limit < 1 || limit > MinerEarningsPageMaximum || (view != "summary" && view != "blocks" && view != "rewards") {
		return nil, ErrInvalidMinerEarningsQuery
	}
	height := uint64(0)
	var err error
	if heightText != "" {
		height, err = strconv.ParseUint(heightText, 10, 64)
		if err != nil || height == 0 || strconv.FormatUint(height, 10) != heightText || view != "rewards" {
			return nil, ErrInvalidMinerEarningsQuery
		}
	}
	if len(cursor) > 2048 {
		return nil, ErrInvalidMinerEarningsCursor
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	snapshot := idb.db.NewSnapshot()
	defer snapshot.Close()
	get := func(key string) ([]byte, error) {
		queryWork.PointReads++
		raw, closer, err := snapshot.Get([]byte(key))
		if err != nil {
			return nil, err
		}
		defer closer.Close()
		return append([]byte(nil), raw...), nil
	}
	raw, err := get(minerEarningsMetadataKey)
	if err != nil {
		return nil, ErrMinerEarningsUnavailable
	}
	var meta minerEarningsMetadata
	if json.Unmarshal(raw, &meta) != nil || meta.Version != 1 || meta.Generation == "" || meta.FirstHeight == 0 || meta.IndexedHeight < meta.FirstHeight {
		return nil, ErrMinerEarningsUnavailable
	}
	idb.mu.RLock()
	source := idb.holderSource
	idb.mu.RUnlock()
	if meta.SourceNode != source {
		return nil, ErrMinerEarningsUnavailable
	}
	state := minerEarningsState{}
	if raw, err = get(minerStateKey(miner)); err == nil {
		if err = json.Unmarshal(raw, &state); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, pebble.ErrNotFound) {
		return nil, err
	}
	pruned := state.RewardPrunedHeight
	if view == "blocks" {
		pruned = state.BlockPrunedHeight
	}
	page := &MinerEarningsPage{SchemaVersion: 1, Generation: meta.Generation, SourceNode: meta.SourceNode, Address: miner, FirstHeight: strconv.FormatUint(meta.FirstHeight, 10), IndexedHeight: strconv.FormatUint(meta.IndexedHeight, 10), IndexedBlockID: meta.BlockID, Partial: meta.FirstHeight > 1 || meta.MissingBlocks > 0, MissingBlocks: strconv.FormatUint(meta.MissingBlocks, 10), ProducedBlocks: strconv.FormatUint(state.Produced, 10), RetentionLimit: MinerEarningsRetention, DetailAvailable: true, DetailPruned: pruned > 0, RetainedFromHeight: strconv.FormatUint(pruned, 10), Items: []json.RawMessage{}}
	page.FB = MinerAssetEarnings{AssetID: assetid.FB, BlockProposer: "0", BlockActive: "0", SpotFee: "0", Total: "0"}
	if raw, err = get(minerAssetKey(miner, assetid.FB)); err == nil {
		if err = json.Unmarshal(raw, &page.FB); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, pebble.ErrNotFound) {
		return nil, err
	}
	retainedKind, retainedSeq := "r", state.Rewards
	if view == "blocks" {
		retainedKind, retainedSeq = "b", state.Produced
	}
	page.RetainedFromHeight = "0"
	if retainedSeq > 0 {
		firstSeq := uint64(1)
		if retainedSeq > MinerEarningsRetention {
			firstSeq = retainedSeq - MinerEarningsRetention + 1
		}
		raw, err = get(minerRowKey(retainedKind, miner, firstSeq))
		if err != nil {
			return nil, ErrMinerEarningsUnavailable
		}
		var first struct {
			Height string `json:"height"`
		}
		if json.Unmarshal(raw, &first) != nil {
			return nil, ErrMinerEarningsUnavailable
		}
		page.RetainedFromHeight = first.Height
	}
	if heightText != "" {
		page.DetailAvailable = height >= meta.FirstHeight && height <= meta.IndexedHeight && (pruned == 0 || height > pruned)
		if page.DetailAvailable && meta.MissingBlocks > 0 {
			page.DetailAvailable = meta.GapTracking && height > meta.UnknownThrough
			if page.DetailAvailable {
				start, _, err := intervalAt(snapshot, minerMissingPrefix, height)
				if err != nil {
					return nil, err
				}
				page.DetailAvailable = start == 0
			}
		}
		page.DetailPruned = pruned > 0 && height <= pruned
	}
	prefix := minerAssetPrefix(miner)
	if view == "blocks" {
		prefix = minerRowPrefix("b", miner)
	} else if view == "rewards" {
		prefix = minerRowPrefix("r", miner)
		if heightText != "" {
			prefix = minerHeightPrefix(miner, height)
		}
	}
	start := prefix
	if cursor != "" {
		var c minerEarningsCursor
		data, e := base64.RawURLEncoding.DecodeString(cursor)
		if e != nil || json.Unmarshal(data, &c) != nil || c.Generation != meta.Generation || c.Miner != miner || c.View != view || c.Height != heightText || c.Last == "" || len(c.Last) > 1024 || strings.ContainsAny(c.Last, "/\x00") {
			return nil, ErrInvalidMinerEarningsCursor
		}
		start = prefix + c.Last
		if _, e = get(start); e != nil {
			return nil, ErrInvalidMinerEarningsCursor
		}
		start += "\x00"
	}
	iter, err := snapshot.NewIter(&pebble.IterOptions{LowerBound: []byte(prefix), UpperBound: prefixUpperBound([]byte(prefix))})
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	last := ""
	rowKeys := []string{}
	for ok := iter.SeekGE([]byte(start)); ok; ok = iter.Next() {
		queryWork.Scanned++
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if len(page.Items) == limit {
			page.HasMore = true
			break
		}
		if heightText != "" {
			rowKeys = append(rowKeys, string(iter.Value()))
			page.Items = append(page.Items, nil)
		} else {
			page.Items = append(page.Items, append(json.RawMessage(nil), iter.Value()...))
		}
		last = string(iter.Key())[len(prefix):]
	}
	if err = iter.Error(); err != nil {
		return nil, err
	}
	if len(rowKeys) > 0 {
		ordered := append([]string(nil), rowKeys...)
		var work MinerEarningsWork
		rows, err := minerReadMany(snapshot, rowKeys, &work)
		queryWork.Batches += work.ReadBatches
		queryWork.BatchedReads += work.Reads
		if err != nil {
			return nil, err
		}
		for i, key := range ordered {
			if rows[key] == nil {
				return nil, ErrMinerEarningsUnavailable
			}
			page.Items[i] = rows[key]
		}
	}
	if page.HasMore {
		raw, _ := json.Marshal(minerEarningsCursor{meta.Generation, miner, view, heightText, last})
		page.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	idb.mu.RLock()
	unchanged := idb.holderSource == source
	idb.mu.RUnlock()
	if !unchanged {
		return nil, ErrMinerEarningsUnavailable
	}
	return page, nil
}

func canonicalNonNegMinerAmount(value string) bool {
	if value == "0" {
		return true
	}
	_, ok := canonicalMinerAmount(value)
	return ok
}

                                                                           
                                                                                
func (idb *IndexDB) GetMinerFBEarningsBatch(ctx context.Context, miners []string) (*MinerFBEarningsBatch, error) {
	return idb.getMinerFBEarningsBatch(ctx, miners, &MinerEarningsQueryWork{})
}

func (idb *IndexDB) getMinerFBEarningsBatch(ctx context.Context, miners []string, queryWork *MinerEarningsQueryWork) (*MinerFBEarningsBatch, error) {
	if len(miners) > minerlifecycle.MaxListLimit {
		return nil, ErrInvalidMinerEarningsQuery
	}
	unique := make([]string, 0, len(miners))
	seen := make(map[string]struct{}, len(miners))
	for _, m := range miners {
		if !minerlifecycle.ValidAddress(m) {
			return nil, ErrInvalidMinerEarningsQuery
		}
		if _, ok := seen[m]; !ok {
			seen[m] = struct{}{}
			unique = append(unique, m)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snapshot := idb.db.NewSnapshot()
	defer snapshot.Close()
	queryWork.PointReads++
	raw, closer, err := snapshot.Get([]byte(minerEarningsMetadataKey))
	if err != nil {
		return nil, ErrMinerEarningsUnavailable
	}
	metaBytes := append([]byte(nil), raw...)
	_ = closer.Close()
	var meta minerEarningsMetadata
	if json.Unmarshal(metaBytes, &meta) != nil || meta.Version != 1 || meta.Generation == "" || meta.FirstHeight == 0 || meta.IndexedHeight < meta.FirstHeight {
		return nil, ErrMinerEarningsUnavailable
	}
	source := idb.HolderSource()
	if meta.SourceNode != source {
		return nil, ErrMinerEarningsUnavailable
	}
	totals := make(map[string]string, len(unique))
	if len(unique) > 0 {
		wanted := make([]string, len(unique))
		for i, m := range unique {
			wanted[i] = minerAssetKey(m, assetid.FB)
		}
		var readWork MinerEarningsWork
		rows, readErr := minerReadMany(snapshot, wanted, &readWork)
		queryWork.Batches += readWork.ReadBatches
		queryWork.BatchedReads += readWork.Reads
		if readErr != nil {
			return nil, readErr
		}
		for _, m := range unique {
			key := minerAssetKey(m, assetid.FB)
			if val, ok := rows[key]; ok {
				var ae MinerAssetEarnings
				if json.Unmarshal(val, &ae) != nil || ae.AssetID != assetid.FB || !canonicalNonNegMinerAmount(ae.Total) {
					return nil, ErrMinerEarningsUnavailable
				}
				totals[m] = ae.Total
			} else {
				totals[m] = "0"
			}
		}
	}
	if idb.HolderSource() != source {
		return nil, ErrMinerEarningsUnavailable
	}
	return &MinerFBEarningsBatch{
		Generation:     meta.Generation,
		SourceNode:     meta.SourceNode,
		FirstHeight:    strconv.FormatUint(meta.FirstHeight, 10),
		IndexedHeight:  strconv.FormatUint(meta.IndexedHeight, 10),
		IndexedBlockID: meta.BlockID,
		Partial:        meta.FirstHeight > 1 || meta.MissingBlocks > 0,
		MissingBlocks:  strconv.FormatUint(meta.MissingBlocks, 10),
		Totals:         totals,
	}, nil
}
