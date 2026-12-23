package main

import (
	"context"
	"math/big"
	"path/filepath"
	"time"

	"dex/future"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/vm"

	"google.golang.org/protobuf/proto"
)

                                                                              
                                                                          
func (s *TxSimulator) runLocalFutureScenario(ctx context.Context, node *NodeInstance, maker bool) {
	if len(s.tradingPairs) == 0 {
		return
	}
	worker := localFutureWorker{pair: s.tradingPairs[0], maker: maker}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var lastHeight uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if s.paused.Load() || s.disableFutureOrders.Load() || !isActiveSimNode(node) {
				continue
			}
			_, height := node.ConsensusManager.GetLastAccepted()
			if height > lastHeight {
				lastHeight = height
				worker.advance(s, node)
			}
		}
	}
}

type localFutureWorker struct {
	pair     simTradingPair
	maker    bool
	loaded   bool
	disabled bool
	intent   localFutureIntent
}

type localFutureIntent struct {
	Owner  string `json:"owner"`
	Pair   string `json:"pair"`
	Maker  bool   `json:"maker"`
	Leg    string `json:"leg"`
	Nonce  uint64 `json:"nonce"`
	Target string `json:"target,omitempty"`
	TxID   string `json:"tx_id"`
}

const (
	localSpotOpen     = "spot-open"
	localSpotCancel   = "spot-cancel"
	localFutureOpen   = "future-open"
	localFuturePark   = "future-park"
	localFutureCancel = "future-cancel"
	localMarginAdd    = "margin-add"
	localMarginRemove = "margin-remove"
)

func (w *localFutureWorker) side() future.Side {
	if w.maker {
		return future.Short
	}
	return future.Long
}

func (w *localFutureWorker) quantity() *big.Int {
	return simEncodeAmount(simUnit/100, w.pair.BaseDecimals)
}

func localFutureBase(address string, nonce uint64) *pb.BaseMessage {
	return &pb.BaseMessage{FromAddress: address, Nonce: nonce, Fee: "1000", Status: pb.Status_PENDING}
}

                                                                               
                                                                           
func (w *localFutureWorker) build(node *NodeInstance, intent localFutureIntent) (tx *pb.AnyTx, token string, cost *big.Int) {
	price, qty := w.pair.seedPrice(), w.quantity()
	owner, nonce, target := node.Address, intent.Nonce, intent.Target
	switch intent.Leg {
	case localSpotOpen:
		side := pb.OrderSide_SELL
		token, cost = w.pair.BaseToken, qty
		if !w.maker {
			side, token = pb.OrderSide_BUY, w.pair.QuoteToken
			cost, _ = vm.QuoteFromBasePrice(qty, price)
		}
		tx = generateOrderTx(owner, w.pair.BaseToken, w.pair.QuoteToken, qty.String(), price.String(), nonce, side)
	case localFutureOpen, localFuturePark:
		side := w.side()
		if intent.Leg == localFuturePark {
			side = future.Long
			price.Rsh(price, 1)
		}
		token, cost = w.pair.QuoteToken, future.CalcRequiredMargin(qty, price, 1)
		tx = generateFutureOrderTx(owner, w.pair.pairKey(), qty.String(), price.String(), 1, int32(side), false, nonce)
	case localSpotCancel:
		tx = generateCancelOrderTx(owner, target, nonce)
	case localFutureCancel:
		tx = &pb.AnyTx{Content: &pb.AnyTx_FutureOrderCancelTx{FutureOrderCancelTx: &pb.FutureOrderCancelTx{Base: localFutureBase(owner, nonce), OrderId: target}}}
	case localMarginAdd:
		token, cost = w.pair.QuoteToken, big.NewInt(1)
		tx = &pb.AnyTx{Content: &pb.AnyTx_FutureAddMarginTx{FutureAddMarginTx: &pb.FutureAddMarginTx{Base: localFutureBase(owner, nonce), PositionId: target, Amount: "1"}}}
	case localMarginRemove:
		tx = &pb.AnyTx{Content: &pb.AnyTx_FutureRemoveMarginTx{FutureRemoveMarginTx: &pb.FutureRemoveMarginTx{Base: localFutureBase(owner, nonce), PositionId: target, Amount: "1"}}}
	default:
		return nil, "", nil
	}
	tx.GetBase().PublicKeys = &pb.PublicKeys{Keys: map[int32][]byte{int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): node.KeyManager.PublicKeyBytes()}}
	return tx, token, cost
}

