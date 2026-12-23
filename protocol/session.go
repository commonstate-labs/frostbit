package protocol

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strings"

	"dex/assetid"
)

const (
	MaxSessionsPerOwner      = 16
	MaxSessionAllowedPairs   = 32
	MaxSessionFundsPerTx     = 16
	MaxSessionTTLBlocks      = VaultCommitteeTermBlocks                            
	Local20MaxSessionTTL     = uint64(5000)
	SessionExpiryScanPage    = 64
	sessionIDDomain          = "FrostBit:SessionID:v1\x00"
	MLDSA65PublicKeySize     = 1952
	MLDSA65SignatureSize     = 3309
	Secp256k1CompressedSize  = 33
	SessionAllowedKindCount  = 5
)

                                                                               
func MaxSessionTTLForChain(chainID uint64) uint64 {
	if chainID == Local20ChainID {
		return Local20MaxSessionTTL
	}
	return MaxSessionTTLBlocks
}

                                                               
func DeriveSessionID(chainID uint64, owner string, ownerNonce uint64, algo byte, pubKey []byte) string {
	var u64 [8]byte
	h := sha256.New()
	h.Write([]byte(sessionIDDomain))
	binary.BigEndian.PutUint64(u64[:], chainID)
	h.Write(u64[:])
	h.Write([]byte(owner))
	h.Write([]byte{0})
	binary.BigEndian.PutUint64(u64[:], ownerNonce)
	h.Write(u64[:])
	h.Write([]byte{algo})
	h.Write(pubKey)
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:16])
}

                                                                                             
func SessionAddressFromID(sessionID string) string { return SessionAddressPrefix + sessionID }

                                                                          
func SessionIDFromAddress(address string) (string, bool) {
	if !IsSessionAddress(address) {
		return "", false
	}
	return address[len(SessionAddressPrefix):], true
}

                                                                                         
func IsSessionAllowedTxKind(kind string) bool {
	switch kind {
	case "order", "future_order", "future_order_cancel", "future_add_margin", "future_remove_margin":
		return true
	default:
		return false
	}
}

                                                                                                                                           
func IsValidOracleBaseCode(code string) bool {
	if len(code) < 2 || len(code) > 12 || code == "FB" {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

                                                                           
                                                                                                     
func IsValidSessionPair(pair string) bool {
	base, quote, ok := strings.Cut(pair, "_")
	if !ok || strings.Contains(quote, "_") {
		return false
	}
	if assetid.Valid(base) && assetid.Valid(quote) && base != quote {
		return true
	}
	return IsValidOracleBaseCode(base) && quote == assetid.ETHDAI
}
