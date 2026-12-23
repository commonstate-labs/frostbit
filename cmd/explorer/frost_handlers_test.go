package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/keys"
	"dex/pb"
)

func TestWitnessChallengeBatchPathIsBoundedToRequestPage(t *testing.T) {
	requests := make([]*pb.RechargeRequest, 0, 106)
	for i := 0; i < 105; i++ {
		requests = append(requests, &pb.RechargeRequest{ChallengeId: fmt.Sprintf("challenge-%03d", i)})
	}
	requests = append(requests, &pb.RechargeRequest{ChallengeId: "challenge-000"})
	path := witnessChallengeBatchPath(requests)
	req := httptest.NewRequest("GET", path, nil)
	ids := strings.Split(req.URL.Query().Get("challenge_ids"), ",")
	if len(ids) != 100 || ids[0] != "challenge-000" || ids[99] != "challenge-099" {
		t.Fatalf("ids=%d %q..%q", len(ids), ids[0], ids[len(ids)-1])
	}
}

func TestDeriveWithdrawDebugStatusLatestSelectVaultFailureOverridesSigning(t *testing.T) {
	logs := []*pb.FrostPlanningLog{
		{Step: "StartSigning", Status: "OK", Message: "Signing session old started", Timestamp: 1000},
		{Step: "SelectVault", Status: "FAILED", Message: "Failed to select vault: select vault failed: insufficient balance across ACTIVE vaults for btc/BTC need=2470 max_available=0 max_vault=0 active_count=1", Timestamp: 2000},
	}

	if status := deriveWithdrawDebugStatus("SIGNING", logs); status != "WAIT_VAULT_BALANCE" {
		t.Fatalf("status = %s want WAIT_VAULT_BALANCE", status)
	}
}

func TestResolveJobStatusLatestPlanningBlockerOverridesSigning(t *testing.T) {
	logs := []*pb.FrostPlanningLog{
		{Step: "StartSigning", Status: "OK", Message: "Signing session old started", Timestamp: 1000},
		{Step: "SelectVault", Status: "FAILED", Message: "Failed to select vault: select vault failed: insufficient balance across ACTIVE vaults for btc/BTC need=2470 max_available=0 max_vault=0 active_count=1", Timestamp: 2000},
	}
	status := resolveJobStatus(map[string]struct{}{"SIGNING": {}}, logs)
	if status != "WAIT_VAULT_BALANCE" {
		t.Fatalf("status = %s want WAIT_VAULT_BALANCE", status)
	}
}

func TestDeriveWithdrawDebugStatusSigningLogStillWins(t *testing.T) {
	logs := []*pb.FrostPlanningLog{
		{Step: "SelectVault", Status: "FAILED", Message: "Failed to select vault: no active vault", Timestamp: 1000},
		{Step: "StartSigning", Status: "OK", Message: "Signing session new started", Timestamp: 2000},
	}

	if status := deriveWithdrawDebugStatus("SIGNING", logs); status != "SIGNING" {
		t.Fatalf("status = %s want SIGNING", status)
	}
}

func TestWithdrawVaultIDForExplorerKeepsZeroWhenAssigned(t *testing.T) {
	vaultID := withdrawVaultIDForExplorer(&pb.FrostWithdrawState{Status: "SIGNED", VaultId: 0})
	if vaultID == nil || *vaultID != 0 {
		t.Fatalf("vaultID = %v want pointer to 0", vaultID)
	}
}

func TestWithdrawVaultIDForExplorerOmitsQueuedAuto(t *testing.T) {
	if vaultID := withdrawVaultIDForExplorer(&pb.FrostWithdrawState{Status: "QUEUED", VaultId: 0}); vaultID != nil {
		t.Fatalf("vaultID = %v want nil", *vaultID)
	}
}

func TestCancelledWithdrawIsCompletedWithoutSyntheticJob(t *testing.T) {
	snapshot := buildFrostWithdrawMonitorSnapshot("revision", []*pb.FrostWithdrawState{{
		WithdrawId: "withdraw-cancelled", Requester: "0x1111111111111111111111111111111111111111", Chain: "btc", Asset: "BTC", Amount: "10000", Status: "CANCELLED", RequestHeight: 42,
	}})
	if len(snapshot.Pending) != 0 || len(snapshot.Jobs) != 0 || len(snapshot.UnassignedTasks) != 0 {
		t.Fatalf("cancelled withdrawal leaked into active monitor: pending=%d jobs=%d tasks=%d", len(snapshot.Pending), len(snapshot.Jobs), len(snapshot.UnassignedTasks))
	}
	if len(snapshot.Completed) != 1 || snapshot.Completed[0].Status != "CANCELLED" || snapshot.Completed[0].DerivedStatus != "CANCELLED" {
		t.Fatalf("completed=%+v", snapshot.Completed)
	}
	if snapshot.Completed[0].Requester != "0x1111111111111111111111111111111111111111" {
		t.Fatalf("requester=%q want 0x1111111111111111111111111111111111111111", snapshot.Completed[0].Requester)
	}
}

func TestBuildFrostWithdrawAvailabilityPausesChainWideHandover(t *testing.T) {
	response := buildFrostWithdrawAvailability(100, 5, []*pb.VaultTransitionState{{
		Chain: "trx", VaultId: 0, EpochId: 2, TriggerHeight: 100,
		DkgStatus: "SHARING", DkgDisputeDeadline: 140, Lifecycle: "DRAINING",
	}}, []*pb.FrostVaultState{{
		Chain: "trx", VaultId: 0, KeyEpoch: 1, Status: "ACTIVE",
	}})
	if len(response.Chains) != 1 {
		t.Fatalf("chains=%+v", response.Chains)
	}
	got := response.Chains[0]
	if got.Status != "ROTATING" || got.WithdrawEnabled || got.Phase != "SHARING" {
		t.Fatalf("availability=%+v", got)
	}
	if got.EstimatedResumeHeight != 140 || got.RemainingBlocks != 40 || got.EstimatedSeconds != 200 {
		t.Fatalf("estimate=%+v", got)
	}
}

