package vm

import (
	"fmt"
	"strings"
	"testing"

	"dex/assetid"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
)

func seedSpotMarketConfigForTest(t *testing.T, sv StateView, baseToken, quoteToken string) {
	t.Helper()
	encoded, err := protocol.EncodeMarketIdentity(baseToken, quoteToken)
	if err != nil {
		t.Fatal(err)
	}
	sv.Set(keys.KeySpotMarketConfig(baseToken+"_"+quoteToken), encoded)
}

                                                                             
                                                                 
func seedFutureOrderSpotMarketForTest(t *testing.T, sv StateView, pair string) {
	t.Helper()
	split := strings.LastIndexByte(pair, '_')
	if split <= 0 {
		t.Fatalf("invalid synthetic market pair %q", pair)
	}
	base, quote := pair[:split], pair[split+1:]
	putTestToken(t, sv, &pb.Token{Address: base})
	putTestToken(t, sv, &pb.Token{Address: quote})
	seedSpotMarketConfigForTest(t, sv, base, quote)
}

func TestFutureMarketConfigPreservesCanonicalQuoteAssetID(t *testing.T) {
	sv := newMemStateView()
	baseToken := assetid.FB
	quoteToken := assetid.BASEUSDC
	pair := baseToken + "_" + quoteToken
	putTestToken(t, sv, &pb.Token{Address: baseToken})
	putTestToken(t, sv, &pb.Token{Address: quoteToken})

	market, registration, err := prepareSpotMarket(sv, baseToken, quoteToken)
	if err != nil {
		t.Fatal(err)
	}
	sv.Set(keys.KeySpotMarketConfig(market.Pair), registration)
	if err := ensureFutureMarket(sv, pair, 10); err != nil {
		t.Fatal(err)
	}
	encoded, exists, err := sv.Get(keys.KeyFutureMarketConfig(pair))
	if err != nil || !exists {
		t.Fatalf("future market config missing: exists=%v err=%v", exists, err)
	}
	identity, err := protocol.DecodeMarketIdentity(pair, encoded)
	if err != nil {
		t.Fatal(err)
	}
	if identity.BaseToken != baseToken || identity.QuoteToken != quoteToken {
		t.Fatalf("persisted identity=%+v", identity)
	}
	cfg, err := newFutureEngine(sv, 10).GetMarketConfig(pair)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseToken != baseToken || cfg.QuoteToken != quoteToken {
		t.Fatalf("engine config=%+v", cfg)
	}
}

func TestRegisterSpotMarketRequiresBothAssetsInTokenRegistry(t *testing.T) {
	sv := newMemStateView()
	putTestToken(t, sv, &pb.Token{Address: "BASE"})

	if _, _, err := prepareSpotMarket(sv, "BASE", "QUOTE"); err == nil {
		t.Fatal("unregistered quote asset was accepted")
	}
	if _, exists, err := sv.Get(keys.KeySpotMarketConfig("BASE_QUOTE")); err != nil || exists {
		t.Fatalf("invalid market was persisted: exists=%v err=%v", exists, err)
	}

	putTestToken(t, sv, &pb.Token{Address: "QUOTE"})
	identity, registration, err := prepareSpotMarket(sv, "BASE", "QUOTE")
	if err != nil {
		t.Fatal(err)
	}
	if identity.BaseToken != "BASE" || identity.QuoteToken != "QUOTE" || len(registration) == 0 {
		t.Fatalf("identity=%+v", identity)
	}
}

                                                                              
func futureMarketFixture(t testing.TB, pair string) []byte {
	t.Helper()
	at := strings.LastIndexByte(pair, '_')
	if at < 1 {
		t.Fatalf("invalid fixture market %q", pair)
	}
	raw, err := protocol.EncodeMarketIdentity(pair[:at], pair[at+1:])
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func newFutureMarketTestView(t testing.TB, pairs ...string) StateView {
	t.Helper()
	sv := newMemStateView()
	for _, pair := range pairs {
		sv.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	}
	return sv
}

func TestMissingFutureMarketRequiresRegisteredIdentityWithoutScanning(t *testing.T) {
	pair := assetid.FB + "_" + assetid.BASEUSDC
	for _, data := range [][]byte{nil, {}, []byte(pair), []byte("invalid")} {
		reads := 0
		sv := NewStateView(func(key string) ([]byte, error) {
			reads++
			if key != keys.KeyFutureMarketConfig(pair) {
				t.Fatalf("unexpected point read %q", key)
			}
			return data, nil
		}, func(prefix string) (map[string][]byte, error) {
			t.Fatalf("unexpected market prefix scan %q", prefix)
			return nil, nil
		})
		if cfg, err := loadFutureMarketConfig(sv, pair); err == nil || cfg != nil || reads != 1 {
			t.Fatalf("future config %q: cfg=%v err=%v reads=%d", data, cfg, err, reads)
		}
	}
}

func TestAbsentMarketLookupIgnoresTokenRegistrySize(t *testing.T) {
	pair := assetid.FB + "_" + assetid.ETH
	for _, size := range []int{4095, 4096, 4097, 5000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			reads := 0
			sv := NewStateView(func(key string) ([]byte, error) {
				reads++
				if key != keys.KeyFutureMarketConfig(pair) && key != keys.KeySpotMarketConfig(pair) {
					t.Fatalf("unexpected point read %q", key)
				}
				return nil, nil
			}, func(prefix string) (map[string][]byte, error) {
				t.Fatalf("unexpected registry scan %q", prefix)
				return nil, nil
			})
			for i := 1; i <= size; i++ {
				id := fmt.Sprintf("0x%064x", i)
				sv.Set(keys.KeyToken(id), []byte{1})
			}
			if err := ensureFutureMarket(sv, pair, 1); err == nil {
				t.Fatal("registered a future without a spot market")
			}
			if _, err := loadFutureMarketConfig(sv, pair); err == nil {
				t.Fatal("loaded an unregistered future")
			}
			                                                             
			if reads > 3 || reads < 2 {
				t.Fatalf("unexpected config reads %d", reads)
			}
		})
	}
}