func (w *localFutureWorker) orderKey(i localFutureIntent) (string, bool) {
	switch i.Leg {
	case localSpotOpen:
		return keys.KeyOrderState(i.TxID), true
	case localSpotCancel:
		return keys.KeyOrderState(i.Target), true
	case localFutureOpen, localFuturePark:
		return keys.KeyFutureOrderState(i.TxID), false
	case localFutureCancel:
		return keys.KeyFutureOrderState(i.Target), false
	}
	return "", false
}

func (w *localFutureWorker) isOpen(raw []byte, spot bool, id, owner string) bool {
	if len(raw) == 0 {
		return false
	}
	if spot {
		var order pb.OrderState
		return proto.Unmarshal(raw, &order) == nil && order.OrderId == id && order.Owner == owner &&
			order.BaseToken == w.pair.BaseToken && order.QuoteToken == w.pair.QuoteToken &&
			order.Status == pb.OrderStateStatus_ORDER_OPEN && !order.IsFilled
	}
	var order pb.FutureOrderState
	return proto.Unmarshal(raw, &order) == nil && order.OrderId == id && order.OwnerAddress == owner &&
		order.Pair == w.pair.pairKey() && order.Status == pb.FutureOrderStatus_FUTURE_ORDER_OPEN
}

type localFutureSnapshot struct {
	position, status string
	priced, open     bool
	account          []byte
}

                                                                               
                                                                               
func (w *localFutureWorker) snapshot(owner string, read func([]string) (map[string][]byte, error)) (localFutureSnapshot, error) {
	i := w.intent
	pair := w.pair.pairKey()
	priceKey := keys.KeySpotLastPrice(pair)
	posKey := keys.KeyFutureOwnerPairSidePosition(owner, pair, int32(w.side()))
	acctKey := keys.KeyAccount(owner)
	want := []string{priceKey, posKey}
	orderKey, spot := w.orderKey(i)
	if i.TxID != "" {
		want = append(want, keys.KeyVMAppliedTx(i.TxID), acctKey)
		if orderKey != "" {
			want = append(want, orderKey)
		}
	}
	values, err := read(want)
	if err != nil {
		return localFutureSnapshot{}, err
	}
	position := string(values[posKey])
	priced := new(big.Int).SetBytes(values[priceKey]).Sign() > 0
	orderID := i.TxID
	if i.Leg == localSpotCancel || i.Leg == localFutureCancel {
		orderID = i.Target
	}
	open := w.isOpen(values[orderKey], spot, orderID, owner)
	status := string(values[keys.KeyVMAppliedTx(i.TxID)])
	return localFutureSnapshot{position: position, priced: priced, open: open, status: status, account: values[acctKey]}, nil
}

