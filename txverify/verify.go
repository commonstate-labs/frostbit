                                                                                                                  
  
                  
                                                                                                        
                                                                                                                               
                                                                                                            
                                                                                                                 
                                                                                         
package txverify

import (
	"crypto/sha256"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
	"fmt"
	"strconv"
	"sync"
)

const verifiedSignatureCacheLimit = 131072

var verifiedSignatureCache = struct {
	sync.RWMutex
	seen map[string]struct{}
	keys []string
	next int
}{seen: make(map[string]struct{}, verifiedSignatureCacheLimit), keys: make([]string, 0, verifiedSignatureCacheLimit)}

func verifiedSignatureCacheKey(base *pb.BaseMessage, expectedChainID uint64, pubBytes []byte) string {
	pubHash := sha256.Sum256(pubBytes)
	sigHash := sha256.Sum256(base.Signature)
	return strconv.FormatUint(expectedChainID, 10) + "|" + base.TxId + "|" + base.FromAddress + "|" + string(pubHash[:]) + "|" + string(sigHash[:])
}

func verifiedSignatureCached(key string) bool {
	verifiedSignatureCache.RLock()
	defer verifiedSignatureCache.RUnlock()
	_, ok := verifiedSignatureCache.seen[key]
	return ok
}

func rememberVerifiedSignature(key string) {
	verifiedSignatureCache.Lock()
	defer verifiedSignatureCache.Unlock()
	if _, ok := verifiedSignatureCache.seen[key]; ok {
		return
	}
	if len(verifiedSignatureCache.keys) < verifiedSignatureCacheLimit {
		verifiedSignatureCache.keys = append(verifiedSignatureCache.keys, key)
	} else {
		old := verifiedSignatureCache.keys[verifiedSignatureCache.next]
		delete(verifiedSignatureCache.seen, old)
		verifiedSignatureCache.keys[verifiedSignatureCache.next] = key
		verifiedSignatureCache.next = (verifiedSignatureCache.next + 1) % verifiedSignatureCacheLimit
	}
	verifiedSignatureCache.seen[key] = struct{}{}
}

                                                                                   
                                                                                 
func Verify(tx *pb.AnyTx, expectedChainID uint64) error {
	return verify(tx, expectedChainID, false, false)
}

                                                                               
                                                                            
func VerifyAtHeight(tx *pb.AnyTx, expectedChainID, blockHeight uint64) error {
	historicalFees := protocol.UseHistoricalLocal20EVMFee(expectedChainID, blockHeight)
	metaHeight := protocol.TokenMetadataActivationHeight(expectedChainID)
	legacyMetadata := metaHeight > 0 && blockHeight < metaHeight
	return verify(tx, expectedChainID, historicalFees, legacyMetadata)
}

func verify(tx *pb.AnyTx, expectedChainID uint64, historicalFees, legacyMetadata bool) error {
	if tx == nil {
		return fmt.Errorf("nil transaction")
	}
	base := tx.GetBase()
	if base == nil {
		return fmt.Errorf("missing base message")
	}
	if base.TxId == "" {
		return fmt.Errorf("empty tx id")
	}
	if tx.GetContent() == nil {
		return fmt.Errorf("transaction content is empty (no oneof set)")
	}
	if base.ChainId != expectedChainID {
		return fmt.Errorf("InvalidChainID: got %d, want %d", base.ChainId, expectedChainID)
	}
	if err := validateAccountDestination(tx); err != nil {
		return err
	}
	if issue := tx.GetIssueTokenTx(); issue != nil {
		if err := validateIssuanceID(base.TxId); err != nil {
			return err
		}
		if protocol.TokenMetadataActivationHeight(expectedChainID) == 0 || legacyMetadata {
			if issue.Metadata != nil {
				return fmt.Errorf("token metadata is not active for this chain or block height")
			}
		} else if err := pb.ValidateIssueTokenMetadata(issue.Metadata); err != nil {
			return err
		}
	}
	if base.WalletValidUntilHeight != 0 {
		return verifyLocal20WalletAction(tx, expectedChainID, legacyMetadata)
	}
	if err := validateAssetReferences(tx); err != nil {
		return err
	}
	if guardianTx := tx.GetFrostGuardianSignatureTx(); guardianTx != nil {
		return verifyFrostGuardianSignatureTx(tx, base, guardianTx)
	}
	if raw := tx.GetTransaction().GetEvmRawTx(); len(raw) != 0 {
		return verifyLocal20EVMTransfer(tx, raw, expectedChainID, historicalFees)
	}
	if stake := tx.GetWitnessStakeTx(); len(stake.GetWalletSignature()) != 0 || stake.GetValidUntilHeight() != 0 {
		return verifyLocal20WitnessStake(tx, stake, expectedChainID)
	}

	                                                                            
	if canonical := tx.GenerateTxID(); canonical != base.TxId {
		return fmt.Errorf("tx_id mismatch: got %s, canonical %s", base.TxId, canonical)
	}
	if len(base.Signature) == 0 {
		return fmt.Errorf("missing signature")
	}
	if base.PublicKeys == nil || len(base.PublicKeys.Keys) == 0 {
		return fmt.Errorf("missing public_keys")
	}
	pubBytes := base.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]
	if len(pubBytes) == 0 {
		return fmt.Errorf("missing secp256k1 public key")
	}
	cacheKey := verifiedSignatureCacheKey(base, expectedChainID, pubBytes)
	if verifiedSignatureCached(cacheKey) {
		return nil
	}
	digest := sha256.Sum256([]byte(base.TxId))
	if err := utils.VerifyDexAccountSignature(pubBytes, digest[:], base.Signature, base.FromAddress); err != nil {
		return err
	}
	rememberVerifiedSignature(cacheKey)
	return nil
}

func verifyFrostGuardianSignatureTx(tx *pb.AnyTx, base *pb.BaseMessage, g *pb.FrostGuardianSignatureTx) error {
	if base.FromAddress != "" || base.Fee != "0" || base.Nonce != 0 || len(base.Signature) != 0 ||
		(base.PublicKeys != nil && len(base.PublicKeys.Keys) != 0) ||
		base.TargetHeight != 0 || base.OnlyProposer != "" || base.WalletValidUntilHeight != 0 {
		return fmt.Errorf("invalid guardian signature tx base message")
	}
	if canonical := tx.GenerateTxID(); canonical != base.TxId {
		return fmt.Errorf("tx_id mismatch: got %s, canonical %s", base.TxId, canonical)
	}
	isBTC := false
	switch g.Chain {
	case "btc":
		isBTC = true
	case "eth", "bnb", "base", "arb", "trx":
	default:
		return fmt.Errorf("invalid guardian signature chain: %q", g.Chain)
	}
	if g.KeyEpoch == 0 || g.JobId == "" || len(g.JobId) > 256 || len(g.TemplateHash) != 32 || len(g.Signatures) == 0 || len(g.Signatures) > 500 {
		return fmt.Errorf("invalid guardian signature payload")
	}
	for i, sig := range g.Signatures {
		                                                                                                              
		if isBTC {
			if len(sig) != 64 {
				return fmt.Errorf("invalid guardian signature[%d] length %d, want 64", i, len(sig))
			}
			continue
		}
		if len(sig) != 64 && len(sig) != 96 {
			return fmt.Errorf("invalid guardian signature[%d] length %d, want 64 or 96", i, len(sig))
		}
	}
	return nil
}