func TestBuildFrostWithdrawAvailabilityKeepsAlternateVaultAvailable(t *testing.T) {
	response := buildFrostWithdrawAvailability(99, 5, []*pb.VaultTransitionState{{
		Chain: "trx", VaultId: 0, EpochId: 2, TriggerHeight: 100,
		DkgStatus: "NOT_STARTED", DkgDisputeDeadline: 140, Lifecycle: "DRAINING",
	}}, []*pb.FrostVaultState{
		{Chain: "trx", VaultId: 0, KeyEpoch: 1, Status: "ACTIVE"},
		{Chain: "trx", VaultId: 1, KeyEpoch: 4, Status: "ACTIVE"},
	})
	got := response.Chains[0]
	if got.Status != "PLANNED" || !got.WithdrawEnabled || got.Reason != "alternate_active_vault_available" {
		t.Fatalf("availability=%+v", got)
	}
}

func TestBuildFrostWithdrawAvailabilityRestoresCompletedHandover(t *testing.T) {
	response := buildFrostWithdrawAvailability(150, 5, []*pb.VaultTransitionState{{
		Chain: "trx", VaultId: 0, EpochId: 2, DkgStatus: "KEY_READY",
		Lifecycle: "ACTIVE", MigrationStatus: "SIGNED",
	}}, []*pb.FrostVaultState{{
		Chain: "trx", VaultId: 0, KeyEpoch: 2, Status: "ACTIVE",
	}})
	got := response.Chains[0]
	if got.Status != "AVAILABLE" || !got.WithdrawEnabled {
		t.Fatalf("availability=%+v", got)
	}
}

func TestHandleFrostDKGSessionsExposesHandoverDiagnostics(t *testing.T) {
	const node = "node.example:443"
	srv := newFrostWithdrawV2TestServer([]string{node}, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/frost/dkg/list":
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.VaultTransitionStateList{States: []*pb.VaultTransitionState{{
				Chain: "btc", VaultId: 0, EpochId: 2, DkgSessionId: "btc_0_2_3",
				DkgStatus: "KEY_READY", DkgAttempt: 3, DkgDisqualifiedMembers: []string{"miner-bad"},
				Lifecycle: "DRAINING", MigrationStatus: "INTENT_BLOCKED", MigrationError: "missing vault config",
			}}})
		case "/heightquery":
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.HeightResponse{LastAcceptedHeight: 321})
		case "/frost/vault/list":
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultStateList{})
		case "/frost/vault/funds":
			body := `{"funds":[]}`
			return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(len(body)), Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		default:
			t.Fatalf("unexpected node path %q", req.URL.Path)
			return nil, nil
		}
	})

	recorder := httptest.NewRecorder()
	srv.handleFrostDKGSessions(recorder, httptest.NewRequest(http.MethodGet, "/api/frost/dkg/list?node="+node, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var items []DKGSessionItem
	if err := json.Unmarshal(recorder.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items=%d want 1", len(items))
	}
	item := items[0]
	if item.DkgAttempt != 3 || len(item.DkgDisqualified) != 1 || item.CurrentHeight != 321 || item.EstimatedBlockSecs == 0 {
		t.Fatalf("missing DKG diagnostics: %+v", item)
	}
	if item.MigrationStatus != "INTENT_BLOCKED" || item.MigrationError != "missing vault config" {
		t.Fatalf("missing migration diagnostics: %+v", item)
	}
}

func TestParseExplorerVaultAvailableKey(t *testing.T) {
	key := keys.KeyFrostVaultAvailableBalance("btc", "BTC", 0)
	chain, asset, vaultID, ok := parseExplorerVaultAvailableKey(key, "")
	if !ok || chain != "btc" || asset != "BTC" || vaultID != 0 {
		t.Fatalf("parse = (%q,%q,%d,%v), want (btc,BTC,0,true)", chain, asset, vaultID, ok)
	}
}

func TestAugmentWithdrawPlanningLogsAddsSignedMilestones(t *testing.T) {
	logs := augmentWithdrawPlanningLogs(&pb.FrostWithdrawState{
		Status:     "SIGNED",
		VaultId:    0,
		JobId:      "job_1",
		SignedTxId: "signed_tx_1",
		PlanningLogs: []*pb.FrostPlanningLog{
			{Step: "SelectVault", Status: "FAILED", Message: "old blocker", Timestamp: 100},
		},
	})
	if len(logs) != 4 {
		t.Fatalf("len(logs) = %d want 4", len(logs))
	}
	if logs[1].Step != "Claim" || logs[2].Step != "StartSigning" || logs[3].Step != "Signing" {
		t.Fatalf("unexpected synthetic steps: %s, %s, %s", logs[1].Step, logs[2].Step, logs[3].Step)
	}
}

func TestParseVaultActivityPageClampsPageSize(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/frost/vault/activity?page=2&page_size=999", nil)
	page, pageSize, offset := parseVaultActivityPage(req)
	if page != 2 || pageSize != 50 || offset != 50 {
		t.Fatalf("page=%d pageSize=%d offset=%d, want 2/50/50", page, pageSize, offset)
	}
}

func TestParseVaultActivityPageClampsOffset(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/frost/vault/activity?page=999999&page_size=50", nil)
	_, pageSize, offset := parseVaultActivityPage(req)
	if pageSize != 50 || offset != maxExplorerVaultActivityOffset {
		t.Fatalf("pageSize=%d offset=%d, want 50/%d", pageSize, offset, maxExplorerVaultActivityOffset)
	}
}

func TestFrostWithdrawLogNodesHasBoundedFanout(t *testing.T) {
	defaults := make([]string, explorerMaxFrostMonitorNodes+8)
	for i := range defaults {
		defaults[i] = string(rune('a' + i))
	}
	srv := &server{defaultNodes: defaults}
	nodes := srv.frostWithdrawLogNodes("primary")
	if len(nodes) != explorerMaxFrostMonitorNodes {
		t.Fatalf("node count = %d, want %d", len(nodes), explorerMaxFrostMonitorNodes)
	}
	if nodes[0] != "primary" {
		t.Fatalf("first node = %q, want primary", nodes[0])
	}
}

func TestHandleFrostVaultsShowsConfiguredGenesisVaultWithoutDKGSession(t *testing.T) {
	const node = "node.example:443"
	const vaultRef = "0x74a56D510426fAd9Ad5a149f5AAFE65B0924f3CB"
	members := []string{"member-1", "member-2", "member-3", "member-4"}
	configReads := 0
	srv := newFrostWithdrawV2TestServer([]string{node}, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/frost/vault/list":
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultStateList{States: []*pb.FrostVaultState{{
				Chain:             "base",
				VaultId:           0,
				KeyEpoch:          1,
				GroupPubkey:       []byte{1, 2, 3, 4},
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				Status:            "ACTIVE",
				ActiveSinceHeight: 1,
				CommitteeMembers:  members,
			}}})
		case "/frost/vault/config":
			configReads++
			if req.URL.Query().Get("chain") != "base" {
				t.Fatalf("unexpected config chain %q", req.URL.Query().Get("chain"))
			}
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultConfig{
				Chain:             "base",
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				VaultCount:        1,
				CommitteeSize:     4,
				ThresholdRatio:    0.75,
				VaultRefs:         []string{vaultRef},
				EvmChainId:        8453,
				AuthorityProtocol: 3,
				GuardianPubkey:    []byte{5, 6, 7, 8},
			})
		case "/frost/vault/funds":
			body := `{"funds":[{"chain":"base","asset":"BASE.USDC","vault_id":0,"total_balance":"1000000","available_balance":"1000000"}]}`
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(body)),
				Header:        http.Header{"Content-Type": []string{"application/json"}},
				Body:          io.NopCloser(strings.NewReader(body)),
				Request:       req,
			}, nil
		default:
			t.Fatalf("unexpected node path %q", req.URL.Path)
			return nil, nil
		}
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/frost/vault/list?node="+node, nil)
	srv.handleFrostVaults(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var items []FrostVaultOverviewItem
	if err := json.Unmarshal(recorder.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items=%d want 1", len(items))
	}
	item := items[0]
	if item.Chain != "base" || item.Status != "ACTIVE" || item.KeyEpoch != 1 || item.VaultRef != vaultRef || item.ChainID != "8453" {
		t.Fatalf("unexpected vault overview: %+v", item)
	}
	if item.CommitteeThreshold != 3 || len(item.CommitteeMembers) != 4 {
		t.Fatalf("committee threshold/members=%d/%d want 3/4", item.CommitteeThreshold, len(item.CommitteeMembers))
	}
	if item.AuthorityProtocol != 3 || item.GuardianPubkey != "05060708" || item.GroupPubkey != "01020304" {
		t.Fatalf("unexpected dual custody authorities: %+v", item)
	}
	if configReads != 1 {
		t.Fatalf("config reads=%d want 1", configReads)
	}
	if len(item.VaultFunds) != 1 || item.ManagedAssets[0] != "BASE.USDC" {
		t.Fatalf("unexpected vault funds/assets: %+v / %+v", item.VaultFunds, item.ManagedAssets)
	}
}

