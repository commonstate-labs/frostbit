package main

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"dex/assetid"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

func TestArgon2idRFC9106Vectors(t *testing.T) {
	password, salt := []byte("password"), []byte("somesalt")
	vectors := []struct {
		timeCost, memory uint32
		threads          uint8
		wantHex          string
	}{
		{1, 64, 1, "655ad15eac652dc59f7170a7332bf49b8469be1fdb9c28bb"},
		{2, 64, 1, "068d62b26455936aa6ebe60060b0a65870dbfa3ddf8d41f7"},
		{2, 64, 2, "350ac37222f436ccb5c0972f1ebd3bf6b958bf2071841362"},
		{2, 64, 3, "4a15b31aec7c2590b87d1f520be7d96f56658172deaa3079"},
		{3, 256, 2, "4668d30ac4187e6878eedeacf0fd83c5a0a30db2cc16ef0b"},
		{4, 4096, 4, "145db9733a9f4ee43edf33c509be96b934d505a4efb33c5a"},
		{3, 1024, 6, "1640b932f4b60e272f5d2207b9a9c626ffa1bd88d2349016"},
		{4, 1024, 8, "8dafa8e004f8ea96bf7c0f93eecf67a6047476143d15577f"},
	}
	for i, tc := range vectors {
		got := utils.Argon2IDKey(password, salt, tc.timeCost, tc.memory, tc.threads, uint32(len(tc.wantHex)/2))
		if hex.EncodeToString(got) != tc.wantHex {
			t.Fatalf("vector[%d] (t=%d,m=%d,p=%d): got=%x want=%s", i, tc.timeCost, tc.memory, tc.threads, got, tc.wantHex)
		}
	}
}

