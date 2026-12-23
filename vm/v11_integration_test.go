package vm

import (
	"crypto/ecdsa"
	"crypto/mldsa"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"testing"

	"dex/assetid"
	"dex/db"
	"dex/future"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	oracleconsensus "dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"dex/txverify"
	"dex/utils"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

type v11TestEnv struct {
	t        *testing.T
	chainID  uint64
	mgr      *db.Manager
	exec     *Executor
	parent   string
	proposer string
	nonces   map[string]uint64
}

func newV11TestEnv(t *testing.T, name string, chainID uint64, seedFn func(sv StateView)) *v11TestEnv {
	t.Helper()
	logger := logs.NewNodeLogger(name, 0)
	mgr, err := db.NewManager(t.TempDir(), logger)
	require.NoError(t, err)
	mgr.InitWriteQueue(256, 256)
	t.Cleanup(func() { mgr.Close() })

	reg := NewHandlerRegistry()
	require.NoError(t, RegisterDefaultHandlers(reg))
	exec := NewExecutor(mgr, reg, nil)
	exec.SetNetworkChainID(chainID)
	exec.SetExplorerObserver(false)

	sv := NewStateView(mgr.Get, mgr.Scan)
	sv.(*overlayStateView).BindNetworkChainID(chainID)
	                                       
	proposer := "0x0000000000000000000000000000000000000f01"
	sv.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{
		Address: assetid.FB, TotalSupply: "1000000000000000", Type: pb.TokenType_TOKEN_NATIVE,
	}))
	sv.Set(keys.KeyToken(assetid.ETHDAI), mustMarshalProto(t, &pb.Token{
		Address: assetid.ETHDAI, TotalSupply: "1000000000000000000000000000",
		Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "eth", NativeContract: "0x6b175474e89094c44da98b954eedeac495271d0f",
	}))
	sv.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(protocol.TokenMetadataReceiptValue(chainID)))
	sv.Set(keys.KeyAccount(proposer), mustMarshalProto(t, &pb.Account{Address: proposer}))
	SetBalance(sv, proposer, assetid.FB, &pb.TokenBalance{Balance: "1000000000000000"})
	SetBalance(sv, proposer, assetid.ETHDAI, &pb.TokenBalance{Balance: "1000000000000000000000000000"})
	if seedFn != nil {
		seedFn(sv)
	}
	diff := sv.Diff()
	_, err = mgr.SyncStateUpdates(0, writeOpsAsInterfaces(diff))
	require.NoError(t, err)

	return &v11TestEnv{
		t:        t,
		chainID:  chainID,
		mgr:      mgr,
		exec:     exec,
		parent:   "genesis",
		proposer: proposer,
		nonces:   make(map[string]uint64),
	}
}

func (e *v11TestEnv) commit(height uint64, tsSec int64, txs ...*pb.AnyTx) map[string]*Receipt {
	e.t.Helper()
	blockID := fmt.Sprintf("block-%d-v11", height)
	if tsSec == 0 {
		tsSec = 1765720000 + int64(height)*5                                
	}
	blk := &pb.Block{
		BlockHash: blockID,
		Header: &pb.BlockHeader{
			Height:        height,
			PrevBlockHash: e.parent,
			Miner:         e.proposer,
			Timestamp:     tsSec,
			StateRoot:     e.mgr.GetStateFingerprint(),
		},
		Body: txs,
	}
	require.NoError(e.t, e.exec.CommitFinalizedBlock(blk))
	e.parent = blockID
	return e.exec.TakeCommittedReceipts(blockID)
}

func (e *v11TestEnv) advanceTo(fromHeight, toHeight uint64, baseTs int64) {
	e.t.Helper()
	for h := fromHeight; h <= toHeight; h++ {
		e.commit(h, baseTs+int64(h)*5)
	}
}

func (e *v11TestEnv) nextNonce(addr string) uint64 {
	n := e.nonces[addr]
	e.nonces[addr] = n + 1
	return n
}

func (e *v11TestEnv) bal(addr, token string) *big.Int {
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	v, _ := parseBalanceStrict("bal", GetBalance(sv, addr, token).Balance)
	return v
}

func (e *v11TestEnv) supply(token string) *big.Int {
	raw, err := e.mgr.Get(keys.KeyToken(token))
	require.NoError(e.t, err)
	var tok pb.Token
	require.NoError(e.t, unmarshalProtoCompat(raw, &tok))
	v, _ := parseBalanceStrict("supply", tok.TotalSupply)
	return v
}

func newSecpKey(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	priv, err := crypto.GenerateKey()
	require.NoError(t, err)
	pub := crypto.CompressPubkey(&priv.PublicKey)
	addr, err := utils.AddressFromSecp256k1PubKey(pub)
	require.NoError(t, err)
	return priv, addr
}

func newPQKey(t *testing.T) (*mldsa.PrivateKey, string) {
	t.Helper()
	priv, _, _, addr, err := utils.GenerateMLDSA65Key()
	require.NoError(t, err)
	return priv, addr
}

func newKeyMgr(t *testing.T, priv *ecdsa.PrivateKey) *utils.KeyManager {
	t.Helper()
	km := utils.NewKeyManager()
	require.NoError(t, km.InitKey(hex.EncodeToString(crypto.FromECDSA(priv))))
	return km
}

func signSecpTx(t *testing.T, priv *ecdsa.PrivateKey, tx *pb.AnyTx) *pb.AnyTx {
	t.Helper()
	_, err := txverify.SignWithPrivateKey(tx, hex.EncodeToString(crypto.FromECDSA(priv)))
	require.NoError(t, err)
	return tx
}

func signPQTx(t *testing.T, priv *mldsa.PrivateKey, tx *pb.AnyTx) *pb.AnyTx {
	t.Helper()
	_, err := txverify.SignWithMLDSA65(tx, priv)
	require.NoError(t, err)
	return tx
}

func seedActiveMinerInView(t *testing.T, sv StateView, idx uint32, addr string, stake uint64) {
	t.Helper()
	var acc pb.Account
	if raw, ok, _ := sv.Get(keys.KeyAccount(addr)); ok && len(raw) > 0 {
		_ = unmarshalProtoCompat(raw, &acc)
	}
	acc.Address = addr
	acc.Index = uint64(idx)
	acc.IsMiner = true
	sv.Set(keys.KeyAccount(addr), mustMarshalProto(t, &acc))
	mRaw, err := json.Marshal(&liveness.MinerInfo{
		Index: idx, Address: addr, State: liveness.StateActive, Stake: stake, MaturedStake: stake,
	})
	require.NoError(t, err)
	sv.Set(keys.KeyLivenessMiner(idx), mRaw)
}