func TestHandleFrostVaultsDualProtocolSpecsAndSweptInBalance(t *testing.T) {
	const node = "node.example:443"
	const v3Ref = "0x1111111111111111111111111111111111111111"
	const v4Ref = "0x2222222222222222222222222222222222222222"
	var configReads, totalReads atomic.Int32
	srv := newFrostWithdrawV2TestServer([]string{node}, func(req *http.Request) (*http.Response, error) {
		totalReads.Add(1)
		switch req.URL.Path {
		case "/frost/vault/list":
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultStateList{States: []*pb.FrostVaultState{
				{
					Chain: "eth", VaultId: 0, KeyEpoch: 3, GroupPubkey: []byte{0xaa, 0xbb},
					SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, Status: "DRAINING_OUT", ActiveSinceHeight: 1,
					CommitteeMembers: []string{"m1", "m2", "m3", "m4"},
				},
				{
					Chain: "eth", VaultId: 1, KeyEpoch: 1, GroupPubkey: []byte{0xcc, 0xdd},
					SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, Status: "ACTIVE", ActiveSinceHeight: 500,
					CommitteeMembers: []string{"m1", "m2", "m3", "m4"},
				},
			}})
		case "/frost/vault/config":
			configReads.Add(1)
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultConfig{
				Chain: "eth", VaultCount: 2, EvmChainId: 1,
				VaultSpecs: []*pb.FrostVaultSpec{
					{
						VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: 3,
						GuardianPubkey: []byte{0x33, 0x33}, VaultRef: v3Ref,
						DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED, DepositCutoffHeight: 450, SweepActivateHeight: 500,
					},
					{
						VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: 4,
						GuardianPubkey: []byte{0x44, 0x44}, VaultRef: v4Ref,
						DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
					},
				},
			})
		case "/frost/vault/funds":
			body := `{"funds":[
				{"chain":"eth","asset":"ETH.USDT","vault_id":0,"total_balance":"500","available_balance":"500"},
				{"chain":"eth","asset":"ETH.USDT","vault_id":1,"total_balance":"1500","available_balance":"1500","swept_in_balance":"1000"}
			]}`
			return &http.Response{
				StatusCode: http.StatusOK, ContentLength: int64(len(body)),
				Header: http.Header{"Content-Type": []string{"application/json"}},
				Body:   io.NopCloser(strings.NewReader(body)), Request: req,
			}, nil
		default:
			return nil, fmt.Errorf("unexpected node path %s", req.URL.Path)
		}
	})

	recorder := httptest.NewRecorder()
	srv.handleFrostVaults(recorder, httptest.NewRequest(http.MethodGet, "/api/frost/vault/list?node="+node, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var items []FrostVaultOverviewItem
	if err := json.Unmarshal(recorder.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("items=%d want 2", len(items))
	}
	if configReads.Load() != 1 || totalReads.Load() != 3 {
		t.Fatalf("configReads=%d totalReads=%d want 1/3", configReads.Load(), totalReads.Load())
	}
	v0, v1 := items[0], items[1]
	if v0.VaultID != 0 || v0.AuthorityProtocol != 3 || v0.SignAlgo != "SIGN_ALGO_SCHNORR_ALT_BN128" ||
		v0.DepositPolicy != "VAULT_DEPOSIT_CLOSED" || v0.DepositCutoffHeight != 450 || v0.SweepActivateHeight != 500 ||
		v0.GuardianPubkey != "3333" || v0.VaultRef != v3Ref || v0.Status != "DRAINING_OUT" {
		t.Fatalf("unexpected v0: %+v", v0)
	}
	if v1.VaultID != 1 || v1.AuthorityProtocol != 4 || v1.SignAlgo != "SIGN_ALGO_SCHNORR_SECP256K1_EVM" ||
		v1.DepositPolicy != "VAULT_DEPOSIT_OPEN" || v1.DepositCutoffHeight != 0 || v1.SweepActivateHeight != 0 ||
		v1.GuardianPubkey != "4444" || v1.VaultRef != v4Ref || v1.Status != "ACTIVE" {
		t.Fatalf("unexpected v1: %+v", v1)
	}
	if len(v1.VaultFunds) != 1 || v1.VaultFunds[0].SweptInBalance != "1000" {
		t.Fatalf("missing swept_in_balance in v1 funds: %+v", v1.VaultFunds)
	}
}

func TestFrostVaultOverviewNetworkMetadata(t *testing.T) {
	for _, tc := range []struct {
		name    string
		chainID uint64
		want    string
	}{
		{"mainnet", 728126428, "728126428"},
		{"shasta", 2494104990, "2494104990"},
		{"nile", 3448148188, "3448148188"},
		{"unknown", 0, ""},
		{"full_uint64", ^uint64(0), "18446744073709551615"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const node = "node.example:443"
			var configReads atomic.Int32
			srv := newFrostWithdrawV2TestServer([]string{node}, func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/frost/vault/list":
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultStateList{States: []*pb.FrostVaultState{{Chain: "trx", VaultId: 0, Status: "ACTIVE"}}})
				case "/frost/vault/config":
					configReads.Add(1)
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultConfig{Chain: "trx", EvmChainId: tc.chainID})
				case "/frost/vault/funds":
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"funds":[]}`)), Header: make(http.Header), Request: req}, nil
				default:
					return nil, fmt.Errorf("unexpected node path %s", req.URL.Path)
				}
			})
			recorder := httptest.NewRecorder()
			srv.handleFrostVaults(recorder, httptest.NewRequest(http.MethodGet, "/api/frost/vault/list?node="+node, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			var items []FrostVaultOverviewItem
			if err := json.Unmarshal(recorder.Body.Bytes(), &items); err != nil {
				t.Fatal(err)
			}
			if len(items) != 1 || items[0].ChainID != tc.want || configReads.Load() != 1 {
				t.Fatalf("items=%+v config reads=%d, want chain_id=%q with one config read", items, configReads.Load(), tc.want)
			}
			if tc.want == "" && strings.Contains(recorder.Body.String(), `"chain_id"`) {
				t.Fatalf("unknown network must omit chain_id: %s", recorder.Body.String())
			}
		})
	}
}

func TestFrostVaultGuardianOverviewReusesChainConfigAtScale(t *testing.T) {
	for _, count := range []int{19, 20, 21, 20000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			const node = "node.example:443"
			var configReads, totalReads atomic.Int32
			states := make([]*pb.FrostVaultState, count)
			for i := range states {
				states[i] = &pb.FrostVaultState{Chain: "base", VaultId: uint32(i), KeyEpoch: 1, Status: "ACTIVE", GroupPubkey: []byte{1, 2, 3, 4}}
			}
			srv := newFrostWithdrawV2TestServer([]string{node}, func(req *http.Request) (*http.Response, error) {
				totalReads.Add(1)
				switch req.URL.Path {
				case "/frost/vault/list":
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultStateList{States: states})
				case "/frost/vault/config":
					configReads.Add(1)
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultConfig{Chain: "base", EvmChainId: 84532, AuthorityProtocol: 3, GuardianPubkey: []byte{5, 6, 7, 8}})
				case "/frost/vault/funds":
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"funds":[]}`)), Header: make(http.Header), Request: req}, nil
				default:
					return nil, fmt.Errorf("unexpected node path %s", req.URL.Path)
				}
			})
			recorder := httptest.NewRecorder()
			srv.handleFrostVaults(recorder, httptest.NewRequest(http.MethodGet, "/api/frost/vault/list?node="+node, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			var items []FrostVaultOverviewItem
			if err := json.Unmarshal(recorder.Body.Bytes(), &items); err != nil {
				t.Fatal(err)
			}
			if len(items) != count || configReads.Load() != 1 || totalReads.Load() != 3 {
				t.Fatalf("vaults/config reads/total reads=%d/%d/%d want %d/1/3", len(items), configReads.Load(), totalReads.Load(), count)
			}
			for _, item := range items {
				if item.AuthorityProtocol != 3 || item.GuardianPubkey != "05060708" || item.ChainID != "84532" {
					t.Fatalf("missing guardian or network for vault %d", item.VaultID)
				}
			}
		})
	}
}

