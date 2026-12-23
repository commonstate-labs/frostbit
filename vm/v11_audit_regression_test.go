package vm

import (
	"crypto/ecdsa"
	"math/big"
	"testing"

	"dex/assetid"
	"dex/future"
	"dex/keys"
	oracleconsensus "dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"
	"dex/rent"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

                                                                                     
                                                                                                                                
                                                                                                            
                                                                                                                  
func TestV11AuditP1DelayedCorporateSplitEffectiveHeightAndDelistCleanup(t *testing.T) {
	v1Key, v1Addr := newSecpKey(t)
	v2Key, v2Addr := newSecpKey(t)
	v3Key, v3Addr := newSecpKey(t)
	makerKey, makerAddr := newSecpKey(t)
	takerKey, takerAddr := newSecpKey(t)

	btcPair := protocol.OraclePerpPair("BTC")
	ethPair := protocol.OraclePerpPair("ETH")
	oneWad := protocol.OracleWAD
	price200 := new(big.Int).Mul(big.NewInt(200), oneWad)
	price100 := new(big.Int).Mul(big.NewInt(100), oneWad)

	env := newV11TestEnv(t, "v11-audit-split", protocol.Local20ChainID, func(sv StateView) {
		seedActiveMinerInView(t, sv, 1, v1Addr, 320_000_000_000)
		seedActiveMinerInView(t, sv, 2, v2Addr, 320_000_000_000)
		seedActiveMinerInView(t, sv, 3, v3Addr, 320_000_000_000)
		for _, a := range []string{v1Addr, v2Addr, v3Addr, makerAddr, takerAddr} {
			setAccountBalanceAdjustTotal(sv, a, assetid.FB, big.NewInt(50_000_000_000), "0x0000000000000000000000000000000000000f01")
			setAccountBalanceAdjustTotal(sv, a, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(200000), oneWad), "0x0000000000000000000000000000000000000f01")
		}
	})

	env.commit(1, 1765720005)
	env.commit(2, 1765720010)               

	                                       
	svSeed := NewStateView(env.mgr.Get, env.mgr.Scan)
	gcfg := oracleconsensus.DefaultGlobalConfig(protocol.Local20ChainID)
	gcfg.RoundIntervalBlocks = 1000
	require.NoError(t, saveOracleGlobalConfig(svSeed, gcfg))
	for _, pair := range []string{btcPair, ethPair} {
		require.NoError(t, saveOracleMarketRuntime(svSeed, &pb.OracleMarketRuntimeState{
			Pair: pair, SessionMode: pb.OracleSessionMode_ORACLE_SESSION_NORMAL,
			Protection: pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
			AnchorIndexWad: price200.String(), InternalRefWad: price200.String(), LastPriceHeight: 2,
		}))
		svSeed.Set(keys.KeySpotLastPrice(pair), price200.Bytes())
		svSeed.Set(keys.KeyFutureMarkPrice(pair), price200.Bytes())
	}
	_, err := env.mgr.SyncStateUpdates(3, writeOpsAsInterfaces(svSeed.Diff()))
	require.NoError(t, err)

	                                                
	sellTx := signSecpTx(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "100000000", Price: price200.String(), Leverage: 5,
	}}})
	buyTx := signSecpTx(t, takerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: takerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(takerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Long), Quantity: "100000000", Price: price200.String(), Leverage: 5,
	}}})
	rcs4 := env.commit(4, 1765720020, sellTx, buyTx)
	require.Equal(t, "SUCCEED", rcs4[buyTx.GetTxId()].Status, rcs4[buyTx.GetTxId()].Error)

	                                                                                          
	splitProp := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "Delayed 2:1 split at H=35",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT,
			CorporateSplit: &pb.OracleCorporateSplitAction{
				Pair: btcPair, Numerator: "2", Denominator: "1", EffectiveHeight: 35,
			},
		}},
	}}})
	v1Y := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v2Y := signSecpTx(t, v2Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v2Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v2Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v3Y := signSecpTx(t, v3Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v3Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v3Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	rcs5 := env.commit(5, 1765720025, splitProp, v1Y, v2Y, v3Y)
	require.Equal(t, "SUCCEED", rcs5[splitProp.GetTxId()].Status, rcs5[splitProp.GetTxId()].Error)

	                                                                                                     
	env.advanceTo(6, 25, 1765720000)
	mark25, err := env.mgr.Get(keys.KeyFutureMarkPrice(btcPair))
	require.NoError(t, err)
	require.Equal(t, price200.String(), new(big.Int).SetBytes(mark25).String(), "must NOT execute split early at gov ExecuteHeight=25")
	_, err = env.mgr.Get(keys.KeyOraclePendingSplit(btcPair))
	require.NoError(t, err, "pending split key must be persisted at H=25")

	                                                                         
	dupSplitProp := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "Duplicate pending split",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT,
			CorporateSplit: &pb.OracleCorporateSplitAction{
				Pair: btcPair, Numerator: "3", Denominator: "1", EffectiveHeight: 40,
			},
		}},
	}}})
	rcs26 := env.commit(26, 1765720130, dupSplitProp)
	require.Equal(t, "FAILED", rcs26[dupSplitProp.GetTxId()].Status)

	                                                                                                                                               
	sv34 := NewStateView(env.mgr.Get, env.mgr.Scan)
	posBefore, err := (&svPositionStore{sv: sv34}).GetAllOpenPositions(btcPair)
	require.NoError(t, err)
	require.Len(t, posBefore, 2)
	origMargin := new(big.Int).Add(posBefore[0].Margin, posBefore[1].Margin)

	env.advanceTo(27, 34, 1765720000)
	mark34, _ := env.mgr.Get(keys.KeyFutureMarkPrice(btcPair))
	require.Equal(t, price200.String(), new(big.Int).SetBytes(mark34).String())

	env.commit(35, 1765720175)
	mark35, err := env.mgr.Get(keys.KeyFutureMarkPrice(btcPair))
	require.NoError(t, err)
	require.Equal(t, price100.String(), new(big.Int).SetBytes(mark35).String(), "delayed 2:1 split MUST take effect precisely at effective_height=35")
	_, err = env.mgr.Get(keys.KeyOraclePendingSplit(btcPair))
	require.Error(t, err, "pending split key must be deleted after execution")

	sv35 := NewStateView(env.mgr.Get, env.mgr.Scan)
	posAfter, err := (&svPositionStore{sv: sv35}).GetAllOpenPositions(btcPair)
	require.NoError(t, err)
	require.Len(t, posAfter, 2)
	require.Equal(t, "200000000", posAfter[0].Quantity.String())
	require.Equal(t, origMargin.String(), new(big.Int).Add(posAfter[0].Margin, posAfter[1].Margin).String())

	                                                                                                                      
	ethSplit := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "ETH split H=100",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT,
			CorporateSplit: &pb.OracleCorporateSplitAction{Pair: ethPair, Numerator: "2", Denominator: "1", EffectiveHeight: 100},
		}},
	}}})
	v1Y2 := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v2Y2 := signSecpTx(t, v2Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v2Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v2Addr), Fee: "1000"},
		ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v3Y2 := signSecpTx(t, v3Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v3Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v3Addr), Fee: "1000"},
		ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	env.commit(36, 1765720180, ethSplit, v1Y2, v2Y2, v3Y2)
	env.advanceTo(37, 56, 1765720000)                                       
	_, err = env.mgr.Get(keys.KeyOraclePendingSplit(ethPair))
	require.NoError(t, err)

	ethDelist := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "Delist ETH immediately at exec",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST, TargetPair: ethPair, TargetHeight: 77,
		}},
	}}})
	v1Y3 := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		ProposalId: 3, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v2Y3 := signSecpTx(t, v2Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v2Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v2Addr), Fee: "1000"},
		ProposalId: 3, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v3Y3 := signSecpTx(t, v3Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v3Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v3Addr), Fee: "1000"},
		ProposalId: 3, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	env.commit(57, 1765720285, ethDelist, v1Y3, v2Y3, v3Y3)
	env.advanceTo(58, 77, 1765720000)
	_, err = env.mgr.Get(keys.KeyOraclePendingSplit(ethPair))
	require.Error(t, err, "delisting must delete orphaned pending split key")
	_, err = env.mgr.Get(keys.KeyOracleLifecycleDue(100, ethPair))
	require.Error(t, err, "delisting must delete orphaned lifecycle due key for pending split")
}

                                                                           
                                                                                                                               
                                                                                      
func TestV11AuditP1DelistAndSplitDustAutoSweepsClosingSession(t *testing.T) {
	v1Key, v1Addr := newSecpKey(t)
	v2Key, v2Addr := newSecpKey(t)
	v3Key, v3Addr := newSecpKey(t)
	ownerKey, ownerAddr := newSecpKey(t)
	sessKey, _ := newSecpKey(t)
	makerKey, makerAddr := newSecpKey(t)

	btcPair := protocol.OraclePerpPair("BTC")
	oneWad := protocol.OracleWAD
	btcPrice := new(big.Int).Mul(big.NewInt(50000), oneWad)

	env := newV11TestEnv(t, "v11-audit-closing-delist", protocol.Local20ChainID, func(sv StateView) {
		seedActiveMinerInView(t, sv, 1, v1Addr, 320_000_000_000)
		seedActiveMinerInView(t, sv, 2, v2Addr, 320_000_000_000)
		seedActiveMinerInView(t, sv, 3, v3Addr, 320_000_000_000)
		for _, a := range []string{v1Addr, v2Addr, v3Addr, ownerAddr, makerAddr} {
			setAccountBalanceAdjustTotal(sv, a, assetid.FB, big.NewInt(50_000_000_000), "0x0000000000000000000000000000000000000f01")
			setAccountBalanceAdjustTotal(sv, a, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(200000), oneWad), "0x0000000000000000000000000000000000000f01")
		}
	})

	env.commit(1, 1765720005)
	env.commit(2, 1765720010)
	svSeed := NewStateView(env.mgr.Get, env.mgr.Scan)
	gcfg := oracleconsensus.DefaultGlobalConfig(protocol.Local20ChainID)
	gcfg.RoundIntervalBlocks = 1000
	require.NoError(t, saveOracleGlobalConfig(svSeed, gcfg))
	require.NoError(t, saveOracleMarketRuntime(svSeed, &pb.OracleMarketRuntimeState{
		Pair: btcPair, SessionMode: pb.OracleSessionMode_ORACLE_SESSION_NORMAL,
		Protection: pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
		AnchorIndexWad: btcPrice.String(), InternalRefWad: btcPrice.String(), LastPriceHeight: 2,
	}))
	svSeed.Set(keys.KeySpotLastPrice(btcPair), btcPrice.Bytes())
	svSeed.Set(keys.KeyFutureMarkPrice(btcPair), btcPrice.Bytes())
	_, err := env.mgr.SyncStateUpdates(3, writeOpsAsInterfaces(svSeed.Diff()))
	require.NoError(t, err)

	                                                                                                                                    
	sessPub := crypto.CompressPubkey(&sessKey.PublicKey)
	createNonce := env.nextNonce(ownerAddr)
	sid := protocol.DeriveSessionID(protocol.Local20ChainID, ownerAddr, createNonce, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), sessPub)
	saddr := protocol.SessionAddressFromID(sid)

	createTx := signSecpTx(t, ownerKey, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
		Base:             &pb.BaseMessage{FromAddress: ownerAddr, ChainId: protocol.Local20ChainID, Nonce: createNonce, Fee: "1000"},
		SessionAlgo:      pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX,
		SessionPublicKey: sessPub,
		AllowedPairs:     []string{btcPair},
		MaxLeverage:      10,
		ExpiresAtHeight:  200,
		InitialFunds: []*pb.SessionTokenAmount{
			{Token: assetid.FB, Amount: "100000000"},
			{Token: assetid.ETHDAI, Amount: new(big.Int).Mul(big.NewInt(15000), oneWad).String()},
		},
	}}})
	rcs4 := env.commit(4, 1765720020, createTx)
	require.Equal(t, "SUCCEED", rcs4[createTx.GetTxId()].Status, rcs4[createTx.GetTxId()].Error)

	makerSell := signSecpTx(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "100000000", Price: btcPrice.String(), Leverage: 5,
	}}})
	sessBuy := signSecpTx(t, sessKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: saddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(saddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Long), Quantity: "100000000", Price: btcPrice.String(), Leverage: 5,
	}}})
	rcs5 := env.commit(5, 1765720025, makerSell, sessBuy)
	require.Equal(t, "SUCCEED", rcs5[sessBuy.GetTxId()].Status, rcs5[sessBuy.GetTxId()].Error)

	revokeTx := signSecpTx(t, ownerKey, &pb.AnyTx{Content: &pb.AnyTx_SessionRevokeTx{SessionRevokeTx: &pb.SessionRevokeTx{
		Base: &pb.BaseMessage{FromAddress: ownerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(ownerAddr), Fee: "1000"},
		SessionId: sid,
	}}})
	rcs6 := env.commit(6, 1765720030, revokeTx)
	require.Equal(t, "SUCCEED", rcs6[revokeTx.GetTxId()].Status)
	recRaw6, err := env.mgr.Get(keys.KeySession(sid))
	require.NoError(t, err)
	var rec6 pb.SessionRecord
	require.NoError(t, proto.Unmarshal(recRaw6, &rec6))
	require.Equal(t, pb.SessionStatus_SESSION_STATUS_CLOSING, rec6.Status)

	                                                                                                                               
	ownerDAIBeforeDelist := env.bal(ownerAddr, assetid.ETHDAI)
	delistProp := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "Scheduled delist BTC at H=30",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST, TargetPair: btcPair, TargetHeight: 30,
		}},
	}}})
	v1Y := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v2Y := signSecpTx(t, v2Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v2Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v2Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v3Y := signSecpTx(t, v3Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v3Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v3Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	env.commit(7, 1765720035, delistProp, v1Y, v2Y, v3Y)
	env.advanceTo(8, 30, 1765720000)

	                                                                                                                                    
	_, err = env.mgr.Get(keys.KeySession(sid))
	require.Error(t, err, "CLOSING session must auto-delete in the same block when market delisting settles its last position")
	require.Equal(t, int64(0), env.bal(saddr, assetid.ETHDAI).Int64(), "session sub-ledger must have zero remaining ETH.DAI")
	ownerDAIAfterDelist := env.bal(ownerAddr, assetid.ETHDAI)
	expectedRefund := new(big.Int).Mul(big.NewInt(10000), oneWad)
	require.Equal(t, expectedRefund.String(), new(big.Int).Sub(ownerDAIAfterDelist, ownerDAIBeforeDelist).String())
}

                                                                                         
                                                                                                                  
                                                                                                                              
func TestV11AuditP1LegacyUnpermissionedScheduledDelistAndNonDAIConservation(t *testing.T) {
	v1Key, v1Addr := newSecpKey(t)
	v2Key, v2Addr := newSecpKey(t)
	v3Key, v3Addr := newSecpKey(t)
	traderAddr := "0x0000000000000000000000000000000000000aaa"

	legacyPair := "XRP_" + assetid.FB
	oneWad := protocol.OracleWAD
	posMarginFB := big.NewInt(500_000_000)         
	legacyInsFB := big.NewInt(250_000_000)                                                                              

	env := newV11TestEnv(t, "v11-audit-legacy-delist", protocol.Local20ChainID, func(sv StateView) {
		seedActiveMinerInView(t, sv, 1, v1Addr, 320_000_000_000)
		seedActiveMinerInView(t, sv, 2, v2Addr, 320_000_000_000)
		seedActiveMinerInView(t, sv, 3, v3Addr, 320_000_000_000)
		for _, a := range []string{v1Addr, v2Addr, v3Addr, traderAddr} {
			setAccountBalanceAdjustTotal(sv, a, assetid.FB, big.NewInt(50_000_000_000), "0x0000000000000000000000000000000000000f01")
		}
		enc, err := protocol.EncodeMarketIdentity("XRP", assetid.FB)
		require.NoError(t, err)
		sv.Set(keys.KeyFutureMarketConfig(legacyPair), enc)
		sv.Set(keys.KeySpotLastPrice(legacyPair), oneWad.Bytes())
		sv.Set(keys.KeyFutureMarkPrice(legacyPair), oneWad.Bytes())
		sv.Set(keys.KeyFutureInsuranceFund(legacyPair), legacyInsFB.Bytes())

		                                                                         
		pBal := GetBalance(sv, "0x0000000000000000000000000000000000000f01", assetid.FB)
		pCur, _ := parseBalanceStrict("p", pBal.Balance)
		pBal.Balance = new(big.Int).Sub(pCur, new(big.Int).Add(posMarginFB, legacyInsFB)).String()
		SetBalance(sv, "0x0000000000000000000000000000000000000f01", assetid.FB, pBal)

		require.NoError(t, (&svPositionStore{sv: sv}).SetPosition(&future.Position{
			ID: "legacy-xrp-fb-1", Owner: traderAddr, Pair: legacyPair, Side: future.Long,
			EntryPrice: new(big.Int).Set(oneWad), Quantity: big.NewInt(1e8),
			Margin: posMarginFB, Status: future.StatusOpen, OpenHeight: 1,
			LastCumulativeFunding: new(big.Int), FirstCumulativeFunding: new(big.Int),
			SettledFunding: new(big.Int), LastSettledFunding: new(big.Int),
			RealizedPnL: new(big.Int), ADLWithheldPnL: new(big.Int),
			ClosedQty: new(big.Int), ExitNotional: new(big.Int), MaxQuantity: big.NewInt(1e8), InitialMargin: posMarginFB,
		}))
	})

	env.commit(1, 1765720005)
	env.commit(2, 1765720010)                                                                           

	mktRaw, err := env.mgr.Get(keys.KeyOracleMarket(legacyPair))
	require.NoError(t, err)
	var mkt pb.OracleMarket
	require.NoError(t, proto.Unmarshal(mktRaw, &mkt))
	require.True(t, mkt.LegacyUnpermissioned)
	require.Equal(t, pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY, mkt.Status)

	                                                                                                                          
	delistProp := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "Scheduled delist legacy XRP_FB at H=28",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST, TargetPair: legacyPair, TargetHeight: 28,
		}},
	}}})
	v1Y := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v2Y := signSecpTx(t, v2Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v2Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v2Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v3Y := signSecpTx(t, v3Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v3Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v3Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	env.commit(3, 1765720015, delistProp, v1Y, v2Y, v3Y)
	env.advanceTo(4, 27, 1765720000)

	supplyBefore28 := env.supply(assetid.FB)
	traderFBBefore28 := env.bal(traderAddr, assetid.FB)
	_ = rent.RecycleFundAccount
	env.commit(28, 1765720140)                                                                                

	mktRawAfter, err := env.mgr.Get(keys.KeyOracleMarket(legacyPair))
	require.NoError(t, err)
	var mktAfter pb.OracleMarket
	require.NoError(t, proto.Unmarshal(mktRawAfter, &mktAfter))
	require.Equal(t, pb.OracleMarketStatus_ORACLE_MARKET_DELISTED, mktAfter.Status, "LegacyUnpermissioned market must transition to DELISTED at SettleHeight")

	                                                                                                                         
	_, err = env.mgr.Get(keys.KeyFutureInsuranceFund(legacyPair))
	require.Error(t, err)
	require.Equal(t, posMarginFB.String(), new(big.Int).Sub(env.bal(traderAddr, assetid.FB), traderFBBefore28).String())
	blkReward28 := CalculateBlockRewardForChain(protocol.Local20ChainID, 28)
	wantSup28 := new(big.Int).Sub(new(big.Int).Add(supplyBefore28, blkReward28), legacyInsFB)
	require.Equal(t, wantSup28.String(), env.supply(assetid.FB).String())
}

                                                                                           
                                                                                                                          
                                                                                                                                                    
                                                                                                                               
                                                                                                                              
func TestV11AuditDisableFeedProtectsMarketAndIntervalChangeCleansStaleReports(t *testing.T) {
	v1Key, v1Addr := newSecpKey(t)
	v2Key, v2Addr := newSecpKey(t)
	v3Key, v3Addr := newSecpKey(t)
	makerKey, makerAddr := newSecpKey(t)

	btcPair := protocol.OraclePerpPair("BTC")
	btcFeedID := protocol.OracleCryptoFeedID("BTC")
	price100 := new(big.Int).Mul(big.NewInt(100), protocol.OracleWAD)

	env := newV11TestEnv(t, "v11-audit-feed-disable", protocol.Local20ChainID, func(sv StateView) {
		seedActiveMinerInView(t, sv, 1, v1Addr, 320_000_000_000)
		seedActiveMinerInView(t, sv, 2, v2Addr, 320_000_000_000)
		seedActiveMinerInView(t, sv, 3, v3Addr, 320_000_000_000)
		for _, a := range []string{v1Addr, v2Addr, v3Addr, makerAddr} {
			setAccountBalanceAdjustTotal(sv, a, assetid.FB, big.NewInt(50_000_000_000), "0x0000000000000000000000000000000000000f01")
			setAccountBalanceAdjustTotal(sv, a, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(200000), protocol.OracleWAD), "0x0000000000000000000000000000000000000f01")
		}
	})
	env.commit(1, 1765720005)
	env.commit(2, 1765720010)                                               

	mkReport := func(key *ecdsa.PrivateKey, addr string, round, ts, ver uint64) *pb.AnyTx {
		return signSecpTx(t, key, &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{
			Base:  &pb.BaseMessage{FromAddress: addr, ChainId: protocol.Local20ChainID, Nonce: 0, Fee: "1000"},
			Round: round,
			Quotes: []*pb.OracleFeedQuote{{
				FeedId: btcFeedID, FeedVersion: ver, PriceWad: price100.String(),
				SourceCount: 3, SourceSpreadBps: 10, MinSourceTs: int64(ts), MaxSourceTs: int64(ts),
			}},
		}}})
	}
	loadRT := func() *pb.OracleMarketRuntimeState {
		raw, gErr := env.mgr.Get(keys.KeyOracleMarketRuntime(btcPair))
		require.NoError(t, gErr)
		var rt pb.OracleMarketRuntimeState
		require.NoError(t, proto.Unmarshal(raw, &rt))
		return &rt
	}
	loadFeed := func() *pb.OracleFeed {
		raw, gErr := env.mgr.Get(keys.KeyOracleFeed(btcFeedID))
		require.NoError(t, gErr)
		var f pb.OracleFeed
		require.NoError(t, proto.Unmarshal(raw, &f))
		return &f
	}
	loadFeedSt := func() *pb.OracleFeedState {
		raw, gErr := env.mgr.Get(keys.KeyOracleFeedState(btcFeedID))
		require.NoError(t, gErr)
		var st pb.OracleFeedState
		require.NoError(t, proto.Unmarshal(raw, &st))
		return &st
	}

	                                                                               
	rep3V1 := mkReport(v1Key, v1Addr, 1, 1765720015, 1)
	rcs3 := env.commit(3, 1765720015,
		rep3V1,
		mkReport(v2Key, v2Addr, 1, 1765720015, 1),
		mkReport(v3Key, v3Addr, 1, 1765720015, 1),
	)
	require.Equal(t, "SUCCEED", rcs3[rep3V1.GetTxId()].Status, rcs3[rep3V1.GetTxId()].Error)
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_NONE, loadRT().Protection)
	require.True(t, loadFeedSt().Valid)

	                                                                         
	disabledFeed := proto.Clone(loadFeed()).(*pb.OracleFeed)
	disabledFeed.Enabled = false
	propDisable := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:          &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title:         "Disable BTC feed",
		OracleActions: []*pb.GovOracleAction{{Kind: pb.GovOracleActionKind_GOV_ORACLE_UPSERT_FEED, Feed: disabledFeed}},
	}}})
	v1Y1 := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"}, ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v2Y1 := signSecpTx(t, v2Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v2Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v2Addr), Fee: "1000"}, ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v3Y1 := signSecpTx(t, v3Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v3Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v3Addr), Fee: "1000"}, ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	env.commit(4, 1765720020, propDisable, v1Y1, v2Y1, v3Y1)
	                                                                 
	for h := uint64(5); h <= 23; h++ {
		if h%2 == 1 {
			r := protocol.OracleRoundForHeight(h, 2)
			ts := uint64(1765720000 + int64(h)*5)
			env.commit(h, int64(ts), mkReport(v1Key, v1Addr, r, ts, 1), mkReport(v2Key, v2Addr, r, ts, 1), mkReport(v3Key, v3Addr, r, ts, 1))
		} else {
			env.commit(h, 1765720000+int64(h)*5)
		}
	}
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_NONE, loadRT().Protection)

	                                                                                        
	env.commit(24, 1765720120)
	require.False(t, loadFeed().Enabled)
	require.False(t, loadFeedSt().Valid)
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE, loadRT().Protection)

	                                                           
	openBlocked := signSecpTx(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "100000000", Price: price100.String(), Leverage: 5,
	}}})
	rcs25 := env.commit(25, 1765720125, openBlocked)
	require.Equal(t, "FAILED", rcs25[openBlocked.GetTxId()].Status)
	require.Contains(t, rcs25[openBlocked.GetTxId()].Error, "blocks new risk")

	                                                                                                                                 
	reEnabledFeed := proto.Clone(loadFeed()).(*pb.OracleFeed)
	reEnabledFeed.Enabled = true
	propEnable := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:          &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title:         "Re-enable BTC feed",
		OracleActions: []*pb.GovOracleAction{{Kind: pb.GovOracleActionKind_GOV_ORACLE_UPSERT_FEED, Feed: reEnabledFeed}},
	}}})
	v1Y2 := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"}, ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v2Y2 := signSecpTx(t, v2Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v2Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v2Addr), Fee: "1000"}, ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v3Y2 := signSecpTx(t, v3Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v3Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v3Addr), Fee: "1000"}, ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	env.commit(26, 1765720130, propEnable, v1Y2, v2Y2, v3Y2)
	env.advanceTo(27, 47, 1765720000)
	require.True(t, loadFeed().Enabled)
	require.Equal(t, uint64(3), loadFeed().Version)
	require.False(t, loadFeedSt().Valid)
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE, loadRT().Protection)

	                                                                                     
	r49 := protocol.OracleRoundForHeight(49, 2)
	ts49 := uint64(1765720000 + 49*5)
	env.commit(48, int64(ts49-5))
	env.commit(49, int64(ts49), mkReport(v1Key, v1Addr, r49, ts49, 3), mkReport(v2Key, v2Addr, r49, ts49, 3), mkReport(v3Key, v3Addr, r49, ts49, 3))
	require.True(t, loadFeedSt().Valid)
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_NONE, loadRT().Protection)

	                                                                                                                                    
	svDirect := NewStateView(env.mgr.Get, env.mgr.Scan)
	directFeed := proto.Clone(loadFeed()).(*pb.OracleFeed)
	directFeed.Enabled = false
	directRaw, err := proto.Marshal(directFeed)
	require.NoError(t, err)
	svDirect.Set(keys.KeyOracleFeed(btcFeedID), directRaw)
	_, err = env.mgr.SyncStateUpdates(49, writeOpsAsInterfaces(svDirect.Diff()))
	require.NoError(t, err)
	env.commit(50, 1765720250)
	env.commit(51, 1765720255)
	require.False(t, loadFeedSt().Valid)
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE, loadRT().Protection)

	                                                                                                                               
	svCfg := NewStateView(env.mgr.Get, env.mgr.Scan)
	prevRound51 := protocol.OracleRoundForHeight(51, 2)      
	oldRepKey := keys.KeyOracleRoundReport(prevRound51, v1Addr)
	svCfg.Set(oldRepKey, []byte{1})
	require.NoError(t, applyGovOracleActionsHook(svCfg, protocol.Local20ChainID, 51, []*pb.GovOracleAction{{
		Kind:      pb.GovOracleActionKind_GOV_ORACLE_UPDATE_GLOBAL_CFG,
		GlobalCfg: &pb.OracleGlobalConfig{RoundIntervalBlocks: 1, QuorumBps: 6667},
	}}))
	nextCfg, err := loadOracleGlobalConfig(svCfg, protocol.Local20ChainID)
	require.NoError(t, err)
	require.Equal(t, uint64(2), nextCfg.ConfigVersion)
	require.Equal(t, uint64(1), nextCfg.RoundIntervalBlocks)
	_, exists, err := svCfg.Get(oldRepKey)
	require.NoError(t, err)
	require.False(t, exists, "stale round report key must be deleted when round interval changes")
}

