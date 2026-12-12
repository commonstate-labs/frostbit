package indexdb

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"dex/keys"
	"dex/pb"

	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/proto"
)

const (
	holderNamespace           = "holder_v1_"
	holderMetadataKey         = holderNamespace + "metadata"
	holderRowsPrefix          = holderNamespace + "row_"
	HolderPageDefault         = 50
	HolderPageMaximum         = 200
	HolderBaselinePageMaximum = 1000
	HolderProjectionVersion   = 1
)

var (
	ErrHoldersNotReady         = errors.New("token holders are not ready")
	ErrInvalidHolderQuery      = errors.New("invalid token holder query")
	ErrInvalidHolderCursor     = errors.New("invalid token holder cursor")
	ErrHolderSchema            = errors.New("unsupported token holder schema")
	ErrInvalidHolderProjection = errors.New("invalid token holder projection")
)

                                                                           
                                                                            
                                                                               
type HolderMetadata struct {
	Version         int    `json:"version"`
	Generation      string `json:"generation"`
	SourceNode      string `json:"source_node"`
	BaselineHeight  uint64 `json:"baseline_height"`
	BaselineBlockID string `json:"baseline_block_id"`
	StateRoot       string `json:"state_root"`
	IndexedHeight   uint64 `json:"indexed_height"`
	BlockID         string `json:"block_id"`
	Phase           string `json:"phase"`                               
	Family          string `json:"family,omitempty"`
	Cursor          string `json:"cursor,omitempty"`
	LastPageDigest  string `json:"last_page_digest,omitempty"`
}

type TokenHolder struct {
	Address               string `json:"address"`
	Balance               string `json:"balance"`
	MinerLockedBalance    string `json:"miner_locked_balance"`
	LiquidLockedBalance   string `json:"liquid_locked_balance"`
	WitnessLockedBalance  string `json:"witness_locked_balance"`
	LeverageLockedBalance string `json:"leverage_locked_balance"`
	OrderFrozenBalance    string `json:"order_frozen_balance"`
	ClaimTotal            string `json:"claim_total"`
	Total                 string `json:"total"`
}

type TokenHoldersPage struct {
	Version        int           `json:"version"`
	AssetID        string        `json:"asset_id"`
	IndexedHeight  uint64        `json:"indexed_height"`
	BaselineHeight uint64        `json:"baseline_height"`
	SourceNode     string        `json:"source_node"`
	Items          []TokenHolder `json:"items"`
	HasMore        bool          `json:"has_more"`
	NextCursor     string        `json:"next_cursor"`
}

type HolderStateItem struct {
	Key         string `json:"key"`
	ValueBase64 string `json:"value_base64"`
}

type HolderStatePage struct {
	ProjectionVersion int               `json:"projection_version"`
	Height            uint64            `json:"height"`
	BlockID           string            `json:"block_id"`
	StateRoot         string            `json:"state_root"`
	Family            string            `json:"family"`
	Items             []HolderStateItem `json:"items"`
	HasMore           bool              `json:"has_more"`
	NextCursor        string            `json:"next_cursor"`
}

type holderCursor struct {
	Generation string `json:"g"`
	AssetID    string `json:"a"`
	Owner      string `json:"o"`
}
type holderIdentity struct{ owner, asset string }
type holderChange struct {
	identity   holderIdentity
	balance    *pb.TokenBalance
	balanceSet bool
	claim      string
	claimSet   bool
}
type holderWork struct{ RowsRead, RowsWritten, RowsScanned int }

func ValidHolderAssetID(value string) bool {
	return validHolderIdentityPart(value)
}
func validHolderIdentityPart(value string) bool {
	if value == "" || len(value) > 256 || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}
func holderAssetPrefix(asset string) string {
	return holderRowsPrefix + hex.EncodeToString([]byte(asset)) + "_"
}
func holderRowKey(asset, owner string) string {
	return holderAssetPrefix(asset) + hex.EncodeToString([]byte(owner))
}