func setAccountBalanceAdjustTotal(sv StateView, addr, token string, amt *big.Int, proposer string) {
	if _, ok, _ := sv.Get(keys.KeyAccount(addr)); !ok {
		raw, _ := MarshalProto(&pb.Account{Address: addr})
		sv.Set(keys.KeyAccount(addr), raw)
	}
	pBal := GetBalance(sv, proposer, token)
	pCur, _ := parseBalanceStrict("p", pBal.Balance)
	pBal.Balance = new(big.Int).Sub(pCur, amt).String()
	SetBalance(sv, proposer, token, pBal)

	uBal := GetBalance(sv, addr, token)
	uCur, _ := parseBalanceStrict("u", uBal.Balance)
	uBal.Balance = new(big.Int).Add(uCur, amt).String()
	SetBalance(sv, addr, token, uBal)
}

                                                                                                                                 
                                                                                                                  
                                                                                                                                                 
                                                                                                                         
                                                                 
func TestV11MigrationAndActivationBoundary(t *testing.T) {
	const actH = protocol.ProductionV11ActivationHeight
	ownerKey, ownerAddr := newSecpKey(t)
	sessKey, _ := newSecpKey(t)
	_, pqAddr := newPQKey(t)

	histRentFB := big.NewInt(500_000)
	histRentDAI := new(big.Int).Mul(big.NewInt(250), protocol.OracleWAD)
	emptyLegacyInsDAI := new(big.Int).Mul(big.NewInt(75), protocol.OracleWAD)

	env := newV11TestEnv(t, "v11-mig", protocol.ProductionChainID, func(sv StateView) {
		                                                    
		sv.Set(keys.KeyProtocolVersion(), []byte("3"))
		for _, up := range protocol.UpgradeSchedule(protocol.ProductionChainID) {
			if up.Version <= 3 {
				sv.Set(keys.KeyProtocolUpgradeReceipt(up.Version), []byte(protocol.UpgradeReceiptValue(up)))
			}
		}
		sv.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(protocol.TokenMetadataReceiptValue(protocol.ProductionChainID)))
		seedActiveMinerInView(t, sv, 1, ownerAddr, 320_000_000_000)
		setAccountBalanceAdjustTotal(sv, ownerAddr, assetid.FB, big.NewInt(50_000_000_000), "0x0000000000000000000000000000000000000f01")

		                                                     
		setAccountBalanceAdjustTotal(sv, rent.RecycleFundAccount, assetid.FB, histRentFB, "0x0000000000000000000000000000000000000f01")
		setAccountBalanceAdjustTotal(sv, rent.RecycleFundAccount, assetid.ETHDAI, histRentDAI, "0x0000000000000000000000000000000000000f01")

		                                                                                      
		emptyPair := "SHIB_" + assetid.ETHDAI
		encEmpty, err := protocol.EncodeMarketIdentity("SHIB", assetid.ETHDAI)
		require.NoError(t, err)
		sv.Set(keys.KeyFutureMarketConfig(emptyPair), encEmpty)
		sv.Set(keys.KeyFutureInsuranceFund(emptyPair), emptyLegacyInsDAI.Bytes())
		                                                 
		pBal := GetBalance(sv, "0x0000000000000000000000000000000000000f01", assetid.ETHDAI)
		pCur, _ := parseBalanceStrict("p", pBal.Balance)
		pBal.Balance = new(big.Int).Sub(pCur, emptyLegacyInsDAI).String()
		SetBalance(sv, "0x0000000000000000000000000000000000000f01", assetid.ETHDAI, pBal)

		                                                                                                       
		nonEmptyPair := "PEPE_" + assetid.ETHDAI
		encNE, err := protocol.EncodeMarketIdentity("PEPE", assetid.ETHDAI)
		require.NoError(t, err)
		sv.Set(keys.KeyFutureMarketConfig(nonEmptyPair), encNE)
		sv.Set(keys.KeySpotLastPrice(nonEmptyPair), protocol.OracleWAD.Bytes())
		posMargin := new(big.Int).Mul(big.NewInt(10), protocol.OracleWAD)
		pBal = GetBalance(sv, "0x0000000000000000000000000000000000000f01", assetid.ETHDAI)
		pCur, _ = parseBalanceStrict("p", pBal.Balance)
		pBal.Balance = new(big.Int).Sub(pCur, posMargin).String()
		SetBalance(sv, "0x0000000000000000000000000000000000000f01", assetid.ETHDAI, pBal)
		posStore := &svPositionStore{sv: sv}
		require.NoError(t, posStore.SetPosition(&future.Position{
			ID: "legacy-pepe-1", Owner: ownerAddr, Pair: nonEmptyPair, Side: future.Long,
			EntryPrice: new(big.Int).Set(protocol.OracleWAD), Quantity: big.NewInt(1e8),
			Margin: posMargin, Status: future.StatusOpen, OpenHeight: 100,
			LastCumulativeFunding: new(big.Int), FirstCumulativeFunding: new(big.Int),
			SettledFunding: new(big.Int), LastSettledFunding: new(big.Int),
			RealizedPnL: new(big.Int), ADLWithheldPnL: new(big.Int),
			ClosedQty: new(big.Int), ExitNotional: new(big.Int), MaxQuantity: big.NewInt(1e8), InitialMargin: posMargin,
		}))
	})

	                                                             
	sessTxPre := signSecpTx(t, ownerKey, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
		Base:             &pb.BaseMessage{FromAddress: ownerAddr, ChainId: protocol.ProductionChainID, Nonce: env.nextNonce(ownerAddr), Fee: "1000"},
		SessionAlgo:      pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX,
		SessionPublicKey: crypto.CompressPubkey(&sessKey.PublicKey),
		AllowedPairs:     []string{protocol.OraclePerpPair("BTC")},
		MaxLeverage:      10,
		ExpiresAtHeight:  actH + 100,
	}}})
	                                                
	pqTransferPre := signSecpTx(t, ownerKey, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{FromAddress: ownerAddr, ChainId: protocol.ProductionChainID, Nonce: 99, Fee: "1000"},
		To:   pqAddr, TokenAddress: assetid.FB, Amount: "1000",
	}}})
	require.Error(t, txverify.VerifyAtHeight(pqTransferPre, protocol.ProductionChainID, actH-1))
	require.NoError(t, txverify.VerifyAtHeight(pqTransferPre, protocol.ProductionChainID, actH))

	rcsPre := env.commit(actH-1, 1765720000, sessTxPre)
	require.Equal(t, "FAILED", rcsPre[sessTxPre.GetTxId()].Status)
	version, err := env.mgr.Read(keys.KeyProtocolVersion())
	require.NoError(t, err)
	require.Equal(t, "3", version)
	_, err = env.mgr.Get(keys.KeyProtocolUpgradeReceipt(4))
	require.Error(t, err)

	                                                                                   
	supplyAtActBefore := env.supply(assetid.FB)
	env.commit(actH, 1765720005)
	checkV4 := func() {
		t.Helper()
		version, err := env.mgr.Read(keys.KeyProtocolVersion())
		require.NoError(t, err)
		require.Equal(t, "4", version)
		receipt, err := env.mgr.Read(keys.KeyProtocolUpgradeReceipt(4))
		require.NoError(t, err)
		require.Equal(t, protocol.UpgradeReceiptValue(protocol.Upgrade{
			Version: 4, ActivationHeight: actH, ID: protocol.UpgradeV11,
		}), receipt)
	}
	checkV4()

	                                                                                                                                                                                   
	require.Equal(t, int64(0), env.bal(rent.RecycleFundAccount, assetid.FB).Int64())
	require.Equal(t, int64(0), env.bal(rent.RecycleFundAccount, assetid.ETHDAI).Int64())
	wantPoolDAI := new(big.Int).Add(histRentDAI, emptyLegacyInsDAI)
	require.Equal(t, wantPoolDAI.String(), env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI).String())
	blkReward := CalculateBlockRewardForChain(protocol.ProductionChainID, actH)
	wantSupply := new(big.Int).Sub(new(big.Int).Add(supplyAtActBefore, blkReward), histRentFB)
	require.Equal(t, wantSupply.String(), env.supply(assetid.FB).String())

	                                                                                       
	_, err = env.mgr.Get(keys.KeyFutureMarketConfig("SHIB_" + assetid.ETHDAI))
	require.Error(t, err)
	pepeRaw, err := env.mgr.Get(keys.KeyOracleMarket("PEPE_" + assetid.ETHDAI))
	require.NoError(t, err)
	var pepeMkt pb.OracleMarket
	require.NoError(t, proto.Unmarshal(pepeRaw, &pepeMkt))
	require.True(t, pepeMkt.LegacyUnpermissioned)
	require.Equal(t, pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY, pepeMkt.Status)

	                                                                                                                                                     
	allSeeds := append(append([]string(nil), protocol.SeedCryptoPerpBaseCodes...), protocol.SeedMetalPerpBaseCodes...)
	allSeeds = append(allSeeds, protocol.SeedUSEquityPerpBaseCodes...)
	for _, code := range allSeeds {
		raw, getErr := env.mgr.Get(keys.KeyOracleMarket(protocol.OraclePerpPair(code)))
		require.NoError(t, getErr)
		var mkt pb.OracleMarket
		require.NoError(t, proto.Unmarshal(raw, &mkt))
		require.Equal(t, pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE, mkt.Status)
		require.Equal(t, actH, mkt.ActivateHeight)
	}
	srcs, err := env.mgr.Scan(keys.KeyOracleSourcePrefix())
	require.NoError(t, err)
	require.Len(t, srcs, 192)
	modRaw, err := env.mgr.Get(keys.KeyOracleModule(protocol.OracleBuiltinModuleJSONQuoteV1))
	require.NoError(t, err)
	var mod pb.OracleModule
	require.NoError(t, proto.Unmarshal(modRaw, &mod))
	require.NoError(t, oracleconsensus.ValidateOracleModule(&mod))

	                                                                  
	env.commit(actH+1, 1765720010)
	checkV4()
	wantSupply.Add(wantSupply, CalculateBlockRewardForChain(protocol.ProductionChainID, actH+1))
	require.Equal(t, wantSupply.String(), env.supply(assetid.FB).String())
}

                                                                        
                                                                                                                                                                          
