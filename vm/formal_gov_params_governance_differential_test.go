package vm

import (
	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/formal/itftrace"
	"dex/future"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"dex/utils"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

const formalGovParamsITFEnv = "DEX_FORMAL_ITF_GOV_PARAMS"

                                                              

func independentGovActivationOracle(chainID uint64) (actHeight, votingWin, execDelay uint64) {
	switch chainID {
	case 51025:
		return 20000, 120960, 100
	case 50120:
		return 1, 50, 5
	default:
		return 0, 0, 0
	}
}

func independentGovSupermajorityOracle(yes, total *big.Int) bool {
	if yes == nil || total == nil || yes.Sign() <= 0 || total.Sign() <= 0 {
		return false
	}
	lhs := new(big.Int).Mul(big.NewInt(3), yes)
	rhs := new(big.Int).Mul(big.NewInt(2), total)
	return lhs.Cmp(rhs) > 0
}

func independentGovVetoOracle(no, total *big.Int) bool {
	if no == nil || total == nil || no.Sign() <= 0 || total.Sign() <= 0 {
		return false
	}
	lhs := new(big.Int).Mul(big.NewInt(3), no)
	return lhs.Cmp(total) >= 0
}

func TestFormalGovParamsGovernanceProtocolOracleMatrix(t *testing.T) {
	                                                                        
	chains := []uint64{0, 1, protocol.Local20ChainID, protocol.ProductionChainID, 51520, 99999}
	heights := []uint64{0, 1, 2, 7999, 8000, 19999, 20000, 20001, 50000}
	for _, c := range chains {
		wantAct, wantWin, wantDelay := independentGovActivationOracle(c)
		if got := protocol.GovActivationHeight(c); got != wantAct {
			t.Fatalf("chain=%d activation=%d want=%d", c, got, wantAct)
		}
		gotWin, gotDelay := protocol.GovTimingParams(c)
		if gotWin != wantWin || gotDelay != wantDelay {
			t.Fatalf("chain=%d timing=(%d,%d) want=(%d,%d)", c, gotWin, gotDelay, wantWin, wantDelay)
		}
		for _, h := range heights {
			wantActive := wantAct > 0 && h >= wantAct
			if gotActive := protocol.GovActive(c, h); gotActive != wantActive {
				t.Fatalf("chain=%d h=%d active=%v want=%v", c, h, gotActive, wantActive)
			}
		}
	}

	                                                                               
	wantBounds := map[string][2]uint64{
		"spot_no_fill_order_ttl_blocks":               {100, 2_592_000},
		"future_no_fill_order_ttl_blocks":             {100, 2_592_000},
		"spot_taker_fee_bps":                          {0, 100},
		"spot_maker_fee_bps":                          {0, 100},
		"spot_maker_rebate_bps":                       {0, 100},
		"spot_proposer_fee_bps":                       {0, 100},
		"future_taker_fee_bps":                        {0, 100},
		"future_maker_fee_bps":                        {0, 100},
		"future_maker_rebate_bps":                     {0, 100},
		"future_referrer_rebate_bps":                  {0, 5000},
		"future_referee_discount_bps":                 {0, 5000},
		"future_default_max_leverage":                 {1, 100},
		"future_default_maintenance_margin_rate_bps":  {25, 2500},
		"future_funding_interval_blocks":              {10, 17280},
		"future_max_funding_rate_bps":                 {1, 1000},
		"min_runtime_fee_raw":                         {100, 100_000_000},
		"rent_exempt_min_raw":                         {100_000_000, 100_000_000_000},
		"rent_per_block_raw":                          {1, 100_000},
		"rent_activation_fee_raw":                     {0, 100_000_000},
		"recharge_evidence_depth_k.btc":               {1, 144},
		"recharge_evidence_depth_k.eth":               {1, 256},
		"recharge_evidence_depth_k.bnb":               {1, 256},
		"recharge_evidence_depth_k.base":              {1, 512},
		"recharge_evidence_depth_k.arb":               {1, 512},
		"recharge_evidence_depth_k.trx":               {1, 256},
		"btc_withdraw_fee_rate_sat_per_vb":            {1, 500},
		"min_btc_recharge_sats":                       {10_000, 10_000_000},
		"min_witness_recharge_fee_raw":                {0, 1_000_000_000},
		"requester_bond_raw":                          {100_000_000, 100_000_000_000},
		"min_challenge_contribution_raw":              {100_000_000, 100_000_000_000},
		"witness_case_bond_raw":                       {100_000_000, 100_000_000_000},
		"witness_min_stake_raw":                       {1_000_000_000, 1_000_000_000_000},
	}
	gotKeys := protocol.GovParamKeys()
	if len(gotKeys) != len(wantBounds) {
		t.Fatalf("whitelist key count=%d want=%d", len(gotKeys), len(wantBounds))
	}
	for i, k := range gotKeys {
		if i > 0 && gotKeys[i-1] >= k {
			t.Fatalf("GovParamKeys not strictly sorted at %d: %q >= %q", i, gotKeys[i-1], k)
		}
		wb, ok := wantBounds[k]
		if !ok {
			t.Fatalf("unexpected whitelist key %q", k)
		}
		gb, exists := protocol.GovParamBoundsFor(k)
		if !exists || gb.Min != wb[0] || gb.Max != wb[1] {
			t.Fatalf("key %q bounds=%+v want=[%d,%d]", k, gb, wb[0], wb[1])
		}
		if err := protocol.ValidateGovParamSingle(k, wb[0]); err != nil {
			t.Fatalf("key %q min=%d rejected: %v", k, wb[0], err)
		}
		if err := protocol.ValidateGovParamSingle(k, wb[1]); err != nil {
			t.Fatalf("key %q max=%d rejected: %v", k, wb[1], err)
		}
		if wb[0] > 0 {
			if err := protocol.ValidateGovParamSingle(k, wb[0]-1); err == nil {
				t.Fatalf("key %q min-1=%d unexpectedly accepted", k, wb[0]-1)
			}
		}
		if err := protocol.ValidateGovParamSingle(k, wb[1]+1); err == nil {
			t.Fatalf("key %q max+1=%d unexpectedly accepted", k, wb[1]+1)
		}
		if err := protocol.ValidateGovParamSingle(k, math.MaxUint64); err == nil {
			t.Fatalf("key %q MaxUint64 unexpectedly accepted", k)
		}
	}

	                                       
	for _, forbidden := range []string{
		"", "total_supply_cap", "fb_block_reward_raw", "guardian_pubkey",
		"offline_grace_blocks", "vault_committee_term_blocks", "gov_voting_window_blocks",
	} {
		if protocol.IsValidGovParamKey(forbidden) {
			t.Fatalf("forbidden key %q reported valid", forbidden)
		}
		if err := protocol.ValidateGovParamSingle(forbidden, 1); err == nil {
			t.Fatalf("forbidden key %q passed single validation", forbidden)
		}
		if _, _, err := protocol.MergeAndValidateGovParams(protocol.ProductionChainID, 20000, nil, []protocol.GovParamKV{{Key: forbidden, Value: 1}}); err == nil {
			t.Fatalf("forbidden key %q passed merge validation", forbidden)
		}
	}

	                                                                                  
	base := protocol.DefaultEffectiveGovParams(protocol.ProductionChainID, 20000)
	if err := protocol.ValidateEffectiveGovParams(base); err != nil {
		t.Fatalf("default params invalid: %v", err)
	}
	                                                                       
	spotOK := base
	spotOK.SpotTakerFeeBPS, spotOK.SpotMakerFeeBPS, spotOK.SpotMakerRebateBPS, spotOK.SpotProposerFeeBPS = 5, 10, 0, 5
	if err := protocol.ValidateEffectiveGovParams(spotOK); err != nil {
		t.Fatalf("valid spot maker_fee>0 rejected: %v", err)
	}
	spotBadSum := base
	spotBadSum.SpotMakerRebateBPS, spotBadSum.SpotProposerFeeBPS = 4, 2          
	if err := protocol.ValidateEffectiveGovParams(spotBadSum); err == nil {
		t.Fatalf("spot rebate+proposer != taker unexpectedly accepted")
	}
	spotBadBoth := base
	spotBadBoth.SpotMakerFeeBPS, spotBadBoth.SpotMakerRebateBPS = 1, 4
	if err := protocol.ValidateEffectiveGovParams(spotBadBoth); err == nil {
		t.Fatalf("spot maker_fee>0 && maker_rebate>0 unexpectedly accepted")
	}

	                                          
	futOK := base
	futOK.FutureTakerFeeBPS, futOK.FutureMakerFeeBPS, futOK.FutureMakerRebateBPS = 10, 0, 7
	futOK.FutureRefereeDiscountBPS, futOK.FutureReferrerRebateBPS = 1000, 2000                              
	if err := protocol.ValidateEffectiveGovParams(futOK); err != nil {
		t.Fatalf("exact future referral boundary rejected: %v", err)
	}
	futBadReb := futOK
	futBadReb.FutureMakerRebateBPS = 8                 
	if err := protocol.ValidateEffectiveGovParams(futBadReb); err == nil {
		t.Fatalf("future maker_rebate exceeding remaining taker fee unexpectedly accepted")
	}
	futBadBoth := base
	futBadBoth.FutureMakerFeeBPS, futBadBoth.FutureMakerRebateBPS = 1, 3
	if err := protocol.ValidateEffectiveGovParams(futBadBoth); err == nil {
		t.Fatalf("future maker_fee>0 && maker_rebate>0 unexpectedly accepted")
	}

	                                                       
	levOK := base
	levOK.FutureDefaultMaxLeverage, levOK.FutureDefaultMaintenanceMarginRateBPS = 50, 100           
	if err := protocol.ValidateEffectiveGovParams(levOK); err != nil {
		t.Fatalf("lev*mm == 5000 rejected: %v", err)
	}
	levBad := levOK
	levBad.FutureDefaultMaintenanceMarginRateBPS = 101                  
	if err := protocol.ValidateEffectiveGovParams(levBad); err == nil {
		t.Fatalf("lev*mm == 5050 unexpectedly accepted")
	}

	                                                                               
	rentOK := base
	rentOK.RentExemptMinRaw, rentOK.RentActivationFeeRaw = 100_000_000, 99_999_999
	if err := protocol.ValidateEffectiveGovParams(rentOK); err != nil {
		t.Fatalf("rent activation < exempt_min rejected: %v", err)
	}
	rentBadEq := rentOK
	rentBadEq.RentActivationFeeRaw = 100_000_000
	if err := protocol.ValidateEffectiveGovParams(rentBadEq); err == nil {
		t.Fatalf("rent activation == exempt_min unexpectedly accepted")
	}

	                                  
	witOK := base
	witOK.WitnessMinStakeRaw, witOK.WitnessCaseBondRaw = 1_000_000_000, 1_000_000_000
	if err := protocol.ValidateEffectiveGovParams(witOK); err != nil {
		t.Fatalf("witness min_stake == case_bond rejected: %v", err)
	}
	witBad := witOK
	witBad.WitnessCaseBondRaw = 1_000_000_001
	if err := protocol.ValidateEffectiveGovParams(witBad); err == nil {
		t.Fatalf("witness min_stake < case_bond unexpectedly accepted")
	}

	                                                                                                  
	hugeBase := new(big.Int).Lsh(big.NewInt(1), 66)               
	hugeTotal := new(big.Int).Mul(big.NewInt(3), hugeBase)
	hugeTwoThirds := new(big.Int).Mul(big.NewInt(2), hugeBase)
	tallyCases := []struct {
		total, yes, no *big.Int
	}{
		{big.NewInt(90), big.NewInt(60), big.NewInt(30)},
		{big.NewInt(90), big.NewInt(61), big.NewInt(29)},
		{big.NewInt(100), big.NewInt(66), big.NewInt(33)},
		{big.NewInt(100), big.NewInt(67), big.NewInt(34)},
		{big.NewInt(1), big.NewInt(0), big.NewInt(1)},
		{big.NewInt(1), big.NewInt(1), big.NewInt(0)},
		{big.NewInt(0), big.NewInt(0), big.NewInt(0)},
		{big.NewInt(-10), big.NewInt(10), big.NewInt(10)},
		{hugeTotal, hugeTwoThirds, hugeBase},
		{hugeTotal, new(big.Int).Add(hugeTwoThirds, big.NewInt(1)), new(big.Int).Sub(hugeBase, big.NewInt(1))},
	}
	for _, tc := range tallyCases {
		gotPass := protocol.GovVoteSupermajorityReached(tc.yes, tc.total)
		wantPass := independentGovSupermajorityOracle(tc.yes, tc.total)
		if gotPass != wantPass {
			t.Fatalf("supermajority(%s/%s)=%v want=%v", tc.yes, tc.total, gotPass, wantPass)
		}
		gotVeto := protocol.GovVoteVetoReached(tc.no, tc.total)
		wantVeto := independentGovVetoOracle(tc.no, tc.total)
		if gotVeto != wantVeto {
			t.Fatalf("veto(%s/%s)=%v want=%v", tc.no, tc.total, gotVeto, wantVeto)
		}
		if tc.total.Sign() > 0 && tc.yes.Sign() >= 0 && tc.no.Sign() >= 0 && new(big.Int).Add(tc.yes, tc.no).Cmp(tc.total) <= 0 {
			if gotPass && gotVeto {
				t.Fatalf("supermajority and veto both true for yes=%s no=%s total=%s", tc.yes, tc.no, tc.total)
			}
		}
	}

	                                      
	for _, good := range []struct {
		raw string
		val uint64
	}{
		{"0", 0}, {"1", 1}, {"10000", 10000}, {"18446744073709551615", math.MaxUint64},
	} {
		v, err := protocol.ParseStrictUint64Decimal(good.raw)
		if err != nil || v != good.val {
			t.Fatalf("ParseStrictUint64Decimal(%q)=(%d,%v) want=%d", good.raw, v, err, good.val)
		}
	}
	for _, bad := range []string{"", "00", "01", "+1", "-1", " 1", "1 ", "1_000", "18446744073709551616", "1e5", "abc"} {
		if v, err := protocol.ParseStrictUint64Decimal(bad); err == nil {
			t.Fatalf("ParseStrictUint64Decimal(%q) unexpectedly accepted: %d", bad, v)
		}
	}

	                                                                               
	spotConfigs := [][4]uint64{
		{5, 0, 4, 1},
		{5, 10, 0, 5},
		{10, 2, 0, 10},
		{0, 0, 0, 0},
	}
	for _, cfg := range spotConfigs {
		for _, gross := range []int64{0, 1, 1999, 2000, 3333, 9999, 10000, 100000, 1_000_000_000} {
			g := big.NewInt(gross)
			tf, mf, mr, tpf, mpf := protocol.SplitSpotFillFees(cfg[0], cfg[1], cfg[2], cfg[3], g, g)
			if tf.Sign() < 0 || mf.Sign() < 0 || mr.Sign() < 0 || tpf.Sign() < 0 || mpf.Sign() < 0 {
				t.Fatalf("negative spot fee component cfg=%v gross=%d", cfg, gross)
			}
			if new(big.Int).Add(mr, tpf).Cmp(tf) != 0 {
				t.Fatalf("spot taker split mismatch cfg=%v gross=%d: mr(%s)+tpf(%s) != tf(%s)", cfg, gross, mr, tpf, tf)
			}
			if mpf.Cmp(mf) != 0 {
				t.Fatalf("spot maker fee not fully attributed to proposer cfg=%v gross=%d: mpf(%s) != mf(%s)", cfg, gross, mpf, mf)
			}
		}
	}
}

                                                                                 

type formalGovEnv struct {
	t       *testing.T
	mgr     *db.Manager
	exec    *Executor
	chainID uint64
	pair    string
	price   *big.Int
	nonces  map[string]uint64
	feeRaw  string
}

const (
	formalGovProposerAddr = "0x9999999999999999999999999999999999999999"
	formalGovSinkAddr     = "0x8888888888888888888888888888888888888888"
	formalGovRefAddr      = "0x7777777777777777777777777777777777777777"
)

func newFormalGovEnv(t *testing.T, name string, chainID uint64, miners []liveness.MinerInfo, extraAccounts map[string]*big.Int) *formalGovEnv {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1                                
	cfg.Database.StateDB.CheckpointEvery = 1_000_000
	mgr, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger(name, 0), cfg)
	if err != nil {
		t.Fatalf("new db manager: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })
	mgr.InitWriteQueue(1024, time.Hour)

	pair := utils.GeneratePairKey("BTC", "USDT")
	price := big.NewInt(1000 * 1e8)                   
	defaultFB := new(big.Int).Mul(big.NewInt(5000), big.NewInt(1e8))
	defaultBTC := new(big.Int).Mul(big.NewInt(1000), big.NewInt(1e8))
	defaultUSDT := new(big.Int).Mul(big.NewInt(10_000_000), big.NewInt(1e8))

	seed := NewStateView(nil, nil)
	seedSpotMarketConfigForTest(t, seed, "BTC", "USDT")
	seed.Set(keys.KeySpotLastPrice(pair), price.Bytes())
	seed.Set(keys.KeyFutureMarkPrice(pair), price.Bytes())
	if receipt := protocol.TokenMetadataReceiptValue(chainID); receipt != "" {
		seed.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(receipt))
	}

	totalFB := new(big.Int)
	totalBTC := new(big.Int)
	totalUSDT := new(big.Int)
	seeded := map[string]bool{}
	seedAccount := func(addr string, fbBal, btcBal, usdtBal *big.Int, isMiner bool, idx uint64) {
		if seeded[addr] {
			return
		}
		seeded[addr] = true
		seed.Set(keys.KeyAccount(addr), mustMarshalProto(t, &pb.Account{Address: addr, IsMiner: isMiner, Index: idx}))
		rent.MarkOwnerInitialized(seed, addr)
		if fbBal != nil && fbBal.Sign() > 0 {
			SetBalance(seed, addr, assetid.FB, &pb.TokenBalance{Balance: fbBal.String()})
			totalFB.Add(totalFB, fbBal)
		}
		if btcBal != nil && btcBal.Sign() > 0 {
			SetBalance(seed, addr, "BTC", &pb.TokenBalance{Balance: btcBal.String()})
			totalBTC.Add(totalBTC, btcBal)
		}
		if usdtBal != nil && usdtBal.Sign() > 0 {
			SetBalance(seed, addr, "USDT", &pb.TokenBalance{Balance: usdtBal.String()})
			totalUSDT.Add(totalUSDT, usdtBal)
		}
	}

	for _, m := range miners {
		seedAccount(m.Address, defaultFB, defaultBTC, defaultUSDT, true, uint64(m.Index))
		raw, err := json.Marshal(&m)
		if err != nil {
			t.Fatal(err)
		}
		seed.Set(keys.KeyLivenessMiner(m.Index), raw)
	}
	seedAccount(formalGovProposerAddr, defaultFB, defaultBTC, defaultUSDT, false, 0)
	seedAccount(formalGovSinkAddr, defaultFB, defaultBTC, defaultUSDT, false, 0)
	seedAccount(formalGovRefAddr, defaultFB, defaultBTC, defaultUSDT, false, 0)
	seedAccount(formalMakerAddr, defaultFB, defaultBTC, defaultUSDT, false, 0)
	seedAccount(formalTakerAddr, defaultFB, defaultBTC, defaultUSDT, false, 0)
	for addr, fbBal := range extraAccounts {
		seedAccount(addr, fbBal, nil, nil, false, 0)
	}

	seed.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{
		Address: assetid.FB, TotalSupply: totalFB.String(), Owner: "0x0", Type: pb.TokenType_TOKEN_SYSTEM,
	}))
	seed.Set(keys.KeyToken("BTC"), mustMarshalProto(t, &pb.Token{
		Address: "BTC", TotalSupply: totalBTC.String(), Owner: "0x0", Type: pb.TokenType_TOKEN_BRIDGED,
	}))
	seed.Set(keys.KeyToken("USDT"), mustMarshalProto(t, &pb.Token{
		Address: "USDT", TotalSupply: totalUSDT.String(), Owner: "0x0", Type: pb.TokenType_TOKEN_BRIDGED,
	}))

	if _, err := mgr.SyncStateUpdates(1, writeOpsAsInterfaces(seed.Diff())); err != nil {
		t.Fatalf("seed sync: %v", err)
	}
	if err := mgr.ForceFlush(); err != nil {
		t.Fatalf("seed flush: %v", err)
	}

	reg := NewHandlerRegistry()
	for _, h := range []TxHandler{
		&GovProposalTxHandler{},
		&GovVoteTxHandler{},
		&OrderTxHandler{},
		&FutureOrderTxHandler{},
		&FutureOrderCancelTxHandler{},
		&TransferTxHandler{},
		&SetReferrerTxHandler{},
	} {
		if err := reg.Register(h); err != nil {
			t.Fatal(err)
		}
	}
	exec := NewExecutor(mgr, reg, nil)
	exec.SetNetworkChainID(chainID)
	return &formalGovEnv{
		t:       t,
		mgr:     mgr,
		exec:    exec,
		chainID: chainID,
		pair:    pair,
		price:   price,
		nonces:  map[string]uint64{},
		feeRaw:  strconv.FormatUint(protocol.DefaultMinRuntimeFeeRaw, 10),
	}
}

