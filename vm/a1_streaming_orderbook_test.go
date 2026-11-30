package vm

import (
	"dex/db"
	"dex/keys"
	"dex/pb"
	"fmt"
	"math/big"
	"math/rand"
	"slices"
	"sort"
	"testing"

	"google.golang.org/protobuf/proto"
)

func makeTestFutureOrderBytes(orderID, owner, price, amount string, side int32, height uint64) []byte {
	data, err := proto.Marshal(&pb.FutureOrderState{
		OrderId:      orderID,
		Owner:        owner,
		Pair:         "BTC_USDT",
		Side:         side,
		Price:        price,
		Amount:       amount,
		Leverage:     10,
		Status:       pb.FutureOrderStatus_FUTURE_ORDER_OPEN,
		CreateHeight: height,
	})
	if err != nil {
		panic(err)
	}
	return data
}

func makeTestSpotOrderBytes(orderID, owner, price, amount string, side pb.OrderSide, height uint64) []byte {
	data, err := proto.Marshal(&pb.OrderState{
		OrderId:      orderID,
		Owner:        owner,
		BaseToken:    "BTC",
		QuoteToken:   "USDT",
		Side:         side,
		Price:        price,
		Amount:       amount,
		Status:       pb.OrderStateStatus_ORDER_OPEN,
		CreateHeight: height,
	})
	if err != nil {
		panic(err)
	}
	return data
}