func TestV11AuditDisabledFeedAcrossScheduledClose(t *testing.T) {
	const chainID = protocol.Local20ChainID
	const start = int64(1765832400 - 25*5)                         
	fid, pair := protocol.OracleUSEquityFeedID("AAPL"), protocol.OraclePerpPair("AAPL")
	wad := func(n int64) string { return new(big.Int).Mul(big.NewInt(n), protocol.OracleWAD).String() }
	var priv [3]*ecdsa.PrivateKey
	var addr [3]string
	env := newV11TestEnv(t, "v11-feed-close", chainID, func(sv StateView) {
		for i := range addr {
			priv[i], addr[i] = newSecpKey(t)
			seedActiveMinerInView(t, sv, uint32(i+1), addr[i], 320_000_000_000)
			const proposer = "0x0000000000000000000000000000000000000f01"
			setAccountBalanceAdjustTotal(sv, addr[i], assetid.FB, big.NewInt(50_000_000_000), proposer)
			setAccountBalanceAdjustTotal(sv, addr[i], assetid.ETHDAI, new(big.Int).Mul(big.NewInt(200000), protocol.OracleWAD), proposer)
		}
	})
	read := func(key string, dst proto.Message) {
		t.Helper()
		raw, err := env.mgr.Get(key)
		require.NoError(t, err)
		require.NoError(t, proto.Unmarshal(raw, dst))
	}
	runtime := func() *pb.OracleMarketRuntimeState {
		rt := &pb.OracleMarketRuntimeState{}
		read(keys.KeyOracleMarketRuntime(pair), rt)
		return rt
	}
	base := func(i int) *pb.BaseMessage {
		return &pb.BaseMessage{FromAddress: addr[i], ChainId: chainID, Nonce: env.nextNonce(addr[i]), Fee: "1000"}
	}
	commitOK := func(h uint64, ts int64, txs []*pb.AnyTx) {
		t.Helper()
		rcs := env.commit(h, ts, txs...)
		for _, tx := range txs {
			rc := rcs[tx.GetTxId()]
			require.NotNil(t, rc)
			require.Equal(t, "SUCCEED", rc.Status, rc.Error)
		}
	}
	setEnabled := func(h, id uint64, enabled bool) {
		t.Helper()
		feed := &pb.OracleFeed{}
		read(keys.KeyOracleFeed(fid), feed)
		feed.Enabled = enabled
		p := &pb.GovProposalTx{
			Base: base(0), Title: "Update AAPL feed",
			OracleActions: []*pb.GovOracleAction{{Kind: pb.GovOracleActionKind_GOV_ORACLE_UPSERT_FEED, Feed: feed}},
		}
		txs := []*pb.AnyTx{signSecpTx(t, priv[0], &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: p}})}
		for i := range addr {
			v := &pb.GovVoteTx{Base: base(i), ProposalId: id, Option: pb.GovVoteOption_GOV_VOTE_YES}
			txs = append(txs, signSecpTx(t, priv[i], &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: v}}))
		}
		commitOK(h, start+int64(h)*5, txs)
	}
	report := func(h, version uint64, ts int64, extra ...*pb.AnyTx) {
		t.Helper()
		txs := extra
		for i := range addr {
			r := &pb.OracleReportTx{
				Base:  &pb.BaseMessage{FromAddress: addr[i], ChainId: chainID, Fee: "1000"},
				Round: protocol.OracleRoundForHeight(h, protocol.Local20OracleRoundIntervalBlocks),
				Quotes: []*pb.OracleFeedQuote{{
					FeedId: fid, FeedVersion: version, PriceWad: wad(100), SourceCount: 3, MinSourceTs: ts, MaxSourceTs: ts,
				}},
			}
			txs = append(txs, signSecpTx(t, priv[i], &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: r}}))
		}
		commitOK(h, ts, txs)
	}
	order := func(i int, side future.Side, price int64) *pb.AnyTx {
		return signSecpTx(t, priv[i], &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: base(i), Pair: pair, Side: int32(side), Quantity: "35000000000", Price: wad(price), Leverage: 2,
		}}})
	}

	env.advanceTo(1, 2, start)
	report(3, 1, start+15)
	setEnabled(4, 1, false)
	env.advanceTo(5, 22, start)
	                                                                
	report(23, 1, start+115, order(0, future.Long, 99), order(1, future.Short, 100))
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_NONE, runtime().Protection)

	                                                                                     
	natural, _ := newOrderExpiryRealView(env.mgr, nil, chainID)
	natural.BindExecutionHeight(48)
	active, _, err := processOracleBlockHooks(natural, 48, start+240, nil, nil)
	require.NoError(t, err)
	require.True(t, active[pair])
	healthy, _, err := loadOracleMarketRuntime(natural, pair)
	require.NoError(t, err)
	require.Equal(t, uint64(48), healthy.LastPriceHeight)
	require.NotEqual(t, wad(100), healthy.InternalRefWad)

	env.commit(24, start+120)
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE, runtime().Protection)
	env.commit(25, start+125)
	closed := runtime()
	require.Equal(t, pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED, closed.SessionMode)
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE, closed.Protection)
	require.Equal(t, uint64(23), closed.LastPriceHeight)
	require.Equal(t, wad(100), closed.InternalRefWad)
	open := order(2, future.Long, 99)
	rc := env.commit(26, start+130, open)[open.GetTxId()]
	require.Equal(t, "FAILED", rc.Status)
	require.Contains(t, rc.Error, "blocks new risk")

	setEnabled(27, 2, true)
	env.advanceTo(28, 47, start)
	var feed pb.OracleFeed
	read(keys.KeyOracleFeed(fid), &feed)
	require.True(t, feed.Enabled)
	require.Equal(t, uint64(3), feed.Version)
	                                                                                     
	sv, io := newOrderExpiryRealView(env.mgr, nil, chainID)
	sv.BindExecutionHeight(48)
	changed, stats, err := processOracleBlockHooks(sv, 48, start+240, nil, map[string]bool{pair: true})
	require.NoError(t, err)
	require.Empty(t, changed)
	require.Equal(t, 1, stats.MarketsUpdated)
	require.Zero(t, stats.ClosedBookRefreshed)
	for _, side := range []pb.OrderSide{pb.OrderSide_BUY, pb.OrderSide_SELL} {
		require.Zero(t, io.prefixes[keys.KeyFutureOrderPriceIndexPrefix(pair, side, false)])
	}
	rt, _, err := loadOracleMarketRuntime(sv, pair)
	require.NoError(t, err)
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE, rt.Protection)

	                                                                 
	reopen := closed.NextScheduleCheckTs
	require.Greater(t, reopen, start+240)
	env.commit(48, start+240)
	report(49, 3, reopen)
	require.Equal(t, uint32(1), runtime().ReopenConfirmStreak)
	report(50, 3, reopen+5)

	                                                                       
	                                                                            
	reset, _ := newOrderExpiryRealView(env.mgr, nil, chainID)
	reset.BindExecutionHeight(51)
	off := proto.Clone(&feed).(*pb.OracleFeed)
	off.Enabled = false
	require.NoError(t, applyGovOracleActionsHook(reset, chainID, 51, []*pb.GovOracleAction{
		{Kind: pb.GovOracleActionKind_GOV_ORACLE_UPSERT_FEED, Feed: off},
		{Kind: pb.GovOracleActionKind_GOV_ORACLE_UPSERT_FEED, Feed: &feed},
	}))
	rt, _, err = loadOracleMarketRuntime(reset, pair)
	require.NoError(t, err)
	require.Zero(t, rt.ReopenConfirmStreak)
	_, _, err = processOracleBlockHooks(reset, 51, reopen+10, nil, nil)
	require.NoError(t, err)
	st, _, err := loadOracleFeedState(reset, fid)
	require.NoError(t, err)
	require.False(t, st.Valid)

	env.commit(51, reopen+10)
	require.Equal(t, uint32(2), runtime().ReopenConfirmStreak)
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE, runtime().Protection)
	env.commit(52, reopen+15)
	report(53, 3, reopen+20)
	require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_NONE, runtime().Protection)
	open = order(2, future.Long, 99)
	rc = env.commit(54, reopen+25, open)[open.GetTxId()]
	require.Equal(t, "SUCCEED", rc.Status, rc.Error)
}
