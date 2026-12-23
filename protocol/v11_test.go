package protocol

import (
	"bytes"
	"strings"
	"testing"

	"dex/assetid"
	"dex/pb"
)

func TestPQAddressBech32mStrictValidation(t *testing.T) {
	pub := bytes.Repeat([]byte{0x42}, MLDSA65PublicKeySize)
	addr, ok := DerivePQAddress(PQAddressVersionMLDSA65, pub)
	if !ok {
		t.Fatal("DerivePQAddress failed")
	}
	if len(addr) != PQAddressLength || !strings.HasPrefix(addr, "pq1q") {
		t.Fatalf("unexpected pq address: %q (len=%d)", addr, len(addr))
	}
	if strings.ContainsAny(addr, "_|") {
		t.Fatalf("pq address must not contain _ or |: %q", addr)
	}
	ver, digest, ok := DecodePQAddress(addr)
	if !ok || ver != PQAddressVersionMLDSA65 || digest != ComputePQAddressDigest(PQAddressVersionMLDSA65, pub) {
		t.Fatalf("DecodePQAddress mismatch: ok=%v ver=%d", ok, ver)
	}
	if !IsCanonicalPQAddress(addr) || !IsCanonicalAccountAddress(addr) || IsCanonicalEVMAddress(addr) || IsSessionAddress(addr) {
		t.Fatalf("address classifier mismatch for %q", addr)
	}
	if !IsCanonicalUserAddress(addr, true) || IsCanonicalUserAddress(addr, false) {
		t.Fatal("IsCanonicalUserAddress must honor v11Active gate")
	}

	               
	if IsCanonicalPQAddress(strings.ToUpper(addr)) {
		t.Fatal("uppercase pq address accepted")
	}
	                                          
	mut := []byte(addr)
	if mut[len(mut)-1] == 'q' {
		mut[len(mut)-1] = 'p'
	} else {
		mut[len(mut)-1] = 'q'
	}
	if IsCanonicalPQAddress(string(mut)) {
		t.Fatal("corrupted checksum accepted")
	}
	                                   
	v1Addr, ok := DerivePQAddress(PQAddressVersionSLHDSA, pub)
	if !ok || !strings.HasPrefix(v1Addr, "pq1p") {
		t.Fatalf("expected valid syntactic v1 address, got %q ok=%v", v1Addr, ok)
	}
	if IsCanonicalPQAddress(v1Addr) {
		t.Fatal("reserved SLH-DSA version 1 must be rejected in v1.1")
	}
	                                    
	five, _ := convertBits(digest[:], 8, 5, true)
	data := append([]byte{PQAddressVersionMLDSA65}, five...)
	vals := append(bech32HRPExpand(PQAddressHRP), data...)
	vals = append(vals, 0, 0, 0, 0, 0, 0)
	legacyMod := bech32Polymod(vals) ^ 1
	var legacy strings.Builder
	legacy.WriteString("pq1")
	for _, d := range data {
		legacy.WriteByte(bech32Charset[d])
	}
	for i := 0; i < 6; i++ {
		legacy.WriteByte(bech32Charset[(legacyMod>>uint(5*(5-i)))&31])
	}
	if IsCanonicalPQAddress(legacy.String()) {
		t.Fatal("legacy bech32 checksum constant 1 must be rejected")
	}

	                                   
	typ, kb, ok := DecodeCanonicalAccountKey(addr)
	if !ok || typ != 1 || len(kb) != 33 || kb[0] != 0 || !bytes.Equal(kb[1:], digest[:]) {
		t.Fatalf("DecodeCanonicalAccountKey pq failed: ok=%v typ=%d len=%d", ok, typ, len(kb))
	}
}

func TestSessionAndV11Boundaries(t *testing.T) {
	sid := DeriveSessionID(ProductionChainID, "0x1111111111111111111111111111111111111111", 7, 1, bytes.Repeat([]byte{0x02}, 33))
	saddr := SessionAddressFromID(sid)
	if !IsSessionAddress(saddr) || IsCanonicalAccountAddress(saddr) || IsCanonicalUserAddress(saddr, true) {
		t.Fatalf("session address classification invalid: %q", saddr)
	}
	gotID, ok := SessionIDFromAddress(saddr)
	if !ok || gotID != sid {
		t.Fatalf("SessionIDFromAddress failed: got=%q want=%q", gotID, sid)
	}
	if !IsValidSessionPair(OraclePerpPair("BTC")) || !IsValidSessionPair(assetid.FB+"_"+assetid.ETHDAI) {
		t.Fatal("valid session pairs rejected")
	}
	if IsValidSessionPair(OraclePerpPair("FB")) || IsValidSessionPair(assetid.FB+"_"+assetid.FB) {
		t.Fatal("forbidden session pairs accepted")
	}

	if V11ActivationHeight(ProductionChainID) != 200000 || V11Active(ProductionChainID, 199999) || !V11Active(ProductionChainID, 200000) {
		t.Fatal("51025 v1.1 activation boundary mismatch")
	}
	if V11ActivationHeight(Local20ChainID) != 2 || V11Active(Local20ChainID, 1) || !V11Active(Local20ChainID, 2) {
		t.Fatal("Local20 v1.1 activation boundary mismatch")
	}
	if GovExecutionDelayForRisk(ProductionChainID, true) != 17280 || GovExecutionDelayForRisk(ProductionChainID, false) != 100 {
		t.Fatal("51025 gov risk delay mismatch")
	}
	if !IsHighRiskGovOracleAction(pb.GovOracleActionKind_GOV_ORACLE_UPSERT_MODULE) ||
		IsHighRiskGovOracleAction(pb.GovOracleActionKind_GOV_ORACLE_EMERGENCY_HALT) ||
		IsHighRiskGovOracleAction(pb.GovOracleActionKind_GOV_ORACLE_UPDATE_MARKET_SAFE) {
		t.Fatal("gov oracle risk classification mismatch")
	}
}