func TestA1StreamingOrderbookEquivalence(t *testing.T) {
	rng := rand.New(rand.NewSource(20261127))
	futurePrefix := keys.KeyFutureOrderPriceIndexPrefix("BTC_USDT", pb.OrderSide_SELL, false)
	spotPrefix := keys.KeyOrderPriceIndexPrefix("BTC_USDT", pb.OrderSide_SELL, false)

	baseFuture := make(map[string][]byte, 300)
	baseSpot := make(map[string][]byte, 300)
	for i := 0; i < 250; i++ {
		price := fmt.Sprintf("%d", 50000+rng.Intn(400)*10)
		pk, err := db.PriceToKey128(price)
		if err != nil {
			t.Fatal(err)
		}
		fid := fmt.Sprintf("fbase-%04d", i)
		fk := futurePrefix + "price:" + pk + "|order_id:" + fid
		baseFuture[fk] = makeTestFutureOrderBytes(fid, "0x0000000000000000000000000000000000000001", price, "100", 2, 1)

		sid := fmt.Sprintf("sbase-%04d", i)
		sk := spotPrefix + "price:" + pk + "|order_id:" + sid
		baseSpot[sk] = makeTestSpotOrderBytes(sid, "0x0000000000000000000000000000000000000001", price, "100", pb.OrderSide_SELL, 1)
	}

	hot := NewHotStateCache()
	rawScan := func(prefix string) (map[string][]byte, error) {
		if prefix == futurePrefix {
			return cloneBytesMap(baseFuture), nil
		}
		if prefix == spotPrefix {
			return cloneBytesMap(baseSpot), nil
		}
		return map[string][]byte{}, nil
	}

	sv := NewStateViewWithLimitScanOrderedBatchKeysAndFuture(
		nil, nil, rawScan, nil, nil, nil, nil, nil, nil,
		func(prefix, startAfter string, limit int, reverse bool) ([]futureOrderbookEntry, bool, error) {
			return hot.ScanFutureOrderbookSnapshots(prefix, startAfter, limit, reverse, rawScan)
		},
		func(prefix, startAfter string, limit int, reverse bool, visit FutureOrderbookVisitFn) (bool, error) {
			return hot.VisitFutureOrderbookSnapshots(prefix, startAfter, limit, reverse, rawScan, visit)
		},
	).(*overlayStateView)
	sv.BindOrderbookCursors(
		func(prefix, startAfter string, reverse bool) (futureOrderbookCursor, bool, error) {
			return hot.OpenFutureOrderbookCursor(prefix, startAfter, reverse, rawScan)
		},
		func(prefix, startAfter string, reverse bool) (orderedKeyCursor, bool, error) {
			return hot.OpenKeysCursor(prefix, startAfter, reverse, rawScan)
		},
	)

	                                                                    
	refFuture := cloneBytesMap(baseFuture)
	refSpot := cloneBytesMap(baseSpot)

	fKeys := make([]string, 0, len(baseFuture))
	for k := range baseFuture {
		fKeys = append(fKeys, k)
	}
	sort.Strings(fKeys)
	for i := 0; i < len(fKeys); i += 3 {
		if i%6 == 0 {
			sv.Del(fKeys[i])
			delete(refFuture, fKeys[i])
		} else {
			_, pk, oid, _ := parseFutureOrderbookKey(fKeys[i])
			updated := makeTestFutureOrderBytes(oid, "0x0000000000000000000000000000000000000002", priceIntFromKey128(pk).String(), "77", 2, 2)
			sv.Set(fKeys[i], updated)
			refFuture[fKeys[i]] = updated
		}
	}
	sKeys := make([]string, 0, len(baseSpot))
	for k := range baseSpot {
		sKeys = append(sKeys, k)
	}
	sort.Strings(sKeys)
	for i := 0; i < len(sKeys); i += 4 {
		sv.Del(sKeys[i])
		delete(refSpot, sKeys[i])
	}
	for i := 0; i < 80; i++ {
		price := fmt.Sprintf("%d", 49500+rng.Intn(500)*10)
		pk, _ := db.PriceToKey128(price)
		fid := fmt.Sprintf("fov-%04d", i)
		fk := futurePrefix + "price:" + pk + "|order_id:" + fid
		val := makeTestFutureOrderBytes(fid, "0x0000000000000000000000000000000000000003", price, "50", 2, 2)
		sv.Set(fk, val)
		refFuture[fk] = val

		sid := fmt.Sprintf("sov-%04d", i)
		sk := spotPrefix + "price:" + pk + "|order_id:" + sid
		sv.Set(sk, []byte("1"))
		refSpot[sk] = []byte("1")
	}

	wantFuture := make([]string, 0, len(refFuture))
	for k := range refFuture {
		wantFuture = append(wantFuture, k)
	}
	sort.Strings(wantFuture)
	wantSpot := make([]string, 0, len(refSpot))
	for k := range refSpot {
		wantSpot = append(wantSpot, k)
	}
	sort.Strings(wantSpot)

	for _, reverse := range []bool{false, true} {
		expF := append([]string(nil), wantFuture...)
		expS := append([]string(nil), wantSpot...)
		if reverse {
			slices.Reverse(expF)
			slices.Reverse(expS)
		}
		for _, pageSize := range []int{1, 7, 8, 9, 199, 200, 201} {
			                          
			var gotF []string
			cursor := ""
			for {
				var page []string
				ok, err := sv.VisitFutureOrderbookSnapshots(futurePrefix, cursor, pageSize, reverse, func(e futureOrderbookEntry) bool {
					k := e.indexKey(futurePrefix)
					page = append(page, k)
					var st pb.FutureOrderState
					if err := proto.Unmarshal(refFuture[k], &st); err != nil {
						t.Fatalf("unmarshal ref: %v", err)
					}
					if e.snapshot.amount != st.Amount || e.snapshot.owner != st.Owner {
						t.Fatalf("snapshot mismatch for %s: got (%s,%s) want (%s,%s)", k, e.snapshot.owner, e.snapshot.amount, st.Owner, st.Amount)
					}
					return true
				})
				if err != nil || !ok {
					t.Fatalf("VisitFutureOrderbookSnapshots(rev=%v,page=%d): ok=%v err=%v", reverse, pageSize, ok, err)
				}
				if len(page) == 0 {
					break
				}
				gotF = append(gotF, page...)
				if len(page) < pageSize {
					break
				}
				cursor = page[len(page)-1]
			}
			if !slices.Equal(gotF, expF) {
				t.Fatalf("future stream mismatch (rev=%v, page=%d): got %d want %d", reverse, pageSize, len(gotF), len(expF))
			}

			                            
			var gotS []string
			cursor = ""
			for {
				var page []string
				err := sv.VisitOrderedKeysAfter(spotPrefix, cursor, pageSize, reverse, func(k string) bool {
					page = append(page, k)
					return true
				})
				if err != nil {
					t.Fatalf("VisitOrderedKeysAfter(rev=%v,page=%d): %v", reverse, pageSize, err)
				}
				if len(page) == 0 {
					break
				}
				gotS = append(gotS, page...)
				if len(page) < pageSize {
					break
				}
				cursor = page[len(page)-1]
			}
			if !slices.Equal(gotS, expS) {
				t.Fatalf("spot key stream mismatch (rev=%v, page=%d): got %d want %d", reverse, pageSize, len(gotS), len(expS))
			}
		}
	}

	                                                                              
	_, err := sv.VisitFutureOrderbookSnapshots(futurePrefix, "", 0, false, func(futureOrderbookEntry) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if err := sv.VisitOrderedKeysAfter(spotPrefix, "", 0, false, func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	hot.ApplyDiff([]WriteOp{{Key: fKeys[0], Del: true}})

	                                              
	badSV := NewStateView(nil, nil).(*overlayStateView)
	badSV.scanFutureBook = func(prefix, startAfter string, limit int, reverse bool) ([]futureOrderbookEntry, bool, error) {
		pk1, _ := db.PriceToKey128("200")
		pk2, _ := db.PriceToKey128("100")
		return []futureOrderbookEntry{
			{priceKey: pk1, orderID: "a"},
			{priceKey: pk2, orderID: "b"},
		}, true, nil
	}
	if _, err := badSV.VisitFutureOrderbookSnapshots(futurePrefix, "", 10, false, func(futureOrderbookEntry) bool { return true }); err == nil {
		t.Fatal("expected non-monotonic future base scan error")
	}
	badSV.scanKeysOrdered = func(prefix string, limit int, reverse bool) ([]string, error) {
		return []string{spotPrefix + "b", spotPrefix + "a"}, nil
	}
	if err := badSV.VisitOrderedKeysAfter(spotPrefix, "", 10, false, func(string) bool { return true }); err == nil {
		t.Fatal("expected non-monotonic ordered key base scan error")
	}
}

type instrumentedFutureCursor struct {
	inner futureOrderbookCursor
	nexts *int
}

func (c *instrumentedFutureCursor) Current() (futureOrderbookEntry, bool) { return c.inner.Current() }
func (c *instrumentedFutureCursor) Next() (bool, error) {
	*c.nexts++
	return c.inner.Next()
}
func (c *instrumentedFutureCursor) Close() { c.inner.Close() }

type instrumentedKeyCursor struct {
	inner orderedKeyCursor
	nexts *int
}

func (c *instrumentedKeyCursor) Current() (string, bool) { return c.inner.Current() }
func (c *instrumentedKeyCursor) Next() (bool, error) {
	*c.nexts++
	return c.inner.Next()
}
func (c *instrumentedKeyCursor) Close() { c.inner.Close() }

func TestA1DeepOrderbookPriceBoundaryEarlyStopScale(t *testing.T) {
	futurePrefix := keys.KeyFutureOrderPriceIndexPrefix("BTC_USDT", pb.OrderSide_SELL, false)
	spotPrefix := keys.KeyOrderPriceIndexPrefix("BTC_USDT", pb.OrderSide_SELL, false)

	for _, depth := range []int{100, 1000, 10000} {
		t.Run(fmt.Sprintf("depth_%d", depth), func(t *testing.T) {
			baseFuture := make(map[string][]byte, depth)
			baseSpot := make(map[string][]byte, depth)
			for i := 0; i < depth; i++ {
				                                                       
				price := fmt.Sprintf("%d", 51000+i%50*10)
				pk, _ := db.PriceToKey128(price)
				fid := fmt.Sprintf("fm-%06d", i)
				baseFuture[futurePrefix+"price:"+pk+"|order_id:"+fid] = makeTestFutureOrderBytes(fid, "0x0000000000000000000000000000000000000001", price, "100", 2, 1)
				sid := fmt.Sprintf("sm-%06d", i)
				baseSpot[spotPrefix+"price:"+pk+"|order_id:"+sid] = makeTestSpotOrderBytes(sid, "0x0000000000000000000000000000000000000001", price, "100", pb.OrderSide_SELL, 1)
			}
			hot := NewHotStateCache()
			rawScan := func(prefix string) (map[string][]byte, error) {
				if prefix == futurePrefix {
					return baseFuture, nil
				}
				if prefix == spotPrefix {
					return baseSpot, nil
				}
				return map[string][]byte{}, nil
			}
			                           
			if c, ok, err := hot.OpenFutureOrderbookCursor(futurePrefix, "", false, rawScan); err != nil || !ok {
				t.Fatalf("warm future cursor: ok=%v err=%v", ok, err)
			} else {
				c.Close()
			}
			if c, ok, err := hot.OpenKeysCursor(spotPrefix, "", false, rawScan); err != nil || !ok {
				t.Fatalf("warm spot cursor: ok=%v err=%v", ok, err)
			} else {
				c.Close()
			}

			futureNexts, spotNexts, batchCalls := 0, 0, 0
			sv := NewStateViewWithLimitScanOrderedBatchKeysAndFuture(
				func(key string) ([]byte, error) { return nil, nil },
				func(ks []string) (map[string][]byte, error) {
					batchCalls++
					return map[string][]byte{}, nil
				},
				rawScan, nil, nil, nil, nil, nil, nil, nil, nil,
			).(*overlayStateView)
			sv.BindOrderbookCursors(
				func(prefix, startAfter string, reverse bool) (futureOrderbookCursor, bool, error) {
					c, ok, err := hot.OpenFutureOrderbookCursor(prefix, startAfter, reverse, rawScan)
					if err != nil || !ok {
						return c, ok, err
					}
					return &instrumentedFutureCursor{inner: c, nexts: &futureNexts}, true, nil
				},
				func(prefix, startAfter string, reverse bool) (orderedKeyCursor, bool, error) {
					c, ok, err := hot.OpenKeysCursor(prefix, startAfter, reverse, rawScan)
					if err != nil || !ok {
						return c, ok, err
					}
					return &instrumentedKeyCursor{inner: c, nexts: &spotNexts}, true, nil
				},
			)
			                                                        
			farPK, _ := db.PriceToKey128("99999")
			sv.Set(futurePrefix+"price:"+farPK+"|order_id:ov-far", makeTestFutureOrderBytes("ov-far", "0x0000000000000000000000000000000000000001", "99999", "100", 2, 2))
			sv.Set(spotPrefix+"price:"+farPK+"|order_id:ov-far", []byte("1"))
			sv.ensureOverlayIndexLocked()
			visitsBefore := sv.overlayIndex.rangeVisits

			                                                               
			fTrades, err := MatchFutureOrderAtHeight(sv, "BTC_USDT", pb.OrderSide_BUY, big.NewInt(100), big.NewInt(50000), false, 0, "0x0000000000000000000000000000000000000009", 2)
			if err != nil || len(fTrades) != 0 {
				t.Fatalf("unexpected future fills=%d err=%v", len(fTrades), err)
			}
			                                                             
			sTrades, err := MatchSpotOrderAtHeight(sv, "BTC_USDT", pb.OrderSide_BUY, big.NewInt(100), big.NewInt(50000), false, 0, "0x0000000000000000000000000000000000000009", 2)
			if err != nil || len(sTrades) != 0 {
				t.Fatalf("unexpected spot fills=%d err=%v", len(sTrades), err)
			}
			visitsDelta := sv.overlayIndex.rangeVisits - visitsBefore
			if futureNexts != 0 || spotNexts != 0 || batchCalls != 0 || visitsDelta > 4 {
				t.Fatalf("depth=%d failed O(1) early stop: futureNexts=%d spotNexts=%d batchCalls=%d btreeVisits=%d",
					depth, futureNexts, spotNexts, batchCalls, visitsDelta)
			}
		})
	}

	                                                                        
	t.Run("head_500_tombstones_and_budget_boundaries", func(t *testing.T) {
		const total = 540
		baseSpot := make(map[string][]byte, total)
		orderStates := make(map[string][]byte, total)
		pk, _ := db.PriceToKey128("100000000")
		var allKeys []string
		const makerAddr = "0x0000000000000000000000000000000000000001"
		orderStates[keys.KeyBalance(makerAddr, FeeToken)] = marshalBalRec(makerAddr, FeeToken, "1000000000")
		for i := 0; i < total; i++ {
			id := fmt.Sprintf("ord-%04d", i)
			k := spotPrefix + "price:" + pk + "|order_id:" + id
			baseSpot[k] = []byte("1")
			orderStates[keys.KeyOrderState(id)] = makeTestSpotOrderBytes(id, makerAddr, "100000000", "100000000", pb.OrderSide_SELL, 1)
			allKeys = append(allKeys, k)
		}
		sort.Strings(allKeys)

		for _, budget := range []int{31, 32, 33} {
			hot := NewHotStateCache()
			rawScan := func(prefix string) (map[string][]byte, error) {
				if prefix == spotPrefix {
					return baseSpot, nil
				}
				return map[string][]byte{}, nil
			}
			sv := NewStateViewWithLimitScanOrderedBatchKeysAndFuture(
				func(key string) ([]byte, error) { return orderStates[key], nil },
				func(ks []string) (map[string][]byte, error) {
					out := make(map[string][]byte, len(ks))
					for _, k := range ks {
						if v, ok := orderStates[k]; ok {
							out[k] = v
						}
					}
					return out, nil
				},
				rawScan, nil, nil, nil, nil, nil, nil, nil, nil,
			).(*overlayStateView)
			sv.BindOrderbookCursors(nil, func(prefix, startAfter string, reverse bool) (orderedKeyCursor, bool, error) {
				return hot.OpenKeysCursor(prefix, startAfter, reverse, rawScan)
			})
			for i := 0; i < 500; i++ {
				sv.Del(allKeys[i])
			}
			trades, err := matchOrderFromSV(sv, keys.KeyOrderPriceIndexPrefix, keys.KeyOrderState, "BTC_USDT",
				pb.OrderSide_BUY, big.NewInt(100000000000), big.NewInt(100000000), false, 200, MarketSpot, 0, "0x0000000000000000000000000000000000000009", false, 2, 0, budget)
			if err != nil {
				t.Fatalf("budget=%d: %v", budget, err)
			}
			if len(trades) != budget {
				t.Fatalf("budget=%d: got %d trades, want exact %d", budget, len(trades), budget)
			}
			if trades[0].MakerOrderID != "ord-0500" || trades[budget-1].MakerOrderID != fmt.Sprintf("ord-%04d", 500+budget-1) {
				t.Fatalf("budget=%d: unexpected first/last trade: %s .. %s", budget, trades[0].MakerOrderID, trades[budget-1].MakerOrderID)
			}
		}
	})
}
