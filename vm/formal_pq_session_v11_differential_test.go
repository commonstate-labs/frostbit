package vm

import (
	"crypto/ecdsa"
	"crypto/mldsa"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dex/assetid"
	"dex/db"
	"dex/future"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const formalPQSessionV11ITFEnv = "DEX_FORMAL_ITF_PQ_SESSION_V11"

                                                                                                                 

type formalV11Secp struct {
	priv *ecdsa.PrivateKey
	km   *utils.KeyManager
	pub  []byte
	addr string
}

type formalV11PQ struct {
	priv *mldsa.PrivateKey
	pub  []byte
	addr string
}

func newFormalV11Secp(t *testing.T) formalV11Secp {
	t.Helper()
	priv, err := crypto.GenerateKey()
	require.NoError(t, err)
	km := utils.NewKeyManager()
	require.NoError(t, km.InitKey(hex.EncodeToString(crypto.FromECDSA(priv))))
	pub := km.PublicKeyBytes()
	addr, err := utils.AddressFromSecp256k1PubKey(pub)
	require.NoError(t, err)
	return formalV11Secp{priv: priv, km: km, pub: pub, addr: addr}
}

func newFormalV11PQ(t *testing.T) formalV11PQ {
	t.Helper()
	priv, _, pub, addr, err := utils.GenerateMLDSA65Key()
	require.NoError(t, err)
	return formalV11PQ{priv: priv, pub: pub, addr: addr}
}

func formalV11SignSecp(t *testing.T, k formalV11Secp, tx *pb.AnyTx) *pb.AnyTx {
	t.Helper()
	_, err := txverify.SignWithKeyManager(tx, k.km)
	require.NoError(t, err)
	return tx
}

func formalV11SignPQ(t *testing.T, k formalV11PQ, tx *pb.AnyTx) *pb.AnyTx {
	t.Helper()
	_, err := txverify.SignWithMLDSA65(tx, k.priv)
	require.NoError(t, err)
	return tx
}

                                                                                                                       
func encodeOldBech32Const1(version byte, digest [32]byte) string {
	const charset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"
	gen := [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	polymod := func(vals []byte) uint32 {
		chk := uint32(1)
		for _, v := range vals {
			b := chk >> 25
			chk = ((chk & 0x1ffffff) << 5) ^ uint32(v)
			for i := 0; i < 5; i++ {
				if (b>>uint(i))&1 != 0 {
					chk ^= gen[i]
				}
			}
		}
		return chk
	}
	var acc uint32
	var bits uint
	five := make([]byte, 0, 52)
	for _, b := range digest {
		acc = (acc << 8) | uint32(b)
		bits += 8
		for bits >= 5 {
			bits -= 5
			five = append(five, byte((acc>>bits)&31))
		}
	}
	if bits > 0 {
		five = append(five, byte((acc<<(5-bits))&31))
	}
	data := append([]byte{version}, five...)
	hrp := protocol.PQAddressHRP
	exp := make([]byte, len(hrp)*2+1)
	for i := 0; i < len(hrp); i++ {
		exp[i] = hrp[i] >> 5
		exp[len(hrp)+1+i] = hrp[i] & 31
	}
	vals := append(append(exp, data...), 0, 0, 0, 0, 0, 0)
	mod := polymod(vals) ^ 1                       
	var sb strings.Builder
	sb.WriteString(hrp + "1")
	for _, d := range data {
		sb.WriteByte(charset[d])
	}
	for i := 0; i < 6; i++ {
		sb.WriteByte(charset[(mod>>uint(5*(5-i)))&31])
	}
	return sb.String()
}

type formalPQSessionEnv struct {
	t          *testing.T
	chainID    uint64
	mgr        *db.Manager
	exec       *Executor
	parent     string
	proposer   string
	lastHeight uint64
	nonces     map[string]uint64
}

const formalV11ProposerAddr = "0x0000000000000000000000000000000000000f01"

func newFormalPQSessionEnv(t *testing.T, name string, chainID uint64, preActUpgradesUntilVersion uint64, seedFn func(sv StateView)) *formalPQSessionEnv {
	t.Helper()
	mgr, err := db.NewManager(t.TempDir(), logs.NewNodeLogger(name, 0))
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

	fbSupply := "5000000000000000"
	daiSupply := new(big.Int).Mul(big.NewInt(10_000_000), protocol.OracleWAD).String()
	sv.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{
		Address: assetid.FB, TotalSupply: fbSupply, Type: pb.TokenType_TOKEN_NATIVE,
	}))
	sv.Set(keys.KeyToken(assetid.ETHDAI), mustMarshalProto(t, &pb.Token{
		Address: assetid.ETHDAI, TotalSupply: daiSupply,
		Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "eth", NativeContract: "0x6b175474e89094c44da98b954eedeac495271d0f",
	}))
	sv.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(protocol.TokenMetadataReceiptValue(chainID)))
	if preActUpgradesUntilVersion > 1 {
		sv.Set(keys.KeyProtocolVersion(), []byte(fmt.Sprintf("%d", preActUpgradesUntilVersion)))
		for _, up := range protocol.UpgradeSchedule(chainID) {
			if up.Version <= preActUpgradesUntilVersion {
				sv.Set(keys.KeyProtocolUpgradeReceipt(up.Version), []byte(protocol.UpgradeReceiptValue(up)))
			}
		}
	}
	sv.Set(keys.KeyAccount(formalV11ProposerAddr), mustMarshalProto(t, &pb.Account{Address: formalV11ProposerAddr}))
	SetBalance(sv, formalV11ProposerAddr, assetid.FB, &pb.TokenBalance{Balance: fbSupply})
	SetBalance(sv, formalV11ProposerAddr, assetid.ETHDAI, &pb.TokenBalance{Balance: daiSupply})
	if seedFn != nil {
		seedFn(sv)
	}
	_, err = mgr.SyncStateUpdates(0, writeOpsAsInterfaces(sv.Diff()))
	require.NoError(t, err)

	return &formalPQSessionEnv{
		t:        t,
		chainID:  chainID,
		mgr:      mgr,
		exec:     exec,
		parent:   "genesis",
		proposer: formalV11ProposerAddr,
		nonces:   make(map[string]uint64),
	}
}

func formalV11FundInView(sv StateView, addr, token string, amt *big.Int) {
	if _, ok, _ := sv.Get(keys.KeyAccount(addr)); !ok {
		raw, _ := MarshalProto(&pb.Account{Address: addr})
		sv.Set(keys.KeyAccount(addr), raw)
	}
	pBal := GetBalance(sv, formalV11ProposerAddr, token)
	pCur, _ := parseBalanceStrict("proposer", pBal.Balance)
	pBal.Balance = new(big.Int).Sub(pCur, amt).String()
	SetBalance(sv, formalV11ProposerAddr, token, pBal)

	uBal := GetBalance(sv, addr, token)
	uCur, _ := parseBalanceStrict("user", uBal.Balance)
	uBal.Balance = new(big.Int).Add(uCur, amt).String()
	SetBalance(sv, addr, token, uBal)
}

func formalV11SeedActiveMiner(t *testing.T, sv StateView, idx uint32, addr string, stake uint64) {
	t.Helper()
	var acc pb.Account
	if raw, ok, err := sv.Get(keys.KeyAccount(addr)); err == nil && ok && len(raw) > 0 {
		require.NoError(t, unmarshalProtoCompat(raw, &acc))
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

func (e *formalPQSessionEnv) commit(height uint64, txs ...*pb.AnyTx) map[string]*Receipt {
	e.t.Helper()
	blockID := fmt.Sprintf("block-%d-fv11", height)
	blk := &pb.Block{
		BlockHash: blockID,
		Header: &pb.BlockHeader{
			Height:        height,
			PrevBlockHash: e.parent,
			Miner:         e.proposer,
			Timestamp:     1765720000 + int64(height)*5,
			StateRoot:     e.mgr.GetStateFingerprint(),
		},
		Body: txs,
	}
	require.NoError(e.t, e.exec.CommitFinalizedBlock(blk))
	e.parent = blockID
	e.lastHeight = height
	return e.exec.TakeCommittedReceipts(blockID)
}

func (e *formalPQSessionEnv) commitNext(txs ...*pb.AnyTx) map[string]*Receipt {
	e.t.Helper()
	return e.commit(e.lastHeight+1, txs...)
}

func (e *formalPQSessionEnv) nextNonce(addr string) uint64 {
	n := e.nonces[addr]
	e.nonces[addr] = n + 1
	return n
}

func (e *formalPQSessionEnv) peekNonce(addr string) uint64 {
	raw, err := e.mgr.Get(keys.KeyAccount(addr))
	if err != nil || len(raw) == 0 {
		return 0
	}
	var acc pb.Account
	require.NoError(e.t, unmarshalProtoCompat(raw, &acc))
	return acc.Nonce
}

func (e *formalPQSessionEnv) bal(addr, token string) *big.Int {
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	v, _ := parseBalanceStrict("bal", GetBalance(sv, addr, token).Balance)
	return v
}

func (e *formalPQSessionEnv) seedOraclePair(pair string, priceWad *big.Int, h uint64) {
	e.t.Helper()
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	require.NoError(e.t, saveOracleMarketRuntime(sv, &pb.OracleMarketRuntimeState{
		Pair: pair, SessionMode: pb.OracleSessionMode_ORACLE_SESSION_NORMAL,
		Protection: pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
		AnchorIndexWad: priceWad.String(), InternalRefWad: priceWad.String(), LastPriceHeight: h,
	}))
	sv.Set(keys.KeySpotLastPrice(pair), priceWad.Bytes())
	sv.Set(keys.KeyFutureMarkPrice(pair), priceWad.Bytes())
	_, err := e.mgr.SyncStateUpdates(h, writeOpsAsInterfaces(sv.Diff()))
	require.NoError(e.t, err)
	e.exec.ResetHotStateCache()
}

func (e *formalPQSessionEnv) buildMinerAddTx(
	hotAddr string, nonce uint64, height uint64, amount string, endpoint string,
	signSecp *formalV11Secp, signPQ *formalV11PQ,
	transportSecp *formalV11Secp, blsOwner formalV11Secp, includeSecpPoP bool,
) *pb.AnyTx {
	e.t.Helper()
	mtx := &pb.MinerTx{
		Base:          &pb.BaseMessage{FromAddress: hotAddr, ChainId: e.chainID, Nonce: nonce, Fee: "1000"},
		Op:            pb.OrderOp_ADD,
		Amount:        amount,
		Endpoint:      endpoint,
		RewardAddress: hotAddr,
	}
	var boundSecpPub []byte
	if signPQ != nil {
		require.NotNil(e.t, transportSecp)
		boundSecpPub = transportSecp.pub
		mtx.Secp256K1PublicKey = transportSecp.pub
		if includeSecpPoP {
			pop, err := utils.SignMinerSecp256k1PoP(transportSecp.km, e.chainID, hotAddr)
			require.NoError(e.t, err)
			mtx.Secp256K1Proof = pop
		}
	} else {
		require.NotNil(e.t, signSecp)
		boundSecpPub = signSecp.pub
		mtx.Base.PublicKeys = &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): signSecp.pub,
		}}
	}

	phaseA := protocol.BLS12381PhaseAActive(e.chainID, height)
	phaseB := protocol.BLS12381BlockCryptoActive(e.chainID, height)
	if phaseA || phaseB {
		mtx.Bls12381PublicKey = blsOwner.km.GetBLS12381PublicKeyBytes()
		pop12381, err := utils.SignBLS12381PoP(blsOwner.priv, e.chainID, hotAddr, boundSecpPub)
		require.NoError(e.t, err)
		mtx.Bls12381Proof = pop12381
	}
	if !phaseB {
		bnPub, err := blsOwner.km.BLSPublicKeyBytes()
		require.NoError(e.t, err)
		mtx.BlsPublicKey = bnPub
		digest, err := MinerRegistrationPoPDigest(mtx)
		require.NoError(e.t, err)
		mtx.BlsProof, err = blsOwner.km.SignBLS(digest)
		require.NoError(e.t, err)
	}
	anyTx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: mtx}}
	if signPQ != nil {
		return formalV11SignPQ(e.t, *signPQ, anyTx)
	}
	return formalV11SignSecp(e.t, *signSecp, anyTx)
}