func TestV11PQFullLifecycleAndGovV2(t *testing.T) {
	restoreBLS := protocol.SetBLS12381ScheduleForTest(protocol.Local20ChainID, 1, 100)
	defer restoreBLS()
	evmKey, evmAddr := newSecpKey(t)
	pqKey, pqAddr := newPQKey(t)
	pqMinerKey, pqMinerAddr := newPQKey(t)
	pqSmallKey, pqSmallAddr := newPQKey(t)
	_ = pqSmallKey

	minerSecpKey, _ := newSecpKey(t)
	minerKM := newKeyMgr(t, minerSecpKey)
	minerSecpPub := minerKM.PublicKeyBytes()
	roguePQKey, roguePQAddr := newPQKey(t)
	rogueBLSKey, _ := newSecpKey(t)
	rogueBLSKM := newKeyMgr(t, rogueBLSKey)

	blsPub := minerKM.GetBLS12381PublicKeyBytes()
	bnPub, err := minerKM.BLSPublicKeyBytes()
	require.NoError(t, err)
	secpPop, err := utils.SignMinerSecp256k1PoP(minerKM, protocol.Local20ChainID, pqMinerAddr)
	require.NoError(t, err)
	bls12381Pop, err := utils.SignBLS12381PoP(minerSecpKey, protocol.Local20ChainID, pqMinerAddr, minerSecpPub)
	require.NoError(t, err)

	env := newV11TestEnv(t, "v11-pq-gov", protocol.Local20ChainID, func(sv StateView) {
		seedActiveMinerInView(t, sv, 1, evmAddr, 100_000_000_000)
		setAccountBalanceAdjustTotal(sv, evmAddr, assetid.FB, big.NewInt(500_000_000_000), "0x0000000000000000000000000000000000000f01")
		setAccountBalanceAdjustTotal(sv, evmAddr, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(1000), protocol.OracleWAD), "0x0000000000000000000000000000000000000f01")
		setAccountBalanceAdjustTotal(sv, pqMinerAddr, assetid.FB, big.NewInt(400_000_000_000), "0x0000000000000000000000000000000000000f01")
		setAccountBalanceAdjustTotal(sv, roguePQAddr, assetid.FB, big.NewInt(400_000_000_000), "0x0000000000000000000000000000000000000f01")
	})

	                                   
	env.commit(1, 1765720005)
	env.commit(2, 1765720010)

	                                                                                                                                     
	txNonFB := signSecpTx(t, evmKey, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{FromAddress: evmAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(evmAddr), Fee: "1000"},
		To:   pqSmallAddr, TokenAddress: assetid.ETHDAI, Amount: protocol.OracleWAD.String(),
	}}})
	txFBToPQ := signSecpTx(t, evmKey, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{FromAddress: evmAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(evmAddr), Fee: "1000"},
		To:   pqAddr, TokenAddress: assetid.FB, Amount: "2000000000",
	}}})
	require.NoError(t, txverify.VerifyAtHeight(txNonFB, protocol.Local20ChainID, 3))
	rcs := env.commit(3, 1765720015, txNonFB, txFBToPQ)
	require.Equal(t, "SUCCEED", rcs[txNonFB.GetTxId()].Status, rcs[txNonFB.GetTxId()].Error)
	require.Equal(t, "SUCCEED", rcs[txFBToPQ.GetTxId()].Status, rcs[txFBToPQ.GetTxId()].Error)
	require.Equal(t, "1000000", env.bal(pqSmallAddr, assetid.FB).String())                     

	                                                           
	txFromPQ := signPQTx(t, pqKey, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{FromAddress: pqAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(pqAddr), Fee: "1000"},
		To:   evmAddr, TokenAddress: assetid.FB, Amount: "100000000",
	}}})
	require.NoError(t, txverify.VerifyAtHeight(txFromPQ, protocol.Local20ChainID, 4))
	rcs4 := env.commit(4, 1765720020, txFromPQ)
	require.Equal(t, "SUCCEED", rcs4[txFromPQ.GetTxId()].Status, rcs4[txFromPQ.GetTxId()].Error)

	                                                                                                                   
	regMTX := &pb.MinerTx{
		Base:               &pb.BaseMessage{FromAddress: pqMinerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(pqMinerAddr), Fee: "1000"},
		Op:                 pb.OrderOp_ADD,
		Amount:             "320000000000",
		Endpoint:           "198.51.100.11:6001",
		Secp256K1PublicKey: minerSecpPub,
		Secp256K1Proof:     secpPop,
		BlsPublicKey:       bnPub,
		Bls12381PublicKey:  blsPub,
		Bls12381Proof:      bls12381Pop,
		RewardAddress:      pqAddr,
	}
	bnDigest, err := MinerRegistrationPoPDigest(regMTX)
	require.NoError(t, err)
	regMTX.BlsProof, err = minerKM.SignBLS(bnDigest)
	require.NoError(t, err)
	regPQMiner := signPQTx(t, pqMinerKey, &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: regMTX}})
	require.NoError(t, txverify.VerifyAtHeight(regPQMiner, protocol.Local20ChainID, 5))
	rcs5 := env.commit(5, 1765720025, regPQMiner)
	require.Equal(t, "SUCCEED", rcs5[regPQMiner.GetTxId()].Status, rcs5[regPQMiner.GetTxId()].Error)

	                                                                                                       
	rogueSecpPop, err := utils.SignMinerSecp256k1PoP(minerKM, protocol.Local20ChainID, roguePQAddr)
	require.NoError(t, err)
	rogueBNPub, err := rogueBLSKM.BLSPublicKeyBytes()
	require.NoError(t, err)
	rogueBLS12381Pub := rogueBLSKM.GetBLS12381PublicKeyBytes()
	rogueBLS12381Pop, err := utils.SignBLS12381PoP(rogueBLSKey, protocol.Local20ChainID, roguePQAddr, minerSecpPub)
	require.NoError(t, err)
	rogueMTX := &pb.MinerTx{
		Base:               &pb.BaseMessage{FromAddress: roguePQAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(roguePQAddr), Fee: "1000"},
		Op:                 pb.OrderOp_ADD,
		Amount:             "320000000000",
		Endpoint:           "198.51.100.12:6001",
		Secp256K1PublicKey: minerSecpPub,                                            
		Secp256K1Proof:     rogueSecpPop,
		BlsPublicKey:       rogueBNPub,
		Bls12381PublicKey:  rogueBLS12381Pub,
		Bls12381Proof:      rogueBLS12381Pop,
	}
	rogueBNDigest, err := MinerRegistrationPoPDigest(rogueMTX)
	require.NoError(t, err)
	rogueMTX.BlsProof, err = rogueBLSKM.SignBLS(rogueBNDigest)
	require.NoError(t, err)
	rogueReg := signPQTx(t, roguePQKey, &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: rogueMTX}})
	rcs6 := env.commit(6, 1765720030, rogueReg)
	require.Equal(t, "FAILED", rcs6[rogueReg.GetTxId()].Status)
	require.Contains(t, rcs6[rogueReg.GetTxId()].Error, "already bound")

	                                                                                                                 
	svAct := NewStateView(env.mgr.Get, env.mgr.Scan)
	seedActiveMinerInView(t, svAct, 2, pqMinerAddr, 200_000_000_000)
	_, err = env.mgr.SyncStateUpdates(7, writeOpsAsInterfaces(svAct.Diff()))
	require.NoError(t, err)

	propTx := signPQTx(t, pqMinerKey, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:    &pb.BaseMessage{FromAddress: pqMinerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(pqMinerAddr), Fee: "1000"},
		Title:   "PQ+EVM v2 gov proposal",
		Changes: []*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "1500"}},
	}}})
	votePQ := signPQTx(t, pqMinerKey, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base:       &pb.BaseMessage{FromAddress: pqMinerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(pqMinerAddr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	voteEVM := signSecpTx(t, evmKey, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base:       &pb.BaseMessage{FromAddress: evmAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(evmAddr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	rcs8 := env.commit(8, 1765720040, propTx, votePQ, voteEVM)
	require.Equal(t, "SUCCEED", rcs8[propTx.GetTxId()].Status, rcs8[propTx.GetTxId()].Error)
	require.Equal(t, "SUCCEED", rcs8[votePQ.GetTxId()].Status, rcs8[votePQ.GetTxId()].Error)
	require.Equal(t, "SUCCEED", rcs8[voteEVM.GetTxId()].Status, rcs8[voteEVM.GetTxId()].Error)
	propRaw, err := env.mgr.Get(keys.KeyGovProposal(1))
	require.NoError(t, err)
	var prop pb.GovProposal
	require.NoError(t, proto.Unmarshal(propRaw, &prop))
	require.Equal(t, pb.GovProposalStatus_GOV_PROPOSAL_LOCKED, prop.Status)
}

                                                                                                      
                                                                                                                 
                                                                                                                                                    
func TestV11SessionKeySchemeBFullLifecycle(t *testing.T) {
	ownerKey, ownerAddr := newSecpKey(t)
	makerKey, makerAddr := newSecpKey(t)
	sessSecpKey, _ := newSecpKey(t)
	wrongKey, _ := newSecpKey(t)
	pqOwnerKey, pqOwnerAddr := newPQKey(t)
	sessPQKey, _ := newPQKey(t)

	btcPair := protocol.OraclePerpPair("BTC")
	btcPrice := new(big.Int).Mul(big.NewInt(50000), protocol.OracleWAD)

	env := newV11TestEnv(t, "v11-session", protocol.Local20ChainID, func(sv StateView) {
		setAccountBalanceAdjustTotal(sv, ownerAddr, assetid.FB, big.NewInt(50_000_000_000), "0x0000000000000000000000000000000000000f01")
		setAccountBalanceAdjustTotal(sv, ownerAddr, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(100000), protocol.OracleWAD), "0x0000000000000000000000000000000000000f01")
		setAccountBalanceAdjustTotal(sv, makerAddr, assetid.FB, big.NewInt(50_000_000_000), "0x0000000000000000000000000000000000000f01")
		setAccountBalanceAdjustTotal(sv, makerAddr, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(100000), protocol.OracleWAD), "0x0000000000000000000000000000000000000f01")
		setAccountBalanceAdjustTotal(sv, pqOwnerAddr, assetid.FB, big.NewInt(50_000_000_000), "0x0000000000000000000000000000000000000f01")
		setAccountBalanceAdjustTotal(sv, pqOwnerAddr, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(10000), protocol.OracleWAD), "0x0000000000000000000000000000000000000f01")
	})

	env.commit(1, 1765720005)
	env.commit(2, 1765720010)               

	                                                                                                                                 
	svSeed := NewStateView(env.mgr.Get, env.mgr.Scan)
	gcfg := oracleconsensus.DefaultGlobalConfig(protocol.Local20ChainID)
	gcfg.RoundIntervalBlocks = 100
	require.NoError(t, saveOracleGlobalConfig(svSeed, gcfg))
	require.NoError(t, saveOracleMarketRuntime(svSeed, &pb.OracleMarketRuntimeState{
		Pair: btcPair, SessionMode: pb.OracleSessionMode_ORACLE_SESSION_NORMAL,
		Protection: pb.OracleProtectionReason_ORACLE_PROTECT_NONE, AnchorIndexWad: btcPrice.String(), InternalRefWad: btcPrice.String(), LastPriceHeight: 2,
	}))
	svSeed.Set(keys.KeySpotLastPrice(btcPair), btcPrice.Bytes())
	svSeed.Set(keys.KeyFutureMarkPrice(btcPair), btcPrice.Bytes())
	_, err := env.mgr.SyncStateUpdates(3, writeOpsAsInterfaces(svSeed.Diff()))
	require.NoError(t, err)

	                                                                                                                          
	sessSecpPub := crypto.CompressPubkey(&sessSecpKey.PublicKey)
	createNonce := env.nextNonce(ownerAddr)
	sid := protocol.DeriveSessionID(protocol.Local20ChainID, ownerAddr, createNonce, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), sessSecpPub)
	saddr := protocol.SessionAddressFromID(sid)

	createTx := signSecpTx(t, ownerKey, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
		Base:             &pb.BaseMessage{FromAddress: ownerAddr, ChainId: protocol.Local20ChainID, Nonce: createNonce, Fee: "1000"},
		SessionAlgo:      pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX,
		SessionPublicKey: sessSecpPub,
		AllowedPairs:     []string{btcPair},
		MaxLeverage:      5,
		ExpiresAtHeight:  100,
		InitialFunds: []*pb.SessionTokenAmount{
			{Token: assetid.FB, Amount: "100000000"},
			{Token: assetid.ETHDAI, Amount: new(big.Int).Mul(big.NewInt(20000), protocol.OracleWAD).String()},
		},
	}}})
	pqSessPub := sessPQKey.PublicKey().Bytes()
	pqNonce := env.nextNonce(pqOwnerAddr)
	pqSid := protocol.DeriveSessionID(protocol.Local20ChainID, pqOwnerAddr, pqNonce, byte(pb.SignAlgo_SIGN_ALGO_ML_DSA_65), pqSessPub)
	createPQTx := signPQTx(t, pqOwnerKey, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
		Base:             &pb.BaseMessage{FromAddress: pqOwnerAddr, ChainId: protocol.Local20ChainID, Nonce: pqNonce, Fee: "1000"},
		SessionAlgo:      pb.SignAlgo_SIGN_ALGO_ML_DSA_65,
		SessionPublicKey: pqSessPub,
		AllowedPairs:     []string{btcPair},
		MaxLeverage:      5,
		ExpiresAtHeight:  8,                                  
		InitialFunds: []*pb.SessionTokenAmount{
			{Token: assetid.FB, Amount: "50000000"},
		},
	}}})
	rcs4 := env.commit(4, 1765720020, createTx, createPQTx)
	require.Equal(t, "SUCCEED", rcs4[createTx.GetTxId()].Status, rcs4[createTx.GetTxId()].Error)
	require.Equal(t, "SUCCEED", rcs4[createPQTx.GetTxId()].Status, rcs4[createPQTx.GetTxId()].Error)

	                                                                                            
	fbBeforeGrief := env.bal(saddr, assetid.FB)
	griefTx := signSecpTx(t, wrongKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base:     &pb.BaseMessage{FromAddress: saddr, ChainId: protocol.Local20ChainID, Nonce: 0, Fee: "1000"},
		Pair:     btcPair, Side: int32(future.Long), Quantity: "100000000", Price: btcPrice.String(), Leverage: 2,
	}}})
	rcs5 := env.commit(5, 1765720025, griefTx)
	require.Equal(t, "FAILED", rcs5[griefTx.GetTxId()].Status)
	require.Equal(t, "0", rcs5[griefTx.GetTxId()].Fee)
	require.Equal(t, fbBeforeGrief.String(), env.bal(saddr, assetid.FB).String())

	                                                                                                                                                 
	makerSell := signSecpTx(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "50000000", Price: btcPrice.String(), Leverage: 5,
	}}})
	sessBuy := signSecpTx(t, sessSecpKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: saddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(saddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Long), Quantity: "50000000", Price: btcPrice.String(), Leverage: 2,
	}}})
	require.NoError(t, txverify.VerifyAtHeight(sessBuy, protocol.Local20ChainID, 6))
	rcs6 := env.commit(6, 1765720030, makerSell, sessBuy)
	require.Equal(t, "SUCCEED", rcs6[makerSell.GetTxId()].Status, rcs6[makerSell.GetTxId()].Error)
	require.Equal(t, "SUCCEED", rcs6[sessBuy.GetTxId()].Status, rcs6[sessBuy.GetTxId()].Error)

	                              
	svCheck := NewStateView(env.mgr.Get, env.mgr.Scan)
	sessPosList, err := (&svPositionStore{sv: svCheck}).GetPositionsByOwner(saddr)
	require.NoError(t, err)
	require.Len(t, sessPosList, 1)
	posID := sessPosList[0].ID

	                                                                                                                                                                                              
	badRemove := signSecpTx(t, sessSecpKey, &pb.AnyTx{Content: &pb.AnyTx_FutureRemoveMarginTx{FutureRemoveMarginTx: &pb.FutureRemoveMarginTx{
		Base:       &pb.BaseMessage{FromAddress: saddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(saddr), Fee: "1000"},
		PositionId: posID,
		Amount:     new(big.Int).Mul(big.NewInt(8000), protocol.OracleWAD).String(),
	}}})
	                                       
	badTransfer := signSecpTx(t, sessSecpKey, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{FromAddress: saddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(saddr), Fee: "1000"},
		To:   makerAddr, TokenAddress: assetid.FB, Amount: "1000",
	}}})
	rcs7 := env.commit(7, 1765720035, badRemove, badTransfer)
	require.Equal(t, "FAILED", rcs7[badRemove.GetTxId()].Status)
	require.Equal(t, "1000", rcs7[badRemove.GetTxId()].Fee)                                
	require.Equal(t, "FAILED", rcs7[badTransfer.GetTxId()].Status)

	                                                                                                                                                                   
	revokeTx := signSecpTx(t, ownerKey, &pb.AnyTx{Content: &pb.AnyTx_SessionRevokeTx{SessionRevokeTx: &pb.SessionRevokeTx{
		Base: &pb.BaseMessage{FromAddress: ownerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(ownerAddr), Fee: "1000"},
		SessionId: sid,
	}}})
	rcs8 := env.commit(8, 1765720040, revokeTx)
	require.Equal(t, "SUCCEED", rcs8[revokeTx.GetTxId()].Status, rcs8[revokeTx.GetTxId()].Error)

	                           
	_, err = env.mgr.Get(keys.KeySession(pqSid))
	require.Error(t, err)
	                     
	recRaw, err := env.mgr.Get(keys.KeySession(sid))
	require.NoError(t, err)
	var rec pb.SessionRecord
	require.NoError(t, proto.Unmarshal(recRaw, &rec))
	require.Equal(t, pb.SessionStatus_SESSION_STATUS_CLOSING, rec.Status)

	                                                                                                                                                                              
	deadSessTx := signSecpTx(t, sessSecpKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: saddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(saddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "50000000", Price: btcPrice.String(), IsClose: true, ClosePositionId: posID,
	}}})
	ownerRescueMargin := signSecpTx(t, ownerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureAddMarginTx{FutureAddMarginTx: &pb.FutureAddMarginTx{
		Base:       &pb.BaseMessage{FromAddress: ownerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(ownerAddr), Fee: "1000"},
		PositionId: posID,
		Amount:     new(big.Int).Mul(big.NewInt(500), protocol.OracleWAD).String(),
	}}})
	makerBuyClose := signSecpTx(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Long), Quantity: "50000000", Price: btcPrice.String(), Leverage: 5,
	}}})
	ownerCloseTakeover := signSecpTx(t, ownerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: ownerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(ownerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "50000000", Price: btcPrice.String(), IsClose: true, ClosePositionId: posID,
	}}})
	rcs9 := env.commit(9, 1765720045, deadSessTx, ownerRescueMargin, makerBuyClose, ownerCloseTakeover)
	require.Equal(t, "FAILED", rcs9[deadSessTx.GetTxId()].Status)
	require.Equal(t, "0", rcs9[deadSessTx.GetTxId()].Fee)
	require.Equal(t, "SUCCEED", rcs9[ownerRescueMargin.GetTxId()].Status, rcs9[ownerRescueMargin.GetTxId()].Error)
	require.Equal(t, "SUCCEED", rcs9[makerBuyClose.GetTxId()].Status, rcs9[makerBuyClose.GetTxId()].Error)
	require.Equal(t, "SUCCEED", rcs9[ownerCloseTakeover.GetTxId()].Status, rcs9[ownerCloseTakeover.GetTxId()].Error)

	                                                                                    
	_, err = env.mgr.Get(keys.KeySession(sid))
	require.Error(t, err)
	require.Equal(t, int64(0), env.bal(saddr, assetid.ETHDAI).Int64())
}

                                                                                                                         
                                                                                                                                                          
                                                                           
func TestV11OracleGovBuybackAndBurnEndToEnd(t *testing.T) {
	v1Key, v1Addr := newSecpKey(t)
	v2Key, v2Addr := newSecpKey(t)
	v3Key, v3Addr := newSecpKey(t)
	traderKey, traderAddr := newSecpKey(t)
	makerKey, makerAddr := newSecpKey(t)

	btcPair := protocol.OraclePerpPair("BTC")
	ethPair := protocol.OraclePerpPair("ETH")
	fbDaiPair := utils.GeneratePairKey(assetid.FB, assetid.ETHDAI)
	oneWad := protocol.OracleWAD
	btcWad := new(big.Int).Mul(big.NewInt(60000), oneWad)
	ethWad := new(big.Int).Mul(big.NewInt(3000), oneWad)
	fbPriceWad := new(big.Int).Mul(big.NewInt(2), oneWad)                    

	env := newV11TestEnv(t, "v11-oracle-buyback", protocol.Local20ChainID, func(sv StateView) {
		seedActiveMinerInView(t, sv, 1, v1Addr, 320_000_000_000)
		seedActiveMinerInView(t, sv, 2, v2Addr, 320_000_000_000)
		seedActiveMinerInView(t, sv, 3, v3Addr, 320_000_000_000)
		for _, a := range []string{v1Addr, v2Addr, v3Addr, traderAddr, makerAddr} {
			setAccountBalanceAdjustTotal(sv, a, assetid.FB, big.NewInt(50_000_000_000), "0x0000000000000000000000000000000000000f01")
			setAccountBalanceAdjustTotal(sv, a, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(500000), oneWad), "0x0000000000000000000000000000000000000f01")
		}
	})

	env.commit(1, 1765720005)
	env.commit(2, 1765720010)                                                                

	mkReport := func(k *ecdsa.PrivateKey, addr string, round uint64, ts int64, includeETH bool) *pb.AnyTx {
		quotes := []*pb.OracleFeedQuote{
			{FeedId: protocol.OracleCryptoFeedID("BTC"), FeedVersion: 1, PriceWad: btcWad.String(), SourceCount: 3, SourceSpreadBps: 10, MinSourceTs: ts - 5, MaxSourceTs: ts},
		}
		if includeETH {
			quotes = append(quotes, &pb.OracleFeedQuote{
				FeedId: protocol.OracleCryptoFeedID("ETH"), FeedVersion: 1, PriceWad: ethWad.String(), SourceCount: 3, SourceSpreadBps: 10, MinSourceTs: ts - 5, MaxSourceTs: ts,
			})
		}
		return signSecpTx(t, k, &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{
			Base:   &pb.BaseMessage{FromAddress: addr, ChainId: protocol.Local20ChainID, Nonce: 0, Fee: "1000"},
			Round:  round,
			Quotes: quotes,
		}}})
	}

	                                                                                                                                                                         
	emptyRep := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: 0, Fee: "1000"},
		Round: 1,
	}}})
	v1FBBefore := env.bal(v1Addr, assetid.FB)
	r3a := mkReport(v1Key, v1Addr, 1, 1765720015, true)
	r3b := mkReport(v2Key, v2Addr, 1, 1765720015, true)
	r3c := mkReport(v3Key, v3Addr, 1, 1765720015, true)
	rcs3 := env.commit(3, 1765720015, emptyRep, r3a, r3b, r3c)
	require.Equal(t, "FAILED", rcs3[emptyRep.GetTxId()].Status)
	require.Equal(t, "1000", rcs3[emptyRep.GetTxId()].Fee)
	require.Equal(t, "SUCCEED", rcs3[r3a.GetTxId()].Status, rcs3[r3a.GetTxId()].Error)
	require.Equal(t, "0", rcs3[r3a.GetTxId()].Fee)                
	require.Equal(t, new(big.Int).Sub(v1FBBefore, big.NewInt(1000)).String(), env.bal(v1Addr, assetid.FB).String())

	                                                      
	for _, pair := range []string{btcPair, ethPair} {
		rtRaw, err := env.mgr.Get(keys.KeyOracleMarketRuntime(pair))
		require.NoError(t, err)
		var rt pb.OracleMarketRuntimeState
		require.NoError(t, proto.Unmarshal(rtRaw, &rt))
		require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_NONE, rt.Protection, pair)
	}

	                                                                                                         
	env.commit(4, 1765720020,
		mkReport(v1Key, v1Addr, 2, 1765720020, false),
		mkReport(v2Key, v2Addr, 2, 1765720020, false),
		mkReport(v3Key, v3Addr, 2, 1765720020, false),
	)
	env.commit(5, 1765720025)
	env.commit(6, 1765720030)

	                                                                                                                                                                        
	                                                                                                                                            
	poolBefore := env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI)
	futSell := signSecpTx(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "100000000", Price: btcWad.String(), Leverage: 10,
	}}})
	futBuy := signSecpTx(t, traderKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: traderAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(traderAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Long), Quantity: "100000000", Price: btcWad.String(), Leverage: 10,
	}}})
	                                                                                                                                      
	spotAsk := signSecpTx(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Op: pb.OrderOp_ADD, Side: pb.OrderSide_SELL,
		Amount: "30000000000", Price: fbPriceWad.String(),
	}}})
	spotBid1 := signSecpTx(t, traderKey, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
		Base: &pb.BaseMessage{FromAddress: traderAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(traderAddr), Fee: "1000"},
		BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY,
		Amount: "5000000000", Price: fbPriceWad.String(),
	}}})
	rcs7 := env.commit(7, 1765720035, futSell, futBuy, spotAsk, spotBid1)
	require.Equal(t, "SUCCEED", rcs7[futBuy.GetTxId()].Status, rcs7[futBuy.GetTxId()].Error)
	require.Equal(t, "SUCCEED", rcs7[spotBid1.GetTxId()].Status, rcs7[spotBid1.GetTxId()].Error)

	                                          
	poolAfterFut := env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI)
	require.True(t, poolAfterFut.Cmp(poolBefore) > 0, "buyback pool should receive ETH.DAI from perp net taker fee")

	                                                                                                                           
	spotBid2 := signSecpTx(t, traderKey, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
		Base: &pb.BaseMessage{FromAddress: traderAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(traderAddr), Fee: "1000"},
		BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY,
		Amount: "5000000000", Price: fbPriceWad.String(),
	}}})
	env.commit(8, 1765720040, spotBid2,
		mkReport(v1Key, v1Addr, 4, 1765720040, false),
		mkReport(v2Key, v2Addr, 4, 1765720040, false),
		mkReport(v3Key, v3Addr, 4, 1765720040, false),
	)

	                                                                                                                                                                   
	env.commit(9, 1765720045)
	bstRawBefore, err := env.mgr.Get(keys.KeyBuybackState())
	require.NoError(t, err)
	var bstBefore pb.BuybackState
	require.NoError(t, proto.Unmarshal(bstRawBefore, &bstBefore))
	require.Equal(t, fbPriceWad.String(), bstBefore.SpotRefEmaWad)
	require.Equal(t, uint32(2), bstBefore.AnchorSampleCount)

	supplyBefore10 := env.supply(assetid.FB)
	proposerFBBefore10 := env.bal(env.proposer, assetid.FB)
	env.commit(10, 1765720050,
		mkReport(v1Key, v1Addr, 5, 1765720050, false),
		mkReport(v2Key, v2Addr, 5, 1765720050, false),
		mkReport(v3Key, v3Addr, 5, 1765720050, false),
	)
	bstRawAfter, err := env.mgr.Get(keys.KeyBuybackState())
	require.NoError(t, err)
	var bstAfter pb.BuybackState
	require.NoError(t, proto.Unmarshal(bstRawAfter, &bstAfter))
	fbBurned, _ := parseBalanceStrict("fbBurned", bstAfter.TotalFbBurnedBuyback)
	daiSpent, _ := parseBalanceStrict("daiSpent", bstAfter.TotalDaiSpent)
	require.True(t, fbBurned.Sign() > 0, "buyback IOC must buy and burn FB")
	require.True(t, daiSpent.Sign() > 0, "buyback IOC must spend ETH.DAI")
	                                                                         
	blkReward10 := CalculateBlockRewardForChain(protocol.Local20ChainID, 10)
	wantSup10 := new(big.Int).Sub(new(big.Int).Add(supplyBefore10, blkReward10), fbBurned)
	require.Equal(t, wantSup10.String(), env.supply(assetid.FB).String())
	                                                                                                            
	proposerFBGain10 := new(big.Int).Sub(env.bal(env.proposer, assetid.FB), proposerFBBefore10)
	require.True(t, proposerFBGain10.Cmp(blkReward10) > 0, "proposer must earn 1 bps FB spot fee on buyback IOC on top of block reward")
	                                              
	require.Equal(t, int64(0), env.bal(protocol.BuybackPoolAccount, assetid.FB).Int64())
	buyOrders, err := env.mgr.Scan(keys.KeyOrderPriceIndexPrefix(fbDaiPair, pb.OrderSide_BUY, false))
	require.NoError(t, err)
	require.Empty(t, buyOrders, "buyback IOC must leave zero resting buy orders")

	                                                                                                                                       
	badUnhalt := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "illegal unhalt",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_EMERGENCY_HALT, TargetPair: btcPair, HaltFlag: false,
		}},
	}}})
	splitProp := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "BTC 4:1 split",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT,
			CorporateSplit: &pb.OracleCorporateSplitAction{Pair: btcPair, Numerator: "4", Denominator: "1"},
		}},
	}}})
	rcs11 := env.commit(11, 1765720055, badUnhalt, splitProp)
	require.Equal(t, "FAILED", rcs11[badUnhalt.GetTxId()].Status)
	require.Equal(t, "SUCCEED", rcs11[splitProp.GetTxId()].Status, rcs11[splitProp.GetTxId()].Error)

	                                                       
	propRaw, err := env.mgr.Get(keys.KeyGovProposal(1))
	require.NoError(t, err)
	var sp pb.GovProposal
	require.NoError(t, proto.Unmarshal(propRaw, &sp))
	require.Equal(t, protocol.Local20GovHighRiskExecDelayBlocks, sp.ExecDelayBlocks)

	                                                                                                               
	svBeforeSplit := NewStateView(env.mgr.Get, env.mgr.Scan)
	posBefore, err := (&svPositionStore{sv: svBeforeSplit}).GetAllOpenPositions(btcPair)
	require.NoError(t, err)
	require.Len(t, posBefore, 2)
	origMarginSum := new(big.Int).Add(posBefore[0].Margin, posBefore[1].Margin)

	v1Vote := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v2Vote := signSecpTx(t, v2Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v2Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v2Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	v3Vote := signSecpTx(t, v3Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v3Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v3Addr), Fee: "1000"},
		ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	env.commit(12, 1765720060, v1Vote, v2Vote, v3Vote)
	env.advanceTo(13, 31, 1765720000)
	env.commit(32, 1765720160)                                       

	svAfterSplit := NewStateView(env.mgr.Get, env.mgr.Scan)
	posAfter, err := (&svPositionStore{sv: svAfterSplit}).GetAllOpenPositions(btcPair)
	require.NoError(t, err)
	require.Len(t, posAfter, 2)
	afterMarginSum := new(big.Int).Add(posAfter[0].Margin, posAfter[1].Margin)
	require.Equal(t, origMarginSum.String(), afterMarginSum.String(), "corporate split MUST preserve exact ΔMargin == 0")
	require.Equal(t, "400000000", posAfter[0].Quantity.String())
	require.Equal(t, new(big.Int).Mul(big.NewInt(15000), oneWad).String(), posAfter[0].EntryPrice.String())

	                                                                                                                                                         
	delistProp := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "Delist BTC perp",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST, TargetPair: btcPair, TargetHeight: 53,
		}},
	}}})
	dVote1 := signSecpTx(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	dVote2 := signSecpTx(t, v2Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v2Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v2Addr), Fee: "1000"},
		ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	dVote3 := signSecpTx(t, v3Key, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: v3Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v3Addr), Fee: "1000"},
		ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
	}}})
	rcs33 := env.commit(33, 1765720165, delistProp, dVote1, dVote2, dVote3)
	require.Equal(t, "SUCCEED", rcs33[delistProp.GetTxId()].Status)
	env.advanceTo(34, 52, 1765720000)
	env.commit(53, 1765720265)                            

	svDelisted := NewStateView(env.mgr.Get, env.mgr.Scan)
	posDelisted, err := (&svPositionStore{sv: svDelisted}).GetAllOpenPositions(btcPair)
	require.NoError(t, err)
	require.Empty(t, posDelisted, "all positions must be settled on delisting")
	mktDelisted, ok, err := loadOracleMarket(svDelisted, btcPair)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, pb.OracleMarketStatus_ORACLE_MARKET_DELISTED, mktDelisted.Status)
}
