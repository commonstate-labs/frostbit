package vm

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"

	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/utils"

	"github.com/btcsuite/btcd/btcec/v2"
)

const minerRegistrationPoPDomain = "dex/miner-registration/v1"

                                                                                                                                  
func resolveMinerTxContext(sv StateView, base *pb.BaseMessage) (uint64, uint64, error) {
	chainID := networkChainIDFromView(sv)
	if chainID != 0 {
		if base != nil && base.ChainId != 0 && base.ChainId != chainID {
			return 0, 0, fmt.Errorf("transaction chain_id %d does not match executor network %d", base.ChainId, chainID)
		}
	} else if base != nil {
		chainID = base.ChainId
	}
	if sv != nil {
		if h, ok := sv.(interface{ ExecutionHeight() (uint64, bool) }); ok {
			if boundHeight, bound := h.ExecutionHeight(); bound {
				return chainID, boundHeight, nil
			}
		}
	}
	if base != nil {
		return chainID, base.ExecutedHeight, nil
	}
	return chainID, 0, nil
}

func writeMinerRegistrationField(h interface{ Write([]byte) (int, error) }, value []byte) {
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(value)))
	_, _ = h.Write(size[:])
	_, _ = h.Write(value)
}

func canonicalMinerSecpKey(base *pb.BaseMessage) ([]byte, error) {
	if base == nil || base.PublicKeys == nil {
		return nil, fmt.Errorf("missing miner secp256k1 public key")
	}
	raw := base.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]
	return canonicalCompressedSecpKeyForAddress(raw, base.FromAddress, true)
}

func canonicalCompressedSecpKeyForAddress(raw []byte, expectedAddr string, checkAddrMatch bool) ([]byte, error) {
	parsed, err := btcec.ParsePubKey(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid miner secp256k1 public key: %w", err)
	}
	canonical := parsed.SerializeCompressed()
	if !bytes.Equal(raw, canonical) {
		return nil, fmt.Errorf("miner secp256k1 public key must use compressed canonical encoding")
	}
	if checkAddrMatch {
		derived, err := utils.AddressFromSecp256k1PubKey(canonical)
		if err != nil || derived != expectedAddr {
			return nil, fmt.Errorf("miner secp256k1 public key does not match from_address")
		}
	}
	return canonical, nil
}

                                                                                                   
                                                                                      
