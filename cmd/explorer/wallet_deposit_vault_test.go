package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dex/pb"
	"github.com/btcsuite/btcd/btcutil/base58"
)

func TestAccountDepositAddressRequiresBoundVault(t *testing.T) {
	chains := []struct {
		name            string
		externalChainID uint64
		vault           string
	}{
		{"ETH", 1, "0x2222222222222222222222222222222222222222"},
		{"TRX", 728126428, base58.CheckEncode(bytes.Repeat([]byte{0x22}, 20), 0x41)},
	}
	for _, chain := range chains {
		for _, mode := range []string{"configured", "no_domain", "missing_vault", "disabled", "wrong_dex", "unknown_protocol"} {
			t.Run(chain.name+"/"+mode, func(t *testing.T) {
				cfg := &pb.FrostVaultConfig{
					VaultRefs: []string{chain.vault}, EvmChainId: chain.externalChainID,
					DepositProtocol: 2, DepositDexChainId: 51015,
				}
				switch mode {
				case "no_domain":
					cfg.DepositDexChainId = 0
				case "missing_vault":
					cfg.VaultRefs = nil
				case "disabled":
					cfg.DepositProtocol, cfg.DepositDexChainId = 0, 0
				case "wrong_dex":
					cfg.DepositDexChainId = 1
				case "unknown_protocol":
					cfg.DepositProtocol = 3
				}
				srv := newFrostWithdrawV2TestServer([]string{"node.example:443"}, func(req *http.Request) (*http.Response, error) {
					switch req.URL.Path {
					case "/frost/vault/group_pubkey":
						if req.URL.Query().Get("vault_id") != "0" {
							return nil, fmt.Errorf("no more vaults")
						}
						return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.GetVaultGroupPubKeyResponse{Status: "ACTIVE", GroupPubkey: "0211"})
					case "/frost/vault/config":
						return frostWithdrawV2ProtoResponse(req, http.StatusOK, cfg)
					default:
						return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
					}
				})
				srv.chainID = 51015
				response := httptest.NewRecorder()
				srv.depositAddressContract(context.Background(), response, &depositAddressRequest{Node: "node-0", Chain: chain.name})
				var body depositAddressResponse
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body.DepositAddress != "" {
					t.Fatalf("exposed unsafe plain-transfer deposit address: %s", body.DepositAddress)
				}
				if mode == "configured" {
					if body.Error != "" || body.VaultAddress != cfg.VaultRefs[0] || body.DexChainID != "51015" || body.DepositVersion != 2 {
						t.Fatalf("unexpected response: %+v", body)
					}
				} else if !strings.Contains(body.Error, "do not transfer directly to the vault") || body.VaultAddress != "" || body.ScriptPubkey != "" || body.VaultPubkey != "" || body.DepositVersion != 0 {
					t.Fatalf("configuration did not fail closed: %+v", body)
				}
			})
		}
	}
}