func (e *formalGovEnv) nextBase(txID, from string, height uint64) *pb.BaseMessage {
	n := e.nonces[from]
	e.nonces[from] = n + 1
	return &pb.BaseMessage{
		TxId:           txID,
		FromAddress:    from,
		Nonce:          n,
		Fee:            e.feeRaw,
		ExecutedHeight: height,
		ChainId:        e.chainID,
	}
}

func (e *formalGovEnv) proposalTx(txID, from string, height uint64, title string, changes []*pb.GovParamChange) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base: e.nextBase(txID, from, height), Title: title, Changes: changes,
	}}}
}

func (e *formalGovEnv) voteTx(txID, from string, height, pid uint64, opt pb.GovVoteOption) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: e.nextBase(txID, from, height), ProposalId: pid, Option: opt,
	}}}
}

func (e *formalGovEnv) transferTx(txID, from, to, token string, amount *big.Int, height uint64) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: e.nextBase(txID, from, height), To: to, TokenAddress: token, Amount: amount.String(),
	}}}
}

func (e *formalGovEnv) setReferrerTx(txID, from, referrer string, height uint64) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_SetReferrerTx{SetReferrerTx: &pb.SetReferrerTx{
		Base: e.nextBase(txID, from, height), ReferrerAddress: referrer,
	}}}
}