func resolveMinerSecpAndPQKeys(tx *pb.MinerTx, account *pb.Account, sv StateView, chainID uint64, v11Active bool) (secpKey, pqPubKey []byte, err error) {
	hot := ResolveMinerHot(tx)
	if !protocol.IsCanonicalPQAddress(hot) {
		if len(tx.Secp256K1PublicKey) > 0 || len(tx.Secp256K1Proof) > 0 {
			return nil, nil, fmt.Errorf("0x miner must not provide secp256k1_public_key or secp256k1_proof")
		}
		secpKey, err = canonicalMinerSecpKey(tx.Base)
		return secpKey, nil, err
	}
	if !v11Active {
		return nil, nil, fmt.Errorf("pq1 miner registration requires v1.1 activation")
	}
	if tx.Base == nil || tx.Base.PublicKeys == nil {
		return nil, nil, fmt.Errorf("missing pq1 miner ML-DSA-65 public key")
	}
	pqPub := tx.Base.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ML_DSA_65)]
	if len(pqPub) != protocol.MLDSA65PublicKeySize {
		return nil, nil, fmt.Errorf("invalid pq1 miner ML-DSA-65 public key length")
	}
	derivedPQ, ok := protocol.DerivePQAddress(protocol.PQAddressVersionMLDSA65, pqPub)
	if !ok || derivedPQ != hot {
		return nil, nil, fmt.Errorf("ML-DSA-65 public key does not match pq1 hot address")
	}
	var existingSecp []byte
	if account != nil && account.PublicKeys != nil && account.PublicKeys.Keys != nil {
		existingSecp = account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]
	}
	if len(existingSecp) > 0 {
		                                                                   
		if len(tx.Secp256K1PublicKey) > 0 {
			if !bytes.Equal(tx.Secp256K1PublicKey, existingSecp) {
				return nil, nil, fmt.Errorf("registered miner secp256k1 key is immutable")
			}
			if len(tx.Secp256K1Proof) > 0 {
				if err := utils.VerifyMinerSecp256k1PoP(chainID, hot, existingSecp, tx.Secp256K1Proof); err != nil {
					return nil, nil, err
				}
			}
		} else if len(tx.Secp256K1Proof) > 0 {
			return nil, nil, fmt.Errorf("secp256k1_public_key is required when secp256k1_proof is provided")
		}
		return append([]byte(nil), existingSecp...), append([]byte(nil), pqPub...), nil
	}
	                                                                              
	secpKey, err = canonicalCompressedSecpKeyForAddress(tx.Secp256K1PublicKey, "", false)
	if err != nil {
		return nil, nil, fmt.Errorf("pq1 miner registration requires valid secp256k1_public_key: %w", err)
	}
	if err := utils.VerifyMinerSecp256k1PoP(chainID, hot, secpKey, tx.Secp256K1Proof); err != nil {
		return nil, nil, err
	}
	                                                                                               
	if derived0x, err := utils.AddressFromSecp256k1PubKey(secpKey); err == nil && derived0x != "" {
		if rawAcc, exists, readErr := sv.Get(keys.KeyAccount(derived0x)); readErr != nil {
			return nil, nil, fmt.Errorf("read legacy miner account: %w", readErr)
		} else if exists && len(rawAcc) > 0 {
			var legacyAcc pb.Account
			if unmarshalProtoCompat(rawAcc, &legacyAcc) == nil {
				if legacyAcc.IsMiner || legacyAcc.Index > 0 || (legacyAcc.PublicKeys != nil && len(legacyAcc.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)]) > 0) ||
					(legacyAcc.PublicKeys != nil && len(legacyAcc.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)]) > 0) {
					return nil, nil, fmt.Errorf("secp256k1 key belongs to an existing 0x miner")
				}
			}
		}
		if _, exitExists, readErr := sv.Get(keys.KeyMinerExitRecord(derived0x)); readErr != nil {
			return nil, nil, fmt.Errorf("read legacy miner exit record: %w", readErr)
		} else if exitExists {
			return nil, nil, fmt.Errorf("secp256k1 key belongs to an exiting 0x miner")
		}
	}
	return secpKey, append([]byte(nil), pqPub...), nil
}

                                                                                                                         
func bindMinerSecpKeyWithOp(sv StateView, hot string, secpKey []byte) (*WriteOp, error) {
	ownerKey := keys.KeyMinerSecp256k1PublicKeyOwner(secpKey)
	existingOwner, exists, err := sv.Get(ownerKey)
	if err != nil {
		return nil, fmt.Errorf("read miner secp256k1 key binding: %w", err)
	}
	if exists && string(existingOwner) != hot {
		return nil, fmt.Errorf("miner secp256k1 public key is already bound to another hot address")
	}
	if exists {
		return nil, nil
	}
	val := []byte(hot)
	sv.Set(ownerKey, val)
	return &WriteOp{Key: ownerKey, Value: val, Category: "miner_identity"}, nil
}

func canonicalMinerBLSKey(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("missing miner BLS public key")
	}
	point, err := utils.DeserializePublicKey(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid miner BLS public key: %w", err)
	}
	canonical, err := utils.SerializePublicKey(point)
	if err != nil {
		return nil, fmt.Errorf("serialize miner BLS public key: %w", err)
	}
	if !bytes.Equal(raw, canonical) {
		return nil, fmt.Errorf("miner BLS public key must use canonical encoding")
	}
	return canonical, nil
}

func canonicalMinerRewardAddress(hot, configured string) (string, error) {
	return canonicalMinerRewardAddressAt(hot, configured, true)
}

func canonicalMinerRewardAddressAt(hot, configured string, v11Active bool) (string, error) {
	reward := strings.TrimSpace(configured)
	if reward == "" {
		reward = hot
	}
	if !protocol.IsCanonicalUserAddress(reward, v11Active) {
		return "", fmt.Errorf("reward_address must be a canonical DEX address")
	}
	return reward, nil
}

                                                                             
                                                                              
                                                                                
                                                                            