func TestExplorerVaultRefUsesNativeTRONAddress(t *testing.T) {
	const abiRef = "0xf920a6e6d583182d59b1f195e32bd9709606d48b"
	const tronRef = "TYgUNXGeg9orBcVi1npF3Rr2XZq3btr793"
	if got := explorerVaultRef("trx", abiRef); got != tronRef {
		t.Fatalf("TRON vault ref=%q want %q", got, tronRef)
	}
	if got := explorerVaultRef("trx", tronRef); got != tronRef {
		t.Fatalf("native TRON vault ref changed to %q", got)
	}
	if got := explorerVaultRef("base", abiRef); got != abiRef {
		t.Fatalf("non-TRON vault ref changed to %q", got)
	}
}

func assertSanitizedWithdrawJSON(t *testing.T, body string) {
	t.Helper()
	forbidden := []string{
		`"planning_logs"`, `"derived_reason"`, `"failure_reason"`, `"failure_at"`,
		`"last_planning_step"`, `"last_planning_status"`, `"last_planning_message"`, `"last_planning_at"`,
		`"log_source_count"`, `"queried_nodes"`, `"partial"`, `"reason"`,
		"HTTP 503", "test signing barrier", "Signing session", "WAITING_GUARDIAN:", "select vault failed",
	}
	for _, needle := range forbidden {
		if strings.Contains(body, needle) {
			t.Fatalf("public withdraw response leaked %q: %s", needle, body)
		}
	}
}

