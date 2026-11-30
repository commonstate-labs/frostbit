package referral

import (
	"errors"
	"math/big"
	"testing"
)

                               

type mockReferrerStore struct {
	data map[string]string
}

func newMockReferrerStore() *mockReferrerStore { return &mockReferrerStore{data: map[string]string{}} }
func (m *mockReferrerStore) GetReferrer(user string) (string, bool, error) {
	r, ok := m.data[user]
	return r, ok, nil
}
func (m *mockReferrerStore) SetReferrer(user, referrer string) error {
	m.data[user] = referrer
	return nil
}

type mockBalance struct {
	balances map[string]*big.Int                           
	addErr   error
}

func newMockBalance() *mockBalance                    { return &mockBalance{balances: map[string]*big.Int{}} }
func (m *mockBalance) key(owner, token string) string { return owner + ":" + token }
func (m *mockBalance) Set(owner, token string, amt *big.Int) {
	m.balances[m.key(owner, token)] = new(big.Int).Set(amt)
}
func (m *mockBalance) Get(owner, token string) *big.Int {
	if v, ok := m.balances[m.key(owner, token)]; ok {
		return new(big.Int).Set(v)
	}
	return big.NewInt(0)
}
func (m *mockBalance) DeductBalance(owner, token string, amount *big.Int) error {
	k := m.key(owner, token)
	bal := m.balances[k]
	if bal == nil {
		bal = big.NewInt(0)
	}
	m.balances[k] = new(big.Int).Sub(bal, amount)
	return nil
}
func (m *mockBalance) AddBalance(owner, token string, amount *big.Int) error {
	if m.addErr != nil {
		return m.addErr
	}
	k := m.key(owner, token)
	bal := m.balances[k]
	if bal == nil {
		bal = big.NewInt(0)
	}
	m.balances[k] = new(big.Int).Add(bal, amount)
	return nil
}

type mockInsurance struct {
	funds      map[string]*big.Int
	depositErr error
}

func newMockInsurance() *mockInsurance { return &mockInsurance{funds: map[string]*big.Int{}} }
func (m *mockInsurance) DepositInsuranceFund(pair string, amount *big.Int) error {
	if m.depositErr != nil {
		return m.depositErr
	}
	if m.funds[pair] == nil {
		m.funds[pair] = big.NewInt(0)
	}
	m.funds[pair].Add(m.funds[pair], amount)
	return nil
}

func bi(n int64) *big.Int { return big.NewInt(n) }

func TestCalcAndDistributeFee_PropagatesPayoutErrors(t *testing.T) {
	rs := newMockReferrerStore()
	ba := newMockBalance()
	ins := newMockInsurance()
	ba.Set("alice", "USDT", bi(1_000_000))
	rs.SetReferrer("alice", "bob")
	ba.addErr = errors.New("rebate write failed")
	if _, err := NewEngine(rs, ba, ins, DefaultConfig).CalcAndDistributeFeeWithRole("alice", "BTC_USDT", "USDT", bi(1_000_000), RoleTaker); err == nil {
		t.Fatal("expected rebate write error")
	}

	ba = newMockBalance()
	ins = newMockInsurance()
	ba.Set("alice", "USDT", bi(1_000_000))
	ins.depositErr = errors.New("insurance write failed")
	if _, err := NewEngine(newMockReferrerStore(), ba, ins, DefaultConfig).CalcAndDistributeFeeWithRole("alice", "BTC_USDT", "USDT", bi(1_000_000), RoleTaker); err == nil {
		t.Fatal("expected insurance write error")
	}
}

                       

