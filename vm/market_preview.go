package vm

import (
	"context"
	"dex/config"
	"dex/future"
	"dex/interfaces"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/queryevents"
	"dex/utils"
	"errors"
	"math/big"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"
)

                                                                           
                                                                               
                                                                               
func PreviewMarkets(ctx context.Context, db interfaces.DBManager, cfg *config.Config, chainID uint64, block *pb.Block, markets []queryevents.PreviewMarket, tickets map[string]string) (*queryevents.MarketPreview, error) {
	if db == nil || block == nil || block.Header == nil || block.Header.Height < 2 ||
		block.Header.PrevBlockHash == "" || !queryevents.ValidPreviewMarkets(markets) {
		return nil, errors.New("invalid market preview")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	reg := NewHandlerRegistry()
	if err := RegisterDefaultHandlers(reg, cfg); err != nil {
		return nil, err
	}
	x := NewExecutorWithWitnessService(db, reg, nil, nil)
	x.SetNetworkChainID(chainID)
	x.explorerObserver = false
	capture := &marketPreviewCapture{ctx: ctx, markets: markets, tickets: tickets}
	capture.bindBookCursors(x)
	res, err := x.buildSpecResult(proto.Clone(block).(*pb.Block), false, capture)
	if err != nil {
		return nil, err
	}
	if res == nil || !res.Valid || res.BaseCommittedHash != block.Header.PrevBlockHash || res.BaseCommittedHeight+1 != block.Header.Height {
		return nil, errors.New("invalid preview base")
	}
	return &capture.preview, ctx.Err()
}

type marketPreviewCapture struct {
	ctx     context.Context
	scanErr error
	markets []queryevents.PreviewMarket
	tickets map[string]string
	preview queryevents.MarketPreview
}

const (
	previewScanLimit = 20000
	previewPageSize  = 64
)

type previewSideKey struct {
	prefix  string
	reverse bool
}

type previewKeyBuffer struct {
	prefix, cursor string
	reverse        bool
	exhausted      bool
	keys           []string
	refill         func() error
}

type previewFutureBuffer struct {
	prefix, cursor string
	reverse        bool
	exhausted      bool
	keys           []string
	entries        []futureOrderbookEntry
	side           int32
	refill         func() error
}

func previewSearchAfter(keys []string, startAfter string, reverse bool) int {
	if startAfter == "" {
		return 0
	}
	if reverse {
		return sort.Search(len(keys), func(i int) bool { return keys[i] < startAfter })
	}
	return sort.Search(len(keys), func(i int) bool { return keys[i] > startAfter })
}

type previewKeyCursor struct {
	buf *previewKeyBuffer
	pos int
}

func (c *previewKeyCursor) Current() (string, bool) {
	if c == nil || c.pos < 0 || c.pos >= len(c.buf.keys) {
		return "", false
	}
	return c.buf.keys[c.pos], true
}

func (c *previewKeyCursor) Next() (bool, error) {
	if c == nil || c.pos < 0 || c.pos >= len(c.buf.keys) {
		return false, nil
	}
	c.pos++
	if c.pos >= len(c.buf.keys) && !c.buf.exhausted {
		if err := c.buf.refill(); err != nil {
			return false, err
		}
	}
	return c.pos < len(c.buf.keys), nil
}

func (*previewKeyCursor) Close() {}

type previewFutureCursor struct {
	buf *previewFutureBuffer
	pos int
}

func (c *previewFutureCursor) Current() (futureOrderbookEntry, bool) {
	if c == nil || c.pos < 0 || c.pos >= len(c.buf.entries) {
		return futureOrderbookEntry{}, false
	}
	return c.buf.entries[c.pos], true
}

func (c *previewFutureCursor) Next() (bool, error) {
	if c == nil || c.pos < 0 || c.pos >= len(c.buf.entries) {
		return false, nil
	}
	c.pos++
	if c.pos >= len(c.buf.entries) && !c.buf.exhausted {
		if err := c.buf.refill(); err != nil {
			return false, err
		}
	}
	return c.pos < len(c.buf.entries), nil
}

func (*previewFutureCursor) Close() {}

type previewFutureAsKeyCursor struct {
	prefix string
	inner  *previewFutureCursor
}

func (c *previewFutureAsKeyCursor) Current() (string, bool) {
	e, ok := c.inner.Current()
	if !ok {
		return "", false
	}
	return e.indexKey(c.prefix), true
}

func (c *previewFutureAsKeyCursor) Next() (bool, error) { return c.inner.Next() }
func (c *previewFutureAsKeyCursor) Close()              { c.inner.Close() }

                                                                          
                                                                               
                                      
func (c *marketPreviewCapture) bindBookCursors(x *Executor) {
	x.HotState = nil
	left := previewScanLimit
	keyBufs := make(map[previewSideKey]*previewKeyBuffer)
	futureBufs := make(map[previewSideKey]*previewFutureBuffer)
	nextLimit := func() int {
		if left+1 < previewPageSize {
			return left + 1
		}
		return previewPageSize
	}
	fail := func(err error) error {
		                                                                 
		                                                                
		c.scanErr = err
		return err
	}
	openFuture := func(prefix, after string, reverse bool) (*previewFutureCursor, bool, error) {
		if !isFutureOrderbookPriceIndexPrefix(prefix) {
			return nil, false, nil
		}
		if err := c.err(); err != nil {
			return nil, true, err
		}
		sk := previewSideKey{prefix: prefix, reverse: reverse}
		b := futureBufs[sk]
		if b == nil {
			_, side, _ := parseFutureOrderbookPrefix(prefix)
			b = &previewFutureBuffer{prefix: prefix, reverse: reverse, side: side}
			b.refill = func() error {
				if b.exhausted {
					return nil
				}
				if err := c.err(); err != nil {
					return err
				}
				limit := nextLimit()
				rows, err := x.ScanWithLimitAfterFn(prefix, b.cursor, limit, reverse)
				if err == nil && len(rows) > left {
					err = errors.New("market preview index budget exceeded")
				}
				if err != nil {
					return fail(err)
				}
				left -= len(rows)
				if len(rows) < limit {
					b.exhausted = true
				}
				if len(rows) == 0 {
					return nil
				}
				b.cursor = rows[len(rows)-1].Key
				for _, kv := range rows {
					pfx, priceKey, orderID, ok := parseFutureOrderbookKey(kv.Key)
					if !ok || pfx != prefix {
						continue
					}
					b.keys = append(b.keys, kv.Key)
					b.entries = append(b.entries, futureOrderbookEntry{
						priceKey: priceKey,
						orderID:  orderID,
						snapshot: compactFutureOrderSnapshot(orderID, b.side, kv.Value),
					})
				}
				return nil
			}
			futureBufs[sk] = b
		}
		pos := previewSearchAfter(b.keys, after, reverse)
		for pos >= len(b.keys) && !b.exhausted {
			if err := b.refill(); err != nil {
				return nil, true, err
			}
			pos = previewSearchAfter(b.keys, after, reverse)
		}
		return &previewFutureCursor{buf: b, pos: pos}, true, nil
	}
	x.OpenFutureBookCursorFn = func(prefix, after string, reverse bool) (futureOrderbookCursor, bool, error) {
		cur, ok, err := openFuture(prefix, after, reverse)
		if !ok || err != nil {
			return nil, ok, err
		}
		return cur, true, nil
	}
	x.OpenKeysCursorFn = func(prefix, after string, reverse bool) (orderedKeyCursor, bool, error) {
		if !isOrderbookPriceIndexPrefix(prefix) {
			return nil, false, nil
		}
		if isFutureOrderbookPriceIndexPrefix(prefix) {
			cur, ok, err := openFuture(prefix, after, reverse)
			if !ok || err != nil {
				return nil, ok, err
			}
			return &previewFutureAsKeyCursor{prefix: prefix, inner: cur}, true, nil
		}
		if err := c.err(); err != nil {
			return nil, true, err
		}
		sk := previewSideKey{prefix: prefix, reverse: reverse}
		b := keyBufs[sk]
		if b == nil {
			b = &previewKeyBuffer{prefix: prefix, reverse: reverse}
			b.refill = func() error {
				if b.exhausted {
					return nil
				}
				if err := c.err(); err != nil {
					return err
				}
				limit := nextLimit()
				var rows []string
				var err error
				if x.ScanKeysAfterFn != nil {
					rows, err = x.ScanKeysAfterFn(prefix, b.cursor, limit, reverse)
				} else {
					var pairs []KVPair
					pairs, err = x.ScanWithLimitAfterFn(prefix, b.cursor, limit, reverse)
					rows = make([]string, len(pairs))
					for i, kv := range pairs {
						rows[i] = kv.Key
					}
				}
				if err == nil && len(rows) > left {
					err = errors.New("market preview index budget exceeded")
				}
				if err != nil {
					return fail(err)
				}
				left -= len(rows)
				if len(rows) < limit {
					b.exhausted = true
				}
				if len(rows) == 0 {
					return nil
				}
				b.cursor = rows[len(rows)-1]
				b.keys = append(b.keys, rows...)
				return nil
			}
			keyBufs[sk] = b
		}
		pos := previewSearchAfter(b.keys, after, reverse)
		for pos >= len(b.keys) && !b.exhausted {
			if err := b.refill(); err != nil {
				return nil, true, err
			}
			pos = previewSearchAfter(b.keys, after, reverse)
		}
		return &previewKeyCursor{buf: b, pos: pos}, true, nil
	}
}

func (c *marketPreviewCapture) err() error {
	if c.scanErr != nil {
		return c.scanErr
	}
	return c.ctx.Err()
}

func (*marketPreviewCapture) stopAfterTransactions() bool { return true }

func (c *marketPreviewCapture) capturePostTransaction(StateView, *pb.Block, int, *pb.AnyTx, *Receipt) error {
	return c.err()
}

type previewExecution struct {
	order                   queryevents.PreviewOrder
	owner                   string
	tokens                  []string
	qty, value, fee, rebate big.Int
}

func (e *previewExecution) match(qty, price *big.Int) {
	e.qty.Add(&e.qty, qty)
	e.value.Add(&e.value, new(big.Int).Mul(qty, price)) // safe-math-ok: 只读预览均价的分子可超过 256 位，汇总全部成交后再除以总量。
}

func previewAmount(raw string) *big.Int {
	v, ok := new(big.Int).SetString(raw, 10)
	if !ok {
		return new(big.Int)
	}
	return v
}

func (c *marketPreviewCapture) capturePostTransactions(sv StateView, block *pb.Block, receipts []*Receipt) error {
	if err := c.err(); err != nil {
		return err
	}
	if len(receipts) != len(block.Body) {
		return errors.New("missing preview receipt")
	}
	wanted := make(map[queryevents.PreviewMarket]*queryevents.PreviewBook, len(c.markets))
	for _, m := range c.markets {
		wanted[m] = nil
	}
	orders := make(map[string]*previewExecution)
	for i, rc := range receipts {
		if rc == nil {
			return errors.New("missing preview receipt")
		}
		if rc.Status != "SUCCEED" {
			continue
		}
		tx := block.Body[i]
		if rc.TxID == "" || rc.TxID != tx.GetTxId() {
			return errors.New("inconsistent preview receipt")
		}
		o := queryevents.PreviewOrder{TxID: rc.TxID}
		switch {
		case tx.GetOrderTx() != nil:
			s := tx.GetOrderTx()
			o.Cancel, o.Market = s.Op == pb.OrderOp_REMOVE, s.IsMarket
			o.Pair = utils.GeneratePairKey(s.BaseToken, s.QuoteToken)
		case tx.GetFutureOrderTx() != nil:
			f := tx.GetFutureOrderTx()
			o.Future, o.Pair, o.Market = true, f.Pair, f.IsMarket
		case tx.GetFutureOrderCancelTx() != nil:
			o.Future, o.Cancel = true, true
		default:
			continue
		}
		if o.Cancel {
			for _, event := range rc.Events {
				if event.Kind == EventOrderCancelled {
					o.Pair = event.Payload["pair"]
				}
			}
		}
		book, ok := wanted[o.PreviewMarket]
		if !ok {
			continue
		}
		if book == nil {
			book = &queryevents.PreviewBook{PreviewMarket: o.PreviewMarket}
			wanted[o.PreviewMarket] = book
		}
		ex := &previewExecution{order: o, owner: tx.GetBase().FromAddress}
		if c.tickets[o.TxID] != "" {
			ex.order.Session = protocol.IsSessionAddress(ex.owner)
			if s := tx.GetOrderTx(); s != nil && s.BaseToken != "" && s.QuoteToken != "" && utils.GeneratePairKey(s.BaseToken, s.QuoteToken) == o.Pair {
				ex.tokens = []string{s.BaseToken, s.QuoteToken}
			}
			ex.order.ReduceOnly = tx.GetFutureOrderTx().GetIsClose()
			orders[o.TxID] = ex
		}
		for _, event := range rc.Events {
			p := event.Payload
			switch event.Kind {
			case EventOrderMatched:
				qty, price := previewAmount(p["quantity"]), previewAmount(p["price"])
				if qty.Sign() <= 0 || price.Sign() <= 0 {
					return errors.New("invalid preview fill")
				}
				if orders[o.TxID] != nil {
					ex.match(qty, price)
				}
				if maker := orders[p["maker_order_id"]]; maker != nil {
					maker.match(qty, price)
					if !o.Future {
						maker.rebate.Add(&maker.rebate, previewAmount(p["spot_maker_rebate"]))
						maker.order.RebateToken = p["spot_taker_fee_token"]
					}
				}
				if !o.Future {
					ex.fee.Add(&ex.fee, previewAmount(p["spot_taker_fee"]))
					ex.order.FeeToken = p["spot_taker_fee_token"]
				}
				                                                                
				if len(book.Fills) == 12 {
					book.Fills = book.Fills[1:]
				}
				book.Fills = append(book.Fills, queryevents.PreviewLevel{Price: p["price"], Amount: p["quantity"]})
			case EventFeeCharged:
				if o.Future && p["role"] == "taker" && p["owner"] == tx.GetBase().FromAddress {
					ex.fee.Add(&ex.fee, previewAmount(p["fee"]))
					ex.order.FeeToken = p["token"]
				}
			}
		}
	}
	if len(orders) > 0 {
		if err := previewAccounts(sv, orders, receipts); err != nil {
			return err
		}
		c.preview.Orders = make(map[string]queryevents.PreviewOrder, len(orders))
	}
	for i, rc := range receipts {
		if e := orders[rc.TxID]; e != nil {
			e.order.Filled = e.qty.String()
			if !e.order.Cancel {
				tx := block.Body[i]
				amount := tx.GetOrderTx().GetAmount()
				if e.order.Future {
					amount = tx.GetFutureOrderTx().GetQuantity()
				}
				requested := previewAmount(amount)
				if requested.Sign() <= 0 || requested.Cmp(&e.qty) < 0 {
					return errors.New("invalid preview quantity")
				}
				                                                                  
				e.order.Remaining = requested.Sub(requested, &e.qty).String()
			}
			if e.qty.Sign() > 0 {
				e.order.Average = e.value.Quo(&e.value, &e.qty).String()
			}
			if e.order.FeeToken != "" {
				e.order.Fee = e.fee.String()
			}
			if e.rebate.Sign() > 0 {
				e.order.Rebate = e.rebate.String()
			}
			c.preview.Orders[c.tickets[rc.TxID]] = e.order
		}
	}
	budget := previewScanLimit
	for _, m := range c.markets {
		book := wanted[m]
		if book == nil {
			continue
		}
		var err error
		book.Bids, err = previewDepth(c.ctx, sv, m, pb.OrderSide_BUY, &budget)
		if err != nil {
			return err
		}
		book.Asks, err = previewDepth(c.ctx, sv, m, pb.OrderSide_SELL, &budget)
		if err != nil {
			return err
		}
		c.preview.Books = append(c.preview.Books, *book)
	}
	return nil
}

                                                                                
                                                                            
func previewAccounts(sv StateView, orders map[string]*previewExecution, receipts []*Receipt) error {
	quotes := make(map[string]string)
	keysNeeded := make(map[string]bool)
	for _, rc := range receipts {
		e := orders[rc.TxID]
		if e == nil {
			continue
		}
		if e.order.Future {
			pair := e.order.Pair
			if quotes[pair] == "" {
				token, err := futureMarketQuoteToken(sv, pair)
				if err != nil {
					return err
				}
				quotes[pair] = token
			}
			e.tokens = []string{quotes[pair]}
		}
		for _, token := range e.tokens {
			keysNeeded[keys.KeyBalance(e.owner, token)] = true
		}
	}
	var positionKeys []string
	if len(quotes) > 0 {
		if overlay, ok := sv.(*overlayStateView); ok {
			overlay.ForEachOverlayKey(func(k string) bool {
				if strings.HasPrefix(k, keys.KeyFuturePositionPrefix()) {
					positionKeys = append(positionKeys, k)
				}
				return true
			})
		}
	}
	balanceKeys := make([]string, 0, len(keysNeeded))
	for k := range keysNeeded {
		balanceKeys = append(balanceKeys, k)
	}
	sort.Strings(balanceKeys)
	sort.Strings(positionKeys)
	values, err := getStateMany(sv, append(balanceKeys, positionKeys...))
	if err != nil {
		return err
	}
	balances := make(map[string]string, len(balanceKeys))
	for _, k := range balanceKeys {
		balances[k] = "0"
		if raw := values[k]; len(raw) > 0 {
			var rec pb.TokenBalanceRecord
			if unmarshalProtoCompat(raw, &rec) != nil || rec.Balance == nil {
				return errors.New("invalid preview balance")
			}
			if rec.Balance.Balance != "" {
				balances[k] = rec.Balance.Balance
			}
		}
	}
	type accountMarket struct{ owner, pair string }
	positions := make(map[accountMarket][]queryevents.PreviewPosition)
	for _, k := range positionKeys {
		raw := values[k]
		if len(raw) == 0 {
			continue
		}
		var p pb.FuturePositionState
		if unmarshalProtoCompat(raw, &p) != nil {
			return errors.New("invalid preview position")
		}
		id := accountMarket{p.Owner, p.Pair}
		if p.Status == int32(future.StatusOpen) && len(positions[id]) < 4 {
			positions[id] = append(positions[id], queryevents.PreviewPosition{
				Side: p.Side, Quantity: p.Quantity, EntryPrice: p.EntryPrice, Margin: p.Margin,
			})
		}
	}
	for _, e := range orders {
		if e.order.Future {
			e.order.Positions = positions[accountMarket{e.owner, e.order.Pair}]
		}
		e.order.Available = make(map[string]string, len(e.tokens))
		for _, token := range e.tokens {
			e.order.Available[token] = balances[keys.KeyBalance(e.owner, token)]
		}
	}
	return nil
}

                                                                          
                                                                              
func previewDepth(ctx context.Context, sv StateView, market queryevents.PreviewMarket, side pb.OrderSide, budget *int) ([]queryevents.PreviewLevel, error) {
	prefix := keys.KeyOrderPriceIndexPrefix(market.Pair, side, false)
	if market.Future {
		prefix = keys.KeyFutureOrderPriceIndexPrefix(market.Pair, side, false)
	}
	reverse := side == pb.OrderSide_BUY
	levels := make([]queryevents.PreviewLevel, 0, queryevents.PreviewDepth)
	after := ""
	var total big.Int
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		const page = proposalSpotProjectionScanBatch
		if *budget < page {
			return nil, errors.New("market depth scan budget exceeded")
		}
		var rows []proposalFutureCandidate
		if market.Future {
			var err error
			rows, _, err = scanProposalFutureCandidates(sv, prefix, market.Pair, after, page, reverse)
			if err != nil {
				return nil, err
			}
		} else {
			index, err := scanStateViewOrderedKeysAfter(sv, prefix, after, page, reverse)
			if err != nil {
				return nil, err
			}
			stateKeys := make([]string, len(index))
			for i, key := range index {
				stateKeys[i] = keys.KeyOrderState(extractOrderIDFromKey(key))
			}
			states, err := getStateMany(sv, stateKeys)
			if err != nil {
				return nil, err
			}
			rows = make([]proposalFutureCandidate, len(index))
			for i, key := range index {
				maker, _ := parseMakerOrderSnapshot(states[stateKeys[i]], MarketSpot)
				rows[i] = proposalFutureCandidate{indexKey: key, orderID: extractOrderIDFromKey(key), maker: maker}
			}
		}
		*budget -= len(rows)
		for _, row := range rows {
			maker := row.maker
			if market.Future {
				if !validProposalFutureMaker(maker, row.orderID, market.Pair, side) {
					continue
				}
			} else {
				if maker == nil || maker.spot == nil {
					continue
				}
				s := maker.spot
				pair := spotAddPair{baseToken: s.BaseToken, quoteToken: s.QuoteToken, pairKey: market.Pair}
				if utils.GeneratePairKey(s.BaseToken, s.QuoteToken) != market.Pair || !validProposalSpotMaker(maker, row.orderID, pair, side) {
					continue
				}
			}
			price := maker.price.String()
			if len(levels) == 0 || price != levels[len(levels)-1].Price {
				if len(levels) == queryevents.PreviewDepth {
					return levels, nil
				}
				total.SetInt64(0)
				levels = append(levels, queryevents.PreviewLevel{Price: price})
			}
			total.Add(&total, maker.remain)
			levels[len(levels)-1].Amount = total.String()
		}
		if len(rows) < page {
			return levels, nil
		}
		after = rows[len(rows)-1].indexKey
	}
}