func (e *formalGovEnv) spotAddTx(txID, from string, side pb.OrderSide, qty, price *big.Int, height uint64) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
		Base: e.nextBase(txID, from, height), Op: pb.OrderOp_ADD,
		BaseToken: "BTC", QuoteToken: "USDT", Side: side, Amount: qty.String(), Price: price.String(),
	}}}
}

func (e *formalGovEnv) spotCancelTx(txID, from, targetID string, height uint64) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
		Base: e.nextBase(txID, from, height), Op: pb.OrderOp_REMOVE, OpTargetId: targetID,
	}}}
}

func (e *formalGovEnv) futOrderTx(txID, from string, side future.Side, qty, price *big.Int, height uint64) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: e.nextBase(txID, from, height), Pair: e.pair, Side: int32(side),
		Quantity: qty.String(), Price: price.String(), Leverage: 10,
	}}}
}

func (e *formalGovEnv) futCancelTx(txID, from, orderID string, height uint64) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_FutureOrderCancelTx{FutureOrderCancelTx: &pb.FutureOrderCancelTx{
		Base: e.nextBase(txID, from, height), OrderId: orderID,
	}}}
}

func (e *formalGovEnv) mutateMinerInDB(height uint64, info liveness.MinerInfo) {
	e.t.Helper()
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	acc := &pb.Account{Address: info.Address}
	if oldRaw, err := e.mgr.Get(keys.KeyAccount(info.Address)); err == nil && len(oldRaw) > 0 {
		_ = unmarshalProtoCompat(oldRaw, acc)
	}
	acc.Address = info.Address
	acc.IsMiner = true
	acc.Index = uint64(info.Index)
	sv.Set(keys.KeyAccount(info.Address), mustMarshalProto(e.t, acc))
	raw, err := json.Marshal(&info)
	if err != nil {
		e.t.Fatal(err)
	}
	sv.Set(keys.KeyLivenessMiner(info.Index), raw)
	diff := sv.Diff()
	if _, err := e.mgr.SyncStateUpdates(height, writeOpsAsInterfaces(diff)); err != nil {
		e.t.Fatalf("mutateMinerInDB: %v", err)
	}
	if e.exec.HotState != nil {
		e.exec.HotState.ApplyDiff(diff)
	}
	if err := e.mgr.ForceFlush(); err != nil {
		e.t.Fatalf("mutateMinerInDB flush: %v", err)
	}
}

func (e *formalGovEnv) commitBlock(height uint64, txs []*pb.AnyTx, expectSucceed []bool) *SpecResult {
	e.t.Helper()
	blk := &pb.Block{
		BlockHash: fmt.Sprintf("formal-gov-c%d-h%d-n%d", e.chainID, height, len(txs)),
		Header:    &pb.BlockHeader{Height: height, Miner: formalGovProposerAddr, Timestamp: 1700000000 + int64(height%1_000_000)*5},
		Body:      txs,
	}
	res, err := e.exec.buildSpecResultWithView(blk, false, true)
	if err != nil {
		e.t.Fatalf("buildSpecResultWithView chain=%d h=%d: %v", e.chainID, height, err)
	}
	if !res.Valid {
		e.t.Fatalf("invalid block chain=%d h=%d reason=%s", e.chainID, height, res.Reason)
	}
	if res.retainedSV != nil {
		if _, _, err := e.exec.processRentHooks(blk, res.retainedSV, nil); err != nil {
			e.t.Fatalf("processRentHooks chain=%d h=%d: %v", e.chainID, height, err)
		}
		res.Diff = res.retainedSV.Diff()
		res.retainedSV = nil
	}
	                                                                                       
	AuditGlobalConservationDiff(res.Diff, height, e.mgr.Get)
	if _, err := e.mgr.SyncStateUpdates(height, writeOpsAsInterfaces(res.Diff)); err != nil {
		e.t.Fatalf("SyncStateUpdates chain=%d h=%d: %v", e.chainID, height, err)
	}
	for _, op := range res.Diff {
		if !keys.IsStatefulKey(op.Key) {
			if op.Del {
				e.mgr.EnqueueDel(op.Key)
			} else {
				e.mgr.EnqueueSet(op.Key, string(op.Value))
			}
		}
	}
	if e.exec.HotState != nil {
		e.exec.HotState.ApplyDiff(res.Diff)
	}
	if err := e.mgr.ForceFlush(); err != nil {
		e.t.Fatalf("ForceFlush chain=%d h=%d: %v", e.chainID, height, err)
	}
	receipts := make(map[string]*Receipt, len(res.Receipts))
	for _, rc := range res.Receipts {
		if rc != nil {
			receipts[rc.TxID] = rc
		}
	}
	for i, tx := range txs {
		txID := tx.GetTxId()
		rc := receipts[txID]
		if rc == nil {
			e.t.Fatalf("missing receipt for tx=%s at h=%d", txID, height)
		}
		wantOK := true
		if i < len(expectSucceed) {
			wantOK = expectSucceed[i]
		}
		if wantOK && rc.Status != "SUCCEED" {
			e.t.Fatalf("tx=%s at h=%d failed: status=%s err=%s", txID, height, rc.Status, rc.Error)
		}
		if !wantOK && rc.Status == "SUCCEED" {
			e.t.Fatalf("tx=%s at h=%d unexpectedly succeeded", txID, height)
		}
	}
	return res
}

func (e *formalGovEnv) readEffectiveParams(height uint64) protocol.EffectiveGovParams {
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	sv.(*overlayStateView).BindNetworkChainID(e.chainID)
	sv.(*overlayStateView).BindExecutionHeight(height)
	return EffectiveGovParamsAt(sv, height)
}

func (e *formalGovEnv) readBalance(addr, token string) *big.Int {
	e.t.Helper()
	raw, err := e.mgr.Get(keys.KeyBalance(addr, token))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			return new(big.Int)
		}
		e.t.Fatalf("read balance %s/%s: %v", addr, token, err)
	}
	var rec pb.TokenBalanceRecord
	if err := proto.Unmarshal(raw, &rec); err != nil {
		e.t.Fatalf("unmarshal balance %s/%s: %v", addr, token, err)
	}
	if rec.Balance == nil || rec.Balance.Balance == "" {
		return new(big.Int)
	}
	v, ok := new(big.Int).SetString(rec.Balance.Balance, 10)
	if !ok {
		e.t.Fatalf("invalid balance %q", rec.Balance.Balance)
	}
	return v
}

func (e *formalGovEnv) readInsurance(pair string) *big.Int {
	e.t.Helper()
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	bal, err := (&svInsuranceFund{sv: sv}).GetBalance(pair)
	if err != nil {
		e.t.Fatalf("read insurance %s: %v", pair, err)
	}
	return bal
}

func (e *formalGovEnv) keyExists(k string) bool {
	val, err := e.mgr.Get(k)
	return err == nil && len(val) > 0
}

func (e *formalGovEnv) scanCount(prefix string) int {
	rows, err := e.mgr.Scan(prefix)
	if err != nil {
		e.t.Fatalf("scan %q: %v", prefix, err)
	}
	return len(rows)
}

func formalGovHotPrefixes() []string {
	zeros := strings.Repeat("0", 20)
	return []string{
		keys.KeyGovProposalPrefix(),
		strings.TrimSuffix(keys.KeyGovSnapshot(0), zeros),
		strings.TrimSuffix(keys.KeyGovVoteBitmap(0), zeros),
		keys.KeyGovVotingDuePrefix(),
		keys.KeyGovExecDuePrefix(),
	}
}

func (e *formalGovEnv) assertZeroGovHotState(label string) {
	e.t.Helper()
	for _, pfx := range formalGovHotPrefixes() {
		if n := e.scanCount(pfx); n != 0 {
			e.t.Fatalf("%s: leaked %d hot gov keys under prefix %q", label, n, pfx)
		}
	}
}

func (e *formalGovEnv) loadProposal(id uint64, archived bool) *pb.GovProposal {
	e.t.Helper()
	k := keys.KeyGovProposal(id)
	if archived {
		k = keys.KeyArchiveGovProposal(id)
	}
	raw, err := e.mgr.Get(k)
	if err != nil || len(raw) == 0 {
		e.t.Fatalf("missing proposal %d (archived=%v): err=%v", id, archived, err)
	}
	var p pb.GovProposal
	if err := proto.Unmarshal(raw, &p); err != nil {
		e.t.Fatalf("unmarshal proposal %d: %v", id, err)
	}
	return &p
}

