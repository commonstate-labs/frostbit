package handlers

import (
	"dex/assetid"
	"dex/keys"
	"dex/pb"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestMarketOrientationReadsOnlyTwoExactAssets(t *testing.T) {
	const btc = assetid.BTC
	const dai = assetid.ETHDAI
	rows := make(map[string][]byte, 2)
	for _, asset := range []*pb.Token{
		{Address: btc, Type: pb.TokenType_TOKEN_BRIDGED, Metadata: &pb.TokenMetadata{Decimals: proto.Uint32(8)}},
		{Address: dai, Type: pb.TokenType_TOKEN_BRIDGED, Metadata: &pb.TokenMetadata{Decimals: proto.Uint32(18)}},
	} {
		data, err := proto.Marshal(asset)
		if err != nil {
			t.Fatal(err)
		}
		rows[keys.KeyToken(asset.Address)] = data
	}
	for _, selection := range [][2]string{{btc, dai}, {dai, btc}} {
		calls := 0
		query := url.Values{"asset_a": {selection[0]}, "asset_b": {selection[1]}}
		w := httptest.NewRecorder()
		handleMarketOrientation(w, httptest.NewRequest(http.MethodGet, "/market/orientation?"+query.Encode(), nil), func(batch []string) (map[string][]byte, error) {
			calls++
			if expected := []string{keys.KeyToken(selection[0]), keys.KeyToken(selection[1])}; !reflect.DeepEqual(batch, expected) {
				t.Fatalf("batch = %v, want %v", batch, expected)
			}
			return rows, nil
		})
		if calls != 1 || w.Code != http.StatusOK {
			t.Fatalf("batch calls=%d status=%d body=%s", calls, w.Code, w.Body.String())
		}
		var response marketOrientationResponse
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Pair != btc+"_"+dai || response.BaseToken != btc || response.QuoteToken != dai || len(response.Tokens) != 2 ||
			response.Tokens[0].Address != btc || response.Tokens[1].Address != dai || response.Tokens[1].Metadata.GetDecimals() != 18 {
			t.Fatalf("unexpected orientation for %v: %+v", selection, response)
		}
	}
}

func TestMarketOrientationRejectsInvalidOrUnknownAssets(t *testing.T) {
	for _, query := range []string{"asset_a=A&asset_b=A", "asset_a=A&asset_a=B&asset_b=C", "asset_a=A&asset_b=B&unexpected=1"} {
		w := httptest.NewRecorder()
		handleMarketOrientation(w, httptest.NewRequest(http.MethodGet, "/market/orientation?"+query, nil), func([]string) (map[string][]byte, error) {
			t.Fatal("invalid market query reached the state store")
			return nil, nil
		})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("query=%q status=%d body=%s", query, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	handleMarketOrientation(w, httptest.NewRequest(http.MethodGet, "/market/orientation?asset_a=A&asset_b=B", nil), func([]string) (map[string][]byte, error) {
		return nil, nil
	})
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown assets status=%d body=%s", w.Code, w.Body.String())
	}
}
