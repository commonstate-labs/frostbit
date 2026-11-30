package indexdb

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"dex/pb"
	"github.com/cockroachdb/pebble"
)

                                                                         
                                                                         
                                                                         
                                                                              
                                                          
type SpotDepthBootstrapState struct {
	Source, Phase, Cursor, BlockID, StateRoot string
	BaselineHeight, Height                    uint64
}

func (m *MarketDepth) bootstrapState(r pebble.Reader) (*SpotDepthBootstrapState, error) {
	gen, err := getIndexValue(r, m.ready)
	if err != nil {
		return nil, err
	}
	if gen != "" {
		return &SpotDepthBootstrapState{Phase: "ready"}, nil
	}
	var state SpotDepthBootstrapState
	if err := readDepthJSON(r, m.bootstrap, &state); err != nil {
		return nil, err
	}
	if state.Phase != "" {
		return &state, nil
	}
	hist, err := historyMetadata(r)
	if err != nil {
		return nil, err
	}
	cov, err := readModelCoverage(r)
	if err != nil {
		return nil, err
	}
	if hist != nil && hist.Partial || cov != nil && cov.BaseHeight > 1 {
		return &SpotDepthBootstrapState{Phase: "partial"}, nil
	}
	return nil, nil
}
func (m *MarketDepth) Bootstrap() (*SpotDepthBootstrapState, error) {
	r := m.index.db.NewSnapshot()
	defer r.Close()
	st, err := m.bootstrapState(r)
	if st != nil && st.Phase == "local" {
		return nil, err
	}
	return st, err
}
func (m *MarketDepth) ResetImport(source string) error {
	m.index.writeMu.Lock()
	defer m.index.writeMu.Unlock()
	st, err := m.bootstrapState(m.index.db)
	if err != nil {
		return err
	}
	if st == nil || st.Phase == "ready" || st.Source != source {
		return nil
	}
	return m.index.db.DeleteRange([]byte(m.namespace), prefixUpperBound([]byte(m.namespace)), pebble.NoSync)
}
func (m *MarketDepth) ImportPage(ctx context.Context, source, requestedCursor string, page *HolderStatePage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if page == nil || page.ProjectionVersion != 1 || page.Family != m.checkpointFamily || page.Height == 0 || page.BlockID == "" || len(page.BlockID) > 2048 || len(page.StateRoot) != 66 || !strings.HasPrefix(page.StateRoot, "0x") || len(page.Items) > HolderBaselinePageMaximum || (page.HasMore && (len(page.Items) == 0 || page.NextCursor == "" || requestedCursor == page.NextCursor)) || (!page.HasMore && page.NextCursor != "") || len(page.NextCursor) > 4096 || len(source) > 512 || source == "" {
		return fmt.Errorf("invalid market depth checkpoint page")
	}
	if _, err := hex.DecodeString(page.StateRoot[2:]); err != nil {
		return fmt.Errorf("invalid market depth checkpoint root")
	}
	m.index.writeMu.Lock()
	defer m.index.writeMu.Unlock()
	st, err := m.bootstrapState(m.index.db)
	if err != nil {
		return err
	}
	if st == nil || st.Phase == "ready" {
		return ErrSpotDepthTipChanged
	}
	b := m.index.NewBatch()
	defer b.Close()
	if st.Phase == "partial" {
		if requestedCursor != "" {
			return ErrSpotDepthTipChanged
		}
		hist, err := m.index.GetHistoryMetadata()
		if err != nil {
			return err
		}
		if hist != nil && (page.Height < hist.LastGapEnd || page.Height+1 < hist.BaseHeight) {
			return ErrSpotDepthBaseline
		}
		tip, err := m.index.GetSyncHeight()
		if err != nil {
			return err
		}
		if page.Height <= tip {
			h, err := m.index.GetBlockHash(page.Height)
			if err != nil {
				return err
			}
			if h != "" && h != page.BlockID || h == "" && page.Height == tip {
				return ErrSpotDepthBaseline
			}
		}
		*st = SpotDepthBootstrapState{Source: source, Phase: "importing", Height: page.Height, BaselineHeight: page.Height, BlockID: page.BlockID, StateRoot: page.StateRoot}
	}
	if st.Phase != "importing" || st.Source != source || st.Height != page.Height || st.BlockID != page.BlockID || st.StateRoot != page.StateRoot || st.Cursor != requestedCursor {
		return ErrSpotDepthTipChanged
	}
	d := depthDeltas{}
	seen := make(map[string]struct{}, len(page.Items))
	for _, item := range page.Items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !strings.HasPrefix(item.Key, m.statePrefix) || len(item.ValueBase64) > 2<<20 {
			return fmt.Errorf("invalid checkpoint order")
		}
		raw, err := base64.StdEncoding.DecodeString(item.ValueBase64)
		if err != nil {
			return err
		}
		order, err := m.decodeOrder(raw)
		if err != nil {
			return err
		}
		if !order.open || order.owner == "" || order.id == "" || m.statePrefix+order.id != item.Key {
			return fmt.Errorf("invalid checkpoint open order")
		}
		shadow := m.orderRow + order.id
		if _, ok := seen[shadow]; ok {
			return fmt.Errorf("duplicate checkpoint order")
		}
		seen[shadow] = struct{}{}
		if err := d.setOrder(m.depthLayout, b, shadow, order); err != nil {
			return err
		}
	}
	rowKeys := make([]string, 0, len(seen))
	for k := range seen {
		rowKeys = append(rowKeys, k)
	}
	if err := walkExact(m.index.db, rowKeys, func(_ string, raw []byte) error {
		if len(raw) > 0 {
			return fmt.Errorf("duplicate checkpoint order")
		}
		return nil
	}); err != nil {
		return err
	}
	if err := d.write(m.depthLayout, m.index.db, b, st.Height); err != nil {
		return err
	}
	st.Cursor = page.NextCursor
	if !page.HasMore {
		st.Phase = "catchup"
	}
	if err := setDepthJSON(b, m.bootstrap, st); err != nil {
		return err
	}
	return b.Commit()
}