func TestFormalGovParamsGovernanceExecutorEndToEndInvariants(t *testing.T) {
	t.Run("INV01_PreActivation_ZeroWrite_And_UnknownChainIsolation", func(t *testing.T) {
		m1 := govTestAddr(1)
		for _, tc := range []struct {
			name    string
			chainID uint64
			height  uint64
		}{
			{"Mainnet51025_BeforeActivation", protocol.ProductionChainID, protocol.ProductionGovActivationHeight - 1},
			{"UnknownChain_99999", 99999, 50000},
		} {
			t.Run(tc.name, func(t *testing.T) {
				env := newFormalGovEnv(t, "fg-"+tc.name, tc.chainID, []liveness.MinerInfo{
					{Index: 1, Address: m1, State: liveness.StateActive, Stake: 1000 * 1e8, MaturedStake: 1000 * 1e8},
				}, nil)
				                                                                               
				                                                                                   
				svDirect := NewStateView(env.mgr.Get, env.mgr.Scan)
				svDirect.(*overlayStateView).BindNetworkChainID(tc.chainID)
				svDirect.(*overlayStateView).BindExecutionHeight(tc.height)
				if err := processGovBlockStartHook(svDirect, tc.height); err != nil {
					t.Fatalf("direct pre-activation hook error: %v", err)
				}
				if len(svDirect.Diff()) != 0 {
					t.Fatalf("pre-activation gov hook wrote %d ops", len(svDirect.Diff()))
				}
				emptyRes := env.commitBlock(tc.height, nil, nil)
				for _, op := range emptyRes.Diff {
					if strings.Contains(op.Key, "_gov_") {
						t.Fatalf("pre-activation empty block wrote gov key %q", op.Key)
					}
				}
				                                                             
				env.commitBlock(tc.height, []*pb.AnyTx{
					env.proposalTx("pre-p1", m1, tc.height, "pre-act", []*pb.GovParamChange{
						{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "2000"},
					}),
					env.voteTx("pre-v1", m1, tc.height, 1, pb.GovVoteOption_GOV_VOTE_YES),
				}, []bool{false, false})
				env.assertZeroGovHotState(tc.name)
				if env.keyExists(keys.KeyGovMeta()) || env.keyExists(keys.KeyGovParams()) {
					t.Fatalf("%s: pre-activation wrote KeyGovMeta or KeyGovParams", tc.name)
				}
				wantDef := protocol.DefaultEffectiveGovParams(tc.chainID, tc.height)
				if got := env.readEffectiveParams(tc.height); got != wantDef {
					t.Fatalf("%s: effective params drifted from compile-time default", tc.name)
				}
			})
		}
	})

	t.Run("INV02_03_04_05_07_CaliberB_Snapshot_Supermajority_Veto_Expiry_HotKeys", func(t *testing.T) {
		m1, m2, m3, m4, m5 := govTestAddr(1), govTestAddr(2), govTestAddr(3), govTestAddr(4), govTestAddr(5)
		                                                                        
		                                                                                     
		env := newFormalGovEnv(t, "fg-lifecycle", protocol.Local20ChainID, []liveness.MinerInfo{
			{Index: 1, Address: m1, State: liveness.StateActive, Stake: 400 * 1e8, MaturedStake: 400 * 1e8},
			{Index: 2, Address: m2, State: liveness.StateActive, Stake: 200 * 1e8, MaturedStake: 200 * 1e8},
			{Index: 3, Address: m3, State: liveness.StateActive, Stake: 300 * 1e8, MaturedStake: 300 * 1e8},
			{Index: 4, Address: m4, State: liveness.StateProbation, Stake: 500 * 1e8, MaturedStake: 500 * 1e8},
			{Index: 5, Address: m5, State: liveness.StateActive, Stake: 0, MaturedStake: 0},
		}, nil)

		                                                                    
		env.commitBlock(10, []*pb.AnyTx{
			env.proposalTx("bad-prob", m4, 10, "prob", []*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "2000"}}),
			env.proposalTx("bad-zero", m5, 10, "zero", []*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "2000"}}),
			env.proposalTx("bad-key", m1, 10, "forb", []*pb.GovParamChange{{Key: "total_supply_cap", Value: "1"}}),
			env.proposalTx("p1", m1, 10, "p1-fee", []*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "2500"}}),
		}, []bool{false, false, false, true})

		p1 := env.loadProposal(1, false)
		if p1.TotalMaturedStake != strconv.FormatUint(900*1e8, 10) || p1.SnapshotVoterCount != 3 {
			t.Fatalf("p1 snapshot mismatch: total=%s count=%d", p1.TotalMaturedStake, p1.SnapshotVoterCount)
		}
		if !env.keyExists(keys.KeyGovSnapshot(1)) || !env.keyExists(keys.KeyGovVoteBitmap(1)) || !env.keyExists(keys.KeyGovVotingDue(10+protocol.Local20GovVotingWindowBlocks, 1)) {
			t.Fatalf("p1 missing hot voting keys")
		}

		                                                                                           
		env.mutateMinerInDB(11, liveness.MinerInfo{Index: 1, Address: m1, State: liveness.StateActive, Stake: 1, MaturedStake: 1})
		env.mutateMinerInDB(11, liveness.MinerInfo{Index: 4, Address: m4, State: liveness.StateActive, Stake: 9999 * 1e8, MaturedStake: 9999 * 1e8})

		                                                                                              
		                                                              
		env.commitBlock(12, []*pb.AnyTx{
			env.voteTx("v-m4-out", m4, 12, 1, pb.GovVoteOption_GOV_VOTE_YES),
			env.voteTx("v-m1-yes", m1, 12, 1, pb.GovVoteOption_GOV_VOTE_YES),
			env.voteTx("v-m1-dup", m1, 12, 1, pb.GovVoteOption_GOV_VOTE_YES),
			env.voteTx("v-m2-yes", m2, 12, 1, pb.GovVoteOption_GOV_VOTE_YES),
		}, []bool{false, true, false, true})

		p1 = env.loadProposal(1, false)
		if p1.Status != pb.GovProposalStatus_GOV_PROPOSAL_VOTING || p1.YesStake != strconv.FormatUint(600*1e8, 10) {
			t.Fatalf("exact 2/3 (600/900) must stay VOTING, got status=%v yes=%s", p1.Status, p1.YesStake)
		}

		                                                                
		                                                                                
		env.commitBlock(13, []*pb.AnyTx{
			env.voteTx("v-m3-yes", m3, 13, 1, pb.GovVoteOption_GOV_VOTE_YES),
		}, []bool{true})
		p1 = env.loadProposal(1, false)
		execH := uint64(13) + protocol.Local20GovExecutionDelayBlocks
		if p1.Status != pb.GovProposalStatus_GOV_PROPOSAL_LOCKED || p1.LockHeight != 13 || p1.ExecuteHeight != execH {
			t.Fatalf("unexpected locked p1: %+v", p1)
		}
		if env.keyExists(keys.KeyGovSnapshot(1)) || env.keyExists(keys.KeyGovVoteBitmap(1)) || env.keyExists(keys.KeyGovVotingDue(10+protocol.Local20GovVotingWindowBlocks, 1)) {
			t.Fatalf("leaving VOTING leaked snapshot/bitmap/vdue hot keys")
		}
		if !env.keyExists(keys.KeyGovExecDue(execH, 1)) {
			t.Fatalf("missing KeyGovExecDue(%d, 1)", execH)
		}
		if got := env.readEffectiveParams(13).MinRuntimeFeeRaw; got != protocol.DefaultMinRuntimeFeeRaw {
			t.Fatalf("params mutated intra-block on lock: got=%d", got)
		}

		                                      
		env.commitBlock(execH-1, nil, nil)
		if got := env.readEffectiveParams(execH - 1).MinRuntimeFeeRaw; got != protocol.DefaultMinRuntimeFeeRaw {
			t.Fatalf("params mutated early at H=%d: got=%d", execH-1, got)
		}

		                                                                                
		                                                                
		env.feeRaw = "2500"
		env.commitBlock(execH, []*pb.AnyTx{
			env.voteTx("v-terminal", m1, execH, 1, pb.GovVoteOption_GOV_VOTE_NO),
		}, []bool{false})
		if got := env.readEffectiveParams(execH).MinRuntimeFeeRaw; got != 2500 {
			t.Fatalf("p1 not effective at H=%d: got=%d", execH, got)
		}
		if arch := env.loadProposal(1, true); arch.Status != pb.GovProposalStatus_GOV_PROPOSAL_EXECUTED {
			t.Fatalf("archived p1 status=%v want EXECUTED", arch.Status)
		}
		env.assertZeroGovHotState("after P1 EXECUTED")

		                                                                                                     
		env.mutateMinerInDB(19, liveness.MinerInfo{Index: 1, Address: m1, State: liveness.StateActive, Stake: 400 * 1e8, MaturedStake: 400 * 1e8})
		env.mutateMinerInDB(19, liveness.MinerInfo{Index: 4, Address: m4, State: liveness.StateProbation, Stake: 0, MaturedStake: 0})

		                                                                                              
		env.commitBlock(20, []*pb.AnyTx{
			env.proposalTx("p2", m1, 20, "p2-veto", []*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "3000"}}),
			env.voteTx("p2-no", m3, 20, 2, pb.GovVoteOption_GOV_VOTE_NO),
		}, []bool{true, true})
		if arch := env.loadProposal(2, true); arch.Status != pb.GovProposalStatus_GOV_PROPOSAL_REJECTED {
			t.Fatalf("p2 exact 1/3 veto status=%v want REJECTED", arch.Status)
		}
		env.assertZeroGovHotState("after P2 REJECTED")

		                                                                                              
		env.commitBlock(25, []*pb.AnyTx{
			env.proposalTx("p3", m2, 25, "p3-expire", []*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "3500"}}),
		}, []bool{true})
		p3End := uint64(25) + protocol.Local20GovVotingWindowBlocks
		env.commitBlock(p3End, nil, nil)
		if p3 := env.loadProposal(3, false); p3.Status != pb.GovProposalStatus_GOV_PROPOSAL_VOTING {
			t.Fatalf("p3 should remain VOTING at exact votingEndH=%d", p3End)
		}
		env.commitBlock(p3End+1, nil, nil)
		if arch := env.loadProposal(3, true); arch.Status != pb.GovProposalStatus_GOV_PROPOSAL_EXPIRED {
			t.Fatalf("p3 at votingEndH+1 status=%v want EXPIRED", arch.Status)
		}
		env.assertZeroGovHotState("after P3 EXPIRED")
	})

	t.Run("INV06_ConcurrentConflictingLockedProposals_Revalidation_NoPollution", func(t *testing.T) {
		m1, m2 := govTestAddr(1), govTestAddr(2)
		env := newFormalGovEnv(t, "fg-concurrent", protocol.Local20ChainID, []liveness.MinerInfo{
			{Index: 1, Address: m1, State: liveness.StateActive, Stake: 1000 * 1e8, MaturedStake: 1000 * 1e8},
			{Index: 2, Address: m2, State: liveness.StateActive, Stake: 100 * 1e8, MaturedStake: 100 * 1e8},
		}, nil)

		                                                                                                        
		                                                                                                                       
		env.commitBlock(10, []*pb.AnyTx{
			env.proposalTx("setup-lev", m1, 10, "setup-20-100", []*pb.GovParamChange{
				{Key: protocol.GovParamFutureDefaultMaxLeverage, Value: "20"},
				{Key: protocol.GovParamFutureDefaultMaintenanceMarginRateBP, Value: "100"},
			}),
			env.voteTx("setup-v1", m1, 10, 1, pb.GovVoteOption_GOV_VOTE_YES),
		}, []bool{true, true})
		env.commitBlock(10+protocol.Local20GovExecutionDelayBlocks, nil, nil)
		eff0 := env.readEffectiveParams(15)
		if eff0.FutureDefaultMaxLeverage != 20 || eff0.FutureDefaultMaintenanceMarginRateBPS != 100 {
			t.Fatalf("setup failed: %+v", eff0)
		}

		                                                                                                                   
		                                                                               
		                                                                                    
		env.commitBlock(16, []*pb.AnyTx{
			env.proposalTx("conc-p2", m1, 16, "p2-lev50", []*pb.GovParamChange{
				{Key: protocol.GovParamFutureDefaultMaxLeverage, Value: "50"},
				{Key: protocol.GovParamSpotMakerFeeBPS, Value: "2"},
				{Key: protocol.GovParamSpotMakerRebateBPS, Value: "0"},
				{Key: protocol.GovParamSpotProposerFeeBPS, Value: "5"},
			}),
			env.proposalTx("conc-p3", m2, 16, "p3-mm200", []*pb.GovParamChange{
				{Key: protocol.GovParamFutureDefaultMaintenanceMarginRateBP, Value: "200"},
			}),
			env.voteTx("conc-v2", m1, 16, 2, pb.GovVoteOption_GOV_VOTE_YES),
			env.voteTx("conc-v3", m1, 16, 3, pb.GovVoteOption_GOV_VOTE_YES),
		}, []bool{true, true, true, true})

		                                                                                                                                         
		env.commitBlock(21, nil, nil)
		if arch2 := env.loadProposal(2, true); arch2.Status != pb.GovProposalStatus_GOV_PROPOSAL_EXECUTED {
			t.Fatalf("P2 status=%v want EXECUTED", arch2.Status)
		}
		if arch3 := env.loadProposal(3, true); arch3.Status != pb.GovProposalStatus_GOV_PROPOSAL_EXECUTION_FAILED {
			t.Fatalf("P3 status=%v want EXECUTION_FAILED", arch3.Status)
		}
		effAfter := env.readEffectiveParams(21)
		if effAfter.FutureDefaultMaxLeverage != 50 || effAfter.FutureDefaultMaintenanceMarginRateBPS != 100 ||
			effAfter.SpotMakerFeeBPS != 2 || effAfter.SpotMakerRebateBPS != 0 || effAfter.SpotProposerFeeBPS != 5 {
			t.Fatalf("GovParams polluted by failed concurrent proposal: %+v", effAfter)
		}
		if err := protocol.ValidateEffectiveGovParams(effAfter); err != nil {
			t.Fatalf("post-execution GovParams violate guardrail: %v", err)
		}
		env.assertZeroGovHotState("after concurrent execution")
	})

	t.Run("INV08_09_10_DynamicTTL_PiecewiseRent_MakerFeeCap_And_InFlightWitnessBonds", func(t *testing.T) {
		                                                                                                                              
		m1 := govTestAddr(1)
		prodEnv := newFormalGovEnv(t, "fg-ttl-prod", protocol.ProductionChainID, []liveness.MinerInfo{
			{Index: 1, Address: m1, State: liveness.StateActive, Stake: 1000 * 1e8, MaturedStake: 1000 * 1e8},
		}, nil)
		unit := big.NewInt(1e8)
		doubleUnit := big.NewInt(2 * 1e8)
		hPre := protocol.ProductionGovActivationHeight - 1         
		hAct := protocol.ProductionGovActivationHeight             
		hExec := hAct + protocol.ProductionGovExecutionDelayBlocks

		                                                                                       
		prodEnv.commitBlock(hPre, []*pb.AnyTx{
			prodEnv.spotAddTx("s_legacy", formalMakerAddr, pb.OrderSide_SELL, unit, prodEnv.price, hPre),
		}, nil)
		                                                                                                                          
		prodEnv.commitBlock(hAct, []*pb.AnyTx{
			prodEnv.spotAddTx("s_persisted", formalMakerAddr, pb.OrderSide_SELL, unit, new(big.Int).Add(prodEnv.price, big.NewInt(10*1e8)), hAct),
			prodEnv.futOrderTx("f_persisted", formalMakerAddr, future.Short, unit, new(big.Int).Add(prodEnv.price, big.NewInt(10*1e8)), hAct),
			prodEnv.futOrderTx("f_refresh", formalMakerAddr, future.Short, doubleUnit, prodEnv.price, hAct),
			prodEnv.proposalTx("ttl-shrink", m1, hAct, "ttl-200", []*pb.GovParamChange{
				{Key: protocol.GovParamSpotNoFillOrderTTLBlocks, Value: "200"},
				{Key: protocol.GovParamFutureNoFillOrderTTLBlocks, Value: "200"},
			}),
			prodEnv.voteTx("ttl-yes", m1, hAct, 1, pb.GovVoteOption_GOV_VOTE_YES),
		}, nil)

		                                            
		                                                                                                       
		                                                                                        
		prodEnv.commitBlock(hExec, []*pb.AnyTx{
			prodEnv.spotCancelTx("c_legacy", formalMakerAddr, "s_legacy", hExec),
			prodEnv.spotCancelTx("c_persisted", formalMakerAddr, "s_persisted", hExec),
			prodEnv.spotAddTx("s_after_gov", formalMakerAddr, pb.OrderSide_SELL, unit, new(big.Int).Add(prodEnv.price, big.NewInt(20*1e8)), hExec),
			prodEnv.futCancelTx("c_fpersisted", formalMakerAddr, "f_persisted", hExec),
			prodEnv.futOrderTx("t_partial", formalTakerAddr, future.Long, unit, prodEnv.price, hExec),
		}, nil)
		                                                                                                                      
		spotExpRows, _ := prodEnv.mgr.Scan("v1_order_expiry_")
		wantSpotKey := keys.KeyOrderExpiry(hExec+200, "s_after_gov")
		if len(spotExpRows) != 1 || spotExpRows[wantSpotKey] == nil {
			t.Fatalf("unexpected spot expiry keys after dynamic TTL shrink: got=%v want only %s", spotExpRows, wantSpotKey)
		}
		                                                                                
		futExpRows, _ := prodEnv.mgr.Scan("v1_future_order_expiry_")
		wantRefreshKey := keys.KeyFutureOrderExpiry(hExec+200, "f_refresh")
		if len(futExpRows) != 1 || futExpRows[wantRefreshKey] == nil {
			t.Fatalf("unexpected future expiry keys after dynamic TTL refresh: got=%v want only %s", futExpRows, wantRefreshKey)
		}
		                                                                                      
		prodEnv.commitBlock(hExec+200, nil, nil)
		if n := prodEnv.scanCount("v1_order_expiry_"); n != 0 {
			t.Fatalf("spot expiry left %d orphan keys", n)
		}
		if n := prodEnv.scanCount("v1_future_order_expiry_"); n != 0 {
			t.Fatalf("future expiry left %d orphan keys", n)
		}

		                                                                                                                                                          
		rentUser := govTestAddr(101)
		makerZero := govTestAddr(201)
		makerCap := govTestAddr(202)
		defer protocol.SetUpgradeScheduleForTest(protocol.Local20ChainID, []protocol.Upgrade{
			{Version: 2, ActivationHeight: protocol.Local20EVMFeeActivationHeight, ID: protocol.UpgradeLocal20EVMFee},
		})()
		env := newFormalGovEnv(t, "fg-downstream", protocol.Local20ChainID, []liveness.MinerInfo{
			{Index: 1, Address: m1, State: liveness.StateActive, Stake: 1000 * 1e8, MaturedStake: 1000 * 1e8},
		}, map[string]*big.Int{
			rentUser:  big.NewInt(1_999_999),                               
			makerZero: new(big.Int).Mul(big.NewInt(5000), big.NewInt(1e8)),
			makerCap:  new(big.Int).Mul(big.NewInt(5000), big.NewInt(1e8)),
		})

		                                                                                                                        
		                                                                                                                  
		pZero := new(big.Int).Set(env.price)
		pCap := new(big.Int).Set(env.price)
		marginZero := new(big.Int).Div(pZero, big.NewInt(10))                                      
		marginCap := new(big.Int).Div(pCap, big.NewInt(10))                                        
		env.commitBlock(10, []*pb.AnyTx{
			env.transferTx("touch-rent-10", m1, rentUser, assetid.FB, big.NewInt(1), 10),
			env.setReferrerTx("bind-maker-ref", makerCap, formalGovRefAddr, 10),
			env.transferTx("fund-mzero-usdt", m1, makerZero, "USDT", marginZero, 10),
			env.transferTx("fund-mcap-usdt", m1, makerCap, "USDT", new(big.Int).Add(marginCap, big.NewInt(50)), 10),
		}, nil)
		if got := env.readBalance(rentUser, assetid.FB); got.Int64() != 2_000_000 {
			t.Fatalf("rentUser H=10 balance=%s want 2000000", got)
		}

		                                                                                                                   
		env.commitBlock(15, []*pb.AnyTx{
			env.proposalTx("rent-p1", m1, 15, "rent-300", []*pb.GovParamChange{{Key: protocol.GovParamRentPerBlockRaw, Value: "300"}}),
			env.voteTx("rent-v1", m1, 15, 1, pb.GovVoteOption_GOV_VOTE_YES),
		}, nil)
		env.commitBlock(20, nil, nil)                              

		                                                                                                                                        
		                                                                                                                                
		env.commitBlock(25, []*pb.AnyTx{
			env.futOrderTx("rest-mzero", makerZero, future.Short, unit, pZero, 25),
			env.futOrderTx("rest-mcap", makerCap, future.Short, unit, pCap, 25),
			env.proposalTx("gov-p2", m1, 25, "rent500-fees-bonds", []*pb.GovParamChange{
				{Key: protocol.GovParamRentPerBlockRaw, Value: "500"},
				{Key: protocol.GovParamSpotMakerFeeBPS, Value: "10"},
				{Key: protocol.GovParamSpotMakerRebateBPS, Value: "0"},
				{Key: protocol.GovParamSpotProposerFeeBPS, Value: "5"},
				{Key: protocol.GovParamFutureMakerFeeBPS, Value: "10"},
				{Key: protocol.GovParamFutureMakerRebateBPS, Value: "0"},
				{Key: protocol.GovParamRequesterBondRaw, Value: "2000000000"},
				{Key: protocol.GovParamWitnessCaseBondRaw, Value: "2000000000"},
			}),
			env.voteTx("gov-v2", m1, 25, 2, pb.GovVoteOption_GOV_VOTE_YES),
		}, nil)
		if got := env.readBalance(makerZero, "USDT"); got.Sign() != 0 {
			t.Fatalf("makerZero resting Available USDT=%s want 0", got)
		}
		if got := env.readBalance(makerCap, "USDT"); got.Int64() != 50 {
			t.Fatalf("makerCap resting Available USDT=%s want 50", got)
		}

		                                                                                                                          
		witAddr := govTestAddr(301)
		svPre := NewStateView(env.mgr.Get, env.mgr.Scan)
		svPre.(*overlayStateView).BindNetworkChainID(protocol.Local20ChainID)
		svPre.(*overlayStateView).BindExecutionHeight(28)
		SetBalance(svPre, witAddr, assetid.FB, &pb.TokenBalance{Balance: "0", WitnessLockedBalance: "3200000000"})
		                                                                                
		{
			rawTok, ok, _ := svPre.Get(keys.KeyToken(assetid.FB))
			if !ok {
				t.Fatal("missing FB token")
			}
			var tok pb.Token
			_ = proto.Unmarshal(rawTok, &tok)
			sup, _ := new(big.Int).SetString(tok.TotalSupply, 10)
			tok.TotalSupply = new(big.Int).Add(sup, big.NewInt(3_200_000_000)).String()
			svPre.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &tok))
		}
		svPre.Set(keys.KeyWitnessInfo(witAddr), mustMarshalProto(t, &pb.WitnessInfo{
			Address: witAddr, Status: pb.WitnessStatus_WITNESS_ACTIVE,
			StakeAmount: "3200000000", ReservedStakeAmount: "0",
		}))
		inFlightReq := &pb.RechargeRequest{
			RequestId: "fg-inflight-req", RequesterAddress: m1,
			Status: pb.RechargeRequestStatus_RECHARGE_PENDING_SELECTION,
			EconomicsPolicy: protocol.RechargeEconomicsLaunchV1, CreateHeight: 28,
			ArbitrationProtocolVersion: protocol.ArbitrationProtocolVersion,
		}
		svPre.Set(keys.KeyRechargeRequest(inFlightReq.RequestId), mustMarshalProto(t, inFlightReq))
		if err := collectRequesterBond(svPre, inFlightReq); err != nil {
			t.Fatalf("collect old 10 FB requester bond: %v", err)
		}
		if err := reserveWitnessCaseCollateral(svPre, inFlightReq, []WitnessCaseAssignment{
			{Address: witAddr, Role: WitnessCaseRoleOriginal, Amount: strconv.FormatInt(protocol.WitnessCaseBondRaw, 10)},
		}, "3200000000"); err != nil {
			t.Fatalf("reserve old 10 FB witness case bond: %v", err)
		}
		svPre.Set(keys.KeyRechargeRequest(inFlightReq.RequestId), mustMarshalProto(t, inFlightReq))
		preDiff := svPre.Diff()
		AuditGlobalConservationDiff(preDiff, 28, env.mgr.Get)
		if _, err := env.mgr.SyncStateUpdates(28, writeOpsAsInterfaces(preDiff)); err != nil {
			t.Fatalf("sync inflight witness seed: %v", err)
		}
		if env.exec.HotState != nil {
			env.exec.HotState.ApplyDiff(preDiff)
		}
		_ = env.mgr.ForceFlush()

		                                                                                                  
		env.commitBlock(30, nil, nil)

		        
		                                                                                                              
		                                                                                         
		                                                                                             
		                                                                            
		                                                                                          
		                                                                                                                  
		propBTCBefore := env.readBalance(formalGovProposerAddr, "BTC")
		propUSDTBefore := env.readBalance(formalGovProposerAddr, "USDT")
		refUSDTBefore := env.readBalance(formalGovRefAddr, "USDT")
		insBefore := env.readInsurance(env.pair)

		res35 := env.commitBlock(35, []*pb.AnyTx{
			env.transferTx("touch-rent-35", m1, rentUser, assetid.FB, big.NewInt(1), 35),
			env.spotAddTx("spot-mk-fee", formalMakerAddr, pb.OrderSide_SELL, unit, env.price, 35),
			env.spotAddTx("spot-tk-fee", formalTakerAddr, pb.OrderSide_BUY, unit, env.price, 35),
			env.futOrderTx("fut-tk-hit-zero", formalTakerAddr, future.Long, unit, pZero, 35),
			env.futOrderTx("fut-tk-hit-cap", formalTakerAddr, future.Long, unit, pCap, 35),
		}, nil)
		                                                                                                                     
		sawMakerCapFeeEvent := false
		for _, rc := range res35.Receipts {
			for _, ev := range rc.Events {
				if ev.Kind == EventFeeCharged && ev.Payload["role"] == "maker" {
					if ev.Payload["owner"] == makerZero {
						t.Fatalf("makerZero with Available=0 must not emit positive maker fee event: %v", ev.Payload)
					}
					if ev.Payload["owner"] == makerCap {
						sawMakerCapFeeEvent = true
						if ev.Payload["fee"] != "50" || ev.Payload["referrer_rebate"] != "10" || ev.Payload["insurance"] != "40" {
							t.Fatalf("unexpected makerCap fee event: %v", ev.Payload)
						}
					}
				}
			}
		}
		if !sawMakerCapFeeEvent {
			t.Fatalf("missing capped maker FEE_CHARGED event for makerCap")
		}

		                                                                                   
		if got := env.readBalance(rentUser, assetid.FB); got.Int64() != 1_993_501 {
			t.Fatalf("piecewise rent user FB=%s want 1993501 (exact accrued 6500)", got)
		}
		if got := env.readBalance(rent.RecycleFundAccount, assetid.FB); got.Int64() != 6500 {
			t.Fatalf("piecewise rent recycle fund=%s want 6500", got)
		}

		                                                                                    
		propBTCDiff := new(big.Int).Sub(env.readBalance(formalGovProposerAddr, "BTC"), propBTCBefore)
		propUSDTDiff := new(big.Int).Sub(env.readBalance(formalGovProposerAddr, "USDT"), propUSDTBefore)
		wantSpotTakerFeeBTC := new(big.Int).Div(new(big.Int).Mul(unit, big.NewInt(5)), big.NewInt(10000))                
		wantSpotMakerFeeUSDT := new(big.Int).Div(new(big.Int).Mul(env.price, big.NewInt(10)), big.NewInt(10000))               
		if propBTCDiff.Cmp(wantSpotTakerFeeBTC) != 0 {
			t.Fatalf("spot taker fee to proposer=%s want=%s", propBTCDiff, wantSpotTakerFeeBTC)
		}
		if propUSDTDiff.Cmp(wantSpotMakerFeeUSDT) != 0 {
			t.Fatalf("spot maker fee to proposer=%s want=%s", propUSDTDiff, wantSpotMakerFeeUSDT)
		}

		                                                                                                          
		if got := env.readBalance(makerZero, "USDT"); got.Sign() != 0 {
			t.Fatalf("makerZero USDT=%s want 0", got)
		}
		if got := env.readBalance(makerCap, "USDT"); got.Sign() != 0 {
			t.Fatalf("makerCap USDT=%s want 0 after cap deduction", got)
		}
		refUSDTDiff := new(big.Int).Sub(env.readBalance(formalGovRefAddr, "USDT"), refUSDTBefore)
		if refUSDTDiff.Int64() != 10 {                                  
			t.Fatalf("makerCap capped referrer rebate=%s want 10", refUSDTDiff)
		}
		                                                                          
		takerFeeZero := new(big.Int).Div(new(big.Int).Mul(pZero, big.NewInt(5)), big.NewInt(10000))
		takerFeeCap := new(big.Int).Div(new(big.Int).Mul(pCap, big.NewInt(5)), big.NewInt(10000))
		wantInsGain := new(big.Int).Add(new(big.Int).Add(takerFeeZero, takerFeeCap), big.NewInt(40))
		insGain := new(big.Int).Sub(env.readInsurance(env.pair), insBefore)
		if insGain.Cmp(wantInsGain) != 0 {
			t.Fatalf("future insurance gain=%s want=%s (taker0=%s takerCap=%s makerCapIns=40)", insGain, wantInsGain, takerFeeZero, takerFeeCap)
		}

		                                                                                                         
		                                                                         
		svPost := NewStateView(env.mgr.Get, env.mgr.Scan)
		svPost.(*overlayStateView).BindNetworkChainID(protocol.Local20ChainID)
		svPost.(*overlayStateView).BindExecutionHeight(35)
		if gotBond := effectiveWitnessCaseBond(svPost, 35); gotBond.String() != "2000000000" {
			t.Fatalf("effectiveWitnessCaseBond(35)=%s want 2000000000", gotBond)
		}
		if err := settleRequesterBond(svPost, inFlightReq, true); err != nil {
			t.Fatalf("in-flight requester bond settlement failed after bond hike: %v", err)
		}
		if inFlightReq.RequesterBondStatus != pb.RequesterBondStatus_REQUESTER_BOND_RETURNED {
			t.Fatalf("in-flight requester bond status=%v want RETURNED", inFlightReq.RequesterBondStatus)
		}
		if err := releaseWitnessCaseCollateral(svPost, inFlightReq); err != nil {
			t.Fatalf("in-flight witness case collateral release failed after bond hike: %v", err)
		}
		                                                                                               
		newReq := &pb.RechargeRequest{
			RequestId: "fg-new-req-35", RequesterAddress: m1,
			Status: pb.RechargeRequestStatus_RECHARGE_PENDING_SELECTION,
			EconomicsPolicy: protocol.RechargeEconomicsLaunchV1, CreateHeight: 35,
			ArbitrationProtocolVersion: protocol.ArbitrationProtocolVersion,
		}
		if err := reserveWitnessCaseCollateral(svPost, newReq, []WitnessCaseAssignment{
			{Address: witAddr, Role: WitnessCaseRoleOriginal, Amount: strconv.FormatInt(protocol.WitnessCaseBondRaw, 10)},
		}, "3200000000"); err == nil {
			t.Fatalf("new witness case at H=35 unexpectedly accepted old 10 FB bond after gov raised bond to 20 FB")
		}
		if err := reserveWitnessCaseCollateral(svPost, newReq, []WitnessCaseAssignment{
			{Address: witAddr, Role: WitnessCaseRoleOriginal, Amount: "2000000000"},
		}, "3200000000"); err != nil {
			t.Fatalf("new witness case at H=35 rejected valid new 20 FB bond: %v", err)
		}
		postDiff := svPost.Diff()
		AuditGlobalConservationDiff(postDiff, 35, env.mgr.Get)
	})
}

                                                                 