func TestPairResolutionDisambiguationMatrix(t *testing.T) {
	spotBTCDAI := assetid.BTC + "_" + assetid.ETHDAI
	spotETHDAI := assetid.ETH + "_" + assetid.ETHDAI
	spotARBDAI := assetid.ARB + "_" + assetid.ETHDAI
	spotBNBDAI := assetid.BNB + "_" + assetid.ETHDAI
	spotFBDAI := assetid.FB + "_" + assetid.ETHDAI
	spotBTCUSDT := assetid.BTC + "_" + assetid.ETHUSDT

	perpBTC := protocol.OraclePerpPair("BTC")
	perpETH := protocol.OraclePerpPair("ETH")
	perpARB := protocol.OraclePerpPair("ARB")
	perpBNB := protocol.OraclePerpPair("BNB")
	perpXAU := protocol.OraclePerpPair("XAU")
	perpSOL := protocol.OraclePerpPair("SOL")
	perpNVDA := protocol.OraclePerpPair("NVDA")

	                                                                                             
	perpCases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"BTC", perpBTC, false},
		{"XAU", perpXAU, false},
		{"BTC_ETH.DAI", perpBTC, false},
		{"ETH_ETH.DAI", perpETH, false},
		{"ARB_ETH.DAI", perpARB, false},
		{"BNB_ETH.DAI", perpBNB, false},
		{"XAU_ETH.DAI", perpXAU, false},
		{"perp:BTC", perpBTC, false},
		{"PERP:BTC_ETH.DAI", perpBTC, false},
		{"Perp:sol_ETH.DAI", perpSOL, false},
		{perpBTC, perpBTC, false},
		{"spot:BTC_ETH.DAI", "", true},
		{"SPOT:FB_ETH.DAI", "", true},
		{"perp:FB_ETH.DAI", "", true},
		{"perp:FB", "", true},
		{"perp:BTC_ETH.USDT", "", true},
		{"FB", "", true},
	}
	for _, tc := range perpCases {
		got, err := ResolvePerpPair(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("ResolvePerpPair(%q): err=%v wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("ResolvePerpPair(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	                                                                                                                                                       
	sessionCases := []struct {
		name        string
		in          string
		maxLeverage uint64
		want        string
		wantErr     bool
	}{
		                                                      
		{"explicit_perp_overlap_lev0", "perp:BTC_ETH.DAI", 0, perpBTC, false},
		{"explicit_perp_upper_symbol", "PERP:xau", 0, perpXAU, false},
		{"explicit_spot_overlap_lev10", "spot:BTC_ETH.DAI", 10, spotBTCDAI, false},
		{"explicit_spot_upper_fb", "SPOT:FB_ETH.DAI", 10, spotFBDAI, false},
		{"explicit_spot_missing_quote", "spot:BTC", 10, "", true},
		{"explicit_spot_non_asset", "spot:XAU_ETH.DAI", 0, "", true},
		{"explicit_perp_fb_forbidden", "perp:FB_ETH.DAI", 10, "", true},

		                        
		{"canonical_spot_passthrough", spotFBDAI, 10, spotFBDAI, false},
		{"canonical_perp_passthrough", perpBTC, 0, perpBTC, false},

		                                                               
		{"symbol_btc_lev5", "BTC", 5, perpBTC, false},
		{"symbol_xau_lev1", "XAU", 1, perpXAU, false},
		{"symbol_sol_lev5", "SOL", 5, perpSOL, false},
		{"symbol_btc_lev0_reject", "BTC", 0, "", true},
		{"symbol_xau_lev0_reject", "XAU", 0, "", true},
		{"symbol_fb_reject", "FB", 5, "", true},

		                                                                                                  
		{"fb_dai_lev0_spot", "FB_ETH.DAI", 0, spotFBDAI, false},
		{"fb_dai_lev10_spot", "FB_ETH.DAI", 10, spotFBDAI, false},
		{"btc_usdt_lev10_spot", "BTC_ETH.USDT", 10, spotBTCUSDT, false},
		{"xau_dai_lev5_perp", "XAU_ETH.DAI", 5, perpXAU, false},
		{"sol_dai_lev5_perp", "SOL_ETH.DAI", 5, perpSOL, false},
		{"nvda_dai_lev0_perp", "NVDA_ETH.DAI", 0, perpNVDA, false},

		                                                                                            
		{"overlap_btc_lev5_perp", "BTC_ETH.DAI", 5, perpBTC, false},
		{"overlap_btc_lev0_spot", "BTC_ETH.DAI", 0, spotBTCDAI, false},
		{"overlap_eth_lev5_perp", "ETH_ETH.DAI", 5, perpETH, false},
		{"overlap_eth_lev0_spot", "ETH_ETH.DAI", 0, spotETHDAI, false},
		{"overlap_arb_lev5_perp", "ARB_ETH.DAI", 5, perpARB, false},
		{"overlap_arb_lev0_spot", "ARB_ETH.DAI", 0, spotARBDAI, false},
		{"overlap_bnb_lev5_perp", "BNB_ETH.DAI", 5, perpBNB, false},
		{"overlap_bnb_lev0_spot", "BNB_ETH.DAI", 0, spotBNBDAI, false},
	}
	for _, tc := range sessionCases {
		got, err := ResolveSessionPair(tc.in, tc.maxLeverage)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: ResolveSessionPair(%q, %d) err=%v wantErr=%v", tc.name, tc.in, tc.maxLeverage, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("%s: ResolveSessionPair(%q, %d) = %q, want %q", tc.name, tc.in, tc.maxLeverage, got, tc.want)
		}
	}
	                                                                         
	for _, overlap := range []string{"ARB_ETH.DAI", "BNB_ETH.DAI", "BTC_ETH.DAI", "ETH_ETH.DAI"} {
		p1, err1 := ResolvePerpPair(overlap)
		p2, err2 := ResolveSessionPair(overlap, 5)
		if err1 != nil || err2 != nil || p1 != p2 {
			t.Fatalf("overlap %s mismatch: perp=(%q,%v) session=(%q,%v)", overlap, p1, err1, p2, err2)
		}
	}
}

func TestKeystoreEncryptDecryptAndTamperReject(t *testing.T) {
	dir := t.TempDir()
	ksPath := filepath.Join(dir, "alice.json")
	pass := "correct-horse-battery-staple"

	ks, err := CreateKeystoreFile(ksPath, pass)
	if err != nil {
		t.Fatalf("CreateKeystoreFile: %v", err)
	}
	if ks.Version != KeystoreVersion || ks.Algorithm != KeystoreAlgorithm || !protocol.IsCanonicalPQAddress(ks.Address) {
		t.Fatalf("unexpected keystore metadata: %+v", ks)
	}
	if len(ks.PublicKeyHex) != protocol.MLDSA65PublicKeySize*2 {
		t.Fatalf("unexpected pubkey hex length: %d", len(ks.PublicKeyHex))
	}
	if ks.Crypto.KDF != KeystoreKDFName || ks.Crypto.Cipher != KeystoreCipherName {
		t.Fatalf("unexpected crypto suite: %+v", ks.Crypto)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(ksPath)
		if err != nil {
			t.Fatalf("stat keystore: %v", err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("keystore mode = %o, want 0600", mode)
		}
	}

	                                          
	priv, pub, addr, err := LoadPrivateKeyFromKeystore(ksPath, pass)
	if err != nil {
		t.Fatalf("LoadPrivateKeyFromKeystore: %v", err)
	}
	if addr != ks.Address || hex.EncodeToString(pub) != ks.PublicKeyHex || priv == nil {
		t.Fatalf("decrypted key mismatch")
	}

	                           
	if _, _, _, err := LoadPrivateKeyFromKeystore(ksPath, "wrong-passphrase"); err == nil {
		t.Fatal("wrong passphrase must be rejected")
	}

	                           
	loaded, err := LoadKeystoreFile(ksPath)
	if err != nil {
		t.Fatalf("LoadKeystoreFile: %v", err)
	}
	tamperedCipher := *loaded
	ctBytes, _ := hex.DecodeString(tamperedCipher.Crypto.CiphertextHex)
	ctBytes[0] ^= 0xff
	tamperedCipher.Crypto.CiphertextHex = hex.EncodeToString(ctBytes)
	if _, _, _, err := DecryptKeystore(&tamperedCipher, pass); err == nil {
		t.Fatal("tampered ciphertext must be rejected")
	}

	                                                    
	_, _, _, otherAddr, err := utils.GenerateMLDSA65Key()
	if err != nil {
		t.Fatalf("GenerateMLDSA65Key: %v", err)
	}
	tamperedAddr := *loaded
	tamperedAddr.Address = otherAddr
	if _, _, _, err := DecryptKeystore(&tamperedAddr, pass); err == nil {
		t.Fatal("tampered address metadata must be rejected")
	}
}

func TestAllTxTypesSignAndVerifyActivationBoundary(t *testing.T) {
	priv, _, _, pqAddr, err := utils.GenerateMLDSA65Key()
	if err != nil {
		t.Fatalf("GenerateMLDSA65Key: %v", err)
	}
	_, _, _, peerPQAddr, err := utils.GenerateMLDSA65Key()
	if err != nil {
		t.Fatalf("GenerateMLDSA65Key peer: %v", err)
	}
	km := utils.NewKeyManager()
	if err := km.InitKeyRandom(); err != nil {
		t.Fatalf("InitKeyRandom: %v", err)
	}
	evmAddr := km.GetAddress()

	chainID := protocol.ProductionChainID
	actH := protocol.ProductionV11ActivationHeight
	base := func(nonce uint64) TxBaseOpts {
		return TxBaseOpts{ChainID: chainID, Nonce: nonce, Fee: "1000"}
	}

	type signedCase struct {
		name string
		tx   *pb.AnyTx
		txID string
	}
	var cases []signedCase
	addCase := func(name string, tx *pb.AnyTx, txID string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s build/sign failed: %v", name, err)
		}
		cases = append(cases, signedCase{name: name, tx: tx, txID: txID})
	}

	                                 
	tx, id, err := BuildTransferTx(priv, base(1), evmAddr, "FB", "500000000")
	addCase("transfer_to_evm", tx, id, err)
	tx, id, err = BuildTransferTx(priv, base(2), peerPQAddr, "ETH.DAI", "1000000000000000000")
	addCase("transfer_to_pq", tx, id, err)

	                               
	tx, id, err = BuildOrderTx(priv, base(3), OrderParams{
		Op: pb.OrderOp_ADD, BaseToken: "FB", QuoteToken: "ETH.DAI",
		Side: pb.OrderSide_BUY, Amount: "100000000", Price: "2000000000000000000",
	})
	addCase("spot_order_add", tx, id, err)
	tx, id, err = BuildOrderTx(priv, base(4), OrderParams{
		Op: pb.OrderOp_REMOVE, OpTargetID: id,
	})
	addCase("spot_order_cancel", tx, id, err)

	                                 
	tx, id, err = BuildFutureOrderTx(priv, base(5), FutureOrderParams{
		Pair: "BTC", Side: 1, Quantity: "100000000", Price: "65000000000000000000000", Leverage: 10,
	})
	addCase("future_order_open", tx, id, err)
	tx, id, err = BuildFutureOrderTx(priv, base(6), FutureOrderParams{
		Pair: "BTC_ETH.DAI", Side: 2, Quantity: "100000000", Price: "66000000000000000000000",
		IsClose: true, ClosePositionID: "pos-1", IsMarket: true, MaxSlippageBps: 100,
	})
	addCase("future_order_close", tx, id, err)

	                   
	tx, id, err = BuildFutureCancelTx(priv, base(7), "0xdeadbeef")
	addCase("future_cancel", tx, id, err)

	                       
	tx, id, err = BuildFutureAddMarginTx(priv, base(8), "pos-1", "50000000000000000000")
	addCase("future_add_margin", tx, id, err)

	                          
	tx, id, err = BuildFutureRemoveMarginTx(priv, base(9), "pos-1", "10000000000000000000")
	addCase("future_remove_margin", tx, id, err)

	                          
	tx, id, err = BuildWithdrawTx(priv, base(10), WithdrawParams{
		Chain: "eth", Asset: "ETH.DAI", To: evmAddr, Amount: "200000000000000000000",
	})
	addCase("withdraw_eth", tx, id, err)
	tx, id, err = BuildWithdrawTx(priv, base(11), WithdrawParams{
		Chain: "btc", Asset: "BTC", To: "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4",
		Amount: "100000", BtcProtocolVersion: 1, BtcMaxTotalFee: "5000", BtcMaxParts: 2,
	})
	addCase("withdraw_btc", tx, id, err)

	                                                                                                                             
	secpFile := filepath.Join(t.TempDir(), "transport.key")
	mRes, err := BuildMinerRegisterTx(priv, base(12), MinerRegisterParams{
		Amount: "32000000000", Endpoint: "198.51.100.10:8545",
		RewardAddress: peerPQAddr, SecpKeyFile: secpFile,
	})
	if err != nil {
		t.Fatalf("BuildMinerRegisterTx: %v", err)
	}
	if !mRes.GeneratedSecp || mRes.SavedSecpPath != secpFile {
		t.Fatalf("expected generated secp key saved to %s, got %+v", secpFile, mRes)
	}
	mt := mRes.Tx.GetMinerTx()
	if err := utils.VerifyMinerSecp256k1PoP(chainID, pqAddr, mt.Secp256K1PublicKey, mt.Secp256K1Proof); err != nil {
		t.Fatalf("VerifyMinerSecp256k1PoP failed: %v", err)
	}
	if err := utils.VerifyBLS12381PoP(chainID, pqAddr, mt.Secp256K1PublicKey, mt.Bls12381PublicKey, mt.Bls12381Proof); err != nil {
		t.Fatalf("VerifyBLS12381PoP failed: %v", err)
	}
	                                                                        
	mRes2, err := BuildMinerRegisterTx(priv, base(13), MinerRegisterParams{
		Amount: "32000000000", Endpoint: "198.51.100.10:8545", SecpKeyFile: secpFile,
	})
	if err != nil || mRes2.GeneratedSecp || mRes2.Secp256k1PubHex != mRes.Secp256k1PubHex || mRes2.BLS12381PubHex != mRes.BLS12381PubHex {
		t.Fatalf("reload secp key file mismatch: err=%v res2=%+v", err, mRes2)
	}
	                                                                                       
	if _, err := BuildMinerRegisterTx(priv, base(13), MinerRegisterParams{Amount: "32000000000", Endpoint: "198.51.100.10:8545"}); err == nil {
		t.Fatal("BuildMinerRegisterTx must reject missing secp key file and hex")
	}
	addCase("miner_register", mRes.Tx, mRes.TxID, nil)

	                
	tx, id, err = BuildMinerExitTx(priv, base(14))
	addCase("miner_exit", tx, id, err)

	                    
	tx, id, err = BuildWitnessStakeTx(priv, base(15), pb.OrderOp_ADD, "1000000000")
	addCase("witness_stake_add", tx, id, err)
	tx, id, err = BuildWitnessStakeTx(priv, base(16), pb.OrderOp_REMOVE, "500000000")
	addCase("witness_stake_remove", tx, id, err)

	                                                                      
	tx, id, err = BuildGovProposeTx(priv, base(17), "Update Buyback", "v1.1 params",
		[]*pb.GovParamChange{{Key: "min_runtime_fee", Value: "1000"}},
		[]*pb.GovOracleAction{{Kind: pb.GovOracleActionKind_GOV_ORACLE_EMERGENCY_HALT, TargetPair: protocol.OraclePerpPair("BTC"), HaltFlag: true}},
	)
	addCase("gov_propose", tx, id, err)

	               
	tx, id, err = BuildGovVoteTx(priv, base(18), 1, pb.GovVoteOption_GOV_VOTE_YES)
	addCase("gov_vote_yes", tx, id, err)
	tx, id, err = BuildGovVoteTx(priv, base(19), 2, pb.GovVoteOption_GOV_VOTE_NO)
	addCase("gov_vote_no", tx, id, err)

	                                                            
	funds, err := ParseTokenAmounts("FB:100000000,ETH.DAI:50000000000000000000")
	if err != nil {
		t.Fatalf("ParseTokenAmounts: %v", err)
	}
	sSecp, err := BuildSessionCreateTx(priv, base(20), SessionCreateParams{
		SessionAlgo:     pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX,
		AllowedPairs:    []string{"FB_ETH.DAI", "BTC_ETH.DAI"},
		MaxLeverage:     10,
		ExpiresAtHeight: actH + 1000,
		InitialFunds:    funds,
	})
	if err != nil {
		t.Fatalf("BuildSessionCreateTx secp256k1: %v", err)
	}
	if !protocol.IsSessionAddress(sSecp.SessionAddress) || sSecp.GeneratedPrivSeedHex == "" {
		t.Fatalf("unexpected secp session result: %+v", sSecp)
	}
	addCase("session_create_secp256k1", sSecp.Tx, sSecp.TxID, nil)

	sPQ, err := BuildSessionCreateTx(priv, base(21), SessionCreateParams{
		SessionAlgo:     pb.SignAlgo_SIGN_ALGO_ML_DSA_65,
		AllowedPairs:    []string{"ETH_ETH.DAI"},
		MaxLeverage:     5,
		ExpiresAtHeight: actH + 2000,
		InitialFunds:    funds,
	})
	if err != nil {
		t.Fatalf("BuildSessionCreateTx mldsa65: %v", err)
	}
	if !protocol.IsSessionAddress(sPQ.SessionAddress) || len(sPQ.Tx.GetSessionCreateTx().GetSessionPublicKey()) != protocol.MLDSA65PublicKeySize {
		t.Fatalf("unexpected mldsa65 session result: %+v", sPQ)
	}
	addCase("session_create_mldsa65", sPQ.Tx, sPQ.TxID, nil)

	                   
	tx, id, err = BuildSessionFundTx(priv, base(22), sSecp.SessionID, funds)
	addCase("session_fund", tx, id, err)

	                                            
	tx, id, err = BuildSessionWithdrawTx(priv, base(23), sSecp.SessionID, funds[:1])
	addCase("session_withdraw_partial", tx, id, err)
	tx, id, err = BuildSessionWithdrawTx(priv, base(24), sPQ.SessionID, nil)
	addCase("session_withdraw_all", tx, id, err)

	                     
	tx, id, err = BuildSessionRevokeTx(priv, base(25), sSecp.SessionID)
	addCase("session_revoke", tx, id, err)

	                                                                                                 
	for _, tc := range cases {
		if tc.txID == "" || tc.tx.GetBase().GetTxId() != tc.txID {
			t.Fatalf("%s: empty or mismatched txID", tc.name)
		}
		if err := txverify.VerifyAtHeight(tc.tx, chainID, actH); err != nil {
			t.Errorf("%s: VerifyAtHeight(H=%d) failed: %v", tc.name, actH, err)
		}
		wire, err := proto.Marshal(tc.tx)
		if err != nil {
			t.Fatalf("%s: marshal: %v", tc.name, err)
		}
		var decoded pb.AnyTx
		if err := proto.Unmarshal(wire, &decoded); err != nil {
			t.Fatalf("%s: unmarshal: %v", tc.name, err)
		}
		if err := txverify.VerifyAtHeight(&decoded, chainID, actH+10); err != nil {
			t.Errorf("%s: VerifyAtHeight after protobuf roundtrip failed: %v", tc.name, err)
		}
	}
}

func TestCLIOfflineFormatsAndMockRPC(t *testing.T) {
	dir := t.TempDir()
	ksPath := filepath.Join(dir, "wallet.json")
	pass := "test-pass-2026"

	            
	var out, errBuf bytes.Buffer
	if err := run([]string{"--help"}, &out, &errBuf); err != nil {
		t.Fatalf("help failed: %v", err)
	}
	if !strings.Contains(out.String(), "session-create") || !strings.Contains(out.String(), "miner-register") || !strings.Contains(out.String(), "spot:") || !strings.Contains(out.String(), "perp:") {
		t.Fatalf("help output missing commands or pair syntax: %s", out.String())
	}

	                      
	out.Reset()
	if err := run([]string{"keygen", "--keystore", ksPath, "--passphrase", pass}, &out, &errBuf); err != nil {
		t.Fatalf("keygen failed: %v", err)
	}
	var keygenResp map[string]any
	if err := json.Unmarshal(out.Bytes(), &keygenResp); err != nil {
		t.Fatalf("parse keygen output: %v", err)
	}
	pqAddr, _ := keygenResp["address"].(string)
	if !protocol.IsCanonicalPQAddress(pqAddr) {
		t.Fatalf("invalid generated pq address: %q", pqAddr)
	}

	out.Reset()
	if err := run([]string{"address", "--keystore", ksPath}, &out, &errBuf); err != nil {
		t.Fatalf("address failed: %v", err)
	}
	if !strings.Contains(out.String(), pqAddr) {
		t.Fatalf("address output mismatch: %s", out.String())
	}

	                                                     
	_, _, _, dstPQ, err := utils.GenerateMLDSA65Key()
	if err != nil {
		t.Fatalf("GenerateMLDSA65Key: %v", err)
	}
	out.Reset()
	if err := run([]string{
		"transfer", "--keystore", ksPath, "--passphrase", pass,
		"--nonce", "1", "--to", dstPQ, "--token", "FB", "--amount", "12345",
		"--offline", "--format", "hex",
	}, &out, &errBuf); err != nil {
		t.Fatalf("offline hex transfer failed: %v", err)
	}
	rawHex, err := hex.DecodeString(strings.TrimSpace(out.String()))
	if err != nil {
		t.Fatalf("decode tx hex: %v", err)
	}
	var decodedHex pb.AnyTx
	if err := proto.Unmarshal(rawHex, &decodedHex); err != nil {
		t.Fatalf("unmarshal hex tx: %v", err)
	}
	if err := txverify.VerifyAtHeight(&decodedHex, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err != nil {
		t.Fatalf("verify offline hex tx: %v", err)
	}

	out.Reset()
	if err := run([]string{
		"session-create", "--keystore", ksPath, "--passphrase", pass,
		"--nonce", "2", "--algo", "mldsa65", "--pairs", "spot:BTC_ETH.DAI,perp:BTC_ETH.DAI,FB_ETH.DAI",
		"--max-leverage", "5", "--expires-at", "160000", "--funds", "FB:1000000",
		"--offline", "--format", "json",
	}, &out, &errBuf); err != nil {
		t.Fatalf("offline json session-create failed: %v", err)
	}
	var sessResp struct {
		TxBase64     string   `json:"tx_base64"`
		AllowedPairs []string `json:"allowed_pairs"`
	}
	if err := json.Unmarshal(out.Bytes(), &sessResp); err != nil {
		t.Fatalf("parse session-create json: %v", err)
	}
	wantPairs := []string{assetid.BTC + "_" + assetid.ETHDAI, protocol.OraclePerpPair("BTC"), assetid.FB + "_" + assetid.ETHDAI}
	if len(sessResp.AllowedPairs) != len(wantPairs) || sessResp.AllowedPairs[0] != wantPairs[0] || sessResp.AllowedPairs[1] != wantPairs[1] || sessResp.AllowedPairs[2] != wantPairs[2] {
		t.Fatalf("unexpected allowed_pairs in session-create output: got=%v want=%v", sessResp.AllowedPairs, wantPairs)
	}
	rawB64, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sessResp.TxBase64))
	if err != nil {
		t.Fatalf("decode tx base64: %v", err)
	}
	var decodedB64 pb.AnyTx
	if err := proto.Unmarshal(rawB64, &decodedB64); err != nil {
		t.Fatalf("unmarshal base64 tx: %v", err)
	}
	if err := txverify.VerifyAtHeight(&decodedB64, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err != nil {
		t.Fatalf("verify offline base64 tx: %v", err)
	}

	                                                                                                            
	var txHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read error", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/getaccountbalances":
			var req pb.GetAccountBalancesRequest
			if err := proto.Unmarshal(body, &req); err != nil || req.Address != pqAddr {
				http.Error(w, "bad address", http.StatusBadRequest)
				return
			}
			resp := &pb.GetAccountBalancesResponse{
				Balances: map[string]*pb.TokenBalance{
					assetid.FB:     {Balance: "987654321", MinerLockedBalance: "32000000000"},
					assetid.ETHDAI: {Balance: "500000000000000000000"},
				},
			}
			data, _ := proto.Marshal(resp)
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(data)

		case "/tx":
			txHits.Add(1)
			var tx pb.AnyTx
			if err := proto.Unmarshal(body, &tx); err != nil {
				http.Error(w, "bad proto", http.StatusBadRequest)
				return
			}
			if err := txverify.VerifyAtHeight(&tx, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err != nil {
				http.Error(w, "verify failed: "+err.Error(), http.StatusBadRequest)
				return
			}
			data, _ := proto.Marshal(&pb.StatusResponse{Status: "ok", Info: "Tx received"})
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(data)

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	               
	out.Reset()
	if err := run([]string{"balance", "--rpc", srv.URL, "--keystore", ksPath}, &out, &errBuf); err != nil {
		t.Fatalf("balance rpc failed: %v", err)
	}
	if !strings.Contains(out.String(), "987654321") || !strings.Contains(out.String(), "500000000000000000000") {
		t.Fatalf("unexpected balance output: %s", out.String())
	}

	                                                  
	out.Reset()
	if err := run([]string{
		"transfer", "--keystore", ksPath, "--passphrase", pass,
		"--nonce", "3", "--to", dstPQ, "--token", "FB", "--amount", "100",
		"--rpc", srv.URL, "--offline",
	}, &out, &errBuf); err != nil {
		t.Fatalf("offline+rpc transfer failed: %v", err)
	}
	if txHits.Load() != 0 {
		t.Fatalf("--offline must not send RPC requests, hits=%d", txHits.Load())
	}

	                                                                             
	out.Reset()
	if err := run([]string{"miner-register", "--keystore", ksPath, "--passphrase", pass, "--amount", "32000000000", "--endpoint", "198.51.100.10:8545", "--offline"}, &out, &errBuf); err == nil {
		t.Fatal("miner-register CLI must reject missing --secp-key-file and --secp-key-hex")
	}

	               
	out.Reset()
	if err := run([]string{
		"transfer", "--keystore", ksPath, "--passphrase", pass,
		"--nonce", "4", "--to", dstPQ, "--token", "FB", "--amount", "100",
		"--rpc", srv.URL,
	}, &out, &errBuf); err != nil {
		t.Fatalf("online broadcast transfer failed: %v", err)
	}
	if txHits.Load() != 1 {
		t.Fatalf("expected 1 broadcast hit, got %d", txHits.Load())
	}
	var broadcastResp map[string]any
	if err := json.Unmarshal(out.Bytes(), &broadcastResp); err != nil {
		t.Fatalf("parse broadcast response: %v", err)
	}
	if broadcastResp["broadcasted"] != true || broadcastResp["rpc_status"] != "ok" {
		t.Fatalf("unexpected broadcast output: %+v", broadcastResp)
	}
}

func TestNewPQWalletCommandsSignVerifyAndValidate(t *testing.T) {
	priv, _, _, _, err := utils.GenerateMLDSA65Key()
	if err != nil {
		t.Fatal(err)
	}
	base := TxBaseOpts{ChainID: protocol.ProductionChainID, Nonce: 10, Fee: "1000"}
	checkRoundTrip := func(name string, tx *pb.AnyTx) {
		t.Helper()
		raw, err := proto.Marshal(tx)
		if err != nil {
			t.Fatalf("%s marshal: %v", name, err)
		}
		var back pb.AnyTx
		if err := proto.Unmarshal(raw, &back); err != nil {
			t.Fatalf("%s unmarshal: %v", name, err)
		}
		if err := txverify.VerifyAtHeight(&back, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err != nil {
			t.Fatalf("%s verify: %v", name, err)
		}
	}

	                                                                                     
	addStakeTx, _, err := BuildMinerAddStakeTx(priv, base, "500000000")
	if err != nil {
		t.Fatalf("miner-add-stake failed: %v", err)
	}
	m := addStakeTx.GetMinerTx()
	if m == nil || m.Op != pb.OrderOp_ADD || m.Amount != "500000000" || m.MinerAddress != "" || m.Endpoint != "" || m.RewardAddress != "" || len(m.Bls12381PublicKey) != 0 || len(m.Secp256K1PublicKey) != 0 {
		t.Fatalf("unexpected miner-add-stake payload: %+v", m)
	}
	checkRoundTrip("miner-add-stake", addStakeTx)
	for _, bad := range []string{"", "0", "01", "-5", "abc"} {
		if _, _, err := BuildMinerAddStakeTx(priv, base, bad); err == nil {
			t.Fatalf("miner-add-stake should reject %q", bad)
		}
	}

	                                                                       
	cancelTx, _, err := BuildFrostWithdrawCancelTx(priv, base, "wd-123", nil)
	if err != nil {
		t.Fatalf("frost-withdraw-cancel failed: %v", err)
	}
	checkRoundTrip("frost-withdraw-cancel", cancelTx)
	origReq, _, err := BuildWithdrawTx(priv, base, WithdrawParams{Chain: "eth", Asset: "ETH.DAI", To: "0x0000000000000000000000000000000000000001", Amount: "100"})
	if err != nil {
		t.Fatal(err)
	}
	origBytes, _ := proto.Marshal(origReq)
	cancelWithProof, _, err := BuildFrostWithdrawCancelTx(priv, base, "wd-legacy", origBytes)
	if err != nil {
		t.Fatalf("frost-withdraw-cancel with proof failed: %v", err)
	}
	checkRoundTrip("frost-withdraw-cancel-proof", cancelWithProof)
	if _, _, err := BuildFrostWithdrawCancelTx(priv, base, "", nil); err == nil {
		t.Fatal("empty withdraw-id must fail")
	}
	badOrig, _ := proto.Marshal(addStakeTx)
	if _, _, err := BuildFrostWithdrawCancelTx(priv, base, "wd-legacy", badOrig); err == nil {
		t.Fatal("wrong original_request_tx type must fail")
	}

	                                                                                 
	btcHash := strings.Repeat("ab", 32)
	btcTx, _, err := BuildRechargeRequestTx(priv, base, RechargeRequestParams{
		Chain: "btc", NativeTxHash: btcHash, NativeVout: 1, NativeScriptHex: "5120" + strings.Repeat("01", 32), Amount: "100000",
	})
	if err != nil {
		t.Fatalf("btc recharge-request failed: %v", err)
	}
	if btcTx.GetWitnessRequestTx().GetRechargeFee() != "1000000" {
		t.Fatalf("default recharge fee mismatch: %s", btcTx.GetWitnessRequestTx().GetRechargeFee())
	}
	checkRoundTrip("btc-recharge", btcTx)

	ethTx, _, err := BuildRechargeRequestTx(priv, base, RechargeRequestParams{
		Chain: "eth", NativeTxHash: "0x" + btcHash, NativeContract: "", VaultID: 1, DepositEventIndex: 2, Amount: "1000000",
		HasVaultID: true, HasEventIndex: true,
	})
	if err != nil {
		t.Fatalf("eth recharge-request failed: %v", err)
	}
	if ethTx.GetWitnessRequestTx().GetDepositProtocol() != protocol.DepositProtocolVault {
		t.Fatalf("default deposit protocol mismatch: %d", ethTx.GetWitnessRequestTx().GetDepositProtocol())
	}
	checkRoundTrip("eth-recharge", ethTx)

	negatives := []RechargeRequestParams{
		{Chain: "btc", NativeTxHash: strings.ToUpper(btcHash), NativeScriptHex: "5120" + strings.Repeat("01", 32), Amount: "10"},
		{Chain: "btc", NativeTxHash: btcHash, NativeScriptHex: "5120" + strings.Repeat("01", 32), Amount: "10", HasVaultID: true, VaultID: 1},
		{Chain: "btc", NativeTxHash: btcHash, NativeScriptHex: "5120" + strings.Repeat("01", 32), Amount: "10", NativeContract: "0xabc"},
		{Chain: "btc", NativeTxHash: btcHash, Amount: "10"},
		{Chain: "eth", NativeTxHash: "0x" + btcHash, Amount: "10", NativeVout: 1},
		{Chain: "eth", NativeTxHash: "0x" + btcHash, Amount: "10", NativeScriptHex: "5120aa"},
		{Chain: "eth", NativeTxHash: "0x" + btcHash, Amount: "10", HasProtocol: true, DepositProtocol: 1},
		{Chain: "sol", NativeTxHash: btcHash, Amount: "10"},
	}
	for i, tc := range negatives {
		if _, _, err := BuildRechargeRequestTx(priv, base, tc); err == nil {
			t.Fatalf("recharge negative[%d] should have failed: %+v", i, tc)
		}
	}
}