func (e *formalPQSessionEnv) assertSessionDeletedCompletely(sid, owner, saddr string, expH uint64) {
	e.t.Helper()
	for _, k := range []string{
		keys.KeySession(sid),
		keys.KeyOwnerSession(owner, sid),
		keys.KeySessionExpiry(expH, sid),
		keys.KeyAccount(saddr),
	} {
		_, err := e.mgr.Get(k)
		require.Error(e.t, err, "deleted session must not leave key %s", k)
	}
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	bals, err := sv.Scan(keys.KeyBalancePrefix(saddr))
	require.NoError(e.t, err)
	require.Empty(e.t, bals, "deleted session must have zero remaining balance keys")
	spotOrders, err := sv.Scan(keys.KeySessionOpenSpotOrderPrefix(sid))
	require.NoError(e.t, err)
	require.Empty(e.t, spotOrders, "deleted session must have zero open spot order index")
	futOrders, err := sv.Scan(keys.KeySessionOpenFutureOrderPrefix(sid))
	require.NoError(e.t, err)
	require.Empty(e.t, futOrders, "deleted session must have zero open future order index")
	posList, err := (&svPositionStore{sv: sv}).GetPositionsByOwner(saddr)
	require.NoError(e.t, err)
	for _, p := range posList {
		require.NotEqual(e.t, future.StatusOpen, p.Status, "deleted session must have no open positions")
	}
}

                                                                          

func TestFormalPQSessionV11ProtocolOracleMatrix(t *testing.T) {
	t.Run("V11ActivationBoundaries", func(t *testing.T) {
		                                                                        
		const activation uint64 = 200_000
		require.Equal(t, activation, protocol.V11ActivationHeight(protocol.ProductionChainID))
		for _, h := range []uint64{170_000, 175_364, activation - 1, activation, activation + 1} {
			require.Equal(t, h >= activation, protocol.V11Active(protocol.ProductionChainID, h), "height=%d", h)
		}

		require.Equal(t, uint64(2), protocol.V11ActivationHeight(protocol.Local20ChainID))
		require.False(t, protocol.V11Active(protocol.Local20ChainID, 1))
		require.True(t, protocol.V11Active(protocol.Local20ChainID, 2))

		for _, unknown := range []uint64{0, 1, 99999} {
			require.Equal(t, uint64(0), protocol.V11ActivationHeight(unknown))
			require.False(t, protocol.V11Active(unknown, 1_000_000))
		}
	})

	t.Run("PQAddressBech32mAndVersionStrictness", func(t *testing.T) {
		pq := newFormalV11PQ(t)
		secp := newFormalV11Secp(t)
		require.Len(t, pq.addr, protocol.PQAddressLength)
		require.True(t, strings.HasPrefix(pq.addr, "pq1q"))
		require.True(t, protocol.IsCanonicalPQAddress(pq.addr))
		require.False(t, protocol.IsCanonicalUserAddress(pq.addr, false))
		require.True(t, protocol.IsCanonicalUserAddress(pq.addr, true))

		ver, digest, ok := protocol.DecodePQAddress(pq.addr)
		require.True(t, ok)
		require.Equal(t, protocol.PQAddressVersionMLDSA65, ver)
		require.Equal(t, protocol.ComputePQAddressDigest(0, pq.pub), digest)

		                                      
		oldBech32 := encodeOldBech32Const1(0, digest)
		require.Len(t, oldBech32, protocol.PQAddressLength)
		_, _, okOld := protocol.DecodePQAddress(oldBech32)
		require.False(t, okOld, "old Bech32 constant 1 must be rejected")
		require.False(t, protocol.IsCanonicalPQAddress(oldBech32))

		                           
		require.False(t, protocol.IsCanonicalPQAddress(strings.ToUpper(pq.addr)))

		                                                       
		v1Addr, okV1 := protocol.EncodePQAddress(protocol.PQAddressVersionSLHDSA, digest)
		require.True(t, okV1)
		require.False(t, protocol.IsCanonicalPQAddress(v1Addr))
		require.False(t, protocol.IsCanonicalUserAddress(v1Addr, true))

		                                               
		sid := protocol.DeriveSessionID(protocol.ProductionChainID, secp.addr, 0, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), secp.pub)
		sid2 := protocol.DeriveSessionID(protocol.ProductionChainID, secp.addr, 1, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), secp.pub)
		require.Len(t, sid, 32)
		require.NotEqual(t, sid, sid2)
		saddr := protocol.SessionAddressFromID(sid)
		require.True(t, protocol.IsSessionAddress(saddr))
		require.False(t, protocol.IsCanonicalUserAddress(saddr, false))
		require.False(t, protocol.IsCanonicalUserAddress(saddr, true))
		require.False(t, protocol.IsCanonicalAccountAddress(saddr))
	})

	t.Run("ThreeWayAddressAlgoAntiDowngrade", func(t *testing.T) {
		const cid = protocol.ProductionChainID
		const actH = protocol.ProductionV11ActivationHeight
		evm := newFormalV11Secp(t)
		pq := newFormalV11PQ(t)
		sessSecp := newFormalV11Secp(t)
		sessPQ := newFormalV11PQ(t)
		saddrSecp := protocol.SessionAddressFromID(protocol.DeriveSessionID(cid, evm.addr, 0, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), sessSecp.pub))
		saddrPQ := protocol.SessionAddressFromID(protocol.DeriveSessionID(cid, pq.addr, 0, byte(pb.SignAlgo_SIGN_ALGO_ML_DSA_65), sessPQ.pub))
		btcPair := protocol.OraclePerpPair("BTC")

		                                                                                     
		txEVMValid := formalV11SignSecp(t, evm, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: evm.addr, ChainId: cid, Nonce: 0, Fee: "1000"},
			To:   evm.addr, TokenAddress: assetid.FB, Amount: "100",
		}}})
		require.NoError(t, txverify.VerifyAtHeight(txEVMValid, cid, actH-1))
		require.NoError(t, txverify.VerifyAtHeight(txEVMValid, cid, actH))

		txEVMWithPQ := formalV11SignPQ(t, pq, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: evm.addr, ChainId: cid, Nonce: 1, Fee: "1000"},
			To:   evm.addr, TokenAddress: assetid.FB, Amount: "100",
		}}})
		require.Error(t, txverify.VerifyAtHeight(txEVMWithPQ, cid, actH-1))
		require.Error(t, txverify.VerifyAtHeight(txEVMWithPQ, cid, actH))

		                                                                                           
		txPQValid := formalV11SignPQ(t, pq, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: pq.addr, ChainId: cid, Nonce: 0, Fee: "1000"},
			To:   evm.addr, TokenAddress: assetid.FB, Amount: "100",
		}}})
		require.Error(t, txverify.VerifyAtHeight(txPQValid, cid, actH-1))
		require.NoError(t, txverify.VerifyAtHeight(txPQValid, cid, actH))

		txPQDowngradeSecp := formalV11SignSecp(t, evm, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: pq.addr, ChainId: cid, Nonce: 1, Fee: "1000"},
			To:   evm.addr, TokenAddress: assetid.FB, Amount: "100",
		}}})
		require.Error(t, txverify.VerifyAtHeight(txPQDowngradeSecp, cid, actH))

		                                                                                                  
		txToPQ := formalV11SignSecp(t, evm, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: evm.addr, ChainId: cid, Nonce: 2, Fee: "1000"},
			To:   pq.addr, TokenAddress: assetid.FB, Amount: "100",
		}}})
		require.Error(t, txverify.VerifyAtHeight(txToPQ, cid, actH-1))
		require.NoError(t, txverify.VerifyAtHeight(txToPQ, cid, actH))

		txToSession := formalV11SignSecp(t, evm, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: evm.addr, ChainId: cid, Nonce: 3, Fee: "1000"},
			To:   saddrSecp, TokenAddress: assetid.FB, Amount: "100",
		}}})
		require.Error(t, txverify.VerifyAtHeight(txToSession, cid, actH-1))
		require.Error(t, txverify.VerifyAtHeight(txToSession, cid, actH))

		                                                                                                                       
		allowedTxs := []*pb.AnyTx{
			{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{FromAddress: saddrSecp, ChainId: cid, Nonce: 0, Fee: "1000"},
				Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Amount: "100000000", Price: protocol.OracleWAD.String(),
			}}},
			{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
				Base: &pb.BaseMessage{FromAddress: saddrSecp, ChainId: cid, Nonce: 1, Fee: "1000"},
				Pair: btcPair, Side: int32(future.Long), Quantity: "10000000", Price: protocol.OracleWAD.String(), Leverage: 5,
			}}},
			{Content: &pb.AnyTx_FutureOrderCancelTx{FutureOrderCancelTx: &pb.FutureOrderCancelTx{
				Base: &pb.BaseMessage{FromAddress: saddrSecp, ChainId: cid, Nonce: 2, Fee: "1000"}, OrderId: "ord-1",
			}}},
			{Content: &pb.AnyTx_FutureAddMarginTx{FutureAddMarginTx: &pb.FutureAddMarginTx{
				Base: &pb.BaseMessage{FromAddress: saddrSecp, ChainId: cid, Nonce: 3, Fee: "1000"}, PositionId: "pos-1", Amount: "1000",
			}}},
			{Content: &pb.AnyTx_FutureRemoveMarginTx{FutureRemoveMarginTx: &pb.FutureRemoveMarginTx{
				Base: &pb.BaseMessage{FromAddress: saddrSecp, ChainId: cid, Nonce: 4, Fee: "1000"}, PositionId: "pos-1", Amount: "1000",
			}}},
		}
		for _, atx := range allowedTxs {
			signed := formalV11SignSecp(t, sessSecp, atx)
			require.Error(t, txverify.VerifyAtHeight(signed, cid, actH-1), "session kind %s must fail before v1.1", signed.GetKind())
			require.NoError(t, txverify.VerifyAtHeight(signed, cid, actH), "session kind %s must pass after v1.1", signed.GetKind())
		}
		txSessPQ := formalV11SignPQ(t, sessPQ, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: saddrPQ, ChainId: cid, Nonce: 0, Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "10000000", Price: protocol.OracleWAD.String(), Leverage: 5,
		}}})
		require.Error(t, txverify.VerifyAtHeight(txSessPQ, cid, actH-1))
		require.NoError(t, txverify.VerifyAtHeight(txSessPQ, cid, actH))

		                          
		txSessTransfer := formalV11SignSecp(t, sessSecp, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: saddrSecp, ChainId: cid, Nonce: 0, Fee: "1000"},
			To:   evm.addr, TokenAddress: assetid.FB, Amount: "100",
		}}})
		require.Error(t, txverify.VerifyAtHeight(txSessTransfer, cid, actH))

		                                                            
		txSessMultiPub := proto.Clone(allowedTxs[0]).(*pb.AnyTx)
		txSessMultiPub.GetBase().PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ML_DSA_65)] = sessPQ.pub
		txSessMultiPub.GetBase().TxId = txSessMultiPub.GenerateTxID()
		require.Error(t, txverify.VerifyAtHeight(txSessMultiPub, cid, actH))

		                                                   
		txSessEIP712 := &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{
				FromAddress: saddrSecp, ChainId: cid, Nonce: 0, Fee: "1000",
				WalletValidUntilHeight: actH + 100, Signature: make([]byte, 65),
			},
			Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Amount: "100000000", Price: protocol.OracleWAD.String(),
		}}}
		txSessEIP712.GetBase().TxId = txSessEIP712.GenerateTxID()
		require.Error(t, txverify.VerifyAtHeight(txSessEIP712, cid, actH))
	})
}

                                                                                                                 