func readHolderMetadata(get func(string) ([]byte, error)) (*HolderMetadata, error) {
	raw, err := get(holderMetadataKey)
	if errors.Is(err, pebble.ErrNotFound) || (err == nil && len(raw) == 0) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var meta HolderMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, fmt.Errorf("decode holder metadata: %w", err)
	}
	if meta.Version != HolderProjectionVersion {
		return nil, ErrHolderSchema
	}
	if len(meta.Generation) != 32 || meta.BaselineHeight == 0 || meta.BaselineBlockID == "" || meta.SourceNode == "" {
		return nil, fmt.Errorf("invalid holder metadata")
	}
	if meta.Phase != "importing" && meta.Phase != "anchoring" && meta.Phase != "ready" {
		return nil, fmt.Errorf("invalid holder phase")
	}
	if meta.Phase == "importing" && meta.Family != "balance" && meta.Family != "claim_total" {
		return nil, fmt.Errorf("invalid holder import family")
	}
	return &meta, nil
}

func (idb *IndexDB) holderGet(key string) ([]byte, error) {
	raw, closer, err := idb.db.Get([]byte(key))
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	return append([]byte(nil), raw...), nil
}
func (idb *IndexDB) GetHolderBootstrapState() (*HolderMetadata, error) {
	return readHolderMetadata(idb.holderGet)
}

                                                                              
                                                                         
func (idb *IndexDB) BindHolderSource(source string) {
	idb.mu.Lock()
	idb.holderSource = source
	idb.mu.Unlock()
}

                                                                       
func (idb *IndexDB) HolderSource() string {
	idb.mu.RLock()
	defer idb.mu.RUnlock()
	return idb.holderSource
}
func setHolderMetadata(batch *IndexBatch, meta *HolderMetadata) error {
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return batch.SetBytes(holderMetadataKey, raw)
}

                                                                             
                                                                        
func (idb *IndexDB) ResetTokenHolders() error {
	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	return idb.db.DeleteRange([]byte(holderNamespace), prefixUpperBound([]byte(holderNamespace)), pebble.NoSync)
}

func validateHolderStatePage(page *HolderStatePage) error {
	if page == nil || page.ProjectionVersion != HolderProjectionVersion || page.Height == 0 || page.BlockID == "" || len(page.BlockID) > 512 || len(page.StateRoot) != 66 || !strings.HasPrefix(page.StateRoot, "0x") {
		return fmt.Errorf("invalid holder checkpoint identity")
	}
	if _, err := hex.DecodeString(page.StateRoot[2:]); err != nil {
		return fmt.Errorf("invalid holder checkpoint root")
	}
	if page.Family != "balance" && page.Family != "claim_total" {
		return fmt.Errorf("invalid holder checkpoint family")
	}
	if len(page.Items) > HolderBaselinePageMaximum || len(page.NextCursor) > 4096 || (page.HasMore && (page.NextCursor == "" || len(page.Items) == 0)) || (!page.HasMore && page.NextCursor != "") {
		return fmt.Errorf("invalid holder checkpoint page bounds")
	}
	return nil
}

func (idb *IndexDB) BeginHolderBaseline(source string, page *HolderStatePage) error {
	if err := validateHolderStatePage(page); err != nil {
		return err
	}
	if page.Family != "balance" || source == "" || len(source) > 512 {
		return fmt.Errorf("invalid initial holder page")
	}
	                                                                          
	if _, err := holderChangesForPage(page); err != nil {
		return err
	}
	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	syncHeight, err := idb.GetSyncHeight()
	if err != nil {
		return err
	}
	if page.Height < syncHeight {
		history, err := idb.GetHistoryMetadata()
		if err != nil {
			return err
		}
		if history != nil && (page.Height < history.LastGapEnd || page.Height+1 < history.BaseHeight) {
			return fmt.Errorf("holder checkpoint %d precedes retained contiguous history", page.Height)
		}
		hash, err := idb.holderAnchorHash(page.Height)
		if err != nil {
			return err
		}
		if hash == "" || hash != page.BlockID {
			return fmt.Errorf("holder checkpoint %d does not match indexed history", page.Height)
		}
	}
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return err
	}
	meta := &HolderMetadata{Version: HolderProjectionVersion, Generation: hex.EncodeToString(entropy[:]), SourceNode: source, BaselineHeight: page.Height, BaselineBlockID: page.BlockID, StateRoot: page.StateRoot, IndexedHeight: page.Height, BlockID: page.BlockID, Phase: "importing", Family: "balance"}
	batch := idb.NewBatch()
	defer batch.Close()
	if err := batch.batch.DeleteRange([]byte(holderNamespace), prefixUpperBound([]byte(holderNamespace)), pebble.NoSync); err != nil {
		return err
	}
	if err := setHolderMetadata(batch, meta); err != nil {
		return err
	}
	return batch.Commit()
}

