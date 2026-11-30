                                                                                 
                                                                               
                                                                               
package indexdb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"dex/pb"

	"github.com/cockroachdb/pebble"
)

const depthPriceWidth = 34                                                     

var (
	ErrSpotDepthBaseline   = errors.New("complete finalized order book unavailable")
	ErrSpotDepthTipChanged = errors.New("depth finalized tip changed")
	depthScale             = big.NewInt(100000000)
	maxIndexedFuturePrice  = new(big.Int).Exp(big.NewInt(10), big.NewInt(33), nil)                                    
)

type depthAmounts struct{ Base, Quote big.Int }

func (a *depthAmounts) add(b *depthAmounts) {
	a.Base.Add(&a.Base, &b.Base)
	a.Quote.Add(&a.Quote, &b.Quote)
}
func (a *depthAmounts) negate() {
	a.Base.Neg(&a.Base)
	a.Quote.Neg(&a.Quote)
}
func (a *depthAmounts) encode() string { return a.Base.String() + "/" + a.Quote.String() }
func (a *depthAmounts) decode(v string) error {
	base, quote, ok := strings.Cut(v, "/")
	if !ok {
		return fmt.Errorf("invalid order book level")
	}
	if _, ok := a.Base.SetString(base, 10); !ok {
		return fmt.Errorf("invalid base depth")
	}
	if _, ok := a.Quote.SetString(quote, 10); !ok {
		return fmt.Errorf("invalid quote depth")
	}
	return nil
}

type depthPair struct{ Base, Quote string }

func (p depthPair) key() string { return p.Base + "_" + p.Quote }

func (l *depthLayout) bookLevel(st restingDepthOrder) (string, depthAmounts, error) {
	var a depthAmounts
	if !st.open {
		return "", a, nil
	}
	if st.pair.Base == "" || st.pair.Quote == "" || strings.ContainsAny(st.pair.Base, "/\x00") || strings.ContainsAny(st.pair.Quote, "/\x00") || st.pair.Base == st.pair.Quote {
		return "", a, fmt.Errorf("invalid order identity")
	}
	var amount, filled, price big.Int
	if _, ok := amount.SetString(st.amount, 10); !ok || amount.Sign() <= 0 {
		return "", a, fmt.Errorf("invalid order amount")
	}
	if st.filled != "" {
		if _, ok := filled.SetString(st.filled, 10); !ok || filled.Sign() < 0 || filled.Cmp(&amount) > 0 {
			return "", a, fmt.Errorf("invalid filled amount")
		}
	}
	_, ok := price.SetString(st.price, 10)
	positivePrice := ok && price.Sign() > 0
	                                                                          
	                                                                            
	if l == futureBook && (!positivePrice || price.Cmp(maxIndexedFuturePrice) > 0) {
		return "", a, nil
	}
	if !positivePrice {
		return "", a, fmt.Errorf("invalid order price")
	}
	px := price.String()
	if len(px) > depthPriceWidth || st.side != pb.OrderSide_BUY && st.side != pb.OrderSide_SELL {
		return "", a, fmt.Errorf("invalid order book level")
	}
	a.Base.Sub(&amount, &filled)
	a.Quote.Quo(a.Quote.Mul(&a.Base, &price), depthScale)
	if a.Quote.Sign() == 0 {
		return "", depthAmounts{}, nil
	}                                          
	side := "b"
	if st.side == pb.OrderSide_SELL {
		side = "s"
	}
	return l.level + st.pair.Base + "/" + st.pair.Quote + "/" + side + "/" + strings.Repeat("0", depthPriceWidth-len(px)) + px, a, nil
}

type depthDeltas map[string]*depthAmounts

func (d depthDeltas) add(level string, a *depthAmounts) {
	if current := d[level]; current != nil {
		current.add(a)
	} else {
		d[level] = a
	}
}

                                                                             
                                                                              