func MinerRegistrationPoPDigest(tx *pb.MinerTx) ([]byte, error) {
	if tx == nil || tx.Base == nil || tx.Op != pb.OrderOp_ADD {
		return nil, fmt.Errorf("invalid miner registration transaction")
	}
	hot := ResolveMinerHot(tx)
	if hot == "" || hot != tx.Base.FromAddress {
		return nil, fmt.Errorf("miner_address must equal the signing hot address")
	}
	var secpKey []byte
	var err error
	if protocol.IsCanonicalPQAddress(hot) {
		secpKey, err = canonicalCompressedSecpKeyForAddress(tx.Secp256K1PublicKey, "", false)
	} else {
		secpKey, err = canonicalMinerSecpKey(tx.Base)
	}
	if err != nil {
		return nil, err
	}
	blsKey, err := canonicalMinerBLSKey(tx.BlsPublicKey)
	if err != nil {
		return nil, err
	}
	reward, err := canonicalMinerRewardAddress(hot, tx.RewardAddress)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSpace(tx.Endpoint)
	if endpoint == "" {
		return nil, fmt.Errorf("endpoint is required for miner registration")
	}
	if err := validateMinerEndpoint(endpoint); err != nil {
		return nil, err
	}
	amount, err := parsePositiveBalanceStrict("mining amount", tx.Amount)
	if err != nil {
		return nil, err
	}

	h := sha256.New()
	_, _ = h.Write([]byte(minerRegistrationPoPDomain))
	var chainID [8]byte
	binary.BigEndian.PutUint64(chainID[:], tx.Base.ChainId)
	_, _ = h.Write(chainID[:])
	writeMinerRegistrationField(h, []byte(hot))
	writeMinerRegistrationField(h, []byte(reward))
	writeMinerRegistrationField(h, []byte(endpoint))
	writeMinerRegistrationField(h, []byte(amount.String()))
	writeMinerRegistrationField(h, secpKey)
	writeMinerRegistrationField(h, blsKey)
	return h.Sum(nil), nil
}

func verifyMinerRegistrationPoP(tx *pb.MinerTx, blsKey []byte) error {
	if len(tx.BlsProof) == 0 {
		return fmt.Errorf("missing miner BLS proof-of-possession")
	}
	digest, err := MinerRegistrationPoPDigest(tx)
	if err != nil {
		return err
	}
	point, err := utils.DeserializePublicKey(blsKey)
	if err != nil {
		return fmt.Errorf("invalid miner BLS public key: %w", err)
	}
	if err := utils.BLSVerifySignature(point, string(digest), tx.BlsProof); err != nil {
		return fmt.Errorf("invalid miner BLS proof-of-possession: %w", err)
	}
	return nil
}

                                                                                                     
func canonicalMinerBLS12381Key(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("missing miner BLS12-381 public key")
	}
	if _, err := utils.DecodeCanonicalBLS12381PublicKey(raw); err != nil {
		return nil, fmt.Errorf("invalid miner BLS12-381 public key: %w", err)
	}
	return append([]byte(nil), raw...), nil
}

                                                                                                                   
func verifyMinerBLS12381PoP(chainID uint64, hotAddress string, secpKey, bls12381Key, proof []byte) error {
	if len(proof) == 0 {
		return fmt.Errorf("missing miner BLS12-381 proof-of-possession")
	}
	if err := utils.VerifyBLS12381PoP(chainID, hotAddress, secpKey, bls12381Key, proof); err != nil {
		return fmt.Errorf("invalid miner BLS12-381 proof-of-possession: %w", err)
	}
	return nil
}

                                                                                                                                    
func bindMinerBLS12381Key(sv StateView, account *pb.Account, hotAddress string, secpKey, bls12381Key []byte) (bool, error) {
	accountChanged, ownerOp, err := bindMinerBLS12381KeyWithOp(sv, account, hotAddress, secpKey, bls12381Key)
	return accountChanged || ownerOp != nil, err
}