func TestAccountDepositAddressDualProtocolRoutingAndFailClosed(t *testing.T) {
	ethV3 := "0x2222222222222222222222222222222222222222"
	ethV4 := "0x4444444444444444444444444444444444444444"
	trxV3 := base58.CheckEncode(bytes.Repeat([]byte{0x22}, 20), 0x41)
	trxV4 := base58.CheckEncode(bytes.Repeat([]byte{0x44}, 20), 0x41)

	type vaultStateStub struct {
		status string
		pubkey string
	}
	cases := []struct {
		name         string
		chain        string
		chainID      uint64
		cfg          *pb.FrostVaultConfig
		vaults       map[string]vaultStateStub
		wantVaultID  uint32
		wantAddr     string
		wantProtocol uint32
		wantErrSub   string
	}{
		{
			name: "legacy_single_v3_compat", chain: "ETH", chainID: 1,
			cfg: &pb.FrostVaultConfig{
				Chain: "eth", VaultCount: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				AuthorityProtocol: 3, VaultRefs: []string{ethV3}, EvmChainId: 1,
				DepositProtocol: 2, DepositDexChainId: 51025,
			},
			vaults:       map[string]vaultStateStub{"0": {status: "ACTIVE", pubkey: "0211"}},
			wantVaultID:  0,
			wantAddr:     ethV3,
			wantProtocol: 3,
		},
		{
			name: "dual_v3_grace_v4_open_routes_to_v4_eth", chain: "ETH", chainID: 1,
			cfg: &pb.FrostVaultConfig{
				Chain: "eth", VaultCount: 2, EvmChainId: 1, DepositProtocol: 2, DepositDexChainId: 51025,
				VaultRefs: []string{ethV3, ethV4},
				VaultSpecs: []*pb.FrostVaultSpec{
					{VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: 3, VaultRef: ethV3, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY, DepositCutoffHeight: 5000},
					{VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: 4, VaultRef: ethV4, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN},
				},
			},
			vaults: map[string]vaultStateStub{
				"0": {status: "ACTIVE", pubkey: "0211"},
				"1": {status: "ACTIVE", pubkey: "0244"},
			},
			wantVaultID:  1,
			wantAddr:     ethV4,
			wantProtocol: 4,
		},
		{
			name: "dual_v3_closed_draining_v4_open_routes_to_v4_trx", chain: "TRX", chainID: 728126428,
			cfg: &pb.FrostVaultConfig{
				Chain: "trx", VaultCount: 2, EvmChainId: 728126428, DepositProtocol: 2, DepositDexChainId: 51025,
				VaultSpecs: []*pb.FrostVaultSpec{
					{VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: 3, VaultRef: trxV3, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED},
					{VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: 4, VaultRef: trxV4, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN},
				},
			},
			vaults: map[string]vaultStateStub{
				"0": {status: "DRAINING_OUT", pubkey: "0211"},
				"1": {status: "ACTIVE", pubkey: "0244"},
			},
			wantVaultID:  1,
			wantAddr:     trxV4,
			wantProtocol: 4,
		},
		{
			name: "dual_both_open_prefers_v4", chain: "ETH", chainID: 1,
			cfg: &pb.FrostVaultConfig{
				Chain: "eth", VaultCount: 2, EvmChainId: 1, DepositProtocol: 2, DepositDexChainId: 51025,
				VaultSpecs: []*pb.FrostVaultSpec{
					{VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: 3, VaultRef: ethV3, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN},
					{VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: 4, VaultRef: ethV4, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN},
				},
			},
			vaults: map[string]vaultStateStub{
				"0": {status: "ACTIVE", pubkey: "0211"},
				"1": {status: "ACTIVE", pubkey: "0244"},
			},
			wantVaultID:  1,
			wantAddr:     ethV4,
			wantProtocol: 4,
		},
		{
			name: "v4_key_ready_not_active_v3_grace_fail_closed", chain: "ETH", chainID: 1,
			cfg: &pb.FrostVaultConfig{
				Chain: "eth", VaultCount: 2, EvmChainId: 1, DepositProtocol: 2, DepositDexChainId: 51025,
				VaultSpecs: []*pb.FrostVaultSpec{
					{VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: 3, VaultRef: ethV3, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY},
					{VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: 4, VaultRef: ethV4, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN},
				},
			},
			vaults: map[string]vaultStateStub{
				"0": {status: "ACTIVE", pubkey: "0211"},
				"1": {status: "KEY_READY", pubkey: "0244"},
			},
			wantErrSub: "no active vault with OPEN deposit policy",
		},
		{
			name: "all_vaults_closed_or_grace_fail_closed", chain: "ETH", chainID: 1,
			cfg: &pb.FrostVaultConfig{
				Chain: "eth", VaultCount: 2, EvmChainId: 1, DepositProtocol: 2, DepositDexChainId: 51025,
				VaultSpecs: []*pb.FrostVaultSpec{
					{VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: 3, VaultRef: ethV3, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED},
					{VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: 4, VaultRef: ethV4, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY},
				},
			},
			vaults: map[string]vaultStateStub{
				"0": {status: "ACTIVE", pubkey: "0211"},
				"1": {status: "ACTIVE", pubkey: "0244"},
			},
			wantErrSub: "no active vault with OPEN deposit policy",
		},
		{
			name: "v4_open_but_draining_fail_closed", chain: "ETH", chainID: 1,
			cfg: &pb.FrostVaultConfig{
				Chain: "eth", VaultCount: 1, EvmChainId: 1, DepositProtocol: 2, DepositDexChainId: 51025,
				VaultSpecs: []*pb.FrostVaultSpec{
					{VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: 4, VaultRef: ethV4, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN},
				},
			},
			vaults: map[string]vaultStateStub{
				"0": {status: "DRAINING_OUT", pubkey: "0244"},
			},
			wantErrSub: "no active vault found",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configReads := 0
			srv := newFrostWithdrawV2TestServer([]string{"node.example:443"}, func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/frost/vault/group_pubkey":
					v, ok := tc.vaults[req.URL.Query().Get("vault_id")]
					if !ok {
						return nil, fmt.Errorf("no more vaults")
					}
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.GetVaultGroupPubKeyResponse{Status: v.status, GroupPubkey: v.pubkey})
				case "/frost/vault/config":
					configReads++
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, tc.cfg)
				default:
					return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
				}
			})
			srv.chainID = 51025
			recorder := httptest.NewRecorder()
			srv.depositAddressContract(context.Background(), recorder, &depositAddressRequest{Node: "node-0", Chain: tc.chain})
			var body depositAddressResponse
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if tc.wantErrSub != "" {
				if !strings.Contains(body.Error, tc.wantErrSub) || body.VaultAddress != "" || body.VaultPubkey != "" || body.DepositVersion != 0 {
					t.Fatalf("did not fail closed: %+v", body)
				}
				return
			}
			if body.Error != "" || body.VaultID != tc.wantVaultID || body.VaultAddress != tc.wantAddr || body.AuthorityProtocol != tc.wantProtocol || body.DepositVersion != 2 || body.EVMChainID != tc.chainID {
				t.Fatalf("unexpected selection: %+v", body)
			}
			if configReads != 1 {
				t.Fatalf("config reads=%d want 1", configReads)
			}
		})
	}
}