func TestDeriveDualSigningProgressStateMachine(t *testing.T) {
	const jobA = "54829659025a314aba291b45a1d41d0dbf3a0a0f1200b3631ad515bb822ed53b"
	const jobB = "1111111111111111111111111111111111111111111111111111111111111111"
	guardErr := "Signing session failed: WAITING_GUARDIAN: guardian HTTP 503: test signing barrier (state=WAITING_GUARDIAN, progress=0.90)"
	opErr := "Signing session failed: context deadline exceeded (state=COLLECTING_NONCES, progress=0.20)"

	cases := []struct {
		name        string
		chainStatus string
		jobID       string
		logs        []*pb.FrostPlanningLog
		partial     bool
		wantOp      string
		wantGuard   string
		wantBasis   string
		wantDerived string
		wantRetry   bool
	}{
		{
			name: "queued_no_logs", chainStatus: "QUEUED",
			wantOp: "QUEUED", wantGuard: "QUEUED", wantBasis: "onchain", wantDerived: "QUEUED",
		},
		{
			name: "queued_wait_utxo", chainStatus: "QUEUED",
			logs:   []*pb.FrostPlanningLog{{Step: "PlanBTCJob", Status: "FAILED", Message: "insufficient UTXO", Timestamp: 10}},
			wantOp: "QUEUED", wantGuard: "QUEUED", wantBasis: "onchain", wantDerived: "WAIT_UTXO",
		},
		{
			name: "signing_no_logs_complete", chainStatus: "SIGNING",
			wantOp: "SIGNING", wantGuard: "WAITING_OPERATOR", wantBasis: "unobserved", wantDerived: "SIGNING",
		},
		{
			name: "signing_no_logs_partial", chainStatus: "SIGNING", partial: true,
			wantOp: "UNKNOWN", wantGuard: "UNKNOWN", wantBasis: "runtime_partial", wantDerived: "SIGNING",
		},
		{
			name: "start_signing_only", chainStatus: "SIGNING",
			logs:   []*pb.FrostPlanningLog{{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r0 started", Timestamp: 100}},
			wantOp: "SIGNING", wantGuard: "WAITING_OPERATOR", wantBasis: "runtime_observed", wantDerived: "SIGNING",
		},
		{
			name: "operator_roast_failed", chainStatus: "SIGNING",
			logs: []*pb.FrostPlanningLog{
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r0 started", Timestamp: 100},
				{Step: "Signing", Status: "FAILED", Message: opErr, Timestamp: 200},
			},
			wantOp: "BLOCKED", wantGuard: "WAITING_OPERATOR", wantBasis: "runtime_observed", wantDerived: "SIGN_FAILED",
		},
		{
			name: "guardian_http_503", chainStatus: "SIGNING",
			logs: []*pb.FrostPlanningLog{
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r74 started", Timestamp: 100},
				{Step: "Signing", Status: "FAILED", Message: guardErr, Timestamp: 200},
			},
			wantOp: "OBSERVED_DONE", wantGuard: "BLOCKED", wantBasis: "runtime_observed", wantDerived: "WAIT_GUARDIAN",
		},
		{
			name: "guardian_verify_failed_with_session_id", chainStatus: "SIGNING",
			logs: []*pb.FrostPlanningLog{
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r75 started", Timestamp: 100},
				{Step: "Signing", Status: "FAILED", Message: "Signing session withdraw_" + jobA + "_r75 failed: guardian signature 0 failed verification (state=WAITING_GUARDIAN, progress=0.90)", Timestamp: 200},
			},
			wantOp: "OBSERVED_DONE", wantGuard: "BLOCKED", wantBasis: "runtime_observed", wantDerived: "WAIT_GUARDIAN",
		},
		{
			name: "anti_flicker_retry_after_guardian_blocked", chainStatus: "SIGNING",
			logs: []*pb.FrostPlanningLog{
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r74 started", Timestamp: 100},
				{Step: "Signing", Status: "FAILED", Message: guardErr, Timestamp: 200},
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r75 started", Timestamp: 300},
			},
			wantOp: "SIGNING", wantGuard: "BLOCKED", wantBasis: "runtime_observed", wantDerived: "WAIT_GUARDIAN", wantRetry: true,
		},
		{
			name: "anti_flicker_retry_after_operator_failed", chainStatus: "SIGNING",
			logs: []*pb.FrostPlanningLog{
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r1 started", Timestamp: 100},
				{Step: "Signing", Status: "FAILED", Message: opErr, Timestamp: 200},
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r2 started", Timestamp: 300},
			},
			wantOp: "SIGNING", wantGuard: "WAITING_OPERATOR", wantBasis: "runtime_observed", wantDerived: "SIGNING", wantRetry: true,
		},
		{
			name: "signing_ok_pending_onchain", chainStatus: "SIGNING",
			logs: []*pb.FrostPlanningLog{
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r75 started", Timestamp: 100},
				{Step: "Signing", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r75 completed: Aggregation signature completed", Timestamp: 200},
			},
			wantOp: "OBSERVED_DONE", wantGuard: "OBSERVED_DONE", wantBasis: "runtime_observed", wantDerived: "SIGN_DONE",
		},
		{
			name: "signed_overrides_historical_errors", chainStatus: "SIGNED",
			logs:   []*pb.FrostPlanningLog{{Step: "Signing", Status: "FAILED", Message: guardErr, Timestamp: 200}},
			wantOp: "CONFIRMED", wantGuard: "CONFIRMED", wantBasis: "onchain", wantDerived: "SIGNED",
		},
		{
			name: "cancelled_overrides_logs", chainStatus: "CANCELLED",
			logs:   []*pb.FrostPlanningLog{{Step: "Signing", Status: "FAILED", Message: opErr, Timestamp: 200}},
			wantOp: "CANCELLED", wantGuard: "CANCELLED", wantBasis: "onchain", wantDerived: "CANCELLED",
		},
		{
			name: "btc_v3_single_child_untagged_attributed", chainStatus: "CLAIMED", jobID: jobA,
			logs: []*pb.FrostPlanningLog{
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r0 started", Timestamp: 100},
				{Step: "Signing", Status: "FAILED", Message: guardErr, Timestamp: 200},
			},
			wantOp: "OBSERVED_DONE", wantGuard: "BLOCKED", wantBasis: "runtime_observed", wantDerived: "WAIT_GUARDIAN",
		},
		{
			name: "btc_v3_concurrent_untagged_fail_closed", chainStatus: "CLAIMED", jobID: jobA,
			logs: []*pb.FrostPlanningLog{
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r0 started", Timestamp: 100},
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobB + "_r0 started", Timestamp: 110},
				{Step: "Signing", Status: "FAILED", Message: guardErr, Timestamp: 200},
			},
			wantOp: "UNKNOWN", wantGuard: "UNKNOWN", wantBasis: "unobserved", wantDerived: "SIGNING",
		},
		{
			name: "btc_v3_concurrent_tagged_exact_match", chainStatus: "CLAIMED", jobID: jobA,
			logs: []*pb.FrostPlanningLog{
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobA + "_r0 started", Timestamp: 100},
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobB + "_r0 started", Timestamp: 110},
				{Step: "Signing", Status: "FAILED", Message: "Signing session withdraw_" + jobB + "_r0 failed: " + opErr, Timestamp: 190},
				{Step: "Signing", Status: "FAILED", Message: "Signing session withdraw_" + jobA + "_r0 failed: WAITING_GUARDIAN: guardian HTTP 503: test signing barrier (state=WAITING_GUARDIAN, progress=0.90)", Timestamp: 200},
			},
			wantOp: "OBSERVED_DONE", wantGuard: "BLOCKED", wantBasis: "runtime_observed", wantDerived: "WAIT_GUARDIAN",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, derived := deriveDualSigningProgress(tc.chainStatus, tc.jobID, tc.logs, tc.partial)
			if got.Operator.State != tc.wantOp || got.Guardian.State != tc.wantGuard || got.AuthorityBasis != tc.wantBasis || derived != tc.wantDerived {
				t.Fatalf("got=(op=%s guard=%s basis=%s derived=%s) want=(op=%s guard=%s basis=%s derived=%s)",
					got.Operator.State, got.Guardian.State, got.AuthorityBasis, derived,
					tc.wantOp, tc.wantGuard, tc.wantBasis, tc.wantDerived)
			}
			if tc.wantRetry && !got.Operator.Retrying {
				t.Fatalf("expected operator retrying=true, got %+v", got)
			}
		})
	}
}