func (l *depthLayout) shadowKey(primary string) (string, error) {
	_, id, ok := strings.Cut(primary, "|order_id:")
	if !ok || id == "" {
		return "", fmt.Errorf("invalid order key")
	}
	return l.orderRow + id, nil
}
func (d depthDeltas) setOrder(l *depthLayout, b *IndexBatch, key string, st restingDepthOrder) error {
	k, a, err := l.bookLevel(st)
	if err != nil {
		return err
	}
	if k == "" {
		return b.Delete(key)
	}
	base, quote := a.Base.Bytes(), a.Quote.Bytes()
	value := make([]byte, 0, len(k)+len(base)+len(quote)+4)
	value = append(value, k...)
	value = append(value, 0)
	value = binary.AppendUvarint(value, uint64(len(base)))
	value = append(value, base...)
	value = append(value, quote...)
	d.add(k, &a)
	return b.SetBytes(key, value)
}
func (d depthDeltas) removeOrder(value []byte) error {
	if len(value) == 0 {
		return nil
	}
	level, tail, ok := bytes.Cut(value, []byte{0})
	if !ok {
		return fmt.Errorf("invalid order projection")
	}
	n, used := binary.Uvarint(tail)
	if used <= 0 || n == 0 || n >= uint64(len(tail)-used) {
		return fmt.Errorf("invalid projected quantity")
	}
	tail = tail[used:]
	var amount depthAmounts
	amount.Base.SetBytes(tail[:n])
	amount.Quote.SetBytes(tail[n:])
	amount.negate()
	d.add(string(level), &amount)
	return nil
}

                                                                           
                                                                            
func walkExact(reader pebble.Reader, list []string, visit func(string, []byte) error) error {
	if len(list) == 0 {
		return nil
	}
	sort.Strings(list)
	it, err := reader.NewIter(nil)
	if err != nil {
		return err
	}
	defer it.Close()
	var valid bool
	for i, key := range list {
		target := []byte(key)
		if i == 0 {
			valid = it.SeekGE(target)
		} else if valid && bytes.Compare(it.Key(), target) < 0 {
			valid = it.Next()
			if valid && bytes.Compare(it.Key(), target) < 0 {
				valid = it.SeekGE(target)
			}
		}
		var raw []byte
		if valid && bytes.Equal(it.Key(), target) {
			raw = it.Value()
		} else if err := it.Error(); err != nil {
			return err
		}
		if err := visit(key, raw); err != nil {
			return err
		}
	}
	return it.Error()
}

func (d depthDeltas) write(l *depthLayout, reader pebble.Reader, batch *IndexBatch, height uint64) error {
	var levels []string
	for k, v := range d {
		if v.Base.Sign() != 0 || v.Quote.Sign() != 0 {
			levels = append(levels, k)
		}
	}
	markets := make(map[string]struct{})
	err := walkExact(reader, levels, func(key string, raw []byte) error {
		change := d[key]
		if len(raw) > 0 {
			var old depthAmounts
			if err := old.decode(string(raw)); err != nil {
				return err
			}
			change.add(&old)
		}
		if change.Base.Sign() < 0 || change.Quote.Sign() < 0 {
			return fmt.Errorf("order book level underflow: %s", key)
		}
		path := strings.TrimPrefix(key, l.level)
		pair := path[:len(path)-depthPriceWidth-3]                               
		markets[pair] = struct{}{}
		if change.Base.Sign() == 0 {
			return batch.Delete(key)
		}
		return batch.Set(key, change.encode())
	})
	if err != nil {
		return err
	}
	marker := strconv.FormatUint(height, 10)
	for pair := range markets {
		if err := batch.Set(l.dirty+pair, marker); err != nil {
			return err
		}
	}
	return nil
}
func (m *MarketDepth) applyBlock(batch *IndexBatch, model *pb.BlockReadModel) error {
	if batch.gapStart != 0 {
		return batch.batch.DeleteRange([]byte(m.namespace), prefixUpperBound([]byte(m.namespace)), nil)
	}
	ready, err := m.index.Get(m.ready)
	if err != nil {
		return err
	}
	if ready == "" {
		return m.attachCheckpoint(batch, model)
	}
	return m.applyChanges(batch, model)
}