func TestCalcAndDistributeFee_NoReferrer(t *testing.T) {
	rs := newMockReferrerStore()
	ba := newMockBalance()
	ins := newMockInsurance()
	ba.Set("alice", "USDT", bi(1_000_000))

	eng := NewEngine(rs, ba, ins, DefaultConfig)
	                                                          
	result, err := eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", bi(1_000_000))
	if err != nil {
		t.Fatal(err)
	}
	if result.FullFee.Cmp(bi(500)) != 0 {
		t.Fatalf("fullFee: got %s, want 500", result.FullFee)
	}
	if result.ActualFee.Cmp(bi(500)) != 0 {
		t.Fatalf("actualFee: got %s, want 500", result.ActualFee)
	}
	if result.InsuranceAmount.Cmp(bi(500)) != 0 {
		t.Fatalf("insurance: got %s, want 500", result.InsuranceAmount)
	}
	if result.ReferrerRebate.Sign() != 0 {
		t.Fatalf("rebate should be 0, got %s", result.ReferrerRebate)
	}
	                                          
	if ba.Get("alice", "USDT").Cmp(bi(999_500)) != 0 {
		t.Fatalf("alice balance: got %s, want 999500", ba.Get("alice", "USDT"))
	}
	                    
	if ins.funds["BTC_USDT"].Cmp(bi(500)) != 0 {
		t.Fatalf("insurance fund: got %s, want 500", ins.funds["BTC_USDT"])
	}
}

func TestCalcAndDistributeFee_WithReferrer(t *testing.T) {
	rs := newMockReferrerStore()
	ba := newMockBalance()
	ins := newMockInsurance()
	ba.Set("alice", "USDT", bi(1_000_000))

	rs.SetReferrer("alice", "bob")

	eng := NewEngine(rs, ba, ins, DefaultConfig)
	                                                                                                        
	result, err := eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", bi(1_000_000))
	if err != nil {
		t.Fatal(err)
	}
	if result.FullFee.Cmp(bi(500)) != 0 {
		t.Fatalf("fullFee: got %s, want 500", result.FullFee)
	}
	if result.ActualFee.Cmp(bi(450)) != 0 {
		t.Fatalf("actualFee: got %s, want 450", result.ActualFee)
	}
	if result.ReferrerRebate.Cmp(bi(100)) != 0 {
		t.Fatalf("rebate: got %s, want 100", result.ReferrerRebate)
	}
	if result.InsuranceAmount.Cmp(bi(350)) != 0 {
		t.Fatalf("insurance: got %s, want 350", result.InsuranceAmount)
	}
	                                   
	if ba.Get("alice", "USDT").Cmp(bi(999_550)) != 0 {
		t.Fatalf("alice balance: got %s, want 999550", ba.Get("alice", "USDT"))
	}
	                     
	if ba.Get("bob", "USDT").Cmp(bi(100)) != 0 {
		t.Fatalf("bob balance: got %s, want 100", ba.Get("bob", "USDT"))
	}
	                 
	if ins.funds["BTC_USDT"].Cmp(bi(350)) != 0 {
		t.Fatalf("insurance: got %s, want 350", ins.funds["BTC_USDT"])
	}
}

func TestBindReferrer(t *testing.T) {
	rs := newMockReferrerStore()
	eng := NewEngine(rs, nil, nil, DefaultConfig)

	               
	if err := eng.BindReferrer("alice", "bob"); err != nil {
		t.Fatal(err)
	}

	                           
	if err := eng.BindReferrer("charlie", "charlie"); err != ErrSelfReferral {
		t.Fatalf("want ErrSelfReferral, got %v", err)
	}

	                     
	if err := eng.BindReferrer("alice", "charlie"); err != ErrAlreadyBound {
		t.Fatalf("want ErrAlreadyBound, got %v", err)
	}
}

func TestCalcAndDistributeFee_ZeroNotional(t *testing.T) {
	eng := NewEngine(newMockReferrerStore(), newMockBalance(), newMockInsurance(), DefaultConfig)
	result, err := eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", bi(0))
	if err != nil {
		t.Fatal(err)
	}
	if result != nil {
		t.Fatal("expected nil result for zero notional")
	}
}

func TestCalcAndDistributeFee_NilNotional(t *testing.T) {
	eng := NewEngine(newMockReferrerStore(), newMockBalance(), newMockInsurance(), DefaultConfig)
	result, err := eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result != nil {
		t.Fatal("expected nil result for nil notional")
	}
}