func TestFormalPQSessionV11ExecutorEndToEndInvariants(t *testing.T) {
	t.Run("ActivationBoundaryAndPQMinerBidirectionalAntiRogueKey", func(t *testing.T) {
		const cid = protocol.ProductionChainID
		const actH = protocol.ProductionV11ActivationHeight

		legacy0x := newFormalV11Secp(t)                                                                  
		k1 := newFormalV11Secp(t)                                                                                                
		k2 := newFormalV11Secp(t)                                           
		m2PQ := newFormalV11PQ(t)
		m3PQ := newFormalV11PQ(t)
		blsM2 := newFormalV11Secp(t)
		blsM1 := newFormalV11Secp(t)
		blsM3 := newFormalV11Secp(t)
		sessK := newFormalV11Secp(t)

		env := newFormalPQSessionEnv(t, "fv11-miner", cid, 3, func(sv StateView) {
			formalV11SeedActiveMiner(t, sv, 1, legacy0x.addr, 320_000_000_000)
			                                                                          
			for _, addr := range []string{legacy0x.addr, k1.addr, m2PQ.addr, m3PQ.addr} {
				formalV11FundInView(sv, addr, assetid.FB, big.NewInt(1_000_000_000_000))
			}
		})

		                                                                 
		prePQReg := env.buildMinerAddTx(m2PQ.addr, env.nextNonce(m2PQ.addr), actH-1, "320000000000", "198.51.100.21:6001", nil, &m2PQ, &k1, blsM2, true)
		preSess := formalV11SignSecp(t, legacy0x, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
			Base:             &pb.BaseMessage{FromAddress: legacy0x.addr, ChainId: cid, Nonce: env.nextNonce(legacy0x.addr), Fee: "1000"},
			SessionAlgo:      pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX,
			SessionPublicKey: sessK.pub,
			AllowedPairs:     []string{protocol.OraclePerpPair("BTC")},
			MaxLeverage:      5,
			ExpiresAtHeight:  actH + 100,
		}}})
		rcsPre := env.commit(actH-1, prePQReg, preSess)
		require.Equal(t, "FAILED", rcsPre[prePQReg.GetTxId()].Status)
		require.Equal(t, "FAILED", rcsPre[preSess.GetTxId()].Status)
		_, err := env.mgr.Get(keys.KeyMinerSecp256k1PublicKeyOwner(k1.pub))
		require.Error(t, err, "pre-activation must not write miner secp owner key")

		                                                                    
		receiptKey := keys.KeyProtocolUpgradeReceipt(4)
		const receiptV4 = "version=4;activation_height=200000;id=v1.1-pq-session-oracle-buyback"
		version, err := env.mgr.Get(keys.KeyProtocolVersion())
		require.NoError(t, err)
		require.Equal(t, "3", string(version))
		_, exists, err := NewStateView(env.mgr.Get, env.mgr.Scan).Get(receiptKey)
		require.NoError(t, err)
		require.False(t, exists)
		env.commit(actH)
		version, err = env.mgr.Get(keys.KeyProtocolVersion())
		require.NoError(t, err)
		require.Equal(t, "4", string(version))
		receipt, err := env.mgr.Get(receiptKey)
		require.NoError(t, err)
		require.Equal(t, receiptV4, string(receipt))

		                                                                                                 
		                                                   
		                                                                            
		hijackLegacy := env.buildMinerAddTx(m2PQ.addr, env.nextNonce(m2PQ.addr), actH+1, "320000000000", "198.51.100.21:6001", nil, &m2PQ, &legacy0x, blsM2, true)
		missingPop := env.buildMinerAddTx(m2PQ.addr, env.nextNonce(m2PQ.addr), actH+1, "320000000000", "198.51.100.21:6001", nil, &m2PQ, &k1, blsM2, false)
		validM2 := env.buildMinerAddTx(m2PQ.addr, env.nextNonce(m2PQ.addr), actH+1, "320000000000", "198.51.100.21:6001", nil, &m2PQ, &k1, blsM2, true)
		rcs1 := env.commit(actH+1, hijackLegacy, missingPop, validM2)
		receipt, err = env.mgr.Get(receiptKey)
		require.NoError(t, err)
		require.Equal(t, receiptV4, string(receipt))
		require.Equal(t, "FAILED", rcs1[hijackLegacy.GetTxId()].Status)
		require.Contains(t, rcs1[hijackLegacy.GetTxId()].Error, "existing 0x miner")
		require.Equal(t, "FAILED", rcs1[missingPop.GetTxId()].Status)
		require.Equal(t, "SUCCEED", rcs1[validM2.GetTxId()].Status, rcs1[validM2.GetTxId()].Error)

		ownerBytes, err := env.mgr.Get(keys.KeyMinerSecp256k1PublicKeyOwner(k1.pub))
		require.NoError(t, err)
		require.Equal(t, m2PQ.addr, string(ownerBytes))

		                                                                                                                  
		                                                                            
		                                                  
		                                            
		                                                                                               
		reverseEVM := env.buildMinerAddTx(k1.addr, env.nextNonce(k1.addr), actH+2, "320000000000", "198.51.100.22:6001", &k1, nil, nil, blsM1, false)
		hijackPQ3 := env.buildMinerAddTx(m3PQ.addr, env.nextNonce(m3PQ.addr), actH+2, "320000000000", "198.51.100.23:6001", nil, &m3PQ, &k1, blsM3, true)
		rotateM2 := env.buildMinerAddTx(m2PQ.addr, env.nextNonce(m2PQ.addr), actH+2, "10000000000", "198.51.100.21:6001", nil, &m2PQ, &k2, blsM2, true)
		topUpM2 := env.buildMinerAddTx(m2PQ.addr, env.nextNonce(m2PQ.addr), actH+2, "10000000000", "198.51.100.21:6001", nil, &m2PQ, &k1, blsM2, true)
		rcs2 := env.commit(actH+2, reverseEVM, hijackPQ3, rotateM2, topUpM2)
		require.Equal(t, "FAILED", rcs2[reverseEVM.GetTxId()].Status)
		require.Contains(t, rcs2[reverseEVM.GetTxId()].Error, "already bound")
		require.Equal(t, "FAILED", rcs2[hijackPQ3.GetTxId()].Status)
		require.Contains(t, rcs2[hijackPQ3.GetTxId()].Error, "already bound")
		require.Equal(t, "FAILED", rcs2[rotateM2.GetTxId()].Status)
		require.Contains(t, rcs2[rotateM2.GetTxId()].Error, "immutable")
		require.Equal(t, "SUCCEED", rcs2[topUpM2.GetTxId()].Status, rcs2[topUpM2.GetTxId()].Error)

		downgradeM2 := formalV11SignSecp(t, k1, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: m2PQ.addr, ChainId: cid, Nonce: 99, Fee: "1000"},
			To:   legacy0x.addr, TokenAddress: assetid.FB, Amount: "100",
		}}})
		require.Error(t, txverify.VerifyAtHeight(downgradeM2, cid, actH+2))
	})

	t.Run("GovSnapshotV1V2MixedNoDoubleVote", func(t *testing.T) {
		const cid = protocol.Local20ChainID
		m0 := newFormalV11Secp(t)
		m1 := newFormalV11Secp(t)
		m2PQ := newFormalV11PQ(t)

		env := newFormalPQSessionEnv(t, "fv11-gov", cid, 0, func(sv StateView) {
			formalV11SeedActiveMiner(t, sv, 1, m0.addr, 100_000_000_000)
			formalV11SeedActiveMiner(t, sv, 2, m1.addr, 100_000_000_000)
			for _, addr := range []string{m0.addr, m1.addr, m2PQ.addr} {
				formalV11FundInView(sv, addr, assetid.FB, big.NewInt(500_000_000_000))
			}
		})

		                                                                                             
		propV1 := formalV11SignSecp(t, m0, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
			Base:    &pb.BaseMessage{FromAddress: m0.addr, ChainId: cid, Nonce: env.nextNonce(m0.addr), Fee: "1000"},
			Title:   "v1 snapshot proposal",
			Changes: []*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "1200"}},
		}}})
		rcs1 := env.commit(1, propV1)
		require.Equal(t, "SUCCEED", rcs1[propV1.GetTxId()].Status, rcs1[propV1.GetTxId()].Error)
		snap1, err := env.mgr.Get(keys.KeyGovSnapshot(1))
		require.NoError(t, err)
		require.Equal(t, byte(protocol.GovSnapshotBinaryVersion), snap1[0])

		                                                                                                                         
		env.commit(2)
		svUpd := NewStateView(env.mgr.Get, env.mgr.Scan)
		formalV11SeedActiveMiner(t, svUpd, 1, m0.addr, 300_000_000_000)                                          
		formalV11SeedActiveMiner(t, svUpd, 3, m2PQ.addr, 250_000_000_000)
		_, err = env.mgr.SyncStateUpdates(2, writeOpsAsInterfaces(svUpd.Diff()))
		require.NoError(t, err)

		                                                                                                                     
		                                                                                                                  
		pqOnV1 := formalV11SignPQ(t, m2PQ, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base:       &pb.BaseMessage{FromAddress: m2PQ.addr, ChainId: cid, Nonce: env.nextNonce(m2PQ.addr), Fee: "1000"},
			ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
		}}})
		m0OnV1 := formalV11SignSecp(t, m0, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base:       &pb.BaseMessage{FromAddress: m0.addr, ChainId: cid, Nonce: env.nextNonce(m0.addr), Fee: "1000"},
			ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
		}}})
		m0DoubleV1 := formalV11SignSecp(t, m0, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base:       &pb.BaseMessage{FromAddress: m0.addr, ChainId: cid, Nonce: env.nextNonce(m0.addr), Fee: "1000"},
			ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
		}}})
		propV2 := formalV11SignPQ(t, m2PQ, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
			Base:    &pb.BaseMessage{FromAddress: m2PQ.addr, ChainId: cid, Nonce: env.nextNonce(m2PQ.addr), Fee: "1000"},
			Title:   "v2 mixed proposal",
			Changes: []*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "1500"}},
		}}})
		rcs3 := env.commit(3, pqOnV1, m0OnV1, m0DoubleV1, propV2)
		require.Equal(t, "FAILED", rcs3[pqOnV1.GetTxId()].Status)
		require.Equal(t, "SUCCEED", rcs3[m0OnV1.GetTxId()].Status, rcs3[m0OnV1.GetTxId()].Error)
		require.Equal(t, "FAILED", rcs3[m0DoubleV1.GetTxId()].Status)
		require.Contains(t, rcs3[m0DoubleV1.GetTxId()].Error, "already voted")
		require.Equal(t, "SUCCEED", rcs3[propV2.GetTxId()].Status, rcs3[propV2.GetTxId()].Error)

		p1Raw, err := env.mgr.Get(keys.KeyGovProposal(1))
		require.NoError(t, err)
		var p1 pb.GovProposal
		require.NoError(t, proto.Unmarshal(p1Raw, &p1))
		require.Equal(t, "100000000000", p1.YesStake, "v1 snapshot weight must stay frozen at 100B")

		snap2, err := env.mgr.Get(keys.KeyGovSnapshot(2))
		require.NoError(t, err)
		require.Equal(t, byte(protocol.GovSnapshotBinaryVersionV2), snap2[0])

		                                                                                               
		pqVoteV2 := formalV11SignPQ(t, m2PQ, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base:       &pb.BaseMessage{FromAddress: m2PQ.addr, ChainId: cid, Nonce: env.nextNonce(m2PQ.addr), Fee: "1000"},
			ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
		}}})
		pqDoubleV2 := formalV11SignPQ(t, m2PQ, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base:       &pb.BaseMessage{FromAddress: m2PQ.addr, ChainId: cid, Nonce: env.nextNonce(m2PQ.addr), Fee: "1000"},
			ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
		}}})
		evmVoteV2 := formalV11SignSecp(t, m0, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base:       &pb.BaseMessage{FromAddress: m0.addr, ChainId: cid, Nonce: env.nextNonce(m0.addr), Fee: "1000"},
			ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
		}}})
		rcs4 := env.commit(4, pqVoteV2, pqDoubleV2, evmVoteV2)
		require.Equal(t, "SUCCEED", rcs4[pqVoteV2.GetTxId()].Status, rcs4[pqVoteV2.GetTxId()].Error)
		require.Equal(t, "FAILED", rcs4[pqDoubleV2.GetTxId()].Status)
		require.Contains(t, rcs4[pqDoubleV2.GetTxId()].Error, "already voted")
		require.Equal(t, "SUCCEED", rcs4[evmVoteV2.GetTxId()].Status, rcs4[evmVoteV2.GetTxId()].Error)

		p2Raw, err := env.mgr.Get(keys.KeyGovProposal(2))
		require.NoError(t, err)
		var p2 pb.GovProposal
		require.NoError(t, proto.Unmarshal(p2Raw, &p2))
		require.Equal(t, pb.GovProposalStatus_GOV_PROPOSAL_LOCKED, p2.Status)
	})

	t.Run("SessionSchemeBFullLifecycleGuardrailsAndTakeover", func(t *testing.T) {
		const cid = protocol.Local20ChainID
		owner := newFormalV11Secp(t)
		maker := newFormalV11Secp(t)
		stranger := newFormalV11Secp(t)
		s1Key := newFormalV11Secp(t)
		wrongKey := newFormalV11Secp(t)
		pqOwner := newFormalV11PQ(t)
		s2Key := newFormalV11PQ(t)

		btcPair := protocol.OraclePerpPair("BTC")
		ethPair := protocol.OraclePerpPair("ETH")
		spotMarket, err := protocol.CanonicalMarketIdentity(assetid.FB, assetid.ETHDAI, 8, 18)
		require.NoError(t, err)
		btcPrice := new(big.Int).Mul(big.NewInt(50000), protocol.OracleWAD)
		spotPrice := new(big.Int).Mul(big.NewInt(2), protocol.OracleWAD)                

		env := newFormalPQSessionEnv(t, "fv11-ses", cid, 0, func(sv StateView) {
			for _, addr := range []string{owner.addr, maker.addr, stranger.addr, pqOwner.addr} {
				formalV11FundInView(sv, addr, assetid.FB, big.NewInt(100_000_000_000))
				formalV11FundInView(sv, addr, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(200_000), protocol.OracleWAD))
			}
		})
		env.commit(1)
		env.commit(2)
		env.seedOraclePair(btcPair, btcPrice, 2)
		env.seedOraclePair(ethPair, new(big.Int).Mul(big.NewInt(3000), protocol.OracleWAD), 2)

		                                                                                                                                                           
		n1 := env.nextNonce(owner.addr)
		sid1 := protocol.DeriveSessionID(cid, owner.addr, n1, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), s1Key.pub)
		saddr1 := protocol.SessionAddressFromID(sid1)
		create1 := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
			Base:             &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: n1, Fee: "1000"},
			SessionAlgo:      pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX,
			SessionPublicKey: s1Key.pub,
			AllowedPairs:     []string{btcPair, spotMarket.Pair},
			MaxLeverage:      5,
			ExpiresAtHeight:  50,
			InitialFunds: []*pb.SessionTokenAmount{
				{Token: assetid.FB, Amount: "200000000"},
				{Token: assetid.ETHDAI, Amount: new(big.Int).Mul(big.NewInt(25000), protocol.OracleWAD).String()},
			},
		}}})

		n2 := env.nextNonce(pqOwner.addr)
		sid2 := protocol.DeriveSessionID(cid, pqOwner.addr, n2, byte(pb.SignAlgo_SIGN_ALGO_ML_DSA_65), s2Key.pub)
		saddr2 := protocol.SessionAddressFromID(sid2)
		create2 := formalV11SignPQ(t, pqOwner, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
			Base:             &pb.BaseMessage{FromAddress: pqOwner.addr, ChainId: cid, Nonce: n2, Fee: "1000"},
			SessionAlgo:      pb.SignAlgo_SIGN_ALGO_ML_DSA_65,
			SessionPublicKey: s2Key.pub,
			AllowedPairs:     []string{btcPair},
			MaxLeverage:      5,
			ExpiresAtHeight:  9,
			InitialFunds: []*pb.SessionTokenAmount{
				{Token: assetid.FB, Amount: "500"},                                                                            
				{Token: assetid.ETHDAI, Amount: new(big.Int).Mul(big.NewInt(1000), protocol.OracleWAD).String()},
			},
		}}})
		                                                                                             
		ownerSpotOrder := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"},
			Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: spotMarket.BaseToken, QuoteToken: spotMarket.QuoteToken,
			Amount: "100000000", Price: spotPrice.String(),
		}}})
		rcs3 := env.commit(3, create1, create2, ownerSpotOrder)
		require.Equal(t, "SUCCEED", rcs3[create1.GetTxId()].Status, rcs3[create1.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcs3[create2.GetTxId()].Status, rcs3[create2.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcs3[ownerSpotOrder.GetTxId()].Status, rcs3[ownerSpotOrder.GetTxId()].Error)
		ownerOrderID := ownerSpotOrder.GetTxId()

		                                                                                                                                        
		                                                                                       
		s1FBBefore := env.bal(saddr1, assetid.FB)
		s1NonceBefore := env.peekNonce(saddr1)
		feePoolBefore := env.bal(RuntimeFeePoolAccount, assetid.FB)
		pqOwnerFBBefore := env.bal(pqOwner.addr, assetid.FB)
		pqOwnerDAIBefore := env.bal(pqOwner.addr, assetid.ETHDAI)

		griefWrongPub := formalV11SignSecp(t, wrongKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: 0, Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "10000000", Price: btcPrice.String(), Leverage: 2,
		}}})
		griefWrongAlgo := formalV11SignPQ(t, s2Key, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: 0, Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "10000000", Price: btcPrice.String(), Leverage: 2,
		}}})
		griefGhost := formalV11SignSecp(t, wrongKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: "session:deadbeefdeadbeefdeadbeefdeadbeef", ChainId: cid, Nonce: 0, Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "10000000", Price: btcPrice.String(), Leverage: 2,
		}}})
		s2NoFee := formalV11SignPQ(t, s2Key, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: saddr2, ChainId: cid, Nonce: env.nextNonce(saddr2), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "10000000", Price: btcPrice.String(), Leverage: 2,
		}}})
		rcs4 := env.commit(4, griefWrongPub, griefWrongAlgo, griefGhost, s2NoFee)
		for _, gtx := range []*pb.AnyTx{griefWrongPub, griefWrongAlgo, griefGhost} {
			require.Equal(t, "FAILED", rcs4[gtx.GetTxId()].Status)
			require.Equal(t, "0", rcs4[gtx.GetTxId()].Fee)
		}
		require.Equal(t, s1FBBefore.String(), env.bal(saddr1, assetid.FB).String())
		require.Equal(t, s1NonceBefore, env.peekNonce(saddr1))
		require.Equal(t, feePoolBefore.String(), env.bal(RuntimeFeePoolAccount, assetid.FB).String())
		require.Equal(t, "FAILED", rcs4[s2NoFee.GetTxId()].Status)
		require.Equal(t, pqOwnerFBBefore.String(), env.bal(pqOwner.addr, assetid.FB).String(), "INV-SES-1: owner FB must never cover session fee")
		require.Equal(t, pqOwnerDAIBefore.String(), env.bal(pqOwner.addr, assetid.ETHDAI).String(), "INV-SES-1: owner DAI must never decrease")

		                                                                                                                                                   
		env.seedOraclePair(btcPair, btcPrice, 4)
		badTransfer := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
			To:   maker.addr, TokenAddress: assetid.FB, Amount: "1000",
		}}})
		badPair := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
			Pair: ethPair, Side: int32(future.Long), Quantity: "10000000", Price: new(big.Int).Mul(big.NewInt(3000), protocol.OracleWAD).String(), Leverage: 2,
		}}})
		badLev := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "10000000", Price: btcPrice.String(), Leverage: 10,
		}}})
		badCancelOwner := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
			Op: pb.OrderOp_REMOVE, OpTargetId: ownerOrderID,
		}}})
		extPoison := formalV11SignSecp(t, stranger, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: stranger.addr, ChainId: cid, Nonce: env.nextNonce(stranger.addr), Fee: "1000"},
			To:   saddr1, TokenAddress: assetid.ETHDAI, Amount: protocol.OracleWAD.String(),
		}}})
		makerSell := formalV11SignSecp(t, maker, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: maker.addr, ChainId: cid, Nonce: env.nextNonce(maker.addr), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Short), Quantity: "50000000", Price: btcPrice.String(), Leverage: 5,
		}}})
		s1OpenPos := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "50000000", Price: btcPrice.String(), Leverage: 2,
		}}})
		s1SpotResting := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
			Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: spotMarket.BaseToken, QuoteToken: spotMarket.QuoteToken,
			Amount: "100000000", Price: spotPrice.String(),
		}}})
		s1FutResting := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "10000000", Price: new(big.Int).Mul(big.NewInt(40000), protocol.OracleWAD).String(), Leverage: 5,
		}}})
		rcs5 := env.commit(5, badTransfer, badPair, badLev, badCancelOwner, extPoison, makerSell, s1OpenPos, s1SpotResting, s1FutResting)
		for _, btx := range []*pb.AnyTx{badTransfer, badPair, badLev, badCancelOwner} {
			require.Equal(t, "FAILED", rcs5[btx.GetTxId()].Status)
			require.Equal(t, "1000", rcs5[btx.GetTxId()].Fee, "Step C policy rejection must charge session fee")
		}
		require.Equal(t, "FAILED", rcs5[extPoison.GetTxId()].Status, "VM TransferTxHandler must block external deposit to session:")
		require.Equal(t, "SUCCEED", rcs5[makerSell.GetTxId()].Status, rcs5[makerSell.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcs5[s1OpenPos.GetTxId()].Status, rcs5[s1OpenPos.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcs5[s1SpotResting.GetTxId()].Status, rcs5[s1SpotResting.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcs5[s1FutResting.GetTxId()].Status, rcs5[s1FutResting.GetTxId()].Error)

		svCheck := NewStateView(env.mgr.Get, env.mgr.Scan)
		posList, err := (&svPositionStore{sv: svCheck}).GetPositionsByOwner(saddr1)
		require.NoError(t, err)
		require.Len(t, posList, 1)
		posID := posList[0].ID

		                                                   
		                                                                                   
		                                                                                    
		badRemove := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureRemoveMarginTx{FutureRemoveMarginTx: &pb.FutureRemoveMarginTx{
			Base:       &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
			PositionId: posID, Amount: new(big.Int).Mul(big.NewInt(8000), protocol.OracleWAD).String(),
		}}})
		okRemove := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureRemoveMarginTx{FutureRemoveMarginTx: &pb.FutureRemoveMarginTx{
			Base:       &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
			PositionId: posID, Amount: new(big.Int).Mul(big.NewInt(2000), protocol.OracleWAD).String(),
		}}})
		rcs6 := env.commit(6, badRemove, okRemove)
		require.Equal(t, "FAILED", rcs6[badRemove.GetTxId()].Status)
		require.Contains(t, rcs6[badRemove.GetTxId()].Error, "max_leverage")
		require.Equal(t, "SUCCEED", rcs6[okRemove.GetTxId()].Status, rcs6[okRemove.GetTxId()].Error)

		                                                                                                                          
		ownerFBBeforeRevoke := env.bal(owner.addr, assetid.FB)
		ownerDAIBeforeRevoke := env.bal(owner.addr, assetid.ETHDAI)
		revoke1 := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionRevokeTx{SessionRevokeTx: &pb.SessionRevokeTx{
			Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"}, SessionId: sid1,
		}}})
		rcs7 := env.commit(7, revoke1)
		require.Equal(t, "SUCCEED", rcs7[revoke1.GetTxId()].Status, rcs7[revoke1.GetTxId()].Error)

		recRaw, err := env.mgr.Get(keys.KeySession(sid1))
		require.NoError(t, err)
		var rec pb.SessionRecord
		require.NoError(t, proto.Unmarshal(recRaw, &rec))
		require.Equal(t, pb.SessionStatus_SESSION_STATUS_CLOSING, rec.Status)
		_, err = env.mgr.Get(keys.KeySessionExpiry(50, sid1))
		require.Error(t, err, "CLOSING must delete expiry index")
		require.Equal(t, int64(0), env.bal(saddr1, assetid.FB).Int64())
		require.Equal(t, int64(0), env.bal(saddr1, assetid.ETHDAI).Int64())
		require.True(t, env.bal(owner.addr, assetid.FB).Cmp(ownerFBBeforeRevoke) > 0, "idle FB must sweep back to owner")
		require.True(t, env.bal(owner.addr, assetid.ETHDAI).Cmp(ownerDAIBeforeRevoke) > 0, "idle + cancelled order DAI must sweep back to owner")

		                                                                                                                                                                                                                                                            
		env.seedOraclePair(btcPair, btcPrice, 7)
		ownerDAIBeforeH8 := env.bal(owner.addr, assetid.ETHDAI)
		s1NonceClosing := env.peekNonce(saddr1)
		deadS1Tx := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureAddMarginTx{FutureAddMarginTx: &pb.FutureAddMarginTx{
			Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: s1NonceClosing, Fee: "1000"}, PositionId: posID, Amount: "1000",
		}}})
		strangerRescue := formalV11SignSecp(t, stranger, &pb.AnyTx{Content: &pb.AnyTx_FutureAddMarginTx{FutureAddMarginTx: &pb.FutureAddMarginTx{
			Base: &pb.BaseMessage{FromAddress: stranger.addr, ChainId: cid, Nonce: env.nextNonce(stranger.addr), Fee: "1000"}, PositionId: posID, Amount: protocol.OracleWAD.String(),
		}}})
		ownerRescue := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_FutureAddMarginTx{FutureAddMarginTx: &pb.FutureAddMarginTx{
			Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"},
			PositionId: posID, Amount: new(big.Int).Mul(big.NewInt(500), protocol.OracleWAD).String(),
		}}})
		makerBuyClose := formalV11SignSecp(t, maker, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: maker.addr, ChainId: cid, Nonce: env.nextNonce(maker.addr), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "50000000", Price: btcPrice.String(), Leverage: 5,
		}}})
		ownerTakeoverClose := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Short), Quantity: "50000000", Price: btcPrice.String(), IsClose: true, ClosePositionId: posID,
		}}})
		                                                                                                                                                                            
		ownerSameBlockUseRefund := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"},
			To:   maker.addr, TokenAddress: assetid.ETHDAI, Amount: ownerDAIBeforeH8.String(),
		}}})
		rcs8 := env.commit(8, deadS1Tx, strangerRescue, ownerRescue, makerBuyClose, ownerTakeoverClose, ownerSameBlockUseRefund)
		require.Equal(t, "FAILED", rcs8[deadS1Tx.GetTxId()].Status)
		require.Equal(t, "0", rcs8[deadS1Tx.GetTxId()].Fee)
		require.Equal(t, "FAILED", rcs8[strangerRescue.GetTxId()].Status)
		require.Equal(t, "SUCCEED", rcs8[ownerRescue.GetTxId()].Status, rcs8[ownerRescue.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcs8[makerBuyClose.GetTxId()].Status, rcs8[makerBuyClose.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcs8[ownerTakeoverClose.GetTxId()].Status, rcs8[ownerTakeoverClose.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcs8[ownerSameBlockUseRefund.GetTxId()].Status, rcs8[ownerSameBlockUseRefund.GetTxId()].Error)
		env.assertSessionDeletedCompletely(sid1, owner.addr, saddr1, 50)

		                                                                                                                     
		env.commit(9)
		env.assertSessionDeletedCompletely(sid2, pqOwner.addr, saddr2, 9)
		require.Equal(t, new(big.Int).Add(pqOwnerFBBefore, big.NewInt(500)).String(), env.bal(pqOwner.addr, assetid.FB).String())
		require.Equal(t, new(big.Int).Add(pqOwnerDAIBefore, new(big.Int).Mul(big.NewInt(1000), protocol.OracleWAD)).String(), env.bal(pqOwner.addr, assetid.ETHDAI).String())
	})

	t.Run("ClosingSessionLiquidationAutoSweepAndZeroOwnerLoss", func(t *testing.T) {
		const cid = protocol.Local20ChainID
		owner := newFormalV11Secp(t)
		maker := newFormalV11Secp(t)
		s3Key := newFormalV11Secp(t)
		btcPair := protocol.OraclePerpPair("BTC")
		openPrice := new(big.Int).Mul(big.NewInt(50000), protocol.OracleWAD)
		crashPrice := new(big.Int).Mul(big.NewInt(40100), protocol.OracleWAD)                                                                                                                             

		env := newFormalPQSessionEnv(t, "fv11-liq", cid, 0, func(sv StateView) {
			for _, addr := range []string{owner.addr, maker.addr} {
				formalV11FundInView(sv, addr, assetid.FB, big.NewInt(100_000_000_000))
				formalV11FundInView(sv, addr, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(200_000), protocol.OracleWAD))
			}
		})
		env.commit(1)
		env.commit(2)
		env.seedOraclePair(btcPair, openPrice, 2)

		n3 := env.nextNonce(owner.addr)
		sid3 := protocol.DeriveSessionID(cid, owner.addr, n3, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), s3Key.pub)
		saddr3 := protocol.SessionAddressFromID(sid3)
		create3 := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
			Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: n3, Fee: "1000"},
			SessionAlgo: pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX, SessionPublicKey: s3Key.pub,
			AllowedPairs: []string{btcPair}, MaxLeverage: 5, ExpiresAtHeight: 50,
			InitialFunds: []*pb.SessionTokenAmount{
				{Token: assetid.FB, Amount: "10000000"},
				{Token: assetid.ETHDAI, Amount: new(big.Int).Mul(big.NewInt(6000), protocol.OracleWAD).String()},
			},
		}}})
		makerShort := formalV11SignSecp(t, maker, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: maker.addr, ChainId: cid, Nonce: env.nextNonce(maker.addr), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Short), Quantity: "50000000", Price: openPrice.String(), Leverage: 5,
		}}})
		s3Long := formalV11SignSecp(t, s3Key, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: saddr3, ChainId: cid, Nonce: env.nextNonce(saddr3), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "50000000", Price: openPrice.String(), Leverage: 5,
		}}})
		rcs3 := env.commit(3, create3, makerShort, s3Long)
		require.Equal(t, "SUCCEED", rcs3[create3.GetTxId()].Status)
		require.Equal(t, "SUCCEED", rcs3[s3Long.GetTxId()].Status, rcs3[s3Long.GetTxId()].Error)

		                                                                        
		revoke3 := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionRevokeTx{SessionRevokeTx: &pb.SessionRevokeTx{
			Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"}, SessionId: sid3,
		}}})
		rcs4 := env.commit(4, revoke3)
		require.Equal(t, "SUCCEED", rcs4[revoke3.GetTxId()].Status)

		ownerFBAfterRevoke := env.bal(owner.addr, assetid.FB)
		ownerDAIAfterRevoke := env.bal(owner.addr, assetid.ETHDAI)
		insBeforeRaw, _ := env.mgr.Get(keys.KeyFutureInsuranceFund(btcPair))
		insBefore := new(big.Int).SetBytes(insBeforeRaw)

		                                                                                                                                                
		env.seedOraclePair(btcPair, crashPrice, 4)
		svLiqDue := NewStateView(env.mgr.Get, env.mgr.Scan)
		scheduleFutureLiqDue(svLiqDue, btcPair, 5)
		_, err := env.mgr.SyncStateUpdates(4, writeOpsAsInterfaces(svLiqDue.Diff()))
		require.NoError(t, err)
		env.exec.ResetHotStateCache()
		env.commit(5)

		                                                                                                                    
		require.True(t, env.bal(owner.addr, assetid.FB).Cmp(ownerFBAfterRevoke) >= 0, "owner FB must not decrease on session liquidation")
		require.True(t, env.bal(owner.addr, assetid.ETHDAI).Cmp(ownerDAIAfterRevoke) >= 0, "owner DAI must not decrease on session liquidation")
		insAfterRaw, err := env.mgr.Get(keys.KeyFutureInsuranceFund(btcPair))
		require.NoError(t, err)
		require.True(t, new(big.Int).SetBytes(insAfterRaw).Cmp(insBefore) > 0, "liquidated margin must flow into FutureInsuranceFund")
		env.assertSessionDeletedCompletely(sid3, owner.addr, saddr3, 50)
	})

	t.Run("ClosingSessionDelistAndReverseSplitDustAutoSweepToDeleted", func(t *testing.T) {
		const cid = protocol.Local20ChainID
		govMiner := newFormalV11Secp(t)
		owner := newFormalV11Secp(t)
		maker := newFormalV11Secp(t)
		sDelistKey := newFormalV11Secp(t)
		sSplitKey := newFormalV11Secp(t)
		btcPair := protocol.OraclePerpPair("BTC")
		ethPair := protocol.OraclePerpPair("ETH")
		btcPrice := new(big.Int).Mul(big.NewInt(50000), protocol.OracleWAD)
		ethPrice := new(big.Int).Mul(big.NewInt(3000), protocol.OracleWAD)

		env := newFormalPQSessionEnv(t, "fv11-p1-3", cid, 0, func(sv StateView) {
			formalV11SeedActiveMiner(t, sv, 1, govMiner.addr, 320_000_000_000)
			for _, addr := range []string{govMiner.addr, owner.addr, maker.addr} {
				formalV11FundInView(sv, addr, assetid.FB, big.NewInt(200_000_000_000))
				formalV11FundInView(sv, addr, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(200_000), protocol.OracleWAD))
			}
		})
		env.commit(1)
		env.commit(2)               

		                                                                                                                           
		env.seedOraclePair(btcPair, btcPrice, 2)
		const delistSessionExpH uint64 = 200
		nD := env.nextNonce(owner.addr)
		sidD := protocol.DeriveSessionID(cid, owner.addr, nD, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), sDelistKey.pub)
		saddrD := protocol.SessionAddressFromID(sidD)
		createD := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
			Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: nD, Fee: "1000"},
			SessionAlgo: pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX, SessionPublicKey: sDelistKey.pub,
			AllowedPairs: []string{btcPair}, MaxLeverage: 5, ExpiresAtHeight: delistSessionExpH,
			InitialFunds: []*pb.SessionTokenAmount{
				{Token: assetid.FB, Amount: "10000000"},
				{Token: assetid.ETHDAI, Amount: new(big.Int).Mul(big.NewInt(6000), protocol.OracleWAD).String()},
			},
		}}})
		makerShortD := formalV11SignSecp(t, maker, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: maker.addr, ChainId: cid, Nonce: env.nextNonce(maker.addr), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Short), Quantity: "50000000", Price: btcPrice.String(), Leverage: 5,
		}}})
		sLongD := formalV11SignSecp(t, sDelistKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: saddrD, ChainId: cid, Nonce: env.nextNonce(saddrD), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "50000000", Price: btcPrice.String(), Leverage: 5,
		}}})
		rcs3 := env.commit(3, createD, makerShortD, sLongD)
		require.Equal(t, "SUCCEED", rcs3[createD.GetTxId()].Status, rcs3[createD.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcs3[sLongD.GetTxId()].Status, rcs3[sLongD.GetTxId()].Error)

		                                                                                                                                               
		const delistSettleH uint64 = 26
		revokeD := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionRevokeTx{SessionRevokeTx: &pb.SessionRevokeTx{
			Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"}, SessionId: sidD,
		}}})
		propDelist := formalV11SignSecp(t, govMiner, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
			Base:  &pb.BaseMessage{FromAddress: govMiner.addr, ChainId: cid, Nonce: env.nextNonce(govMiner.addr), Fee: "1000"},
			Title: "scheduled delist BTC_ETHDAI",
			OracleActions: []*pb.GovOracleAction{{
				Kind:         pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST,
				TargetPair:   btcPair,
				TargetHeight: delistSettleH,
			}},
		}}})
		voteDelist := formalV11SignSecp(t, govMiner, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base:       &pb.BaseMessage{FromAddress: govMiner.addr, ChainId: cid, Nonce: env.nextNonce(govMiner.addr), Fee: "1000"},
			ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
		}}})
		rcs4 := env.commit(4, revokeD, propDelist, voteDelist)
		require.Equal(t, "SUCCEED", rcs4[revokeD.GetTxId()].Status, rcs4[revokeD.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcs4[propDelist.GetTxId()].Status, rcs4[propDelist.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcs4[voteDelist.GetTxId()].Status, rcs4[voteDelist.GetTxId()].Error)

		svD := NewStateView(env.mgr.Get, env.mgr.Scan)
		posDList, err := (&svPositionStore{sv: svD}).GetPositionsByOwner(saddrD)
		require.NoError(t, err)
		require.Len(t, posDList, 1)
		posDMargin := new(big.Int).Set(posDList[0].Margin)
		require.True(t, posDMargin.Sign() > 0)
		ownerDAIBeforeDelist := env.bal(owner.addr, assetid.ETHDAI)

		for env.lastHeight+1 < delistSettleH {
			env.commitNext()
		}
		                                                                                
		mktBeforeRaw, err := env.mgr.Get(keys.KeyOracleMarket(btcPair))
		require.NoError(t, err)
		var mktBefore pb.OracleMarket
		require.NoError(t, proto.Unmarshal(mktBeforeRaw, &mktBefore))
		require.Equal(t, pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY, mktBefore.Status)
		recBeforeRaw, err := env.mgr.Get(keys.KeySession(sidD))
		require.NoError(t, err)
		var recBefore pb.SessionRecord
		require.NoError(t, proto.Unmarshal(recBeforeRaw, &recBefore))
		require.Equal(t, pb.SessionStatus_SESSION_STATUS_CLOSING, recBefore.Status)

		                                                                                                                                       
		env.commit(delistSettleH)
		mktAfterRaw, err := env.mgr.Get(keys.KeyOracleMarket(btcPair))
		require.NoError(t, err)
		var mktAfter pb.OracleMarket
		require.NoError(t, proto.Unmarshal(mktAfterRaw, &mktAfter))
		require.Equal(t, pb.OracleMarketStatus_ORACLE_MARKET_DELISTED, mktAfter.Status)
		env.assertSessionDeletedCompletely(sidD, owner.addr, saddrD, delistSessionExpH)
		require.Equal(t, new(big.Int).Add(ownerDAIBeforeDelist, posDMargin).String(), env.bal(owner.addr, assetid.ETHDAI).String(),
			"INV-SES-5: scheduled delist via Oracle Hook must refund full margin to owner and delete CLOSING session in same block")

		                                                                                                                                
		env.seedOraclePair(ethPair, ethPrice, env.lastHeight)
		const splitSessionExpH uint64 = 200
		nS := env.nextNonce(owner.addr)
		sidS := protocol.DeriveSessionID(cid, owner.addr, nS, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), sSplitKey.pub)
		saddrS := protocol.SessionAddressFromID(sidS)
		createS := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
			Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: nS, Fee: "1000"},
			SessionAlgo: pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX, SessionPublicKey: sSplitKey.pub,
			AllowedPairs: []string{ethPair}, MaxLeverage: 5, ExpiresAtHeight: splitSessionExpH,
			InitialFunds: []*pb.SessionTokenAmount{
				{Token: assetid.FB, Amount: "10000000"},
				{Token: assetid.ETHDAI, Amount: new(big.Int).Mul(big.NewInt(100), protocol.OracleWAD).String()},
			},
		}}})
		                                                                                                                          
		makerShortS := formalV11SignSecp(t, maker, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: maker.addr, ChainId: cid, Nonce: env.nextNonce(maker.addr), Fee: "1000"},
			Pair: ethPair, Side: int32(future.Short), Quantity: "5000", Price: ethPrice.String(), Leverage: 5,
		}}})
		sLongS := formalV11SignSecp(t, sSplitKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: saddrS, ChainId: cid, Nonce: env.nextNonce(saddrS), Fee: "1000"},
			Pair: ethPair, Side: int32(future.Long), Quantity: "5000", Price: ethPrice.String(), Leverage: 5,
		}}})
		rcsSplitOpen := env.commitNext(createS, makerShortS, sLongS)
		require.Equal(t, "SUCCEED", rcsSplitOpen[createS.GetTxId()].Status, rcsSplitOpen[createS.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcsSplitOpen[sLongS.GetTxId()].Status, rcsSplitOpen[sLongS.GetTxId()].Error)

		                                                                                                                                                     
		revokeS := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionRevokeTx{SessionRevokeTx: &pb.SessionRevokeTx{
			Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"}, SessionId: sidS,
		}}})
		propSplit := formalV11SignSecp(t, govMiner, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
			Base:  &pb.BaseMessage{FromAddress: govMiner.addr, ChainId: cid, Nonce: env.nextNonce(govMiner.addr), Fee: "1000"},
			Title: "reverse split 1:10000 dust cleanup ETH_ETHDAI",
			OracleActions: []*pb.GovOracleAction{{
				Kind: pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT,
				CorporateSplit: &pb.OracleCorporateSplitAction{
					Pair:            ethPair,
					Numerator:       "1",
					Denominator:     "10000",
					EffectiveHeight: 0,
				},
			}},
		}}})
		voteSplit := formalV11SignSecp(t, govMiner, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base:       &pb.BaseMessage{FromAddress: govMiner.addr, ChainId: cid, Nonce: env.nextNonce(govMiner.addr), Fee: "1000"},
			ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
		}}})
		rcsSplitProp := env.commitNext(revokeS, propSplit, voteSplit)
		require.Equal(t, "SUCCEED", rcsSplitProp[revokeS.GetTxId()].Status, rcsSplitProp[revokeS.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcsSplitProp[propSplit.GetTxId()].Status, rcsSplitProp[propSplit.GetTxId()].Error)
		require.Equal(t, "SUCCEED", rcsSplitProp[voteSplit.GetTxId()].Status, rcsSplitProp[voteSplit.GetTxId()].Error)

		prop2Raw, err := env.mgr.Get(keys.KeyGovProposal(2))
		require.NoError(t, err)
		var prop2 pb.GovProposal
		require.NoError(t, proto.Unmarshal(prop2Raw, &prop2))
		require.Equal(t, pb.GovProposalStatus_GOV_PROPOSAL_LOCKED, prop2.Status)
		splitExecH := prop2.ExecuteHeight
		require.True(t, splitExecH > env.lastHeight)

		svS := NewStateView(env.mgr.Get, env.mgr.Scan)
		posSList, err := (&svPositionStore{sv: svS}).GetPositionsByOwner(saddrS)
		require.NoError(t, err)
		require.Len(t, posSList, 1)
		posSMargin := new(big.Int).Set(posSList[0].Margin)
		require.True(t, posSMargin.Sign() > 0)
		ownerDAIBeforeSplit := env.bal(owner.addr, assetid.ETHDAI)

		for env.lastHeight+1 < splitExecH {
			env.commitNext()
		}
		                                               
		recSBeforeRaw, err := env.mgr.Get(keys.KeySession(sidS))
		require.NoError(t, err)
		var recSBefore pb.SessionRecord
		require.NoError(t, proto.Unmarshal(recSBeforeRaw, &recSBefore))
		require.Equal(t, pb.SessionStatus_SESSION_STATUS_CLOSING, recSBefore.Status)

		                                                                                                                                               
		env.commit(splitExecH)
		env.assertSessionDeletedCompletely(sidS, owner.addr, saddrS, splitSessionExpH)
		require.Equal(t, new(big.Int).Add(ownerDAIBeforeSplit, posSMargin).String(), env.bal(owner.addr, assetid.ETHDAI).String(),
			"INV-SES-5: reverse split dust cleanup via Gov Hook must refund full margin to owner and delete CLOSING session in same block")
	})
}

                                                                                   

