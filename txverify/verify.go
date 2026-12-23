                                                                                                                  
  
                  
                                                                                                        
                                                                                                                               
                                                                                                            
                                                                                                                 
                                                                                         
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

func verifiedSignatureCacheKey(base *pb.BaseMessage, expectedChainID uint64, algo int32, pubBytes []byte) string {
	pubHash := sha256.Sum256(pubBytes)
	sigHash := sha256.Sum256(base.Signature)
	return strconv.FormatUint(expectedChainID, 10) + "|" + strconv.Itoa(int(algo)) + "|" + base.TxId + "|" + base.FromAddress + "|" + string(pubHash[:]) + "|" + string(sigHash[:])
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
	return verify(tx, expectedChainID, false, false, protocol.V11ActivationHeight(expectedChainID) > 0)
}

                                                                               
                                                                            
func VerifyAtHeight(tx *pb.AnyTx, expectedChainID, blockHeight uint64) error {
	historicalFees := protocol.UseHistoricalLocal20EVMFee(expectedChainID, blockHeight)
	metaHeight := protocol.TokenMetadataActivationHeight(expectedChainID)
	legacyMetadata := metaHeight > 0 && blockHeight < metaHeight
	v11Active := protocol.V11Active(expectedChainID, blockHeight)
	return verify(tx, expectedChainID, historicalFees, legacyMetadata, v11Active)
}

                                                                                                        
func IsV11GatedTransaction(tx *pb.AnyTx) bool {
	if tx == nil {
		return false
	}
	base := tx.GetBase()
	if base != nil && (protocol.IsCanonicalPQAddress(base.FromAddress) || protocol.IsSessionAddress(base.FromAddress)) {
		return true
	}
	if isV11OnlyTransaction(tx) {
		return true
	}
	switch c := tx.GetContent().(type) {
	case *pb.AnyTx_Transaction:
		return isV11OnlyAddr(c.Transaction.GetTo())
	case *pb.AnyTx_MintTokenTx:
		return isV11OnlyAddr(c.MintTokenTx.GetTo())
	case *pb.AnyTx_FreezeTx:
		return isV11OnlyAddr(c.FreezeTx.GetTargetAddr())
	case *pb.AnyTx_TransferOwnershipTx:
		return isV11OnlyAddr(c.TransferOwnershipTx.GetNewOwner())
	case *pb.AnyTx_WitnessRequestTx:
		return isV11OnlyAddr(c.WitnessRequestTx.GetReceiverAddress())
	case *pb.AnyTx_SetReferrerTx:
		return isV11OnlyAddr(c.SetReferrerTx.GetReferrerAddress())
	case *pb.AnyTx_MinerTx:
		return isV11OnlyAddr(c.MinerTx.GetRewardAddress())
	default:
		return false
	}
}

func isV11OnlyAddr(addr string) bool {
	return protocol.IsCanonicalPQAddress(addr) || protocol.IsSessionAddress(addr)
}

func isV11OnlyTransaction(tx *pb.AnyTx) bool {
	switch c := tx.GetContent().(type) {
	case *pb.AnyTx_SessionCreateTx,
		*pb.AnyTx_SessionFundTx,
		*pb.AnyTx_SessionWithdrawTx,
		*pb.AnyTx_SessionRevokeTx,
		*pb.AnyTx_OracleReportTx:
		return true
	case *pb.AnyTx_GovProposalTx:
		return len(c.GovProposalTx.GetOracleActions()) > 0
	case *pb.AnyTx_MinerTx:
		return len(c.MinerTx.GetSecp256K1PublicKey()) > 0 || len(c.MinerTx.GetSecp256K1Proof()) > 0
	default:
		return false
	}
}