func TestHandleFrostWithdrawDetailSurvivesBlackholesAndCovers20Nodes(t *testing.T) {
	nodes := make([]string, 20)
	for i := range nodes {
		nodes[i] = fmt.Sprintf("node-%02d.example:6000", i)
	}
	const withdrawID = "ff8ba756ec514332c330e03b158400d3159ef4ae39d751959a4b409d14239eb3"
	const jobID = "54829659025a314aba291b45a1d41d0dbf3a0a0f1200b3631ad515bb822ed53b"
	var coordHits atomic.Int32

	srv := newFrostWithdrawV2TestServer(nodes, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case nodes[1], nodes[2]:
			                                                           
			<-req.Context().Done()
			return nil, req.Context().Err()
		case nodes[3]:
			return &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader("boom")), Header: make(http.Header), Request: req}, nil
		case nodes[18]:
			coordHits.Add(1)
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.GetWithdrawStatusResponse{
				LotId: withdrawID, Chain: "btc", Status: "SIGNING", Amount: "100000", Receiver: "tb1pdest", Height: 100, TxHash: jobID,
				PlanningLogs: []*pb.FrostPlanningLog{
					{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_" + jobID + "_r74 started", Timestamp: 1000},
					{Step: "Signing", Status: "FAILED", Message: "Signing session failed: WAITING_GUARDIAN: guardian HTTP 503: test signing barrier (state=WAITING_GUARDIAN, progress=0.90)", Timestamp: 2000},
				},
			})
		default:
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.GetWithdrawStatusResponse{
				LotId: withdrawID, Chain: "btc", Status: "SIGNING", Amount: "100000", Receiver: "tb1pdest", Height: 100, TxHash: jobID,
			})
		}
	})
	srv.timeout = 900 * time.Millisecond

	start := time.Now()
	rec := httptest.NewRecorder()
	srv.handleFrostWithdrawDetail(rec, httptest.NewRequest(http.MethodGet, "/api/frost/withdraw/detail?node=auto&withdraw_id="+withdrawID, nil))
	elapsed := time.Since(start)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s elapsed=%s, want 200 OK", rec.Code, rec.Body.String(), elapsed)
	}
	if elapsed >= srv.timeout {
		t.Fatalf("elapsed=%s reached outer budget %s", elapsed, srv.timeout)
	}
	assertSanitizedWithdrawJSON(t, rec.Body.String())
	var detail FrostWithdrawDetailResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.DerivedStatus != "WAIT_GUARDIAN" {
		t.Fatalf("unexpected derived status=%q", detail.DerivedStatus)
	}
	if detail.SigningProgress == nil || detail.SigningProgress.AuthorityBasis != "runtime_partial" ||
		detail.SigningProgress.Operator.State != "OBSERVED_DONE" || detail.SigningProgress.Guardian.State != "BLOCKED" {
		t.Fatalf("unexpected signing_progress=%+v", detail.SigningProgress)
	}

	                                                                               
	rec2 := httptest.NewRecorder()
	srv.handleFrostWithdrawDetail(rec2, httptest.NewRequest(http.MethodGet, "/api/frost/withdraw/detail?node=auto&withdraw_id="+withdrawID, nil))
	if rec2.Code != http.StatusOK || coordHits.Load() != 1 {
		t.Fatalf("auto cache miss: code=%d coordHits=%d", rec2.Code, coordHits.Load())
	}
}