func (m *MarketDepth) applyChanges(batch *IndexBatch, model *pb.BlockReadModel) error {
	changes := depthDeltas{}
	prefix := m.accountOpenPrefix
	var oldKeys []string
	for _, mutation := range model.Mutations {
		if pair, ok := strings.CutPrefix(mutation.Key, m.fillPrefix); ok {
			if mutation.Op == pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT && len(mutation.Value) == 1 && mutation.Value[0] == 1 {
				base, quote, ok := strings.Cut(pair, "_")
				if !ok || base == "" || quote == "" || strings.ContainsAny(pair, "/\x00") {
					return fmt.Errorf("invalid matched pair %q", pair)
				}
				height := strconv.FormatUint(model.Height, 10)
				if err := batch.Set(m.dirty+base+"/"+quote, height); err != nil {
					return err
				}
				if err := batch.Set(m.fill+pair, height); err != nil {
					return err
				}
			}
			continue
		}
		if !strings.HasPrefix(mutation.Key, prefix) || !strings.Contains(mutation.Key, "|status:open|") {
			continue
		}
		shadow, err := m.shadowKey(mutation.Key)
		if err != nil {
			return err
		}
		if mutation.Op == pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT {
			st, err := m.decodeOrder(mutation.Value)
			if err != nil {
				return err
			}
			if st.height != model.Height {
				oldKeys = append(oldKeys, shadow)
			}
			if err := changes.setOrder(m.depthLayout, batch, shadow, st); err != nil {
				return err
			}
		} else {
			oldKeys = append(oldKeys, shadow)
			if err := batch.Delete(shadow); err != nil {
				return err
			}
		}
	}
	if err := walkExact(m.index.db, oldKeys, func(_ string, raw []byte) error { return changes.removeOrder(raw) }); err != nil {
		return err
	}
	return changes.write(m.depthLayout, m.index.db, batch, model.Height)
}

                                                                        
                                                                            
                                                                          
                                                                           
                                                                             
func (m *MarketDepth) snapshot(ctx context.Context, tip uint64) (*pebble.Snapshot, error) {
	var snapshot *pebble.Snapshot
	var stage *SpotDepthBootstrapState
	begin := func() error {
		m.index.writeMu.Lock()
		defer m.index.writeMu.Unlock()
		h, err := m.index.GetSyncHeight()
		if err != nil {
			return err
		}
		if tip != h {
			return ErrSpotDepthTipChanged
		}
		meta, err := m.bootstrapState(m.index.db)
		if err != nil {
			return err
		}
		if meta != nil && meta.Phase == "ready" {
			snapshot = m.index.db.NewSnapshot()
			return nil
		}
		if meta != nil && meta.Phase != "local" {
			return ErrSpotDepthBaseline
		}
		cov, err := m.index.GetReadModelCoverage()
		if err != nil {
			return err
		}
		if cov == nil || cov.BaseHeight > 1 || cov.TipHeight != tip {
			return ErrSpotDepthBaseline
		}
		hash, err := m.index.GetBlockHash(tip)
		if err != nil {
			return err
		}
		if hash == "" {
			return ErrSpotDepthBaseline
		}
		source, err := m.index.GetSyncNode()
		if err != nil {
			return err
		}
		stage = &SpotDepthBootstrapState{Phase: "local", Source: source, BaselineHeight: tip, Height: tip, BlockID: hash}
		b := m.index.NewBatch()
		defer b.Close()
		if err := b.batch.DeleteRange([]byte(m.namespace), prefixUpperBound([]byte(m.namespace)), nil); err != nil {
			return err
		}
		if err := setDepthJSON(b, m.bootstrap, stage); err != nil {
			return err
		}
		if err := b.Commit(); err != nil {
			return err
		}
		snapshot = m.index.db.NewSnapshot()
		return nil
	}
	if err := begin(); err != nil {
		return nil, err
	}
	if stage == nil {
		return snapshot, nil
	}
	defer snapshot.Close()
	prefix := []byte(m.accountOpenPrefix)
	iter, err := snapshot.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixUpperBound(prefix)})
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	changes := depthDeltas{}
	b := m.index.NewBatch()
	defer func() { b.Close() }()
	flush := func(finish bool) error {
		m.index.writeMu.Lock()
		defer m.index.writeMu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		var st SpotDepthBootstrapState
		if err := readDepthJSON(m.index.db, m.bootstrap, &st); err != nil {
			return err
		}
		if st != *stage {
			return ErrSpotDepthTipChanged
		}
		if err := changes.write(m.depthLayout, m.index.db, b, tip); err != nil {
			return err
		}
		if finish {
			h, err := m.index.GetSyncHeight()
			if err != nil {
				return err
			}
			if h == tip {
				if err := m.promote(b, stage.BlockID); err != nil {
					return err
				}
			} else {
				st.Phase = "catchup"
				if err := setDepthJSON(b, m.bootstrap, &st); err != nil {
					return err
				}
				if err := b.Commit(); err != nil {
					return err
				}
				return ErrSpotDepthTipChanged
			}
		}
		if err := b.Commit(); err != nil {
			return err
		}
		b.Close()
		b = m.index.NewBatch()
		changes = depthDeltas{}
		return nil
	}
	for ok := iter.First(); ok; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		key := string(iter.Key())
		if !strings.Contains(key, "|status:open|") {
			sep := strings.Index(key, "|height:")
			if sep >= 0 {
				ok = iter.SeekGE(prefixUpperBound([]byte(key[:sep+1])))
			} else {
				ok = iter.Next()
			}
			continue
		}
		shadow, err := m.shadowKey(key)
		if err != nil {
			return nil, err
		}
		st, err := m.decodeOrder(iter.Value())
		if err != nil {
			return nil, err
		}
		if err := changes.setOrder(m.depthLayout, b, shadow, st); err != nil {
			return nil, err
		}

		if len(changes) >= 1024 || b.batch.Len() >= 1<<20 {
			if err := flush(false); err != nil {
				return nil, err
			}
		}
		ok = iter.Next()
	}
	if err := iter.Error(); err != nil {
		return nil, err
	}
	if err := flush(true); err != nil {
		return nil, err
	}
	                                                                          
	out := m.index.db.NewSnapshot()
	h, err := getIndexValue(out, KeySyncHeight)
	if err != nil || h != strconv.FormatUint(tip, 10) {
		out.Close()
		if err != nil {
			return nil, err
		}
		return nil, ErrSpotDepthTipChanged
	}
	return out, nil
}