type pqSesITFBigInt int64

func (b *pqSesITFBigInt) UnmarshalJSON(raw []byte) error {
	var obj struct {
		BigInt string `json:"#bigint"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && obj.BigInt != "" {
		v, ok := new(big.Int).SetString(obj.BigInt, 10)
		if !ok {
			return fmt.Errorf("invalid #bigint %q", obj.BigInt)
		}
		*b = pqSesITFBigInt(v.Int64())
		return nil
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err != nil {
		return err
	}
	*b = pqSesITFBigInt(n)
	return nil
}

type pqSessionITFFile struct {
	States []pqSessionITFState `json:"states"`
}

type pqSessionITFState struct {
	Ctx struct {
		Height     pqSesITFBigInt `json:"height"`
		NetChainID pqSesITFBigInt `json:"netChainID"`
	} `json:"ctx"`
	Miners struct {
		KeyOwner0 pqSesITFBigInt `json:"keyOwner0"`
		KeyOwner1 pqSesITFBigInt `json:"keyOwner1"`
		KeyOwner3 pqSesITFBigInt `json:"keyOwner3"`
		M1        struct{ Registered bool `json:"registered"` } `json:"m1"`
		M2        struct{ Registered bool `json:"registered"` } `json:"m2"`
		M3        struct{ Registered bool `json:"registered"` } `json:"m3"`
	} `json:"miners"`
	Gov struct {
		V1 struct {
			Active   bool      `json:"active"`
			Version  pqSesITFBigInt `json:"version"`
			YesCount pqSesITFBigInt `json:"yesCount"`
			NoCount  pqSesITFBigInt `json:"noCount"`
		} `json:"v1"`
		V2 struct {
			Active   bool      `json:"active"`
			Version  pqSesITFBigInt `json:"version"`
			YesCount pqSesITFBigInt `json:"yesCount"`
			NoCount  pqSesITFBigInt `json:"noCount"`
		} `json:"v2"`
	} `json:"gov"`
	Ses struct {
		OwnerSessionCount pqSesITFBigInt          `json:"ownerSessionCount"`
		S1                pqSessionITFSlot   `json:"s1"`
		S2                pqSessionITFSlot   `json:"s2"`
	} `json:"ses"`
	Trace struct {
		Edge         pqSesITFBigInt `json:"edge"`
		LastOp       pqSesITFBigInt `json:"lastOp"`
		LastArg1     pqSesITFBigInt `json:"lastArg1"`
		LastArg2     pqSesITFBigInt `json:"lastArg2"`
		LastAccepted bool      `json:"lastAccepted"`
	} `json:"trace"`
}

type pqSessionITFSlot struct {
	Status  pqSesITFBigInt `json:"status"`
	Nonce   pqSesITFBigInt `json:"nonce"`
	PosOpen bool      `json:"posOpen"`
}

func TestFormalPQSessionV11ITFDifferential(t *testing.T) {
	pattern := strings.TrimSpace(os.Getenv(formalPQSessionV11ITFEnv))
	if pattern == "" {
		t.Skipf("%s is not set; run via formal/formal_pq_session_v11.ps1", formalPQSessionV11ITFEnv)
	}
	matches, err := filepath.Glob(pattern)
	require.NoError(t, err)
	require.NotEmpty(t, matches, "no ITF files matched %q", pattern)

	raw, err := os.ReadFile(matches[0])
	require.NoError(t, err)
	var doc pqSessionITFFile
	require.NoError(t, json.Unmarshal(raw, &doc))
	require.Len(t, doc.States, 53, "expected 53 ITF states (init + 52 edges)")

	const cid = protocol.ProductionChainID
	const actH = protocol.ProductionV11ActivationHeight

	                                                                                                                           
	m0 := newFormalV11Secp(t)
	mAux := newFormalV11Secp(t)
	k1 := newFormalV11Secp(t)                                                                
	k2 := newFormalV11Secp(t)
	k3 := newFormalV11Secp(t)
	m2 := newFormalV11PQ(t)
	m3 := newFormalV11PQ(t)
	blsM1, blsM2, blsM3 := newFormalV11Secp(t), newFormalV11Secp(t), newFormalV11Secp(t)

	owner := newFormalV11Secp(t)
	cp := newFormalV11Secp(t)
	s1Key := newFormalV11Secp(t)
	wrongKey := newFormalV11Secp(t)
	s2Key := newFormalV11PQ(t)

	btcPair := protocol.OraclePerpPair("BTC")
	ethPair := protocol.OraclePerpPair("ETH")
	spotMarket, err := protocol.CanonicalMarketIdentity(assetid.FB, assetid.ETHDAI, 8, 18)
	require.NoError(t, err)
	btcPrice := new(big.Int).Mul(big.NewInt(50000), protocol.OracleWAD)
	ethPrice := new(big.Int).Mul(big.NewInt(3000), protocol.OracleWAD)
	spotPrice := new(big.Int).Mul(big.NewInt(2), protocol.OracleWAD)

	env := newFormalPQSessionEnv(t, "fv11-itf", cid, 3, func(sv StateView) {
		formalV11SeedActiveMiner(t, sv, 1, m0.addr, 40_000_000_000)
		formalV11SeedActiveMiner(t, sv, 9, mAux.addr, 60_000_000_000)
		for _, addr := range []string{m0.addr, mAux.addr, k1.addr, m2.addr, m3.addr, owner.addr, cp.addr} {
			formalV11FundInView(sv, addr, assetid.FB, big.NewInt(2_000_000_000_000))
			formalV11FundInView(sv, addr, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(500_000), protocol.OracleWAD))
		}
	})

	                                                                                                                                     
	preM2Reg := env.buildMinerAddTx(m2.addr, env.nextNonce(m2.addr), actH-1, "320000000000", "198.51.100.31:6001", nil, &m2, &k2, blsM2, true)
	preSess1 := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
		Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"},
		SessionAlgo: pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX, SessionPublicKey: s1Key.pub,
		AllowedPairs: []string{btcPair, spotMarket.Pair}, MaxLeverage: 5, ExpiresAtHeight: actH + 100,
	}}})
	prePropV1 := formalV11SignSecp(t, m0, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:    &pb.BaseMessage{FromAddress: m0.addr, ChainId: cid, Nonce: env.nextNonce(m0.addr), Fee: "1000"},
		Title:   "itf-v1-prop",
		Changes: []*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "1200"}},
	}}})
	preRcs := env.commit(actH-1, preM2Reg, preSess1, prePropV1)

	var (
		sid1, saddr1, posID1 string
		sid2, saddr2         string
		ownerSpotOrderID     string
		s1ExpH, s2ExpH       uint64
		step31Accepted       bool
	)

	                                                        
	for edge := 0; edge < 52; edge++ {
		st := doc.States[edge+1]
		require.Equal(t, pqSesITFBigInt(edge+1), st.Trace.Edge, "edge index mismatch at %d", edge)
		wantAcc := st.Trace.LastAccepted
		var gotAcc bool

		switch edge {
		case 0:                                         
			tx := formalV11SignPQ(t, m2, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
				Base: &pb.BaseMessage{FromAddress: m2.addr, ChainId: cid, Nonce: 0, Fee: "1000"},
				To:   owner.addr, TokenAddress: assetid.FB, Amount: "100",
			}}})
			gotAcc = txverify.VerifyAtHeight(tx, cid, actH-1) == nil
		case 1:                                   
			tmpSaddr := protocol.SessionAddressFromID(protocol.DeriveSessionID(cid, owner.addr, 0, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), s1Key.pub))
			tx := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{FromAddress: tmpSaddr, ChainId: cid, Nonce: 0, Fee: "1000"},
				Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: spotMarket.BaseToken, QuoteToken: spotMarket.QuoteToken, Amount: "100000000", Price: spotPrice.String(),
			}}})
			gotAcc = txverify.VerifyAtHeight(tx, cid, actH-1) == nil
		case 2:                              
			gotAcc = preRcs[preM2Reg.GetTxId()].Status == "SUCCEED"
		case 3:                          
			gotAcc = preRcs[preSess1.GetTxId()].Status == "SUCCEED"
		case 4:                           
			gotAcc = preRcs[prePropV1.GetTxId()].Status == "SUCCEED"
			snap1, err := env.mgr.Get(keys.KeyGovSnapshot(1))
			require.NoError(t, err)
			require.Equal(t, byte(protocol.GovSnapshotBinaryVersion), snap1[0])
		case 5:                                          
			env.commit(actH)
			env.seedOraclePair(btcPair, btcPrice, actH)
			env.seedOraclePair(ethPair, ethPrice, actH)
			gotAcc = protocol.V11Active(cid, actH)
		case 6:                                                  
			_, d, ok := protocol.DecodePQAddress(m2.addr)
			require.True(t, ok)
			oldAddr := encodeOldBech32Const1(0, d)
			gotAcc = protocol.IsCanonicalPQAddress(oldAddr)
		case 7:                                              
			_, d, ok := protocol.DecodePQAddress(m2.addr)
			require.True(t, ok)
			v1Addr, ok := protocol.EncodePQAddress(protocol.PQAddressVersionSLHDSA, d)
			require.True(t, ok)
			gotAcc = protocol.IsCanonicalPQAddress(v1Addr)
		case 8:                                                 
			tx := formalV11SignSecp(t, k1, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
				Base: &pb.BaseMessage{FromAddress: m2.addr, ChainId: cid, Nonce: 0, Fee: "1000"},
				To:   owner.addr, TokenAddress: assetid.FB, Amount: "100",
			}}})
			gotAcc = txverify.VerifyAtHeight(tx, cid, actH) == nil
		case 9:                                        
			tx := formalV11SignPQ(t, m2, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
				Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: 0, Fee: "1000"},
				To:   owner.addr, TokenAddress: assetid.FB, Amount: "100",
			}}})
			gotAcc = txverify.VerifyAtHeight(tx, cid, actH) == nil
		case 10:                                                          
			tmpSaddr := protocol.SessionAddressFromID(protocol.DeriveSessionID(cid, owner.addr, 0, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), s1Key.pub))
			tx := &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{FromAddress: tmpSaddr, ChainId: cid, Nonce: 0, Fee: "1000", WalletValidUntilHeight: actH + 10, Signature: make([]byte, 65)},
				Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: spotMarket.BaseToken, QuoteToken: spotMarket.QuoteToken, Amount: "100000000", Price: spotPrice.String(),
			}}}
			tx.GetBase().TxId = tx.GenerateTxID()
			gotAcc = txverify.VerifyAtHeight(tx, cid, actH) == nil
		case 11:                                                     
			tmpSaddr := protocol.SessionAddressFromID(protocol.DeriveSessionID(cid, owner.addr, 0, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), s1Key.pub))
			tx := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
				Base: &pb.BaseMessage{FromAddress: tmpSaddr, ChainId: cid, Nonce: 0, Fee: "1000"},
				To:   owner.addr, TokenAddress: assetid.FB, Amount: "100",
			}}})
			gotAcc = txverify.VerifyAtHeight(tx, cid, actH) == nil
		case 12:                                                   
			tx := formalV11SignPQ(t, m2, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
				Base: &pb.BaseMessage{FromAddress: m2.addr, ChainId: cid, Nonce: 0, Fee: "1000"},
				To:   owner.addr, TokenAddress: assetid.FB, Amount: "100",
			}}})
			gotAcc = txverify.VerifyAtHeight(tx, cid, actH) == nil

		case 13:                                                
			tx := env.buildMinerAddTx(m2.addr, env.nextNonce(m2.addr), env.lastHeight+1, "320000000000", "198.51.100.31:6001", nil, &m2, &m0, blsM2, true)
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 14:                                     
			tx := env.buildMinerAddTx(m2.addr, env.nextNonce(m2.addr), env.lastHeight+1, "320000000000", "198.51.100.31:6001", nil, &m2, &k1, blsM2, false)
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 15:                                                     
			tx := env.buildMinerAddTx(m2.addr, env.nextNonce(m2.addr), env.lastHeight+1, "320000000000", "198.51.100.31:6001", nil, &m2, &k1, blsM2, true)
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 16:                                                               
			tx := env.buildMinerAddTx(k1.addr, env.nextNonce(k1.addr), env.lastHeight+1, "320000000000", "198.51.100.32:6001", &k1, nil, nil, blsM1, false)
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 17:                                      
			tx := env.buildMinerAddTx(m3.addr, env.nextNonce(m3.addr), env.lastHeight+1, "320000000000", "198.51.100.33:6001", nil, &m3, &k1, blsM3, true)
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 18:                                                  
			tx := env.buildMinerAddTx(m3.addr, env.nextNonce(m3.addr), env.lastHeight+1, "320000000000", "198.51.100.33:6001", nil, &m3, &k3, blsM3, true)
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 19:                                      
			tx := env.buildMinerAddTx(m2.addr, env.nextNonce(m2.addr), env.lastHeight+1, "10000000000", "198.51.100.31:6001", nil, &m2, &k2, blsM2, true)
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"

		case 20:                                            
			tx := formalV11SignPQ(t, m2, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
				Base: &pb.BaseMessage{FromAddress: m2.addr, ChainId: cid, Nonce: env.nextNonce(m2.addr), Fee: "1000"}, ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 21:                                               
			tx := formalV11SignSecp(t, m0, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
				Base: &pb.BaseMessage{FromAddress: m0.addr, ChainId: cid, Nonce: env.nextNonce(m0.addr), Fee: "1000"}, ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_YES,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 22:                                                  
			tx := formalV11SignSecp(t, m0, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
				Base: &pb.BaseMessage{FromAddress: m0.addr, ChainId: cid, Nonce: env.nextNonce(m0.addr), Fee: "1000"}, ProposalId: 1, Option: pb.GovVoteOption_GOV_VOTE_NO,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 23:                                                                    
			svAct := NewStateView(env.mgr.Get, env.mgr.Scan)
			formalV11SeedActiveMiner(t, svAct, 2, m2.addr, 50_000_000_000)
			formalV11SeedActiveMiner(t, svAct, 3, m3.addr, 20_000_000_000)
			_, err := env.mgr.SyncStateUpdates(env.lastHeight, writeOpsAsInterfaces(svAct.Diff()))
			require.NoError(t, err)
			env.exec.ResetHotStateCache()
			tx := formalV11SignSecp(t, mAux, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
				Base:    &pb.BaseMessage{FromAddress: mAux.addr, ChainId: cid, Nonce: env.nextNonce(mAux.addr), Fee: "1000"},
				Title:   "itf-v2-prop",
				Changes: []*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "1300"}},
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
			snap2, err := env.mgr.Get(keys.KeyGovSnapshot(2))
			require.NoError(t, err)
			require.Equal(t, byte(protocol.GovSnapshotBinaryVersionV2), snap2[0])
		case 24:                                    
			tx := env.buildMinerAddTx(m2.addr, env.nextNonce(m2.addr), env.lastHeight+1, "10000000000", "198.51.100.31:6001", nil, &m2, &k1, blsM2, true)
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 25:                                                
			tx := formalV11SignPQ(t, m2, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
				Base: &pb.BaseMessage{FromAddress: m2.addr, ChainId: cid, Nonce: env.nextNonce(m2.addr), Fee: "1000"}, ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_YES,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 26:                                                   
			tx := formalV11SignPQ(t, m2, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
				Base: &pb.BaseMessage{FromAddress: m2.addr, ChainId: cid, Nonce: env.nextNonce(m2.addr), Fee: "1000"}, ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_NO,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 27:                                              
			tx := formalV11SignSecp(t, m0, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
				Base: &pb.BaseMessage{FromAddress: m0.addr, ChainId: cid, Nonce: env.nextNonce(m0.addr), Fee: "1000"}, ProposalId: 2, Option: pb.GovVoteOption_GOV_VOTE_NO,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"

		case 28:                                                                                               
			n := env.nextNonce(owner.addr)
			s1ExpH = env.lastHeight + 100
			sid1 = protocol.DeriveSessionID(cid, owner.addr, n, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), s1Key.pub)
			saddr1 = protocol.SessionAddressFromID(sid1)
			c1 := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
				Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: n, Fee: "1000"},
				SessionAlgo: pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX, SessionPublicKey: s1Key.pub,
				AllowedPairs: []string{btcPair, spotMarket.Pair}, MaxLeverage: 5, ExpiresAtHeight: s1ExpH,
				InitialFunds: []*pb.SessionTokenAmount{
					{Token: assetid.FB, Amount: "6000"},                                                                                                                
					{Token: assetid.ETHDAI, Amount: new(big.Int).Mul(big.NewInt(30000), protocol.OracleWAD).String()},
				},
			}}})
			oSpot := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"},
				Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: spotMarket.BaseToken, QuoteToken: spotMarket.QuoteToken,
				Amount: "100000000", Price: spotPrice.String(),
			}}})
			rcs := env.commitNext(c1, oSpot)
			gotAcc = rcs[c1.GetTxId()].Status == "SUCCEED"
			require.Equal(t, "SUCCEED", rcs[oSpot.GetTxId()].Status)
			ownerSpotOrderID = oSpot.GetTxId()
		case 29:                                                                                                                                     
			n := env.nextNonce(owner.addr)
			                                                                                                        
			s2ExpH = env.lastHeight + 22
			sid2 = protocol.DeriveSessionID(cid, owner.addr, n, byte(pb.SignAlgo_SIGN_ALGO_ML_DSA_65), s2Key.pub)
			saddr2 = protocol.SessionAddressFromID(sid2)
			c2 := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
				Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: n, Fee: "1000"},
				SessionAlgo: pb.SignAlgo_SIGN_ALGO_ML_DSA_65, SessionPublicKey: s2Key.pub,
				AllowedPairs: []string{ethPair, spotMarket.Pair}, MaxLeverage: 10, ExpiresAtHeight: s2ExpH,
				InitialFunds: []*pb.SessionTokenAmount{
					{Token: assetid.FB, Amount: "2000"},                                                    
					{Token: assetid.ETHDAI, Amount: new(big.Int).Mul(big.NewInt(15000), protocol.OracleWAD).String()},
				},
			}}})
			gotAcc = env.commitNext(c2)[c2.GetTxId()].Status == "SUCCEED"

		case 30:                                                                                                                     
			fbBefore := env.bal(saddr1, assetid.FB)
			tx30 := formalV11SignSecp(t, wrongKey, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: 0, Fee: "1000"},
				Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: spotMarket.BaseToken, QuoteToken: spotMarket.QuoteToken, Amount: "100000000", Price: spotPrice.String(),
			}}})
			tx31 := formalV11SignPQ(t, s2Key, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: 0, Fee: "1000"},
				Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: spotMarket.BaseToken, QuoteToken: spotMarket.QuoteToken, Amount: "100000000", Price: spotPrice.String(),
			}}})
			rcs := env.commitNext(tx30, tx31)
			rc30, rc31 := rcs[tx30.GetTxId()], rcs[tx31.GetTxId()]
			require.Equal(t, "0", rc30.Fee)
			require.Equal(t, "0", rc31.Fee)
			require.Equal(t, fbBefore.String(), env.bal(saddr1, assetid.FB).String())
			require.Equal(t, uint64(0), env.peekNonce(saddr1))
			gotAcc = rc30.Status == "SUCCEED"
			step31Accepted = rc31.Status == "SUCCEED"
		case 31:                                                                           
			gotAcc = step31Accepted
		case 32:                                                                  
			tx := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
				Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
				To:   cp.addr, TokenAddress: assetid.FB, Amount: "100",
			}}})
			rc := env.commitNext(tx)[tx.GetTxId()]
			gotAcc = rc.Status == "SUCCEED"
			require.Equal(t, "1000", rc.Fee)
		case 33:                                                                     
			tx := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
				Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
				Pair: ethPair, Side: int32(future.Long), Quantity: "10000000", Price: ethPrice.String(), Leverage: 5,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 34:                                         
			tx := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
				Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
				Pair: btcPair, Side: int32(future.Long), Quantity: "50000000", Price: btcPrice.String(), Leverage: 10,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 35:                                                              
			tx := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
				Op: pb.OrderOp_REMOVE, OpTargetId: ownerSpotOrderID,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 36:                                                                                   
			env.seedOraclePair(btcPair, btcPrice, env.lastHeight)
			tx := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
				Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
				Pair: btcPair, Side: int32(future.Long), Quantity: "50000000", Price: btcPrice.String(), Leverage: 5,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 37:                                                  
			env.seedOraclePair(btcPair, btcPrice, env.lastHeight)
			tx := formalV11SignSecp(t, cp, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
				Base: &pb.BaseMessage{FromAddress: cp.addr, ChainId: cid, Nonce: env.nextNonce(cp.addr), Fee: "1000"},
				Pair: btcPair, Side: int32(future.Short), Quantity: "50000000", Price: btcPrice.String(), Leverage: 5,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
			sv := NewStateView(env.mgr.Get, env.mgr.Scan)
			ps, err := (&svPositionStore{sv: sv}).GetPositionsByOwner(saddr1)
			require.NoError(t, err)
			require.Len(t, ps, 1)
			posID1 = ps[0].ID
		case 38:                                                                     
			tx := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureRemoveMarginTx{FutureRemoveMarginTx: &pb.FutureRemoveMarginTx{
				Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
				PositionId: posID1, Amount: new(big.Int).Mul(big.NewInt(1000), protocol.OracleWAD).String(),
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 39:                                                                                   
			ownerFBBefore := env.bal(owner.addr, assetid.FB)
			tx := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: env.nextNonce(saddr1), Fee: "1000"},
				Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: spotMarket.BaseToken, QuoteToken: spotMarket.QuoteToken,
				Amount: "100000000", Price: spotPrice.String(),
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
			require.Equal(t, ownerFBBefore.String(), env.bal(owner.addr, assetid.FB).String(), "INV-SES-1: owner FB must not be charged when session FB is exhausted")

		case 40:                                                                  
			env.seedOraclePair(ethPair, ethPrice, env.lastHeight)
			tx := formalV11SignPQ(t, s2Key, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
				Base: &pb.BaseMessage{FromAddress: saddr2, ChainId: cid, Nonce: env.nextNonce(saddr2), Fee: "1000"},
				Pair: ethPair, Side: int32(future.Long), Quantity: "100000000", Price: ethPrice.String(), Leverage: 10,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 41:                                                         
			env.seedOraclePair(ethPair, ethPrice, env.lastHeight)
			tx := formalV11SignSecp(t, cp, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
				Base: &pb.BaseMessage{FromAddress: cp.addr, ChainId: cid, Nonce: env.nextNonce(cp.addr), Fee: "1000"},
				Pair: ethPair, Side: int32(future.Short), Quantity: "100000000", Price: ethPrice.String(), Leverage: 5,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 42:                                                                                        
			ownerDAIBefore := env.bal(owner.addr, assetid.ETHDAI)
			crashSpot := new(big.Int).Mul(big.NewInt(1500), protocol.OracleWAD)
			crashMark := new(big.Int).Mul(big.NewInt(2100), protocol.OracleWAD)
			env.seedOraclePair(ethPair, crashSpot, env.lastHeight)
			svCrash := NewStateView(env.mgr.Get, env.mgr.Scan)
			svCrash.Set(keys.KeyFutureMarkPrice(ethPair), crashMark.Bytes())
			scheduleFutureLiqDue(svCrash, ethPair, env.lastHeight+1)
			_, err := env.mgr.SyncStateUpdates(env.lastHeight, writeOpsAsInterfaces(svCrash.Diff()))
			require.NoError(t, err)
			env.exec.ResetHotStateCache()
			env.commitNext()
			sv := NewStateView(env.mgr.Get, env.mgr.Scan)
			ps2, err := (&svPositionStore{sv: sv}).GetPositionsByOwner(saddr2)
			require.NoError(t, err)
			open2 := false
			for _, p := range ps2 {
				if p.Status == future.StatusOpen {
					open2 = true
				}
			}
			require.False(t, open2, "S2 position must be liquidated")
			require.Equal(t, ownerDAIBefore.String(), env.bal(owner.addr, assetid.ETHDAI).String(), "INV-SES-1: owner zero loss on liquidation")
			gotAcc = true
		case 43:                                                                          
			tx := formalV11SignPQ(t, s2Key, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{FromAddress: saddr2, ChainId: cid, Nonce: env.nextNonce(saddr2), Fee: "1000"},
				Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: spotMarket.BaseToken, QuoteToken: spotMarket.QuoteToken,
				Amount: "100000000", Price: spotPrice.String(),
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"

		case 44:                                                                                
			tx := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_SessionRevokeTx{SessionRevokeTx: &pb.SessionRevokeTx{
				Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"}, SessionId: sid1,
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 45:                                                                           
			nBefore := env.peekNonce(saddr1)
			tx := formalV11SignSecp(t, s1Key, &pb.AnyTx{Content: &pb.AnyTx_FutureAddMarginTx{FutureAddMarginTx: &pb.FutureAddMarginTx{
				Base: &pb.BaseMessage{FromAddress: saddr1, ChainId: cid, Nonce: nBefore, Fee: "1000"}, PositionId: posID1, Amount: "1000",
			}}})
			rc := env.commitNext(tx)[tx.GetTxId()]
			gotAcc = rc.Status == "SUCCEED"
			require.Equal(t, "0", rc.Fee)
			require.Equal(t, nBefore, env.peekNonce(saddr1))
		case 46:                                                                                     
			tx := formalV11SignSecp(t, cp, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
				Base: &pb.BaseMessage{FromAddress: cp.addr, ChainId: cid, Nonce: env.nextNonce(cp.addr), Fee: "1000"},
				To:   saddr1, TokenAddress: assetid.ETHDAI, Amount: protocol.OracleWAD.String(),
			}}})
			require.Error(t, txverify.VerifyAtHeight(tx, cid, env.lastHeight+1))
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 47:                                                                       
			                                                                               
			env.commitNext()
			require.Equal(t, int64(0), env.bal(saddr1, assetid.ETHDAI).Int64())
			gotAcc = true
		case 48:                                                        
			env.seedOraclePair(btcPair, btcPrice, env.lastHeight)
			tx := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_FutureAddMarginTx{FutureAddMarginTx: &pb.FutureAddMarginTx{
				Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"},
				PositionId: posID1, Amount: new(big.Int).Mul(big.NewInt(500), protocol.OracleWAD).String(),
			}}})
			gotAcc = env.commitNext(tx)[tx.GetTxId()].Status == "SUCCEED"
		case 49:                                                                                                 
			env.seedOraclePair(btcPair, btcPrice, env.lastHeight)
			closePrice := new(big.Int).Mul(big.NewInt(49500), protocol.OracleWAD)
			cpBuy := formalV11SignSecp(t, cp, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
				Base: &pb.BaseMessage{FromAddress: cp.addr, ChainId: cid, Nonce: env.nextNonce(cp.addr), Fee: "1000"},
				Pair: btcPair, Side: int32(future.Long), Quantity: "50000000", Price: closePrice.String(), Leverage: 5,
			}}})
			takeover := formalV11SignSecp(t, owner, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
				Base: &pb.BaseMessage{FromAddress: owner.addr, ChainId: cid, Nonce: env.nextNonce(owner.addr), Fee: "1000"},
				Pair: btcPair, Side: int32(future.Short), Quantity: "50000000", Price: closePrice.String(), IsClose: true, ClosePositionId: posID1,
			}}})
			rcs := env.commitNext(cpBuy, takeover)
			require.Equal(t, "SUCCEED", rcs[cpBuy.GetTxId()].Status, rcs[cpBuy.GetTxId()].Error)
			gotAcc = rcs[takeover.GetTxId()].Status == "SUCCEED"
			env.assertSessionDeletedCompletely(sid1, owner.addr, saddr1, s1ExpH)
		case 50:                                                                                       
			require.Equal(t, s2ExpH-1, env.lastHeight+1, "edge 50 must land at exact S2 ExpiresAtHeight-1")
			env.commitNext()
			raw2, err := env.mgr.Get(keys.KeySession(sid2))
			require.NoError(t, err)
			var rec2 pb.SessionRecord
			require.NoError(t, proto.Unmarshal(raw2, &rec2))
			require.Equal(t, pb.SessionStatus_SESSION_STATUS_ACTIVE, rec2.Status)
			gotAcc = true
		case 51:                                                                                                         
			require.Equal(t, s2ExpH, env.lastHeight+1, "edge 51 must land on exact S2 ExpiresAtHeight")
			env.commitNext()
			env.assertSessionDeletedCompletely(sid2, owner.addr, saddr2, s2ExpH)
			gotAcc = true
		}

		require.Equal(t, wantAcc, gotAcc, "ITF differential mismatch on edge=%d (op=%d arg1=%d arg2=%d)", edge, st.Trace.LastOp, st.Trace.LastArg1, st.Trace.LastArg2)

		                                                              
		if edge == 18 {
			b1, err := env.mgr.Get(keys.KeyMinerSecp256k1PublicKeyOwner(k1.pub))
			require.NoError(t, err)
			require.Equal(t, m2.addr, string(b1))
			b3, err := env.mgr.Get(keys.KeyMinerSecp256k1PublicKeyOwner(k3.pub))
			require.NoError(t, err)
			require.Equal(t, m3.addr, string(b3))
			require.True(t, st.Miners.M2.Registered && st.Miners.M3.Registered && !st.Miners.M1.Registered)
		}
		if edge == 44 {
			recRaw, err := env.mgr.Get(keys.KeySession(sid1))
			require.NoError(t, err)
			var rec pb.SessionRecord
			require.NoError(t, proto.Unmarshal(recRaw, &rec))
			require.Equal(t, pb.SessionStatus_SESSION_STATUS_CLOSING, rec.Status)
			require.Equal(t, pqSesITFBigInt(2), st.Ses.S1.Status)               
		}
		if edge == 50 {
			require.Equal(t, pqSesITFBigInt(3), st.Ses.S1.Status)               
			require.Equal(t, pqSesITFBigInt(1), st.Ses.S2.Status)                                    
			require.Equal(t, pqSesITFBigInt(1), st.Ses.OwnerSessionCount)
		}
		if edge == 51 {
			require.Equal(t, pqSesITFBigInt(3), st.Ses.S1.Status)               
			require.Equal(t, pqSesITFBigInt(3), st.Ses.S2.Status)               
			require.Equal(t, pqSesITFBigInt(0), st.Ses.OwnerSessionCount)
		}
	}
}