func bindMinerBLS12381KeyWithOp(sv StateView, account *pb.Account, hotAddress string, secpKey, bls12381Key []byte) (bool, *WriteOp, error) {
	if account == nil || account.Address != hotAddress {
		return false, nil, fmt.Errorf("miner account identity mismatch")
	}
	if account.PublicKeys != nil && account.PublicKeys.Keys != nil {
		if existing := account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]; len(existing) > 0 && !bytes.Equal(existing, secpKey) {
			return false, nil, fmt.Errorf("registered miner secp256k1 key is immutable")
		}
		if existing := account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)]; len(existing) > 0 && !bytes.Equal(existing, bls12381Key) {
			return false, nil, fmt.Errorf("registered miner BLS12-381 key is immutable")
		}
	}
	ownerKey := keys.KeyMinerBLS12381PublicKeyOwner(bls12381Key)
	existingOwner, exists, err := sv.Get(ownerKey)
	if err != nil {
		return false, nil, fmt.Errorf("read miner BLS12-381 key binding: %w", err)
	}
	if exists && string(existingOwner) != hotAddress {
		return false, nil, fmt.Errorf("miner BLS12-381 public key is already bound to another hot address")
	}

	accountChanged := false
	needSecp := account.PublicKeys == nil || len(account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]) == 0
	needBLS12381 := account.PublicKeys == nil || len(account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)]) == 0
	if needSecp || needBLS12381 {
		if account.PublicKeys == nil {
			account.PublicKeys = &pb.PublicKeys{Keys: make(map[int32][]byte)}
		} else if account.PublicKeys.Keys == nil {
			account.PublicKeys.Keys = make(map[int32][]byte)
		}
		if needSecp {
			account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)] = append([]byte(nil), secpKey...)
			accountChanged = true
		}
		if needBLS12381 {
			account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)] = append([]byte(nil), bls12381Key...)
			accountChanged = true
		}
	}
	var ownerOp *WriteOp
	if !exists {
		val := []byte(hotAddress)
		sv.Set(ownerKey, val)
		ownerOp = &WriteOp{Key: ownerKey, Value: val, Category: "miner_identity"}
	}
	return accountChanged, ownerOp, nil
}

func completeRegisteredMinerIdentity(account *pb.Account, hot string, signingSecp []byte) ([]byte, error) {
	if account == nil || account.Address != hot || account.PublicKeys == nil {
		return nil, fmt.Errorf("miner identity is incomplete")
	}
	registeredSecp := account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]
	if !bytes.Equal(registeredSecp, signingSecp) {
		return nil, fmt.Errorf("registered miner secp256k1 key does not match signer")
	}
	registeredBLS, err := canonicalMinerBLSKey(account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)])
	if err != nil {
		return nil, fmt.Errorf("miner identity is incomplete: %w", err)
	}
	if strings.TrimSpace(account.Ip) == "" {
		return nil, fmt.Errorf("miner identity is incomplete: endpoint is missing")
	}
	if strings.TrimSpace(account.RewardAddress) == "" {
		return nil, fmt.Errorf("miner identity is incomplete: reward_address is missing")
	}
	if _, err := canonicalMinerRewardAddress(hot, account.RewardAddress); err != nil {
		return nil, fmt.Errorf("miner identity is incomplete: %w", err)
	}
	return registeredBLS, nil
}