func TestHandleFrostWithdrawDetailSkipsProbedUnhealthyNodesAndValidatesJobID(t *testing.T) {
	nodes := []string{"healthy-a.example:6000", "dead.example:6000", "healthy-b.example:6000"}
	var deadHits atomic.Int32
	srv := newFrostWithdrawV2TestServer(nodes, func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == nodes[1] {
			deadHits.Add(1)
			return nil, fmt.Errorf("should not dial probed-unhealthy node")
		}
		return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.GetWithdrawStatusResponse{
			LotId: "w-1", Chain: "eth", Status: "SIGNING", Amount: "10", Receiver: "0xabc", Height: 50,
		})
	})
	srv.gateway.healthMu.Lock()
	srv.gateway.health[nodes[0]] = &nodeHealthState{probed: true, healthy: true, finalizedHeight: 100}
	srv.gateway.health[nodes[1]] = &nodeHealthState{probed: true, healthy: false, consecutiveFails: 5}
	srv.gateway.health[nodes[2]] = &nodeHealthState{probed: true, healthy: true, finalizedHeight: 100}
	srv.gateway.healthMu.Unlock()

	rec := httptest.NewRecorder()
	srv.handleFrostWithdrawDetail(rec, httptest.NewRequest(http.MethodGet, "/api/frost/withdraw/detail?node=auto&withdraw_id=w-1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if deadHits.Load() != 0 {
		t.Fatalf("dialed probed-unhealthy node %d times", deadHits.Load())
	}
	assertSanitizedWithdrawJSON(t, rec.Body.String())
	var detail FrostWithdrawDetailResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.SigningProgress == nil || detail.SigningProgress.AuthorityBasis != "runtime_partial" ||
		detail.SigningProgress.Operator.State != "UNKNOWN" || detail.SigningProgress.Guardian.State != "UNKNOWN" {
		t.Fatalf("expected runtime_partial UNKNOWN when healthy subset has no logs, got %+v", detail.SigningProgress)
	}

	badRec := httptest.NewRecorder()
	srv.handleFrostWithdrawDetail(badRec, httptest.NewRequest(http.MethodGet, "/api/frost/withdraw/detail?node=auto&withdraw_id=w-1&job_id=bad/id", nil))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid job_id status=%d want 400", badRec.Code)
	}
}

func TestPublicWithdrawEndpointsSanitizeInternalLogsAndReasons(t *testing.T) {
	states := []*pb.FrostWithdrawState{
		{
			WithdrawId: "w-guardian", Chain: "btc", Asset: "BTC", Status: "SIGNING", JobId: "job-g", Amount: "10000", RequestHeight: 100,
			PlanningLogs: []*pb.FrostPlanningLog{
				{Step: "StartSigning", Status: "OK", Message: "Signing session withdraw_job-g_r1 started", Timestamp: 1000},
				{Step: "Signing", Status: "FAILED", Message: "Signing session failed: WAITING_GUARDIAN: guardian HTTP 503: test signing barrier (state=WAITING_GUARDIAN, progress=0.90)", Timestamp: 2000},
			},
		},
		{
			WithdrawId: "w-balance", Chain: "btc", Asset: "BTC", Status: "QUEUED", Amount: "20000", RequestHeight: 101,
			PlanningLogs: []*pb.FrostPlanningLog{
				{Step: "SelectVault", Status: "FAILED", Message: "select vault failed: insufficient balance across ACTIVE vaults", Timestamp: 3000},
			},
		},
	}
	srv := newFrostWithdrawV2TestServer([]string{"node-0.example:6000"}, func(req *http.Request) (*http.Response, error) {
		return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostWithdrawStateList{States: states})
	})

	for _, tc := range []struct {
		name    string
		path    string
		handler http.HandlerFunc
	}{
		{"page", "/api/frost/withdraw/page?section=all&limit=20", srv.handleFrostWithdrawMonitorPage},
		{"queue", "/api/frost/withdraw/queue?limit=20", srv.handleFrostWithdrawQueue},
		{"jobs", "/api/frost/withdraw/jobs?limit=20", srv.handleFrostWithdrawJobs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			assertSanitizedWithdrawJSON(t, body)
			if !strings.Contains(body, `"WAIT_GUARDIAN"`) {
				t.Fatalf("expected WAIT_GUARDIAN derived_status in %s response: %s", tc.name, body)
			}
		})
	}
}

