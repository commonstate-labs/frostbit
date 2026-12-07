package main

import (
	"encoding/json"
	"strings"
	"testing"

	"dex/pb"
	"dex/utils"
)

func TestConvertAccountToInfoBLS12381ObservationFields(t *testing.T) {
	km := utils.NewKeyManager()
	if err := km.InitKey("000000000000000000000000000000000000000000000000000000000000000c"); err != nil {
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
			name: "invalid_short_bls12381",
			keysMap: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         []byte{0x01, 0x02},
			},
			wantComplete: false, wantReady: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			acct := &pb.Account{
				Address:       km.GetAddress(),
				RewardAddress: km.GetAddress(),
				IsMiner:       true,
				Ip:            "203.0.113.77:6000",
				PublicKeys:    &pb.PublicKeys{Keys: tc.keysMap},
			}
			info := convertAccountToInfo(acct, nil, nil, nil, nil)
			if info.MinerIdentityComplete != tc.wantComplete || info.BLS12381Ready != tc.wantReady {
				t.Fatalf("info=(complete=%v ready=%v) want=(%v,%v)",
					info.MinerIdentityComplete, info.BLS12381Ready, tc.wantComplete, tc.wantReady)
			}
			raw, err := json.Marshal(info)
			if err != nil {
				t.Fatal(err)
			}
			wantToken := `"bls12381_ready":false`
			if tc.wantReady {
				wantToken = `"bls12381_ready":true`
			}
			if !strings.Contains(string(raw), wantToken) {
				t.Fatalf("JSON=%s missing %s", raw, wantToken)
			}
		})
	}
}