func completeRegisteredMinerIdentityPhaseB(account *pb.Account, hot string, signingSecp []byte) ([]byte, error) {
	if account == nil || account.Address != hot || account.PublicKeys == nil {
		return nil, fmt.Errorf("miner identity is incomplete")
	}
	registeredSecp := account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]
	if !bytes.Equal(registeredSecp, signingSecp) {
		return nil, fmt.Errorf("registered miner secp256k1 key does not match signer")
	}
	registeredBLS12381, err := canonicalMinerBLS12381Key(account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)])
	if err != nil {
		return nil, fmt.Errorf("miner BLS12-381 identity is incomplete: %w", err)
	}
	if strings.TrimSpace(account.Ip) == "" {
		return nil, fmt.Errorf("miner identity is incomplete: endpoint is missing")
	}
	if strings.TrimSpace(account.RewardAddress) == "" {
		return nil, fmt.Errorf("miner identity is incomplete: reward_address is missing")
	}
	if _, err := canonicalMinerRewardAddress(hot, account.RewardAddress); err != nil {
		return nil, fmt.Errorf("miner identity is incomplete: %w", err)
	}
	return registeredBLS12381, nil
}

                                                                                                                                                                
func prepareMinerIdentity(tx *pb.MinerTx, account *pb.Account, sv StateView) (string, []WriteOp, error) {
	hot := ResolveMinerHot(tx)
	if account == nil || account.Address != hot {
		return "", nil, fmt.Errorf("miner account identity mismatch")
	}
	if account.IsMiner && strings.TrimSpace(account.RewardAddress) == "" {
		return "", nil, fmt.Errorf("existing miner has no fixed reward_address; migrate genesis state before accepting ADD")
	}

	chainID, height, err := resolveMinerTxContext(sv, tx.Base)
	if err != nil {
		return "", nil, err
	}
	v11Active := protocol.V11Active(chainID, height)
	secpKey, pqPubKey, err := resolveMinerSecpAndPQKeys(tx, account, sv, chainID, v11Active)
	if err != nil {
		return "", nil, err
	}
	var secpBindOp *WriteOp
	if v11Active {
		secpBindOp, err = bindMinerSecpKeyWithOp(sv, hot, secpKey)
		if err != nil {
			return "", nil, err
		}
	}
	if len(pqPubKey) > 0 {
		if account.PublicKeys == nil {
			account.PublicKeys = &pb.PublicKeys{Keys: make(map[int32][]byte)}
		} else if account.PublicKeys.Keys == nil {
			account.PublicKeys.Keys = make(map[int32][]byte)
		}
		account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ML_DSA_65)] = append([]byte(nil), pqPubKey...)
	}

	phaseAActive := protocol.BLS12381PhaseAActive(chainID, height)
	phaseBActive := protocol.BLS12381BlockCryptoActive(chainID, height)
	hasBLS12381PK := len(tx.Bls12381PublicKey) > 0
	hasBLS12381Proof := len(tx.Bls12381Proof) > 0
	if !phaseAActive {
		if hasBLS12381PK || hasBLS12381Proof {
			return "", nil, fmt.Errorf("BLS12-381 miner registration is not active at height %d", height)
		}
	} else if hasBLS12381PK != hasBLS12381Proof {
		return "", nil, fmt.Errorf("bls12381_public_key and bls12381_proof must be provided together")
	}

	rewardInput := tx.RewardAddress
	if account.RewardAddress != "" {
		if rewardInput != "" && strings.TrimSpace(rewardInput) != account.RewardAddress {
			return "", nil, fmt.Errorf("reward_address is immutable once bound")
		}
		rewardInput = account.RewardAddress
	}
	reward, err := canonicalMinerRewardAddressAt(hot, rewardInput, v11Active)
	if err != nil {
		return "", nil, err
	}

	if phaseBActive {
		r, ops, err := prepareMinerIdentityPhaseB(tx, account, sv, chainID, hot, secpKey, reward, hasBLS12381PK)
		if err == nil && secpBindOp != nil {
			ops = append(ops, *secpBindOp)
		}
		return r, ops, err
	}

	var ops []WriteOp
	if secpBindOp != nil {
		ops = append(ops, *secpBindOp)
	}
	registeredBLS, completeErr := completeRegisteredMinerIdentity(account, hot, secpKey)
	if completeErr == nil {
		if len(tx.BlsPublicKey) > 0 && !bytes.Equal(tx.BlsPublicKey, registeredBLS) {
			return "", nil, fmt.Errorf("registered miner BLS key is immutable")
		}
		if endpoint := strings.TrimSpace(tx.Endpoint); endpoint != "" && endpoint != account.Ip {
			return "", nil, fmt.Errorf("registered endpoint must be updated with MinerInfoTx")
		}
		_, bnOp, err := bindMinerBLSKey(sv, hot, registeredBLS, reward)
		if err != nil {
			return "", nil, err
		}
		if bnOp != nil {
			ops = append(ops, *bnOp)
		}
		                                                                                                                            
		if phaseAActive && hasBLS12381PK {
			bls12381Key, err := canonicalMinerBLS12381Key(tx.Bls12381PublicKey)
			if err != nil {
				return "", nil, err
			}
			if err := verifyMinerBLS12381PoP(chainID, hot, secpKey, bls12381Key, tx.Bls12381Proof); err != nil {
				return "", nil, err
			}
			_, ownerOp, err := bindMinerBLS12381KeyWithOp(sv, account, hot, secpKey, bls12381Key)
			if err != nil {
				return "", nil, err
			}
			if ownerOp != nil {
				ops = append(ops, *ownerOp)
			}
		}
		account.RewardAddress = reward
		return reward, ops, nil
	}

	                                                                                                                            
	blsKey, err := canonicalMinerBLSKey(tx.BlsPublicKey)
	if err != nil {
		return "", nil, fmt.Errorf("incomplete miner identity requires registration fields: %w", err)
	}
	if err := verifyMinerRegistrationPoP(tx, blsKey); err != nil {
		return "", nil, err
	}
	var bls12381Key []byte
	if phaseAActive {
		bls12381Key, err = canonicalMinerBLS12381Key(tx.Bls12381PublicKey)
		if err != nil {
			return "", nil, fmt.Errorf("Phase A miner registration requires BLS12-381 key: %w", err)
		}
		if err := verifyMinerBLS12381PoP(chainID, hot, secpKey, bls12381Key, tx.Bls12381Proof); err != nil {
			return "", nil, err
		}
	}
	if account.PublicKeys != nil && account.PublicKeys.Keys != nil {
		if existing := account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]; len(existing) > 0 && !bytes.Equal(existing, secpKey) {
			return "", nil, fmt.Errorf("registered miner secp256k1 key is immutable")
		}
		if existing := account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)]; len(existing) > 0 && !bytes.Equal(existing, blsKey) {
			return "", nil, fmt.Errorf("registered miner BLS key is immutable")
		}
	}
	_, bnOp, err := bindMinerBLSKey(sv, hot, blsKey, reward)
	if err != nil {
		return "", nil, err
	}
	if bnOp != nil {
		ops = append(ops, *bnOp)
	}
	if phaseAActive {
		_, ownerOp, err := bindMinerBLS12381KeyWithOp(sv, account, hot, secpKey, bls12381Key)
		if err != nil {
			return "", nil, err
		}
		if ownerOp != nil {
			ops = append(ops, *ownerOp)
		}
	}
	if account.PublicKeys == nil {
		account.PublicKeys = &pb.PublicKeys{Keys: make(map[int32][]byte)}
	} else if account.PublicKeys.Keys == nil {
		account.PublicKeys.Keys = make(map[int32][]byte)
	}
	account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)] = append([]byte(nil), secpKey...)
	account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)] = append([]byte(nil), blsKey...)
	account.Ip = strings.TrimSpace(tx.Endpoint)
	account.RewardAddress = reward
	return reward, ops, nil
}