func (w *localFutureWorker) advance(s *TxSimulator, node *NodeInstance) *pb.AnyTx {
	if w.disabled || node.DataPath == "" {
		return nil
	}
	path := filepath.Join(node.DataPath, localFutureIntentFile)
	if !w.loaded {
		if err := w.load(path, node); err != nil {
			logs.Warn("Local futures scenario disabled: %v", err)
			w.disabled = true
			return nil
		}
		w.loaded = true
	}
	i := w.intent
	state, err := w.snapshot(node.Address, node.DBManager.GetKVs)
	if err != nil {
		return nil
	}
	position, priced, open, status := state.position, state.priced, state.open, state.status
	if position == "" {
		if pairs, err := node.DBManager.ScanKVWithLimitOrdered(keys.KeyFuturePosFIFOPrefix(node.Address, w.pair.pairKey(), int32(w.side())), 1, false); err == nil && len(pairs) > 0 {
			position = string(pairs[0].Value)
		}
	}
	if i.TxID != "" && status == "" {
		var account pb.Account
		if proto.Unmarshal(state.account, &account) != nil || account.Address != node.Address {
			return nil
		}
		if node.TxPool.HasTransaction(i.TxID) {
			return nil
		}
		                                                                
		                                                                 
		replayable := true
		switch i.Leg {
		case localSpotCancel, localFutureCancel:
			replayable = open
		case localMarginAdd, localMarginRemove:
			replayable = position == i.Target
		}
		if account.Nonce <= i.Nonce && replayable {
			                                                                 
			return w.submit(s, node, path, i.Leg, i.Target, true)
		}
		                                                                   
		                                                                  
		if open && (i.Leg == localSpotOpen || i.Leg == localFutureOpen || i.Leg == localFuturePark) {
			status = "SUCCEED"
		}
	}
	if status == "SUCCEED" {
		switch i.Leg {
		case localSpotOpen:
			if open {
				if !priced {
					return nil
				}
				return w.submit(s, node, path, localSpotCancel, i.TxID, false)
			}
		case localFutureOpen, localFuturePark:
			if open {
				if i.Leg == localFutureOpen && position == "" {
					return nil
				}
				return w.submit(s, node, path, localFutureCancel, i.TxID, false)
			}
		case localMarginAdd:
			if position != "" && position == i.Target {
				return w.submit(s, node, path, localMarginRemove, position, false)
			}
		case localMarginRemove:
			return w.submit(s, node, path, localFuturePark, "", false)
		}
	} else if open && (status == "" || status == "FAILED") && (i.Leg == localSpotCancel || i.Leg == localFutureCancel) {
		return w.submit(s, node, path, i.Leg, i.Target, false)
	}
	if !priced {
		if s.disableOrders.Load() {
			return nil
		}
		return w.submit(s, node, path, localSpotOpen, "", false)
	}
	if position == "" {
		return w.submit(s, node, path, localFutureOpen, "", false)
	}
	return w.submit(s, node, path, localMarginAdd, position, false)
}

func (w *localFutureWorker) submit(s *TxSimulator, node *NodeInstance, path, leg, target string, replay bool) *pb.AnyTx {
	previous := w.intent
	next := localFutureIntent{Owner: node.Address, Pair: w.pair.pairKey(), Maker: w.maker, Leg: leg, Target: target}
	tx, token, cost := w.build(node, next)
	if tx == nil {
		return nil
	}
	build := func(nonce uint64) *pb.AnyTx {
		if replay && nonce != w.intent.Nonce {
			return nil
		}
		next.Nonce = nonce
		tx.GetBase().Nonce = nonce
		next.TxID = tx.GenerateTxID()
		if replay && next != w.intent {
			return nil
		}
		if next != w.intent {
			if err := writeLocalScenarioJSON(path, next); err != nil {
				                                                                
				w.loaded = false
				logs.Warn("Local futures scenario: could not persist %s intent: %v", leg, err)
				return nil
			}
			w.intent = next
		}
		return tx
	}
	var admitted *pb.AnyTx
	if token != "" {
		admitted = localFutureAdmitted(s.submitGeneratedTxWithCapital(node, token, cost, build))
	} else {
		admitted = localFutureAdmitted(s.submitGeneratedTx(node, build))
	}
	if admitted == nil && previous.TxID != "" && previous != w.intent {
		                                                                    
		                                                                     
		if err := writeLocalScenarioJSON(path, previous); err != nil {
			w.disabled = true
			logs.Warn("Local futures scenario disabled after recording a refused submission: %v", err)
		} else {
			w.intent = previous
		}
	}
	return admitted
}

func localFutureAdmitted(_ uint64, tx *pb.AnyTx, admitted bool) *pb.AnyTx {
	if !admitted {
		return nil
	}
	return tx
}