func verify(tx *pb.AnyTx, expectedChainID uint64, historicalFees, legacyMetadata, v11Active bool) error {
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
	if !v11Active && (isV11OnlyTransaction(tx) || protocol.IsCanonicalPQAddress(base.FromAddress) || protocol.IsSessionAddress(base.FromAddress)) {
		return fmt.Errorf("v1.1 features are not active at this chain or block height")
	}
	if err := validateAccountDestination(tx, v11Active); err != nil {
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
		return verifyLocal20WalletAction(tx, expectedChainID, legacyMetadata, v11Active)
	}
	if err := validateAssetReferences(tx, v11Active); err != nil {
		return err
	}
	if guardianTx := tx.GetFrostGuardianSignatureTx(); guardianTx != nil {
		return verifyFrostGuardianSignatureTx(tx, base, guardianTx)
	}
	if raw := tx.GetTransaction().GetEvmRawTx(); len(raw) != 0 {
		if !protocol.IsCanonicalEVMAddress(base.FromAddress) {
			return fmt.Errorf("EVM raw tx requires a canonical 0x from_address")
		}
		return verifyLocal20EVMTransfer(tx, raw, expectedChainID, historicalFees)
	}
	if stake := tx.GetWitnessStakeTx(); len(stake.GetWalletSignature()) != 0 || stake.GetValidUntilHeight() != 0 {
		if !protocol.IsCanonicalEVMAddress(base.FromAddress) {
			return fmt.Errorf("wallet witness stake requires a canonical 0x from_address")
		}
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

	                                                                      
	switch {
	case protocol.IsCanonicalPQAddress(base.FromAddress):
		if !v11Active {
			return fmt.Errorf("pq1 address requires v1.1 activation")
		}
		const algo = int32(pb.SignAlgo_SIGN_ALGO_ML_DSA_65)
		pubBytes := base.PublicKeys.Keys[algo]
		if len(pubBytes) != protocol.MLDSA65PublicKeySize {
			return fmt.Errorf("missing or invalid ML-DSA-65 public key")
		}
		cacheKey := verifiedSignatureCacheKey(base, expectedChainID, algo, pubBytes)
		if verifiedSignatureCached(cacheKey) {
			return nil
		}
		if err := utils.VerifyPQAccountSignature(pubBytes, base.TxId, base.Signature, base.FromAddress); err != nil {
			return err
		}
		rememberVerifiedSignature(cacheKey)
		return nil

	case protocol.IsSessionAddress(base.FromAddress):
		if !v11Active {
			return fmt.Errorf("session address requires v1.1 activation")
		}
		if !protocol.IsSessionAllowedTxKind(tx.GetKind()) {
			return fmt.Errorf("transaction kind %q is forbidden for session key", tx.GetKind())
		}
		return verifySessionSignedTx(base, expectedChainID)

	default:
		                                                                              
		const algo = int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)
		pubBytes := base.PublicKeys.Keys[algo]
		if len(pubBytes) == 0 {
			return fmt.Errorf("missing secp256k1 public key")
		}
		cacheKey := verifiedSignatureCacheKey(base, expectedChainID, algo, pubBytes)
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
}

                                                                                                   
                                                                                            
func verifySessionSignedTx(base *pb.BaseMessage, expectedChainID uint64) error {
	if len(base.PublicKeys.Keys) != 1 {
		return fmt.Errorf("session transaction must carry exactly one signing public key")
	}
	if pubBytes, ok := base.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]; ok {
		if len(pubBytes) != protocol.Secp256k1CompressedSize {
			return fmt.Errorf("invalid session secp256k1 public key length")
		}
		cacheKey := verifiedSignatureCacheKey(base, expectedChainID, int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), pubBytes)
		if verifiedSignatureCached(cacheKey) {
			return nil
		}
		digest := sha256.Sum256([]byte(base.TxId))
		if !utils.VerifyECDSASignature(pubBytes, digest[:], base.Signature) {
			return fmt.Errorf("invalid session ECDSA signature")
		}
		rememberVerifiedSignature(cacheKey)
		return nil
	}
	if pubBytes, ok := base.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ML_DSA_65)]; ok {
		cacheKey := verifiedSignatureCacheKey(base, expectedChainID, int32(pb.SignAlgo_SIGN_ALGO_ML_DSA_65), pubBytes)
		if verifiedSignatureCached(cacheKey) {
			return nil
		}
		digest := utils.MLDSA65TxDigest(base.TxId)
		if err := utils.VerifyMLDSA65Signature(pubBytes, digest[:], base.Signature); err != nil {
			return err
		}
		rememberVerifiedSignature(cacheKey)
		return nil
	}
	return fmt.Errorf("unsupported session signing algorithm")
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