type itfGovProp struct {
	ID         int64
	Status     int64
	YesStake   int64
	NoStake    int64
	HasPropKey bool
	HasSnapKey bool
	HasBmKey   bool
	HasVDueKey bool
	HasEDueKey bool
	Archived   bool
}

type itfGovState struct {
	NetChainID   int64
	Height       int64
	Phase        int64
	MetaOpenCnt  int64
	LastOp       int64
	LastArg1     int64
	LastArg2     int64
	LastAccepted bool
	Edge         int64
	P1           itfGovProp
	P2           itfGovProp
	Spot1Status  int64
	Spot2Status  int64
	Fut1Status   int64
	RentRecycle  int64
}

func decodeITFGovProp(t *testing.T, st itftrace.State, field string) itfGovProp {
	t.Helper()
	raw, err := st.Raw(field)
	if err != nil {
		t.Fatalf("ITF raw %s: %v", field, err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal %s: %v", field, err)
	}
	getI := func(k string) int64 {
		n, err := itftrace.DecodeBigInt(m[k])
		if err != nil {
			t.Fatalf("decode %s.%s: %v", field, k, err)
		}
		return n
	}
	getB := func(k string) bool {
		var b bool
		if err := json.Unmarshal(m[k], &b); err != nil {
			t.Fatalf("decode %s.%s: %v", field, k, err)
		}
		return b
	}
	return itfGovProp{
		ID: getI("id"), Status: getI("status"),
		YesStake: getI("yesStake"), NoStake: getI("noStake"),
		HasPropKey: getB("hasPropKey"), HasSnapKey: getB("hasSnapKey"),
		HasBmKey: getB("hasBitmapKey"), HasVDueKey: getB("hasVDueKey"),
		HasEDueKey: getB("hasEDueKey"), Archived: getB("archived"),
	}
}

func decodeITFOrderStatus(t *testing.T, st itftrace.State, field string) int64 {
	t.Helper()
	raw, err := st.Raw(field)
	if err != nil {
		t.Fatalf("ITF raw %s: %v", field, err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal %s: %v", field, err)
	}
	n, err := itftrace.DecodeBigInt(m["status"])
	if err != nil {
		t.Fatalf("decode %s.status: %v", field, err)
	}
	return n
}

func decodeITFGovState(t *testing.T, st itftrace.State) itfGovState {
	t.Helper()
	return itfGovState{
		NetChainID:   mustITFInt(t, st, "netChainID"),
		Height:       mustITFInt(t, st, "height"),
		Phase:        mustITFInt(t, st, "phase"),
		MetaOpenCnt:  mustITFInt(t, st, "metaOpenCount"),
		LastOp:       mustITFInt(t, st, "lastOp"),
		LastArg1:     mustITFInt(t, st, "lastArg1"),
		LastArg2:     mustITFInt(t, st, "lastArg2"),
		LastAccepted: mustITFBool(t, st, "lastAccepted"),
		Edge:         mustITFInt(t, st, "edge"),
		P1:           decodeITFGovProp(t, st, "p1"),
		P2:           decodeITFGovProp(t, st, "p2"),
		Spot1Status:  decodeITFOrderStatus(t, st, "spot1"),
		Spot2Status:  decodeITFOrderStatus(t, st, "spot2"),
		Fut1Status:   decodeITFOrderStatus(t, st, "fut1"),
		RentRecycle:  mustITFInt(t, st, "rentRecycleFB"),
	}
}

func TestFormalGovParamsGovernanceITFDifferential(t *testing.T) {
	pattern := strings.TrimSpace(os.Getenv(formalGovParamsITFEnv))
	if pattern == "" {
		t.Skipf("%s is not set; run via formal/formal_gov_params_governance.ps1", formalGovParamsITFEnv)
	}
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		t.Fatalf("no ITF files matched %q (err=%v)", pattern, err)
	}
	trace, err := itftrace.Load(matches[0])
	if err != nil {
		t.Fatalf("load ITF %s: %v", matches[0], err)
	}
	if len(trace.States) != 56 {
		t.Fatalf("expected 56 ITF states (init + 55 edges), got %d", len(trace.States))
	}

	                                                                                                               
	mapHeight := func(chainID uint64, modelH int64) uint64 {
		switch chainID {
		case protocol.ProductionChainID:
			m := map[int64]uint64{
				3: 19999,             
				4: 20000,                                                     
				5: 20100,                                                                       
				6: 20200,                                                                    
				7: 20300,                                                                       
				8: 141160,                                      
				9: 141161,                               
			}
			return m[modelH]
		case protocol.Local20ChainID:
			return uint64(modelH)
		default:
			return 50000
		}
	}

	                                                                                
	patchChanges := func(edge int64) []*pb.GovParamChange {
		switch edge {
		case 1, 10:                     
			return []*pb.GovParamChange{
				{Key: protocol.GovParamSpotNoFillOrderTTLBlocks, Value: "800000"},
				{Key: protocol.GovParamFutureNoFillOrderTTLBlocks, Value: "800000"},
				{Key: protocol.GovParamSpotMakerFeeBPS, Value: "2"},
				{Key: protocol.GovParamSpotMakerRebateBPS, Value: "0"},
				{Key: protocol.GovParamSpotProposerFeeBPS, Value: "5"},
				{Key: protocol.GovParamFutureMakerFeeBPS, Value: "2"},
				{Key: protocol.GovParamFutureMakerRebateBPS, Value: "0"},
				{Key: protocol.GovParamFutureDefaultMaxLeverage, Value: "50"},
				{Key: protocol.GovParamRentPerBlockRaw, Value: "300"},
				{Key: protocol.GovParamWitnessMinStakeRaw, Value: "2000000000"},
			}
		case 12:                                                                                                                       
			return []*pb.GovParamChange{
				{Key: protocol.GovParamSpotMakerRebateBPS, Value: "3"},
				{Key: protocol.GovParamSpotProposerFeeBPS, Value: "2"},
			}
		case 32:                          
			return []*pb.GovParamChange{
				{Key: protocol.GovParamSpotNoFillOrderTTLBlocks, Value: "100"},
				{Key: protocol.GovParamFutureNoFillOrderTTLBlocks, Value: "100"},
				{Key: protocol.GovParamRentPerBlockRaw, Value: "200"},
			}
		case 9:                                                      
			return []*pb.GovParamChange{
				{Key: "total_supply_cap", Value: "1"},
				{Key: protocol.GovParamWitnessCaseBondRaw, Value: "1500000000"},
			}
		default:                   
			return []*pb.GovParamChange{
				{Key: protocol.GovParamWitnessCaseBondRaw, Value: "1500000000"},
			}
		}
	}

	propH := &GovProposalTxHandler{}
	voteH := &GovVoteTxHandler{}
	voters := []string{govTestAddr(1), govTestAddr(2), govTestAddr(3), govTestAddr(4)}
	rentUser := govTestAddr(50)
	futMaker := govTestAddr(51)
	futTaker := govTestAddr(52)
	futRef := govTestAddr(53)
	pair := utils.GeneratePairKey("BTC", "USDT")

	var sv *overlayStateView
	var curChainID uint64
	var spotOrders map[int64]*pb.OrderState
	var futOrder *pb.FutureOrderState
	var rentRefCum uint64
	var rentAcctStartRefCum uint64

	initScenario := func(chainID, startH uint64) {
		curChainID = chainID
		sv = newGovTestView(chainID, startH)
		                                                                          
		seedGovActiveMiner(t, sv, 1, voters[0], liveness.StateActive, 40)
		seedGovActiveMiner(t, sv, 2, voters[1], liveness.StateActive, 20)
		seedGovActiveMiner(t, sv, 3, voters[2], liveness.StateActive, 30)
		seedGovActiveMiner(t, sv, 4, voters[3], liveness.StateProbation, 0)
		SetBalance(sv, rentUser, assetid.FB, &pb.TokenBalance{Balance: "2000000"})
		SetBalance(sv, futTaker, "USDT", &pb.TokenBalance{Balance: "1000000000"})
		SetBalance(sv, futMaker, "USDT", &pb.TokenBalance{Balance: "1", OrderFrozenBalance: "100"})
		sv.Set(keys.KeyReferrer(futTaker), []byte(futRef))
		sv.Set(keys.KeyReferrer(futMaker), []byte(futRef))
		encodedMkt, _ := protocol.EncodeMarketIdentity("BTC", "USDT")
		sv.Set(keys.KeyFutureMarketConfig(pair), encodedMkt)
		spotOrders = map[int64]*pb.OrderState{}
		futOrder = nil
		rentRefCum = 0
		rentAcctStartRefCum = 0
	}

	modelStatusToPB := func(st int64) pb.GovProposalStatus {
		switch st {
		case 1:
			return pb.GovProposalStatus_GOV_PROPOSAL_VOTING
		case 2:
			return pb.GovProposalStatus_GOV_PROPOSAL_LOCKED
		case 3:
			return pb.GovProposalStatus_GOV_PROPOSAL_REJECTED
		case 4:
			return pb.GovProposalStatus_GOV_PROPOSAL_EXPIRED
		case 5:
			return pb.GovProposalStatus_GOV_PROPOSAL_EXECUTED
		case 6:
			return pb.GovProposalStatus_GOV_PROPOSAL_EXECUTION_FAILED
		default:
			return pb.GovProposalStatus_GOV_PROPOSAL_UNSPECIFIED
		}
	}

	verifyPropSlot := func(edge int64, mp itfGovProp) {
		t.Helper()
		if mp.ID == 0 || mp.Status == 0 {
			return
		}
		pid := uint64(mp.ID)
		p := loadTestGovProposal(t, sv, pid, mp.Archived)
		if want := modelStatusToPB(mp.Status); p.Status != want {
			t.Fatalf("edge %d proposal %d status=%v want=%v", edge, pid, p.Status, want)
		}
		if p.YesStake != strconv.FormatInt(mp.YesStake, 10) || p.NoStake != strconv.FormatInt(mp.NoStake, 10) {
			t.Fatalf("edge %d proposal %d tally=(%s,%s) want=(%d,%d)", edge, pid, p.YesStake, p.NoStake, mp.YesStake, mp.NoStake)
		}
		_, hasProp, _ := sv.Get(keys.KeyGovProposal(pid))
		_, hasSnap, _ := sv.Get(keys.KeyGovSnapshot(pid))
		_, hasBm, _ := sv.Get(keys.KeyGovVoteBitmap(pid))
		_, hasVDue, _ := sv.Get(keys.KeyGovVotingDue(p.VotingEndHeight, pid))
		hasEDue := false
		if p.ExecuteHeight > 0 {
			_, hasEDue, _ = sv.Get(keys.KeyGovExecDue(p.ExecuteHeight, pid))
		}
		if hasProp != mp.HasPropKey || hasSnap != mp.HasSnapKey || hasBm != mp.HasBmKey || hasVDue != mp.HasVDueKey || hasEDue != mp.HasEDueKey {
			t.Fatalf("edge %d proposal %d hot keys=(prop:%v snap:%v bm:%v vdue:%v edue:%v) want=(%v %v %v %v %v)",
				edge, pid, hasProp, hasSnap, hasBm, hasVDue, hasEDue,
				mp.HasPropKey, mp.HasSnapKey, mp.HasBmKey, mp.HasVDueKey, mp.HasEDueKey)
		}
	}

	prev := decodeITFGovState(t, trace.States[0])
	initScenario(uint64(prev.NetChainID), mapHeight(uint64(prev.NetChainID), prev.Height))
	replayed := 0

	for i := 1; i < len(trace.States); i++ {
		cur := decodeITFGovState(t, trace.States[i])
		if cur.Edge != int64(i) {
			t.Fatalf("state %d edge=%d want=%d", i, cur.Edge, i)
		}
		edge := prev.Edge                                                                    
		prodH := mapHeight(curChainID, prev.Height)
		sv.BindExecutionHeight(prodH)

		switch cur.LastOp {
		case 1:                  
			beforeOps := len(sv.Diff())
			if err := processGovBlockStartHook(sv, prodH); err != nil {
				t.Fatalf("edge %d beginBlockGovHook(h=%d): %v", edge, prodH, err)
			}
			if !protocol.GovActive(curChainID, prodH) && len(sv.Diff()) != beforeOps {
				t.Fatalf("edge %d pre-activation begin-block wrote state", edge)
			}

		case 2:             
			proposer := voters[cur.LastArg1]
			                                                                                                     
			                                                                                                  
			                                                                  
			if edge == 11 || edge == 13 {
				replayed++
				prev = cur
				continue
			}
			_, rc, err := propH.DryRun(makeGovProposalTx(fmt.Sprintf("itf-p-%d", edge), proposer, curChainID, prodH, fmt.Sprintf("e%d", edge), patchChanges(edge)), sv)
			gotOK := err == nil && rc != nil && rc.Status == "SUCCEED"
			if gotOK != cur.LastAccepted {
				t.Fatalf("edge %d submit(proposer=%d) accepted=%v want=%v (err=%v)", edge, cur.LastArg1, gotOK, cur.LastAccepted, err)
			}

		case 3:           
			pid := uint64(cur.LastArg1)
			voter := voters[cur.LastArg2]
			opt := pb.GovVoteOption_GOV_VOTE_YES
			if edge == 28 || edge == 34 || edge == 51 {
				opt = pb.GovVoteOption_GOV_VOTE_NO
			}
			_, rc, err := voteH.DryRun(makeGovVoteTx(fmt.Sprintf("itf-v-%d", edge), voter, curChainID, prodH, pid, opt), sv)
			gotOK := err == nil && rc != nil && rc.Status == "SUCCEED"
			if gotOK != cur.LastAccepted {
				t.Fatalf("edge %d vote(pid=%d,voter=%d) accepted=%v want=%v (err=%v)", edge, pid, cur.LastArg2, gotOK, cur.LastAccepted, err)
			}

		case 4:                 
			idx := uint32(cur.LastArg1) + 1
			stake := uint64(cur.LastArg2)
			st := liveness.StateProbation
			if stake > 0 {
				st = liveness.StateActive
			}
			seedGovActiveMiner(t, sv, idx, voters[cur.LastArg1], st, stake)

		case 5:                 
			slot := cur.LastArg1
			ord := &pb.OrderState{
				OrderId: fmt.Sprintf("itf-spot-%d-%d", slot, edge), Owner: rentUser,
				BaseToken: "BTC", QuoteToken: "USDT", Side: pb.OrderSide_SELL,
				Price: "100000000", Amount: "1000", FilledBase: "0",
				Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: prodH,
			}
			bal := GetBalance(sv, rentUser, "BTC")
			curFrozen, _ := new(big.Int).SetString(bal.OrderFrozenBalance, 10)
			if curFrozen == nil {
				curFrozen = new(big.Int)
			}
			bal.OrderFrozenBalance = new(big.Int).Add(curFrozen, big.NewInt(1000)).String()
			SetBalance(sv, rentUser, "BTC", bal)
			if err := writeSpotOrderSnapshot(sv, ord); err != nil {
				t.Fatalf("edge %d placeSpot: %v", edge, err)
			}
			if !protocol.GovActive(curChainID, prodH) && ord.ExpiryHeight != 0 {
				t.Fatalf("edge %d pre-H_gov spot order must keep ExpiryHeight=0, got %d", edge, ord.ExpiryHeight)
			}
			if protocol.GovActive(curChainID, prodH) && ord.ExpiryHeight != prodH+EffectiveGovParamsAt(sv, prodH).SpotNoFillOrderTTLBlocks {
				t.Fatalf("edge %d post-H_gov spot order ExpiryHeight=%d mismatch", edge, ord.ExpiryHeight)
			}
			spotOrders[slot] = ord

		case 6:                  
			slot := cur.LastArg1
			old := spotOrders[slot]
			dueBefore, ok := spotOrderCurrentExpiryHeight(curChainID, old)
			if !ok {
				t.Fatalf("edge %d missing dueBefore for spot %s", edge, old.OrderId)
			}
			cancelled := proto.Clone(old).(*pb.OrderState)
			cancelled.Status = pb.OrderStateStatus_ORDER_CANCELLED
			if err := writeSpotOrderSnapshot(sv, cancelled, old); err != nil {
				t.Fatalf("edge %d cancelSpot: %v", edge, err)
			}
			if _, exists, _ := sv.Get(keys.KeyOrderExpiry(dueBefore, old.OrderId)); exists {
				t.Fatalf("edge %d cancelSpot left orphan key at %d", edge, dueBefore)
			}
			spotOrders[slot] = cancelled

		case 7:                
			ord := &pb.FutureOrderState{
				OrderId: fmt.Sprintf("itf-fut-%d", edge), Owner: futMaker, OwnerAddress: futMaker,
				Pair: pair, Side: int32(future.Short), Price: "100000000", Amount: "1000",
				FilledBase: "0", Leverage: 10, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: prodH,
			}
			if err := writeFutureOrderSnapshot(sv, ord); err != nil {
				t.Fatalf("edge %d placeFut: %v", edge, err)
			}
			if ord.ExpiryHeight != prodH+EffectiveGovParamsAt(sv, prodH).FutureNoFillOrderTTLBlocks {
				t.Fatalf("edge %d placeFut ExpiryHeight=%d mismatch", edge, ord.ExpiryHeight)
			}
			futOrder = ord

		case 9:                    
			if _, err := settleRentOwner(sv, rentUser, prodH); err != nil {
				t.Fatalf("edge %d activateRent: %v", edge, err)
			}
			rentAcctStartRefCum = rentRefCum

		case 10:                  
			settled, err := settleRentOwner(sv, rentUser, prodH)
			if err != nil {
				t.Fatalf("edge %d settleRent: %v", edge, err)
			}
			wantExact := rentRefCum - rentAcctStartRefCum
			if settled.PaidFB != strconv.FormatUint(wantExact, 10) {
				t.Fatalf("edge %d piecewise rent paid=%s want exact block-by-block sum=%d", edge, settled.PaidFB, wantExact)
			}
			rentAcctStartRefCum = rentRefCum

		case 11:                      
			eff := EffectiveGovParamsAt(sv, prodH)
			gross := big.NewInt(10000)
			tf, mf, mr, tpf, mpf := protocol.SplitSpotFillFees(eff.SpotTakerFeeBPS, eff.SpotMakerFeeBPS, eff.SpotMakerRebateBPS, eff.SpotProposerFeeBPS, gross, gross)
			deducted := new(big.Int).Add(tf, mf)
			distributed := new(big.Int).Add(new(big.Int).Add(mr, tpf), mpf)
			if deducted.Cmp(distributed) != 0 || deducted.Int64() != cur.LastArg1 {
				t.Fatalf("edge %d spot fee conservation mismatch: ded=%s dist=%s model=%d", edge, deducted, distributed, cur.LastArg1)
			}

		case 12:                     
			notional := big.NewInt(10000)
			if edge == 30 {
				notional = big.NewInt(40000)
			}
			refEng := newReferralEngine(sv, prodH, fmt.Sprintf("itf-f-%d", edge))
			tRes, err := refEng.CalcAndDistributeTradeFee(futTaker, futMaker, pair, "USDT", notional)
			if err != nil || tRes == nil {
				t.Fatalf("edge %d future taker fee failed: res=%+v err=%v", edge, tRes, err)
			}
			totalDed := new(big.Int).Set(tRes.ActualFee)
			totalDist := new(big.Int).Add(new(big.Int).Add(tRes.MakerRebate, tRes.ReferrerRebate), tRes.InsuranceAmount)
			if refEng.MakerFeeRate() > 0 {
				makerBal := GetBalance(sv, futMaker, "USDT")
				capBI, _ := new(big.Int).SetString(makerBal.Balance, 10)
				mRes, err := refEng.CalcAndDistributeMakerFeeCapped(futMaker, pair, "USDT", notional, capBI)
				if err != nil || mRes == nil {
					t.Fatalf("edge %d future capped maker fee failed: res=%+v err=%v", edge, mRes, err)
				}
				if mRes.ActualFee.Cmp(capBI) > 0 {
					t.Fatalf("edge %d maker fee %s exceeded avail cap %s", edge, mRes.ActualFee, capBI)
				}
				totalDed.Add(totalDed, mRes.ActualFee)
				totalDist.Add(totalDist, new(big.Int).Add(mRes.ReferrerRebate, mRes.InsuranceAmount))
			}
			if totalDed.Cmp(totalDist) != 0 {
				t.Fatalf("edge %d future fee conservation mismatch: ded=%s dist=%s", edge, totalDed, totalDist)
			}

		case 13:                
			nextProdH := mapHeight(curChainID, cur.Height)
			curRate := EffectiveGovParamsAt(sv, prodH).RentPerBlockRaw
			if nextProdH > prodH {
				rentRefCum += (nextProdH - prodH) * curRate
			}
			                                                                                                           
			for slot, ord := range spotOrders {
				wantStatus := cur.Spot1Status
				if slot == 2 {
					wantStatus = cur.Spot2Status
				}
				if ord.Status == pb.OrderStateStatus_ORDER_OPEN && wantStatus == 4 {               
					dueH, ok := spotOrderCurrentExpiryHeight(curChainID, ord)
					if !ok {
						t.Fatalf("edge %d missing dueH for expiring spot %d", edge, slot)
					}
					processSpotBlockHooks(sv, dueH)
					if _, exists, _ := sv.Get(keys.KeyOrderExpiry(dueH, ord.OrderId)); exists {
						t.Fatalf("edge %d spot %d expiry left orphan key at %d", edge, slot, dueH)
					}
					if _, exists, _ := sv.Get(keys.KeyOrderState(ord.OrderId)); exists {
						t.Fatalf("edge %d spot %d still open after expiry at %d", edge, slot, dueH)
					}
					ord.Status = pb.OrderStateStatus_ORDER_CANCELLED
				}
			}
			if futOrder != nil && futOrder.Status == pb.FutureOrderStatus_FUTURE_ORDER_OPEN && cur.Fut1Status == 4 {
				dueH := futOrder.ExpiryHeight
				if err := expireFutureOrders(sv, dueH); err != nil {
					t.Fatalf("edge %d expireFutureOrders: %v", edge, err)
				}
				if _, exists, _ := sv.Get(keys.KeyFutureOrderExpiry(dueH, futOrder.OrderId)); exists {
					t.Fatalf("edge %d fut expiry left orphan key at %d", edge, dueH)
				}
				if _, exists, _ := sv.Get(keys.KeyFutureOrderState(futOrder.OrderId)); exists {
					t.Fatalf("edge %d fut still open after expiry at %d", edge, dueH)
				}
				futOrder.Status = pb.FutureOrderStatus_FUTURE_ORDER_CANCELLED
			}

		case 14:                     
			initScenario(uint64(cur.NetChainID), mapHeight(uint64(cur.NetChainID), cur.Height))

		default:
			t.Fatalf("edge %d unexpected ITF op %d", edge, cur.LastOp)
		}

		                                                                                 
		verifyPropSlot(edge, cur.P1)
		verifyPropSlot(edge, cur.P2)
		if cur.MetaOpenCnt == 0 {
			for _, pfx := range formalGovHotPrefixes() {
				if rows, _ := sv.Scan(pfx); len(rows) != 0 {
					t.Fatalf("edge %d model openCnt==0 but production leaked %d keys under %q", edge, len(rows), pfx)
				}
			}
		}

		replayed++
		prev = cur
	}

	if replayed != 55 {
		t.Fatalf("replayed %d edges, want 55", replayed)
	}
}