func (idb *IndexDB) ImportHolderBaselinePage(source, requestedCursor string, page *HolderStatePage) error {
	if err := validateHolderStatePage(page); err != nil {
		return err
	}
	changes, err := holderChangesForPage(page)
	if err != nil {
		return err
	}
	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	meta, err := idb.GetHolderBootstrapState()
	if err != nil {
		return err
	}
	pageRaw, _ := json.Marshal(struct {
		Source, Cursor string
		Page           *HolderStatePage
	}{source, requestedCursor, page})
	digest := sha256.Sum256(pageRaw)
	digestText := hex.EncodeToString(digest[:])
	if meta != nil && meta.LastPageDigest == digestText {
		return nil
	}
	if meta == nil || meta.Phase != "importing" || meta.SourceNode != source || meta.Family != page.Family || meta.Cursor != requestedCursor || meta.BaselineHeight != page.Height || meta.BaselineBlockID != page.BlockID || meta.StateRoot != page.StateRoot {
		return fmt.Errorf("holder checkpoint page does not match staging context")
	}
	if page.HasMore && page.NextCursor == requestedCursor {
		return fmt.Errorf("holder checkpoint cursor did not advance")
	}
	batch := idb.NewBatch()
	defer batch.Close()
	if _, err := idb.applyHolderChanges(batch, changes); err != nil {
		return err
	}
	meta.Cursor = page.NextCursor
	meta.LastPageDigest = digestText
	if !page.HasMore {
		if meta.Family == "balance" {
			meta.Family = "claim_total"
			meta.Cursor = ""
		} else {
			meta.Phase = "anchoring"
			meta.Family = ""
			meta.Cursor = ""
		}
	}
	if err := setHolderMetadata(batch, meta); err != nil {
		return err
	}
	return batch.Commit()
}

func (idb *IndexDB) holderAnchorHash(height uint64) (string, error) {
	hash, err := idb.GetBlockHash(height)
	if err != nil || hash != "" {
		return hash, err
	}
	                                                                     
	                                                                        
	return idb.Get(gapKey(gapParentPrefix, height))
}

func (idb *IndexDB) ConfirmHolderBaseline() error {
	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	meta, err := idb.GetHolderBootstrapState()
	if err != nil || meta == nil {
		return err
	}
	if meta.Phase != "anchoring" {
		return nil
	}
	height, err := idb.GetSyncHeight()
	if err != nil {
		return err
	}
	if height < meta.BaselineHeight {
		return nil
	}
	hash, err := idb.holderAnchorHash(meta.BaselineHeight)
	if err != nil {
		return err
	}
	if hash == "" {
		return idb.db.DeleteRange([]byte(holderNamespace), prefixUpperBound([]byte(holderNamespace)), pebble.NoSync)
	}
	if hash != meta.BaselineBlockID {
		if err := idb.db.DeleteRange([]byte(holderNamespace), prefixUpperBound([]byte(holderNamespace)), pebble.NoSync); err != nil {
			return err
		}
		return fmt.Errorf("%w: holder checkpoint anchor conflicts with indexed block", ErrInvalidHolderProjection)
	}
	meta.Phase = "ready"
	batch := idb.NewBatch()
	defer batch.Close()
	if err := setHolderMetadata(batch, meta); err != nil {
		return err
	}
	return batch.Commit()
}

