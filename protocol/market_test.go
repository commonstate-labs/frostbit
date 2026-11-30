package protocol

import (
	"testing"

	"dex/assetid"
)

func TestMarketIdentityRoundTripWithCanonicalAssetIDs(t *testing.T) {
	base := assetid.FB
	quote := assetid.BASEUSDC
	pair := base + "_" + quote
	encoded, err := EncodeMarketIdentity(base, quote)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := DecodeMarketIdentity(pair, encoded)
	if err != nil {
		t.Fatal(err)
	}
	if identity.BaseToken != base || identity.QuoteToken != quote || identity.Pair != pair {
		t.Fatalf("identity mismatch: %+v", identity)
	}
}

func TestMarketIdentityRejectsMismatchedPair(t *testing.T) {
	encoded, err := EncodeMarketIdentity(assetid.FB, assetid.BASEUSDC)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeMarketIdentity(assetid.FB+"_"+assetid.ETHUSDC, encoded); err == nil {
		t.Fatal("mismatched pair was accepted")
	}
}