func TestCalcAndDistributeFee_NegativeNotional(t *testing.T) {
	eng := NewEngine(newMockReferrerStore(), newMockBalance(), newMockInsurance(), DefaultConfig)
	result, err := eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", bi(-100))
	if err != nil {
		t.Fatal(err)
	}
	if result != nil {
		t.Fatal("expected nil result for negative notional")
	}
}

func TestCalcAndDistributeFee_ZeroFeeRate(t *testing.T) {
	cfg := Config{TradingFeeRate: 0, ReferrerRebateRate: 2000, RefereeDiscountRate: 1000}
	eng := NewEngine(newMockReferrerStore(), newMockBalance(), newMockInsurance(), cfg)
	result, err := eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", bi(1_000_000))
	if err != nil {
		t.Fatal(err)
	}
	if result != nil {
		t.Fatal("expected nil result for zero fee rate")
	}
}

                                                                                              
func TestCalcAndDistributeFee_TinyNotionalTruncatesToZero(t *testing.T) {
	ba := newMockBalance()
	ba.Set("alice", "USDT", bi(1_000_000))
	eng := NewEngine(newMockReferrerStore(), ba, newMockInsurance(), DefaultConfig)
	result, err := eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", bi(100))
	if err != nil {
		t.Fatal(err)
	}
	if result != nil {
		t.Fatal("expected nil for tiny notional where fee rounds to 0")
	}
}

                                                         
func TestCalcAndDistributeFee_MinimalNonZeroFee(t *testing.T) {
	ba := newMockBalance()
	ba.Set("alice", "USDT", bi(1_000_000))
	eng := NewEngine(newMockReferrerStore(), ba, newMockInsurance(), DefaultConfig)
	result, err := eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", bi(2000))
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if result.FullFee.Cmp(bi(1)) != 0 {
		t.Fatalf("fullFee: got %s, want 1", result.FullFee)
	}
}

                           
func TestCalcAndDistributeFee_CustomHighFeeRate(t *testing.T) {
	cfg := Config{TradingFeeRate: 30, ReferrerRebateRate: 3000, RefereeDiscountRate: 500}
	rs := newMockReferrerStore()
	ba := newMockBalance()
	ins := newMockInsurance()
	ba.Set("alice", "USDT", bi(10_000_000))
	rs.SetReferrer("alice", "bob")

	eng := NewEngine(rs, ba, ins, cfg)
	                                             
	                                                                        
	                                       
	                                      
	result, err := eng.CalcAndDistributeFee("alice", "ETH_USDT", "USDT", bi(10_000_000))
	if err != nil {
		t.Fatal(err)
	}
	if result.FullFee.Cmp(bi(30_000)) != 0 {
		t.Fatalf("fullFee: got %s, want 30000", result.FullFee)
	}
	if result.ActualFee.Cmp(bi(28_500)) != 0 {
		t.Fatalf("actualFee: got %s, want 28500", result.ActualFee)
	}
	if result.ReferrerRebate.Cmp(bi(9_000)) != 0 {
		t.Fatalf("rebate: got %s, want 9000", result.ReferrerRebate)
	}
	if result.InsuranceAmount.Cmp(bi(19_500)) != 0 {
		t.Fatalf("insurance: got %s, want 19500", result.InsuranceAmount)
	}
	if result.Referrer != "bob" {
		t.Fatalf("referrer: got %s, want bob", result.Referrer)
	}
	                                         
	if ba.Get("alice", "USDT").Cmp(bi(9_971_500)) != 0 {
		t.Fatalf("alice balance: got %s, want 9971500", ba.Get("alice", "USDT"))
	}
	             
	if ba.Get("bob", "USDT").Cmp(bi(9_000)) != 0 {
		t.Fatalf("bob balance: got %s, want 9000", ba.Get("bob", "USDT"))
	}
	                    
	if ins.funds["ETH_USDT"].Cmp(bi(19_500)) != 0 {
		t.Fatalf("insurance: got %s, want 19500", ins.funds["ETH_USDT"])
	}
}

                                             
func TestCalcAndDistributeFee_MultipleTrades(t *testing.T) {
	ba := newMockBalance()
	ins := newMockInsurance()
	ba.Set("alice", "USDT", bi(10_000_000))

	eng := NewEngine(newMockReferrerStore(), ba, ins, DefaultConfig)

	for i := 0; i < 5; i++ {
		_, err := eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", bi(1_000_000))
		if err != nil {
			t.Fatal(err)
		}
	}
	                                                  
	if ins.funds["BTC_USDT"].Cmp(bi(2500)) != 0 {
		t.Fatalf("insurance after 5 trades: got %s, want 2500", ins.funds["BTC_USDT"])
	}
	                                        
	if ba.Get("alice", "USDT").Cmp(bi(9_997_500)) != 0 {
		t.Fatalf("alice balance: got %s, want 9997500", ba.Get("alice", "USDT"))
	}
}

                                                         
func TestCalcAndDistributeFee_MultipleTradesWithReferrer(t *testing.T) {
	rs := newMockReferrerStore()
	ba := newMockBalance()
	ins := newMockInsurance()
	ba.Set("alice", "USDT", bi(10_000_000))
	rs.SetReferrer("alice", "bob")

	eng := NewEngine(rs, ba, ins, DefaultConfig)
	for i := 0; i < 3; i++ {
		_, err := eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", bi(1_000_000))
		if err != nil {
			t.Fatal(err)
		}
	}
	                                                            
	                   
	if ba.Get("bob", "USDT").Cmp(bi(300)) != 0 {
		t.Fatalf("bob balance: got %s, want 300", ba.Get("bob", "USDT"))
	}
	                          
	if ins.funds["BTC_USDT"].Cmp(bi(1050)) != 0 {
		t.Fatalf("insurance: got %s, want 1050", ins.funds["BTC_USDT"])
	}
	                                        
	if ba.Get("alice", "USDT").Cmp(bi(9_998_650)) != 0 {
		t.Fatalf("alice balance: got %s, want 9998650", ba.Get("alice", "USDT"))
	}
}

                                       
func TestCalcAndDistributeFee_DifferentPairsSeparateInsurance(t *testing.T) {
	ba := newMockBalance()
	ins := newMockInsurance()
	ba.Set("alice", "USDT", bi(10_000_000))

	eng := NewEngine(newMockReferrerStore(), ba, ins, DefaultConfig)
	eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", bi(1_000_000))
	eng.CalcAndDistributeFee("alice", "ETH_USDT", "USDT", bi(2_000_000))

	                                
	if ins.funds["BTC_USDT"].Cmp(bi(500)) != 0 {
		t.Fatalf("BTC insurance: got %s, want 500", ins.funds["BTC_USDT"])
	}
	if ins.funds["ETH_USDT"].Cmp(bi(1000)) != 0 {
		t.Fatalf("ETH insurance: got %s, want 1000", ins.funds["ETH_USDT"])
	}
}

                                                                                                     
func TestCalcAndDistributeFee_FundConservation(t *testing.T) {
	rs := newMockReferrerStore()
	ba := newMockBalance()
	ins := newMockInsurance()
	ba.Set("alice", "USDT", bi(100_000_000))
	rs.SetReferrer("alice", "bob")

	eng := NewEngine(rs, ba, ins, DefaultConfig)

	                                          
	notionals := []int64{2000, 10000, 77777, 1_000_000, 123_456_789}
	for _, n := range notionals {
		result, err := eng.CalcAndDistributeFee("alice", "BTC_USDT", "USDT", bi(n))
		if err != nil {
			t.Fatalf("notional=%d: %v", n, err)
		}
		if result == nil {
			continue
		}
		                                          
		sum := new(big.Int).Add(result.ReferrerRebate, result.InsuranceAmount)
		if result.ActualFee.Cmp(sum) != 0 {
			t.Fatalf("notional=%d: conservation violated: actualFee=%s != rebate(%s)+insurance(%s)=%s",
				n, result.ActualFee, result.ReferrerRebate, result.InsuranceAmount, sum)
		}
	}
}

                     
func TestCalcAndDistributeFee_LargeNotional(t *testing.T) {
	ba := newMockBalance()
	ins := newMockInsurance()
	              
	largeBalance, _ := new(big.Int).SetString("1000000000000000000", 10)
	ba.Set("whale", "USDT", largeBalance)

	eng := NewEngine(newMockReferrerStore(), ba, ins, DefaultConfig)
	                                                    
	result, err := eng.CalcAndDistributeFee("whale", "BTC_USDT", "USDT", largeBalance)
	if err != nil {
		t.Fatal(err)
	}
	expectedFee, _ := new(big.Int).SetString("500000000000000", 10)        
	if result.FullFee.Cmp(expectedFee) != 0 {
		t.Fatalf("fullFee: got %s, want %s", result.FullFee, expectedFee)
	}
	if result.InsuranceAmount.Cmp(expectedFee) != 0 {
		t.Fatalf("insurance: got %s, want %s", result.InsuranceAmount, expectedFee)
	}
}

                                                                           
func TestCalcAndDistributeFee_ReferrerTradesNoSelfRebate(t *testing.T) {
	rs := newMockReferrerStore()
	ba := newMockBalance()
	ins := newMockInsurance()
	ba.Set("bob", "USDT", bi(1_000_000))

	                                                                
	rs.SetReferrer("alice", "bob")

	eng := NewEngine(rs, ba, ins, DefaultConfig)
	result, err := eng.CalcAndDistributeFee("bob", "BTC_USDT", "USDT", bi(1_000_000))
	if err != nil {
		t.Fatal(err)
	}
	                                                                        
	if result.Referrer != "" {
		t.Fatalf("bob should have no referrer, got %s", result.Referrer)
	}
	if result.ActualFee.Cmp(bi(500)) != 0 {
		t.Fatalf("actualFee: got %s, want 500", result.ActualFee)
	}
	if result.InsuranceAmount.Cmp(bi(500)) != 0 {
		t.Fatalf("insurance: got %s, want 500", result.InsuranceAmount)
	}
}

                                                               
func TestBindReferrer_Persistence(t *testing.T) {
	rs := newMockReferrerStore()
	eng := NewEngine(rs, nil, nil, DefaultConfig)

	eng.BindReferrer("alice", "bob")

	                     
	ref, exists, _ := rs.GetReferrer("alice")
	if !exists || ref != "bob" {
		t.Fatalf("expected bob, got %s (exists=%v)", ref, exists)
	}

	                                          
	_, exists2, _ := rs.GetReferrer("charlie")
	if exists2 {
		t.Fatal("charlie should not have a referrer")
	}
}

                                             
func TestBindReferrer_MultipleUsersToSameReferrer(t *testing.T) {
	rs := newMockReferrerStore()
	eng := NewEngine(rs, nil, nil, DefaultConfig)

	if err := eng.BindReferrer("alice", "bob"); err != nil {
		t.Fatal(err)
	}
	if err := eng.BindReferrer("charlie", "bob"); err != nil {
		t.Fatal(err)
	}
	if err := eng.BindReferrer("dave", "bob"); err != nil {
		t.Fatal(err)
	}

	for _, user := range []string{"alice", "charlie", "dave"} {
		ref, exists, _ := rs.GetReferrer(user)
		if !exists || ref != "bob" {
			t.Fatalf("%s: expected referrer bob, got %s", user, ref)
		}
	}
}

                                                                              
func TestBindReferrer_CyclicChain(t *testing.T) {
	rs := newMockReferrerStore()
	eng := NewEngine(rs, nil, nil, DefaultConfig)

	                                                  
	if err := eng.BindReferrer("alice", "bob"); err != nil {
		t.Fatal(err)
	}
	                                                             
	if err := eng.BindReferrer("bob", "alice"); err != ErrCyclicReferral {
		t.Fatalf("want ErrCyclicReferral, got %v", err)
	}

	                                                                         
	if err := eng.BindReferrer("charlie", "bob"); err != nil {
		t.Fatal(err)
	}
	                                                                                                               
	                                                                                                                        
	if err := eng.BindReferrer("dave", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := eng.BindReferrer("bob", "dave"); err != ErrCyclicReferral {
		t.Fatalf("3-node cycle: want ErrCyclicReferral, got %v", err)
	}

	                                                                            
	if err := eng.BindReferrer("erin", "bob"); err != nil {
		t.Fatalf("legitimate bind should succeed, got %v", err)
	}
}

                                                
func TestBindReferrer_ChainDepthLimit(t *testing.T) {
	rs := newMockReferrerStore()
	eng := NewEngine(rs, nil, nil, DefaultConfig)

	                                                                                
	                                                      
	for i := 0; i < maxReferralChainDepth+1; i++ {
		rs.SetReferrer(userID(i), userID(i+1))
	}
	                                                                                                          
	if err := eng.BindReferrer("newcomer", userID(0)); err != ErrCyclicReferral {
		t.Fatalf("want ErrCyclicReferral for over-depth chain, got %v", err)
	}
}

func userID(i int) string {
	return "u" + string(rune('0'+i%10)) + string(rune('0'+(i/10)%10))
}

                                                                                     
func TestCalcAndDistributeFee_NoChainedRebate(t *testing.T) {
	rs := newMockReferrerStore()
	ba := newMockBalance()
	ins := newMockInsurance()
	ba.Set("charlie", "USDT", bi(1_000_000))

	                          
	rs.SetReferrer("bob", "alice")
	rs.SetReferrer("charlie", "bob")

	eng := NewEngine(rs, ba, ins, DefaultConfig)
	result, err := eng.CalcAndDistributeFee("charlie", "BTC_USDT", "USDT", bi(1_000_000))
	if err != nil {
		t.Fatal(err)
	}
	                                             
	if result.Referrer != "bob" {
		t.Fatalf("referrer: got %s, want bob", result.Referrer)
	}
	                   
	if ba.Get("bob", "USDT").Cmp(bi(100)) != 0 {
		t.Fatalf("bob balance: got %s, want 100", ba.Get("bob", "USDT"))
	}
	                              
	if ba.Get("alice", "USDT").Sign() != 0 {
		t.Fatalf("alice should get nothing, got %s", ba.Get("alice", "USDT"))
	}
}

type errReferrerStore struct{ err error }

func (e *errReferrerStore) GetReferrer(string) (string, bool, error) { return "", false, e.err }
func (e *errReferrerStore) SetReferrer(string, string) error         { return e.err }

type reasonedMockBalance struct {
	*mockBalance
	reasons []string
	failSub error
}

func (r *reasonedMockBalance) DeductBalanceWithReason(owner, token string, amount *big.Int, reason string) error {
	r.reasons = append(r.reasons, "deduct:"+owner+":"+reason)
	if r.failSub != nil {
		return r.failSub
	}
	return r.DeductBalance(owner, token, amount)
}

func (r *reasonedMockBalance) AddBalanceWithReason(owner, token string, amount *big.Int, reason string) error {
	r.reasons = append(r.reasons, "add:"+owner+":"+reason)
	return r.AddBalance(owner, token, amount)
}

func TestCalcAndDistributeFeeWithRole_MakerZeroFeeNoFallback(t *testing.T) {
	ba := newMockBalance()
	ba.Set("maker", "USDT", bi(1_000_000))
	eng := NewEngine(newMockReferrerStore(), ba, newMockInsurance(), DefaultConfig)
	res, err := eng.CalcAndDistributeFeeWithRole("maker", "BTC_USDT", "USDT", bi(1_000_000), RoleMaker)
	if err != nil || res != nil {
		t.Fatalf("expected nil result for zero MakerFeeRate, got res=%+v err=%v", res, err)
	}
	if ba.Get("maker", "USDT").Cmp(bi(1_000_000)) != 0 {
		t.Fatalf("maker balance mutated: %s", ba.Get("maker", "USDT"))
	}
}

func TestCalcAndDistributeTradeFee_SchemeBAndBoundaries(t *testing.T) {
	for _, hasRef := range []bool{false, true} {
		for _, hasMaker := range []bool{false, true} {
			rs := newMockReferrerStore()
			if hasRef {
				_ = rs.SetReferrer("taker", "ref")
			}
			maker := ""
			if hasMaker {
				maker = "maker"
			}
			var prevFull, prevActual, prevRef, prevMaker, prevIns *big.Int
			insByF := map[int64]int64{}
			notionals := []int64{0, 1, 1999, 2000, 3334, 4000, 6667, 8000, 10000, 12000, 16000, 19999, 20000, 30000, 32000, 40000, 1_000_000}
			for _, n := range notionals {
				ba := newMockBalance()
				ba.Set("taker", "USDT", bi(10_000_000))
				ins := newMockInsurance()
				eng := NewEngine(rs, ba, ins, DefaultConfig)
				res, err := eng.CalcAndDistributeTradeFee("taker", maker, "BTC_USDT", "USDT", bi(n))
				if err != nil {
					t.Fatalf("hasRef=%t hasMaker=%t n=%d err=%v", hasRef, hasMaker, n, err)
				}
				full, actual, refR, makerR, insA := bi(0), bi(0), bi(0), bi(0), bi(0)
				if res != nil {
					full, actual, refR, makerR, insA = res.FullFee, res.ActualFee, res.ReferrerRebate, res.MakerRebate, res.InsuranceAmount
				}
				                        
				sum := new(big.Int).Add(makerR, new(big.Int).Add(refR, insA))
				if actual.Cmp(sum) != 0 || actual.Sign() < 0 || makerR.Sign() < 0 || refR.Sign() < 0 || insA.Sign() < 0 {
					t.Fatalf("hasRef=%t hasMaker=%t n=%d conservation failed: actual=%s maker=%s ref=%s ins=%s", hasRef, hasMaker, n, actual, makerR, refR, insA)
				}
				                                                         
				if n == 3334 && hasRef && res != nil {
					t.Fatalf("notional=3334 with referrer must return nil, got %+v", res)
				}
				                        
				if prevFull != nil {
					if full.Cmp(prevFull) < 0 || actual.Cmp(prevActual) < 0 || refR.Cmp(prevRef) < 0 || makerR.Cmp(prevMaker) < 0 {
						t.Fatalf("direct terms decreased at n=%d", n)
					}
					if !hasRef || !hasMaker {
						if insA.Cmp(prevIns) < 0 {
							t.Fatalf("insurance decreased for unbound/nomaker at n=%d: %s -> %s", n, prevIns, insA)
						}
					} else if new(big.Int).Add(insA, bi(1)).Cmp(prevIns) < 0 {
						t.Fatalf("insurance drop > 1 at n=%d: %s -> %s", n, prevIns, insA)
					}
				}
				if hasRef && hasMaker && full.Int64() >= 0 {
					if insA.Int64() < full.Int64()/10 {
						t.Fatalf("insurance below floor(F/10) at F=%d: got %d", full.Int64(), insA.Int64())
					}
					if prev, ok := insByF[full.Int64()-10]; ok && insA.Int64() != prev+1 {
						t.Fatalf("periodicity violated at F=%d: got %d want %d", full.Int64(), insA.Int64(), prev+1)
					}
					insByF[full.Int64()] = insA.Int64()
				}
				prevFull, prevActual, prevRef, prevMaker, prevIns = full, actual, refR, makerR, insA
			}
		}
	}

	                                             
	                                              
	ba := newMockBalance()
	ba.Set("taker", "USDT", bi(1_000_000))
	ins := newMockInsurance()
	res, err := NewEngine(newMockReferrerStore(), ba, ins, DefaultConfig).CalcAndDistributeTradeFee("taker", "maker", "BTC_USDT", "USDT", bi(1_000_000))
	if err != nil || res.ActualFee.Cmp(bi(500)) != 0 || res.MakerRebate.Cmp(bi(300)) != 0 || res.InsuranceAmount.Cmp(bi(200)) != 0 {
		t.Fatalf("no-ref split mismatch: %+v err=%v", res, err)
	}
	                                                      
	rs := newMockReferrerStore()
	_ = rs.SetReferrer("taker", "ref")
	rba := &reasonedMockBalance{mockBalance: newMockBalance()}
	rba.Set("taker", "USDT", bi(1_000_000))
	ins = newMockInsurance()
	res, err = NewEngine(rs, rba, ins, DefaultConfig).CalcAndDistributeTradeFee("taker", "maker", "BTC_USDT", "USDT", bi(1_000_000))
	if err != nil || res.ActualFee.Cmp(bi(450)) != 0 || res.MakerRebate.Cmp(bi(300)) != 0 || res.ReferrerRebate.Cmp(bi(100)) != 0 || res.InsuranceAmount.Cmp(bi(50)) != 0 {
		t.Fatalf("with-ref split mismatch: %+v err=%v", res, err)
	}
	wantReasons := []string{"deduct:taker:" + ReasonTakerFee, "add:maker:" + ReasonMakerRebate, "add:ref:" + ReasonReferrerRebate}
	if len(rba.reasons) != len(wantReasons) {
		t.Fatalf("reasons=%v want=%v", rba.reasons, wantReasons)
	}
	for i := range wantReasons {
		if rba.reasons[i] != wantReasons[i] {
			t.Fatalf("reason[%d]=%s want=%s", i, rba.reasons[i], wantReasons[i])
		}
	}
}

func TestCalcAndDistributeTradeFee_SelfTradeCollusionAndErrors(t *testing.T) {
	                                                                                          
	rs := newMockReferrerStore()
	_ = rs.SetReferrer("attacker", "ref")
	ba := newMockBalance()
	ba.Set("attacker", "USDT", bi(1_000_000))
	ins := newMockInsurance()
	res, err := NewEngine(rs, ba, ins, DefaultConfig).CalcAndDistributeTradeFee("attacker", "attacker", "BTC_USDT", "USDT", bi(1_000_000))
	if err != nil || res == nil {
		t.Fatalf("self-trade failed: %v", err)
	}
	combined := new(big.Int).Add(ba.Get("attacker", "USDT"), ba.Get("ref", "USDT"))
	if combined.Cmp(bi(999_950)) != 0 || ins.funds["BTC_USDT"].Cmp(bi(50)) != 0 {
		t.Fatalf("collusion net=%s ins=%s", combined, ins.funds["BTC_USDT"])
	}

	                                       
	boom := errors.New("state read error")
	if _, err := NewEngine(&errReferrerStore{err: boom}, ba, ins, DefaultConfig).CalcAndDistributeTradeFee("taker", "maker", "BTC_USDT", "USDT", bi(1_000_000)); !errors.Is(err, boom) {
		t.Fatalf("expected GetReferrer error, got %v", err)
	}
	if err := NewEngine(&errReferrerStore{err: boom}, ba, ins, DefaultConfig).BindReferrer("a", "b"); !errors.Is(err, boom) {
		t.Fatalf("expected BindReferrer GetReferrer error, got %v", err)
	}

	                                                                   
	badCfg := DefaultConfig
	badCfg.MakerRebateRate = 4                                             
	if err := badCfg.Validate(); err == nil {
		t.Fatal("expected bad config error")
	}
	if _, err := NewEngine(rs, ba, ins, badCfg).CalcAndDistributeTradeFee("attacker", "maker", "BTC_USDT", "USDT", bi(1_000_000)); err == nil {
		t.Fatal("expected trade fee error for invalid config")
	}
}