func holderChangesForPage(page *HolderStatePage) (map[holderIdentity]*holderChange, error) {
	changes := make(map[holderIdentity]*holderChange, len(page.Items))
	seen := make(map[string]struct{}, len(page.Items))
	for _, item := range page.Items {
		if len(item.Key) > 1024 || len(item.ValueBase64) > 16384 {
			return nil, fmt.Errorf("oversized holder checkpoint record")
		}
		if _, ok := seen[item.Key]; ok {
			return nil, fmt.Errorf("duplicate holder checkpoint key")
		}
		seen[item.Key] = struct{}{}
		value, err := base64.StdEncoding.DecodeString(item.ValueBase64)
		if err != nil {
			return nil, fmt.Errorf("invalid holder checkpoint encoding")
		}
		if (page.Family == "balance" && !strings.HasPrefix(item.Key, keys.KeyBalanceFamilyPrefix())) || (page.Family == "claim_total" && !strings.HasPrefix(item.Key, keys.KeyAssetClaimTotalFamilyPrefix())) {
			return nil, fmt.Errorf("holder checkpoint key outside requested family")
		}
		if err := collectHolderChange(changes, item.Key, value, false); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

func parseHolderStateIdentity(key, prefix string) (holderIdentity, error) {
	if !strings.HasPrefix(key, prefix) {
		return holderIdentity{}, fmt.Errorf("invalid holder key family")
	}
	rest := strings.TrimPrefix(key, prefix)
	end := -1
	if strings.HasPrefix(rest, "0x") && len(rest) > 43 && rest[42] == '_' {
		if _, err := hex.DecodeString(rest[2:42]); err == nil {
			end = 42
		}
	}
	if end < 0 && strings.HasPrefix(rest, "__") {
		if close := strings.Index(rest[2:], "__"); close >= 0 {
			boundary := close + 4
			if boundary < len(rest) && rest[boundary] == '_' {
				end = boundary
			}
		}
	}
	                                                                             
	if end < 0 && !strings.HasPrefix(rest, "0x") && !strings.HasPrefix(rest, "__") {
		                                                                  
		                                                               
		if strings.Count(rest, "_") != 1 {
			return holderIdentity{}, fmt.Errorf("ambiguous holder identity key")
		}
		end = strings.IndexByte(rest, '_')
	}
	if end <= 0 || end >= len(rest)-1 {
		return holderIdentity{}, fmt.Errorf("invalid holder identity key %q", key)
	}
	id := holderIdentity{owner: rest[:end], asset: rest[end+1:]}
	if !validHolderIdentityPart(id.owner) || !ValidHolderAssetID(id.asset) {
		return holderIdentity{}, fmt.Errorf("invalid holder identity")
	}
	return id, nil
}

func collectHolderChange(changes map[holderIdentity]*holderChange, key string, value []byte, del bool) error {
	isBalance := strings.HasPrefix(key, keys.KeyBalanceFamilyPrefix())
	prefix := keys.KeyAssetClaimTotalFamilyPrefix()
	if isBalance {
		prefix = keys.KeyBalanceFamilyPrefix()
	}
	var id holderIdentity
	var balance *pb.TokenBalance
	var claim string
	var err error
	if isBalance && !del {
		var record pb.TokenBalanceRecord
		if len(value) > 12288 || proto.Unmarshal(value, &record) != nil || record.Balance == nil || !validHolderIdentityPart(record.Address) || !ValidHolderAssetID(record.Token) || keys.KeyBalance(record.Address, record.Token) != key {
			return fmt.Errorf("invalid holder balance record")
		}
		id = holderIdentity{record.Address, record.Token}
		parsed, parseErr := parseHolderStateIdentity(key, prefix)
		if parseErr != nil || parsed != id {
			return fmt.Errorf("non-reversible holder balance identity")
		}
		balance = record.Balance
	} else {
		id, err = parseHolderStateIdentity(key, prefix)
		if err != nil {
			return err
		}
	}
	if !isBalance && !del {
		claim, err = holderAmount(string(value), false)
		if err != nil {
			return err
		}
	}
	change := changes[id]
	if change == nil {
		change = &holderChange{identity: id}
		changes[id] = change
	}
	if isBalance {
		if change.balanceSet {
			return fmt.Errorf("duplicate holder balance mutation")
		}
		change.balanceSet = true
		change.balance = balance
	} else {
		if change.claimSet {
			return fmt.Errorf("duplicate holder claim mutation")
		}
		change.claimSet = true
		change.claim = claim
	}
	return nil
}

func holderAmount(raw string, emptyZero bool) (string, error) {
	if raw == "" && emptyZero {
		return "0", nil
	}
	if raw == "" || len(raw) > 256 {
		return "", fmt.Errorf("invalid holder amount length")
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return "", fmt.Errorf("invalid holder amount")
		}
	}
	n, ok := new(big.Int).SetString(raw, 10)
	if !ok {
		return "", fmt.Errorf("invalid holder amount")
	}
	return n.String(), nil
}
func normalizeHolder(row *TokenHolder) error {
	fields := []*string{&row.Balance, &row.MinerLockedBalance, &row.LiquidLockedBalance, &row.WitnessLockedBalance, &row.LeverageLockedBalance, &row.OrderFrozenBalance, &row.ClaimTotal}
	total := new(big.Int)
	for _, field := range fields {
		normalized, err := holderAmount(*field, true)
		if err != nil {
			return err
		}
		*field = normalized
		n, _ := new(big.Int).SetString(normalized, 10)
		total.Add(total, n)
	}
	row.Total = total.String()
	if len(row.Total) > 256 {
		return fmt.Errorf("holder total exceeds supported amount length")
	}
	return nil
}

                                                                          
                                                                             
                                                                           
                                                                           
func (idb *IndexDB) applyHolderChanges(batch *IndexBatch, changes map[holderIdentity]*holderChange) (holderWork, error) {
	stats := holderWork{}
	if len(changes) == 0 {
		return stats, nil
	}
	ordered := make([]holderIdentity, 0, len(changes))
	for id := range changes {
		ordered = append(ordered, id)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].asset == ordered[j].asset {
			return ordered[i].owner < ordered[j].owner
		}
		return ordered[i].asset < ordered[j].asset
	})
	snapshot := idb.db.NewSnapshot()
	defer snapshot.Close()
	iter, err := snapshot.NewIter(&pebble.IterOptions{LowerBound: []byte(holderRowsPrefix), UpperBound: prefixUpperBound([]byte(holderRowsPrefix))})
	if err != nil {
		return stats, err
	}
	defer iter.Close()
	for _, id := range ordered {
		key := holderRowKey(id.asset, id.owner)
		var raw []byte
		if iter.SeekGE([]byte(key)) && string(iter.Key()) == key {
			raw = iter.Value()
		}
		if err := iter.Error(); err != nil {
			return stats, err
		}
		stats.RowsRead++
		row := TokenHolder{Address: id.owner}
		if len(raw) > 0 {
			if json.Unmarshal(raw, &row) != nil || row.Address != id.owner {
				return stats, fmt.Errorf("corrupt holder row")
			}
		}
		change := changes[id]
		if change.balanceSet {
			b := change.balance
			if b == nil {
				b = &pb.TokenBalance{}
			}
			row.Balance = b.Balance
			row.MinerLockedBalance = b.MinerLockedBalance
			row.LiquidLockedBalance = b.LiquidLockedBalance
			row.WitnessLockedBalance = b.WitnessLockedBalance
			row.LeverageLockedBalance = b.LeverageLockedBalance
			row.OrderFrozenBalance = b.OrderFrozenBalance
		}
		if change.claimSet {
			row.ClaimTotal = change.claim
		}
		if err := normalizeHolder(&row); err != nil {
			return stats, err
		}
		if row.Total == "0" {
			err = batch.Delete(key)
		} else {
			var encoded []byte
			encoded, err = json.Marshal(&row)
			if err == nil {
				err = batch.SetBytes(key, encoded)
			}
		}
		if err != nil {
			return stats, err
		}
		stats.RowsWritten++
	}
	return stats, nil
}

