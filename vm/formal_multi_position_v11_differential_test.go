package vm

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"testing"

	"dex/assetid"
	"dex/formal/itftrace"
	"dex/future"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"github.com/stretchr/testify/require"
)

const formalV11MultiPosITFEnv = "DEX_FORMAL_ITF_MULTI_POSITION_V11"

                                                                            
                                                                                          
                                                                                  
                                                                
func TestFormalMultiPositionV11ITFReplay(t *testing.T) {
	if path := os.Getenv(formalV11MultiPosITFEnv); path != "" {
		trace, err := itftrace.Load(path)
		require.NoError(t, err, "load ITF trace %s", path)
		require.GreaterOrEqual(t, len(trace.States), 26, "ITF trace too short")
		for i, st := range trace.States {
			rawState, ok := st.Values["state"]
			if !ok {
				rawState, err = json.Marshal(st.Values)
				require.NoError(t, err)
			}
			var s struct {
				V11Active         bool `json:"v11Active"`
				OkMp2Isolation    bool `json:"okMp2Isolation"`
				OkMp3FifoAndClose bool `json:"okMp3FifoAndClose"`
				OkMp4RemoveMargin bool `json:"okMp4RemoveMargin"`
			}
			require.NoError(t, json.Unmarshal(rawState, &s), "state %d decode", i)
			require.True(t, s.OkMp2Isolation && s.OkMp3FifoAndClose && s.OkMp4RemoveMargin,
				"state %d witness false: mp2=%v mp3=%v mp4=%v", i, s.OkMp2Isolation, s.OkMp3FifoAndClose, s.OkMp4RemoveMargin)
			if i > 0 {
				require.True(t, s.V11Active, "state %d expected v11Active=true", i)
			}
		}
	}

	                                                                                        
	                                                                                                   
	                                                                                                
	mgr := newOrderExpiryPerfManager(t, "v11-mp-formal-diff")
	cache := NewHotStateCache()
	pair := protocol.OraclePerpPair("TSLA")
	p100 := new(big.Int).Mul(big.NewInt(100), protocol.OracleWAD)
	q10 := big.NewInt(10 * 1e8)                       

	alice := "0x00000000000000000000000000000000000010a1"
	bob := "0x00000000000000000000000000000000000010b2"
	sessAddr := "session:000000000000000000000000000010c3"

	                                                                                    
	seedSV, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(1)
	idBytes, err := protocol.EncodeMarketIdentity("TSLA", assetid.ETHDAI)
	require.NoError(t, err)
	seedSV.Set(keys.KeyFutureMarketConfig(pair), idBytes)
	for _, a := range []string{alice, bob, sessAddr} {
		fundV11Account(seedSV, a, 500_000)
	}
	legacyPos := &future.Position{
		ID: fmt.Sprintf("%s_%s_%d_legacy", alice, pair, future.Long), Owner: alice, Pair: pair, Side: future.Long,
		EntryPrice: new(big.Int).Set(p100), Quantity: new(big.Int).Set(q10),
		Margin: future.CalcRequiredMargin(q10, p100, 10), Status: future.StatusOpen, OpenHeight: 1,
	}
	require.NoError(t, (&svPositionStore{sv: seedSV, height: 1}).SetPosition(legacyPos))
	commitOrderExpiryRealView(t, mgr, cache, 1, seedSV)

	                                                                                                            
	sv2, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv2.BindExecutionHeight(2)
	require.NoError(t, migrateV11(sv2, protocol.Local20ChainID, 2))
	setupV11MultiPosMarket(t, sv2, pair, "TSLA", 2, p100, 10, 500)
	commitOrderExpiryRealView(t, mgr, cache, 2, sv2)

	                                                                                                       
	sv, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv.BindExecutionHeight(3)
	_, err = execFutureOrderTx(t, sv, "df_s1", bob, pair, future.Short, q10, p100, 10, false, "", 3)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv, "df_b1", alice, pair, future.Long, q10, p100, 10, false, "", 3)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv, "df_s2", sessAddr, pair, future.Short, q10, p100, 2, false, "", 3)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv, "df_b2", alice, pair, future.Long, q10, p100, 10, false, "", 3)
	require.NoError(t, err)
	assertV11MultiPosConservation(t, sv, 3)
	commitOrderExpiryRealView(t, mgr, cache, 3, sv)

	                                                                                                       
	                                                                      
	sv3, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv3.BindExecutionHeight(4)
	store := &svPositionStore{sv: sv3, height: 4}
	aliceFifo, err := store.GetOpenPositionsFIFO(alice, pair, future.Long, nil)
	require.NoError(t, err)
	require.Len(t, aliceFifo, 3)
	require.Equal(t, legacyPos.ID, aliceFifo[0].ID)
	require.Equal(t, uint64(0), aliceFifo[0].FifoSeq)
	require.Equal(t, uint64(1), aliceFifo[1].FifoSeq)
	require.Equal(t, uint64(2), aliceFifo[2].FifoSeq)

	                                                                      
	sessFifo, err := store.GetOpenPositionsFIFO(sessAddr, pair, future.Short, nil)
	require.NoError(t, err)
	require.Len(t, sessFifo, 1)
	eng := newFutureEngine(sv3, 4)
	addAmt := new(big.Int).Mul(big.NewInt(200), protocol.OracleWAD)
	require.NoError(t, eng.AddMargin(sessFifo[0].ID, addAmt))
	tooMuch := new(big.Int).Mul(big.NewInt(201), protocol.OracleWAD)
	require.Error(t, eng.RemoveMarginWithMaxLeverage(sessFifo[0].ID, tooMuch, 2), "must reject Session >2x remove")
	require.NoError(t, eng.RemoveMarginWithMaxLeverage(sessFifo[0].ID, addAmt, 2), "must allow exact 2x remove")
	                                                                                                  
	require.Error(t, eng.RemoveMargin(aliceFifo[1].ID, big.NewInt(1)), "must reject Market >10x remove")

	                                                                                                              
	q20 := big.NewInt(20 * 1e8)
	_, err = execFutureOrderTx(t, sv3, "df_cb1", bob, pair, future.Long, q20, p100, 10, false, "", 4)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv3, "df_tc1", alice, pair, future.Short, q20, p100, 10, true, aliceFifo[2].ID, 4)
	require.NoError(t, err)
	afterTarget, err := store.GetOpenPositionsFIFO(alice, pair, future.Long, nil)
	require.NoError(t, err)
	require.Len(t, afterTarget, 2)
	require.Equal(t, legacyPos.ID, afterTarget[0].ID)
	require.Equal(t, aliceFifo[1].ID, afterTarget[1].ID)
	shortCnt, err := store.GetOpenPositionCount(alice, pair, future.Short)
	require.NoError(t, err)
	require.Zero(t, shortCnt)

	                                                                                        
	if raw, ok, _ := sv3.Get(keys.KeyFutureOrderState("df_cb1")); ok && len(raw) > 0 {
		var st pb.FutureOrderState
		require.NoError(t, unmarshalProtoCompat(raw, &st))
		if st.Status == pb.FutureOrderStatus_FUTURE_ORDER_OPEN {
			_, _, err = cancelFutureOpenOrderState(sv3, &st, 4, "future_order_margin_unfreeze")
			require.NoError(t, err)
		}
	}

	                                                                                          
	q15 := big.NewInt(15 * 1e8)
	_, err = execFutureOrderTx(t, sv3, "df_fb1", bob, pair, future.Long, q15, p100, 10, false, "", 4)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv3, "df_fs1", alice, pair, future.Short, q15, p100, 10, false, "", 4)
	require.NoError(t, err)
	afterFifo, err := store.GetOpenPositionsFIFO(alice, pair, future.Long, nil)
	require.NoError(t, err)
	require.Len(t, afterFifo, 1)
	require.Equal(t, aliceFifo[1].ID, afterFifo[0].ID)
	require.Equal(t, 0, afterFifo[0].Quantity.Cmp(big.NewInt(5*1e8)))

	                                                                    
	bb, ba := bestBookPrices(t, sv3, pair)
	if bb != nil && ba != nil {
		require.Less(t, bb.Cmp(ba), 0, "orderbook must never cross")
	}
	assertV11MultiPosConservation(t, sv3, 4)
	commitOrderExpiryRealView(t, mgr, cache, 4, sv3)
}