func prepareMinerIdentityPhaseB(tx *pb.MinerTx, account *pb.Account, sv StateView, chainID uint64, hot string, secpKey []byte, reward string, hasBLS12381PK bool) (string, []WriteOp, error) {
	if len(tx.BlsProof) > 0 && len(tx.BlsPublicKey) == 0 {
		return "", nil, fmt.Errorf("bls_public_key is required when bls_proof is provided")
	}
	var existingBN256 []byte
	if account.PublicKeys != nil && account.PublicKeys.Keys != nil {
		if existing := account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]; len(existing) > 0 && !bytes.Equal(existing, secpKey) {
			return "", nil, fmt.Errorf("registered miner secp256k1 key is immutable")
		}
		existingBN256 = account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)]
	}

	                                                                                                                              
	var optionalBNKey []byte
	var optionalBNOp *WriteOp
	if len(tx.BlsPublicKey) > 0 {
		bnKey, err := canonicalMinerBLSKey(tx.BlsPublicKey)
		if err != nil {
			return "", nil, err
		}
		if len(existingBN256) > 0 {
			if !bytes.Equal(existingBN256, bnKey) {
				return "", nil, fmt.Errorf("registered miner BLS key is immutable")
			}
		} else {
			if err := verifyMinerRegistrationPoP(tx, bnKey); err != nil {
				return "", nil, err
			}
			_, bnOp, err := bindMinerBLSKey(sv, hot, bnKey, reward)
			if err != nil {
				return "", nil, err
			}
			optionalBNKey, optionalBNOp = bnKey, bnOp
		}
	}

	var ops []WriteOp
	if registeredBLS12381, err := completeRegisteredMinerIdentityPhaseB(account, hot, secpKey); err == nil {
		if endpoint := strings.TrimSpace(tx.Endpoint); endpoint != "" && endpoint != account.Ip {
			return "", nil, fmt.Errorf("registered endpoint must be updated with MinerInfoTx")
		}
		if hasBLS12381PK {
			bls12381Key, err := canonicalMinerBLS12381Key(tx.Bls12381PublicKey)
			if err != nil {
				return "", nil, err
			}
			if !bytes.Equal(bls12381Key, registeredBLS12381) {
				return "", nil, fmt.Errorf("registered miner BLS12-381 key is immutable")
			}
			if err := verifyMinerBLS12381PoP(chainID, hot, secpKey, bls12381Key, tx.Bls12381Proof); err != nil {
				return "", nil, err
			}
		}
		_, ownerOp, err := bindMinerBLS12381KeyWithOp(sv, account, hot, secpKey, registeredBLS12381)
		if err != nil {
			return "", nil, err
		}
		if optionalBNOp != nil {
			ops = append(ops, *optionalBNOp)
		}
		if len(optionalBNKey) > 0 {
			account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)] = append([]byte(nil), optionalBNKey...)
		}
		if ownerOp != nil {
			ops = append(ops, *ownerOp)
		}
		account.RewardAddress = reward
		return reward, ops, nil
	}

	                                                                                                               
	endpoint := strings.TrimSpace(tx.Endpoint)
	if existingEP := strings.TrimSpace(account.Ip); existingEP != "" {
		if endpoint != "" && endpoint != existingEP {
			return "", nil, fmt.Errorf("registered endpoint must be updated with MinerInfoTx")
		}
		endpoint = existingEP
	} else {
		if endpoint == "" {
			return "", nil, fmt.Errorf("endpoint is required for miner registration")
		}
		if err := validateMinerEndpoint(endpoint); err != nil {
			return "", nil, err
		}
	}
	bls12381Key, err := canonicalMinerBLS12381Key(tx.Bls12381PublicKey)
	if err != nil {
		return "", nil, fmt.Errorf("Phase B miner registration requires BLS12-381 key: %w", err)
	}
	if err := verifyMinerBLS12381PoP(chainID, hot, secpKey, bls12381Key, tx.Bls12381Proof); err != nil {
		return "", nil, err
	}
	_, ownerOp, err := bindMinerBLS12381KeyWithOp(sv, account, hot, secpKey, bls12381Key)
	if err != nil {
		return "", nil, err
	}
	if optionalBNOp != nil {
		ops = append(ops, *optionalBNOp)
	}
	if len(optionalBNKey) > 0 {
		account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)] = append([]byte(nil), optionalBNKey...)
	}
	if ownerOp != nil {
		ops = append(ops, *ownerOp)
	}
	account.Ip = endpoint
	account.RewardAddress = reward
	return reward, ops, nil
}

func bindMinerBLSKey(sv StateView, hot string, blsKey []byte, reward string) (string, *WriteOp, error) {
	key := keys.KeyMinerBLSPublicKeyOwner(blsKey)
	value, exists, err := sv.Get(key)
	if err != nil {
		return "", nil, fmt.Errorf("read miner BLS key binding: %w", err)
	}
	if exists && string(value) != hot {
		return "", nil, fmt.Errorf("miner BLS public key is already bound to another hot address")
	}
	if exists {
		return reward, nil, nil
	}
	op := &WriteOp{Key: key, Value: []byte(hot), Category: "miner_identity"}
	return reward, op, nil
}