func (idb *IndexDB) applyHolderBlock(batch *IndexBatch, block *pb.Block, model *pb.BlockReadModel) (holderWork, error) {
	stats := holderWork{}
	meta, err := idb.GetHolderBootstrapState()
	if err != nil {
		return stats, err
	}
	if meta == nil {
		return stats, nil
	}
	h := block.Header.Height
	if batch.gapStart != 0 && meta.IndexedHeight < h-1 {
		return stats, batch.batch.DeleteRange([]byte(holderNamespace), prefixUpperBound([]byte(holderNamespace)), nil)
	}
	if meta.Phase == "importing" {
		return stats, nil
	}
	if h < meta.BaselineHeight {
		return stats, nil
	}
	if h == meta.BaselineHeight {
		if block.BlockHash != meta.BaselineBlockID {
			return stats, fmt.Errorf("holder baseline block mismatch")
		}
		if meta.Phase == "anchoring" {
			meta.Phase = "ready"
			return stats, setHolderMetadata(batch, meta)
		}
		return stats, nil
	}
	if meta.Phase == "anchoring" && batch.gapStart != 0 && h == meta.BaselineHeight+1 && block.Header.PrevBlockHash == meta.BaselineBlockID {
		meta.Phase = "ready"
	}
	if meta.Phase == "anchoring" || h <= meta.IndexedHeight || h > meta.IndexedHeight+1 {
		                                                                   
		                                                                     
		return stats, nil
	}
	if meta.Phase != "ready" || h != meta.IndexedHeight+1 || block.Header.PrevBlockHash != meta.BlockID {
		return stats, fmt.Errorf("non-contiguous holder projection")
	}
	if model == nil {
		return stats, fmt.Errorf("missing holder projection")
	}
	changes := make(map[holderIdentity]*holderChange)
	marker := false
	for _, mutation := range model.Mutations {
		if mutation.Key == keys.KeyHolderProjectionVersion() {
			if marker || mutation.Op != pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT || string(mutation.Value) != "1" || mutation.Retention != pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT {
				return stats, fmt.Errorf("invalid holder projection marker")
			}
			marker = true
			continue
		}
		if !isHolderStateKey(mutation.Key) {
			continue
		}
		if mutation.Retention != pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT {
			return stats, fmt.Errorf("holder state must be CURRENT")
		}
		if err := collectHolderChange(changes, mutation.Key, mutation.Value, mutation.Op == pb.ReadModelMutationOp_READ_MODEL_MUTATION_DELETE); err != nil {
			return stats, err
		}
	}
	if !marker {
		return stats, fmt.Errorf("missing holder projection version")
	}
	stats, err = idb.applyHolderChanges(batch, changes)
	if err != nil {
		return stats, err
	}
	meta.IndexedHeight = h
	meta.BlockID = block.BlockHash
	return stats, setHolderMetadata(batch, meta)
}

                                                                             
                                                                         