func TestHandleFrostDKGSessionsParallelAndSingleBTCConfigFetch(t *testing.T) {
	const node = "node.example:443"
	pub1, _ := hex.DecodeString("0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798")
	pub2, _ := hex.DecodeString("02c6047f9441ed7d6d3045406e95c07cd85c778e4b8cef3ca7abac09b95c709ee5")
	guardianPub, _ := hex.DecodeString("02f9308a019258c31049344f85f89d5229b531c845836f99b08601f113bce036f9")

	var barrierWG sync.WaitGroup
	barrierWG.Add(4)
	var barrierOnce sync.Once
	barrierDone := make(chan struct{})
	waitParallel := func() {
		barrierWG.Done()
		go func() {
			barrierWG.Wait()
			barrierOnce.Do(func() { close(barrierDone) })
		}()
		select {
		case <-barrierDone:
		case <-time.After(time.Second):
			t.Errorf("4 initial DKG RPCs did not execute in parallel")
		}
	}

	var btcConfigCalls, totalCalls atomic.Int32
	srv := newFrostWithdrawV2TestServer([]string{node}, func(req *http.Request) (*http.Response, error) {
		totalCalls.Add(1)
		switch req.URL.Path {
		case "/frost/dkg/list":
			waitParallel()
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.VaultTransitionStateList{States: []*pb.VaultTransitionState{
				{Chain: "btc", VaultId: 0, EpochId: 1, NewGroupPubkey: pub1, DkgStatus: "KEY_READY"},
				{Chain: "btc", VaultId: 1, EpochId: 1, NewGroupPubkey: pub2, DkgStatus: "KEY_READY"},
			}})
		case "/heightquery":
			waitParallel()
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.HeightResponse{LastAcceptedHeight: 500})
		case "/frost/vault/list":
			waitParallel()
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultStateList{States: []*pb.FrostVaultState{
				{Chain: "btc", VaultId: 0, Status: "ACTIVE"},
			}})
		case "/frost/vault/funds":
			waitParallel()
			body := `{"funds":[{"chain":"btc","asset":"BTC","vault_id":0,"total_balance":"100","available_balance":"100"}]}`
			return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(len(body)), Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		case "/frost/vault/config":
			btcConfigCalls.Add(1)
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultConfig{
				Chain: "btc", BtcNetwork: "mainnet", GuardianPubkey: guardianPub,
			})
		default:
			return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
		}
	})
	srv.readAPICache = newBoundedTTLCache[[]byte](128, 16<<20, 8)

	rec1 := httptest.NewRecorder()
	srv.handleFrostDKGSessions(rec1, httptest.NewRequest(http.MethodGet, "/api/frost/dkg/list?node=auto", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec1.Code, rec1.Body.String())
	}
	var items []DKGSessionItem
	if err := json.Unmarshal(rec1.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ChainAddresses["btc"] == "" || items[1].ChainAddresses["btc"] == "" {
		t.Fatalf("BTC addresses missing: %+v", items)
	}
	if btcConfigCalls.Load() != 1 {
		t.Fatalf("btc config calls=%d want 1 across 2 BTC sessions", btcConfigCalls.Load())
	}
	                                                                     
	before := totalCalls.Load()
	rec2 := httptest.NewRecorder()
	srv.handleFrostDKGSessions(rec2, httptest.NewRequest(http.MethodGet, "/api/frost/dkg/list", nil))
	if rec2.Code != http.StatusOK || totalCalls.Load() != before || rec2.Body.String() != rec1.Body.String() {
		t.Fatalf("expected readAPICache hit: status=%d calls=%d->%d", rec2.Code, before, totalCalls.Load())
	}
}

func TestHandleFrostWithdrawAvailabilityAndVaultsParallelAndCached(t *testing.T) {
	const node = "node.example:443"
	var availWG sync.WaitGroup
	availWG.Add(3)
	var availOnce sync.Once
	availDone := make(chan struct{})
	waitAvail := func() {
		availWG.Done()
		go func() {
			availWG.Wait()
			availOnce.Do(func() { close(availDone) })
		}()
		select {
		case <-availDone:
		case <-time.After(time.Second):
			t.Errorf("3 availability RPCs did not execute in parallel")
		}
	}

	var calls atomic.Int32
	srv := newFrostWithdrawV2TestServer([]string{node}, func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		switch req.URL.Path {
		case "/heightquery":
			waitAvail()
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.HeightResponse{LastAcceptedHeight: 200})
		case "/frost/dkg/list":
			waitAvail()
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.VaultTransitionStateList{})
		case "/frost/vault/list":
			waitAvail()
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultStateList{States: []*pb.FrostVaultState{
				{Chain: "eth", VaultId: 0, KeyEpoch: 1, Status: "ACTIVE"},
			}})
		default:
			return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
		}
	})
	srv.readAPICache = newBoundedTTLCache[[]byte](128, 16<<20, 8)

	rec1 := httptest.NewRecorder()
	srv.handleFrostWithdrawAvailability(rec1, httptest.NewRequest(http.MethodGet, "/api/frost/withdraw/availability?node=auto", nil))
	if rec1.Code != http.StatusOK || calls.Load() != 3 {
		t.Fatalf("status=%d calls=%d body=%s", rec1.Code, calls.Load(), rec1.Body.String())
	}
	rec2 := httptest.NewRecorder()
	srv.handleFrostWithdrawAvailability(rec2, httptest.NewRequest(http.MethodGet, "/api/frost/withdraw/availability?node=auto", nil))
	if rec2.Code != http.StatusOK || calls.Load() != 3 {
		t.Fatalf("expected cache hit: status=%d calls=%d", rec2.Code, calls.Load())
	}

	                                                                                       
	var vaultWG sync.WaitGroup
	vaultWG.Add(2)
	var vaultOnce sync.Once
	vaultDone := make(chan struct{})
	waitVault := func() {
		vaultWG.Done()
		go func() {
			vaultWG.Wait()
			vaultOnce.Do(func() { close(vaultDone) })
		}()
		select {
		case <-vaultDone:
		case <-time.After(time.Second):
			t.Errorf("vault list and funds did not execute in parallel")
		}
	}
	var vaultCalls atomic.Int32
	vaultSrv := newFrostWithdrawV2TestServer([]string{node}, func(req *http.Request) (*http.Response, error) {
		vaultCalls.Add(1)
		switch req.URL.Path {
		case "/frost/vault/list":
			waitVault()
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultStateList{States: []*pb.FrostVaultState{
				{Chain: "base", VaultId: 0, Status: "ACTIVE"},
			}})
		case "/frost/vault/funds":
			waitVault()
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"funds":[]}`)), Header: make(http.Header), Request: req}, nil
		case "/frost/vault/config":
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultConfig{Chain: "base", EvmChainId: 8453})
		default:
			return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
		}
	})
	vaultSrv.readAPICache = newBoundedTTLCache[[]byte](128, 16<<20, 8)
	vRec1 := httptest.NewRecorder()
	vaultSrv.handleFrostVaults(vRec1, httptest.NewRequest(http.MethodGet, "/api/frost/vault/list?node="+node, nil))
	if vRec1.Code != http.StatusOK || vaultCalls.Load() != 3 {
		t.Fatalf("vaults status=%d calls=%d body=%s", vRec1.Code, vaultCalls.Load(), vRec1.Body.String())
	}
	vRec2 := httptest.NewRecorder()
	vaultSrv.handleFrostVaults(vRec2, httptest.NewRequest(http.MethodGet, "/api/frost/vault/list?node="+node, nil))
	if vRec2.Code != http.StatusOK || vaultCalls.Load() != 3 {
		t.Fatalf("expected vaults cache hit: status=%d calls=%d", vRec2.Code, vaultCalls.Load())
	}
}