func (m *MarketDepth) ConfirmBaseline(source string) error {
	m.index.writeMu.Lock()
	defer m.index.writeMu.Unlock()
	st, err := m.bootstrapState(m.index.db)
	if err != nil {
		return err
	}
	if st != nil && st.Phase == "ready" {
		return nil
	}
	if st == nil || st.Phase != "catchup" || st.Source != source {
		return ErrSpotDepthTipChanged
	}
	tip, err := m.index.GetSyncHeight()
	if err != nil {
		return err
	}
	if tip != st.Height {
		return ErrSpotDepthTipChanged
	}
	hash, err := m.index.GetBlockHash(st.Height)
	if err != nil {
		return err
	}
	if hash == "" || hash != st.BlockID {
		return ErrSpotDepthBaseline
	}
	b := m.index.NewBatch()
	defer b.Close()
	if err := m.promote(b, st.BlockID); err != nil {
		return err
	}
	return b.Commit()
}
func (m *MarketDepth) promote(b *IndexBatch, hash string) error {
	if err := b.Set(m.ready, hash); err != nil {
		return err
	}
	return b.Delete(m.bootstrap)
}

                                                                              
func (m *MarketDepth) attachCheckpoint(b *IndexBatch, model *pb.BlockReadModel) error {
	var st SpotDepthBootstrapState
	if err := readDepthJSON(m.index.db, m.bootstrap, &st); err != nil {
		return err
	}
	if st.Phase != "catchup" {
		return nil
	}
	if model.Height == st.Height && model.BlockId == st.BlockID {
		return m.promote(b, st.BlockID)
	}
	if model.Height == st.Height+1 && model.ParentId == st.BlockID {
		if err := m.applyChanges(b, model); err != nil {
			return err
		}
		return m.promote(b, model.BlockId)
	}
	return nil
}
func (m *MarketDepth) ReplayBlock(ctx context.Context, source string, block *pb.Block, model *pb.BlockReadModel) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateBlockReadModel(block, model); err != nil {
		return err
	}
	m.index.writeMu.Lock()
	defer m.index.writeMu.Unlock()
	var st SpotDepthBootstrapState
	if err := readDepthJSON(m.index.db, m.bootstrap, &st); err != nil {
		return err
	}
	if st.Phase != "catchup" || st.Source != source {
		return ErrSpotDepthTipChanged
	}
	if model.Height != st.Height+1 || model.ParentId != st.BlockID {
		return ErrSpotDepthBaseline
	}
	h, err := m.index.GetBlockHash(model.Height)
	if err != nil {
		return err
	}
	if h == "" || h != model.BlockId {
		return ErrSpotDepthBaseline
	}
	raw, err := m.index.Get(KeyHeightManifest(model.Height))
	if err != nil {
		return err
	}
	var stored struct {
		Digest string `json:"read_model_digest"`
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil || stored.Digest != readModelDigestHex(model) {
		return ErrSpotDepthBaseline
	}
	b := m.index.NewBatch()
	defer b.Close()
	if err := m.applyChanges(b, model); err != nil {
		return err
	}
	st.BlockID, st.Height = model.BlockId, model.Height
	tip, err := m.index.GetSyncHeight()
	if err != nil {
		return err
	}
	if st.Height == tip {
		if err := m.promote(b, st.BlockID); err != nil {
			return err
		}
	} else if err := setDepthJSON(b, m.bootstrap, &st); err != nil {
		return err
	}
	return b.Commit()
}