func (idb *IndexDB) IndexHolderCatchupBlock(block *pb.Block, model *pb.BlockReadModel) error {
	if block.GetHeader() == nil || model == nil {
		return ErrInvalidHolderProjection
	}
	if err := validateBlockReadModel(block, model); err != nil {
		return err
	}
	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	h := block.Header.Height
	hash, err := idb.GetBlockHash(h)
	if err != nil {
		return err
	}
	if hash == "" || hash != block.BlockHash {
		return fmt.Errorf("%w: holder replay canonical hash mismatch at %d", ErrInvalidHolderProjection, h)
	}
	                                                                      
	                                                                       
	raw, err := idb.Get(KeyHeightManifest(h))
	if err != nil {
		return err
	}
	var stored struct {
		Digest string `json:"read_model_digest"`
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil || stored.Digest != readModelDigestHex(model) {
		return fmt.Errorf("%w: holder replay read model mismatch at %d", ErrInvalidHolderProjection, h)
	}
	meta, err := idb.GetHolderBootstrapState()
	if err != nil {
		return err
	}
	if meta == nil || meta.Phase != "ready" || h != meta.IndexedHeight+1 || meta.BlockID != block.Header.PrevBlockHash {
		return fmt.Errorf("%w: non-contiguous holder replay at %d", ErrInvalidHolderProjection, h)
	}
	batch := idb.NewBatch()
	defer batch.Close()
	if _, err = idb.applyHolderBlock(batch, block, model); err != nil {
		return fmt.Errorf("%w at height %d: %w", ErrInvalidHolderProjection, h, err)
	}
	return batch.Commit()
}

func isHolderStateKey(key string) bool {
	return strings.HasPrefix(key, keys.KeyBalanceFamilyPrefix()) || strings.HasPrefix(key, keys.KeyAssetClaimTotalFamilyPrefix())
}

func (idb *IndexDB) GetTokenHoldersPage(ctx context.Context, asset, cursor string, limit int) (*TokenHoldersPage, error) {
	page, _, err := idb.tokenHoldersPage(ctx, asset, cursor, limit)
	return page, err
}
func (idb *IndexDB) tokenHoldersPage(ctx context.Context, asset, cursor string, limit int) (*TokenHoldersPage, holderWork, error) {
	stats := holderWork{}
	if !ValidHolderAssetID(asset) || limit < 1 || limit > HolderPageMaximum {
		return nil, stats, ErrInvalidHolderQuery
	}
	if len(cursor) > 2048 {
		return nil, stats, ErrInvalidHolderCursor
	}
	if err := ctx.Err(); err != nil {
		return nil, stats, err
	}
	snapshot := idb.db.NewSnapshot()
	defer snapshot.Close()
	get := func(key string) ([]byte, error) {
		raw, closer, err := snapshot.Get([]byte(key))
		if err != nil {
			return nil, err
		}
		defer closer.Close()
		return append([]byte(nil), raw...), nil
	}
	meta, err := readHolderMetadata(get)
	if err != nil {
		return nil, stats, err
	}
	if meta == nil || meta.Phase != "ready" {
		return nil, stats, ErrHoldersNotReady
	}
	idb.mu.RLock()
	source := idb.holderSource
	idb.mu.RUnlock()
	if source != "" && meta.SourceNode != source {
		return nil, stats, ErrHoldersNotReady
	}
	var after string
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return nil, stats, ErrInvalidHolderCursor
		}
		var c holderCursor
		if json.Unmarshal(raw, &c) != nil || c.Generation != meta.Generation || c.AssetID != asset || !validHolderIdentityPart(c.Owner) {
			return nil, stats, ErrInvalidHolderCursor
		}
		after = holderRowKey(asset, c.Owner)
	}
	prefix := holderAssetPrefix(asset)
	iter, err := snapshot.NewIter(&pebble.IterOptions{LowerBound: []byte(prefix), UpperBound: prefixUpperBound([]byte(prefix))})
	if err != nil {
		return nil, stats, err
	}
	defer iter.Close()
	page := &TokenHoldersPage{Version: HolderProjectionVersion, AssetID: asset, IndexedHeight: meta.IndexedHeight, BaselineHeight: meta.BaselineHeight, SourceNode: meta.SourceNode, Items: make([]TokenHolder, 0, limit)}
	seek := prefix
	if after != "" {
		seek = after
	}
	valid := iter.SeekGE([]byte(seek))
	if valid && after != "" && string(iter.Key()) == after {
		valid = iter.Next()
	}
	for ; valid; valid = iter.Next() {
		if err := ctx.Err(); err != nil {
			return nil, stats, err
		}
		stats.RowsScanned++
		if len(page.Items) == limit {
			page.HasMore = true
			break
		}
		var row TokenHolder
		if json.Unmarshal(iter.Value(), &row) != nil || holderRowKey(asset, row.Address) != string(iter.Key()) || !validHolderIdentityPart(row.Address) {
			return nil, stats, fmt.Errorf("corrupt holder row")
		}
		savedTotal := row.Total
		if err := normalizeHolder(&row); err != nil || row.Total != savedTotal || row.Total == "0" {
			return nil, stats, fmt.Errorf("corrupt holder total")
		}
		page.Items = append(page.Items, row)
	}
	if err := iter.Error(); err != nil {
		return nil, stats, err
	}
	if page.HasMore {
		encoded, _ := json.Marshal(holderCursor{meta.Generation, asset, page.Items[len(page.Items)-1].Address})
		page.NextCursor = base64.RawURLEncoding.EncodeToString(encoded)
	}
	return page, stats, nil
}