func (m *depthLayout) sideIter(r pebble.Reader, p depthPair, side string) (*pebble.Iterator, error) {
	pfx := []byte(m.level + p.Base + "/" + p.Quote + "/" + side + "/")
	return r.NewIter(&pebble.IterOptions{LowerBound: pfx, UpperBound: prefixUpperBound(pfx)})
}
func levelPrice(it *pebble.Iterator) *big.Int {
	key := it.Key()
	n, _ := new(big.Int).SetString(string(key[len(key)-depthPriceWidth:]), 10)
	return n
}
func (m *depthLayout) sampleBook(ctx context.Context, r pebble.Reader, p depthPair) (depthAmounts, error) {
	var zero depthAmounts
	b, err := m.sideIter(r, p, "b")
	if err != nil {
		return zero, err
	}
	defer b.Close()
	s, err := m.sideIter(r, p, "s")
	if err != nil {
		return zero, err
	}
	defer s.Close()
	if !b.Last() || !s.First() {
		return zero, errors.Join(b.Error(), s.Error())
	}
	bp, sp := levelPrice(b), levelPrice(s)
	if bp.Cmp(sp) >= 0 {
		return zero, nil
	}
	sum := new(big.Int).Add(bp, sp)
	                                                                         
	                                                        
	bound := new(big.Int).Mul(sum, big.NewInt(95))
	bound.Add(bound, big.NewInt(199)).Quo(bound, big.NewInt(200))
	high := new(big.Int).Quo(new(big.Int).Mul(sum, big.NewInt(105)), big.NewInt(200))
	acc := func(it *pebble.Iterator, bids bool) (depthAmounts, error) {
		var out depthAmounts
		for it.Valid() {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			price := levelPrice(it)
			if bids && price.Cmp(bound) < 0 || !bids && price.Cmp(high) > 0 {
				break
			}
			var v depthAmounts
			if err := v.decode(string(it.Value())); err != nil {
				return out, err
			}
			out.add(&v)
			if bids {
				it.Prev()
			} else {
				it.Next()
			}
		}
		return out, it.Error()
	}
	buy, err := acc(b, true)
	if err != nil {
		return zero, err
	}
	sell, err := acc(s, false)
	if err != nil {
		return zero, err
	}
	if sell.Base.Cmp(&buy.Base) < 0 {
		buy.Base.Set(&sell.Base)
	}
	if sell.Quote.Cmp(&buy.Quote) < 0 {
		buy.Quote.Set(&sell.Quote)
	}
	return buy, nil
}

