package minerlifecycle

import (
	"encoding/json"
	"strings"
	"testing"

	"dex/assetid"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/utils"
)

func TestMinerIdentityCompleteAndBLS12381Ready(t *testing.T) {
	km := utils.NewKeyManager()
	if err := km.InitKey("000000000000000000000000000000000000000000000000000000000000000b"); err != nil {
		t.Fatal(err)
	}
	bnPub, err := km.BLSPublicKeyBytes()
	if err != nil {
		t.Fatal(err)
	}
	bls12381Pub := km.GetBLS12381PublicKeyBytes()

	cases := []struct {
		name         string
		keysMap      map[int32][]byte
		wantComplete bool
		wantReady    bool
	}{
		{
			name: "bn256_only",
			keysMap: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2):        bnPub,
			},
			wantComplete: true, wantReady: false,
		},
		{
			name: "dual_key",
			keysMap: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2):        bnPub,
				int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         bls12381Pub,
			},
			wantComplete: true, wantReady: true,
		},
		{
			name: "bls12381_only",
			keysMap: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         bls12381Pub,
			},
			wantComplete: true, wantReady: true,
		},
		{
			name: "short_bls12381_rejected",
			keysMap: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         []byte{1, 2, 3},
			},
			wantComplete: false, wantReady: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t, true)
			s.values[keys.KeyAccount(testAddress)] = packed(t, &pb.Account{
				Address:       testAddress,
				RewardAddress: testAddress,
				IsMiner:       true,
				Index:         1,
				Nonce:         4,
				Ip:            "203.0.113.50:6000",
				PublicKeys:    &pb.PublicKeys{Keys: tc.keysMap},
			})
			var svc Service
			got := svc.Read(s, testAddress, "", Options{ChainID: 51025})
			if !got.Consistent {
				t.Fatalf("status not consistent: %+v", got)
			}
			if got.Account.MinerIdentityComplete != tc.wantComplete || got.Account.BLS12381Ready != tc.wantReady {
				t.Fatalf("account=(complete=%v ready=%v) want=(%v,%v)",
					got.Account.MinerIdentityComplete, got.Account.BLS12381Ready, tc.wantComplete, tc.wantReady)
			}
			rawJSON, err := json.Marshal(got.Account)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(rawJSON), `"bls12381_ready":`) {
				t.Fatalf("JSON missing bls12381_ready field: %s", rawJSON)
			}

			                                                     
			seedGlobal(t, s, 1, 0)
			listRes := svc.List(s, ListOptions{Options: Options{ChainID: 51025}, State: "active", Limit: 10})
			if !listRes.Consistent || len(listRes.Items) != 1 || listRes.Items[0].BLS12381Ready != tc.wantReady {
				t.Fatalf("list result mismatch: %+v want ready=%v", listRes, tc.wantReady)
			}
		})
	}

	                                                                              
	s := &testStore{height: 10, root: 1, values: map[string][]byte{}}
	s.values[keys.KeyAccount(otherAddress)] = packed(t, &pb.Account{Address: otherAddress})
	s.values[keys.KeyBalance(otherAddress, assetid.FB)] = packed(t, &pb.TokenBalanceRecord{
		Address: otherAddress, Token: assetid.FB, Balance: &pb.TokenBalance{Balance: "100"},
	})
	rawLive, _ := json.Marshal(liveness.MinerInfo{Address: otherAddress, Index: 0, State: liveness.StateFrozen})
	s.values[keys.KeyLivenessMiner(0)] = rawLive
	var svc Service
	got := svc.Read(s, otherAddress, "", Options{ChainID: 51025})
	if !got.Consistent || got.Account.MinerIdentityComplete || got.Account.BLS12381Ready {
		t.Fatalf("empty account unexpected status: %+v", got)
	}
}