const (
	defaultOrderBookTopDepth = 50
	maxOrderBookTopDepth     = 200
)

type DepthBookLevel struct {
	Price string
	Base  string
	Quote string
}

func parseDepthPair(pair string) (depthPair, bool) {
	if pair == "" || strings.ContainsAny(pair, "/\x00") {
		return depthPair{}, false
	}
	base, quote, ok := strings.Cut(pair, "_")
	if !ok || base == "" || quote == "" || strings.Contains(quote, "_") {
		return depthPair{}, false
	}
	return depthPair{Base: base, Quote: quote}, true
}

func (idb *IndexDB) GetSpotOrderBookTop(pair string, depth int) (bids, asks []DepthBookLevel, height uint64, ready bool, err error) {
	p, ok := parseDepthPair(pair)
	if !ok {
		return nil, nil, 0, false, nil
	}
	return idb.GetOrderBookTopByTokens(KLineMarketSpot, p.Base, p.Quote, depth)
}

func (idb *IndexDB) GetFutureOrderBookTop(pair string, depth int) (bids, asks []DepthBookLevel, height uint64, ready bool, err error) {
	p, ok := parseDepthPair(pair)
	if !ok {
		return nil, nil, 0, false, nil
	}
	return idb.GetOrderBookTopByTokens(KLineMarketFuture, p.Base, p.Quote, depth)
}

func (idb *IndexDB) GetOrderBookTopByTokens(market, base, quote string, depth int) (bids, asks []DepthBookLevel, height uint64, ready bool, err error) {
	if idb == nil || idb.db == nil {
		return nil, nil, 0, false, nil
	}
	if base == "" || quote == "" || strings.ContainsAny(base, "/\x00") || strings.ContainsAny(quote, "/\x00") {
		return nil, nil, 0, false, fmt.Errorf("invalid order book tokens")
	}
	var md *MarketDepth
	switch market {
	case KLineMarketSpot:
		md = idb.SpotDepth()
	case KLineMarketFuture:
		md = idb.FutureDepth()
	default:
		return nil, nil, 0, false, fmt.Errorf("invalid order book market %q", market)
	}
	return md.topLevels(depthPair{Base: base, Quote: quote}, depth)
}

func (m *MarketDepth) topLevels(pair depthPair, depth int) (bids, asks []DepthBookLevel, height uint64, ready bool, err error) {
	if depth <= 0 {
		depth = defaultOrderBookTopDepth
	}
	if depth > maxOrderBookTopDepth {
		depth = maxOrderBookTopDepth
	}
	snap := m.index.db.NewSnapshot()
	defer snap.Close()

	readyVal, err := getIndexValue(snap, m.ready)
	if err != nil || readyVal == "" {
		return nil, nil, 0, false, err
	}
	syncRaw, err := getIndexValue(snap, KeySyncHeight)
	if err != nil || syncRaw == "" {
		return nil, nil, 0, false, err
	}
	height, err = strconv.ParseUint(syncRaw, 10, 64)
	if err != nil {
		return nil, nil, 0, false, fmt.Errorf("invalid sync height %q: %w", syncRaw, err)
	}

	readSide := func(side string, desc bool) ([]DepthBookLevel, error) {
		it, err := m.sideIter(snap, pair, side)
		if err != nil {
			return nil, err
		}
		defer it.Close()
		levels := make([]DepthBookLevel, 0, depth)
		var ok bool
		if desc {
			ok = it.Last()
		} else {
			ok = it.First()
		}
		for ok && len(levels) < depth {
			px := levelPrice(it)
			if px == nil {
				return nil, fmt.Errorf("invalid order book level price")
			}
			var amt depthAmounts
			if err := amt.decode(string(it.Value())); err != nil {
				return nil, err
			}
			levels = append(levels, DepthBookLevel{
				Price: px.String(),
				Base:  amt.Base.String(),
				Quote: amt.Quote.String(),
			})
			if desc {
				ok = it.Prev()
			} else {
				ok = it.Next()
			}
		}
		return levels, it.Error()
	}

	if bids, err = readSide("b", true); err != nil {
		return nil, nil, 0, false, err
	}
	if asks, err = readSide("s", false); err != nil {
		return nil, nil, 0, false, err
	}
	return bids, asks, height, true, nil
}
