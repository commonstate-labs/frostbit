package roast

import (
	"bytes"
	"fmt"
	"math/big"

	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/pb"
	"dex/utils"
)

func taskTweakAt(tweaks [][]byte, taskIdx int) []byte {
	if taskIdx < 0 || taskIdx >= len(tweaks) {
		return nil
	}
	return tweaks[taskIdx]
}

func deriveSigningPubkeyForTask(signAlgo pb.SignAlgo, groupPubkey, tweak []byte) ([]byte, *big.Int, error) {
	verifyPubkey := append([]byte(nil), groupPubkey...)

	if signAlgo == pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128 {
		canonicalPubkey, _, err := canonicalBN128Pubkey(groupPubkey)
		if err != nil {
			return nil, nil, err
		}
		return canonicalPubkey, new(big.Int).SetBytes(canonicalPubkey[:32]), nil
	}

	if signAlgo == pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM {
		if len(tweak) != 0 {
			return nil, nil, fmt.Errorf("unexpected tweak for EVM secp256k1 signing")
		}
		px, err := evm.CanonicalEVMSecp256k1PublicKey(groupPubkey)
		if err != nil {
			return nil, nil, err
		}
		return px, new(big.Int).SetBytes(px), nil
	}

	if signAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340 {
		groupPubX := big.NewInt(0)
		switch len(groupPubkey) {
		case 33:
			groupPubX.SetBytes(groupPubkey[1:33])
		default:
			if len(groupPubkey) < 32 {
				return nil, nil, fmt.Errorf("invalid group pubkey length: %d", len(groupPubkey))
			}
			groupPubX.SetBytes(groupPubkey[:32])
		}
		return verifyPubkey, groupPubX, nil
	}

	if len(tweak) == 32 {
		tweakedPubkey, err := utils.ComputeTweakedPubkey(groupPubkey, tweak)
		if err != nil {
			return nil, nil, fmt.Errorf("compute tweaked pubkey failed: %w", err)
		}
		verifyPubkey = tweakedPubkey
	}

	xOnly, err := utils.NormalizeSecp256k1XOnlyPubKey(verifyPubkey)
	if err != nil {
		return nil, nil, err
	}
	return xOnly, new(big.Int).SetBytes(xOnly), nil
}

func deriveTaskSecretShare(signAlgo pb.SignAlgo, groupPubkey, rawShare, tweak []byte) (*big.Int, bool, bool, error) {
	share := new(big.Int).SetBytes(rawShare)
	if signAlgo == pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128 {
		_, negated, err := canonicalBN128Pubkey(groupPubkey)
		if err != nil {
			return nil, false, false, err
		}
		if !negated {
			return share, false, false, nil
		}
		order := curve.NewBN256Group().Order()
		share.Neg(share)
		share.Mod(share, order)
		return share, true, false, nil
	}

	if signAlgo == pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM {
		                                                                                                                      
		if len(tweak) != 0 {
			return nil, false, false, fmt.Errorf("unexpected tweak for EVM secp256k1 signing")
		}
		if _, err := evm.CanonicalEVMSecp256k1PublicKey(groupPubkey); err != nil {
			return nil, false, false, err
		}
		oddY := (len(groupPubkey) == 33 && groupPubkey[0] == 0x03) || (len(groupPubkey) == 64 && groupPubkey[63]&1 == 1)
		if !oddY {
			return share, false, false, nil
		}
		order := curve.NewSecp256k1Group().Order()
		normalized := new(big.Int).Sub(order, share)
		normalized.Mod(normalized, order)
		return normalized, true, false, nil
	}

	if signAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340 {
		return share, false, false, nil
	}

	                                                                   
	shareNegated := false
	share = normalizeSecretShareForBIP340(signAlgo, groupPubkey, share)
	if share.Cmp(new(big.Int).SetBytes(rawShare)) != 0 {
		shareNegated = true
	}

	if len(tweak) != 32 {
		return share, shareNegated, false, nil
	}

	                                                          
	order := curve.NewSecp256k1Group().Order()
	tweakScalar := new(big.Int).SetBytes(tweak)
	tweakScalar.Mod(tweakScalar, order)
	share = new(big.Int).Add(share, tweakScalar)
	share.Mod(share, order)

	                                                                     
	                                                                      
	tweakedPubkey, err := utils.ComputeTweakedPubkey(groupPubkey, tweak)
	if err != nil {
		return nil, false, false, fmt.Errorf("compute tweaked pubkey for task share failed: %w", err)
	}
	normalizedTweakedShare := normalizeSecretShareForBIP340(signAlgo, tweakedPubkey, share)
	if normalizedTweakedShare.Cmp(share) != 0 {
		shareNegated = true
	}
	return normalizedTweakedShare, shareNegated, true, nil
}

func canonicalBN128Pubkey(groupPubkey []byte) ([]byte, bool, error) {
	out, err := evm.CanonicalBN128PublicKey(groupPubkey)
	if err != nil {
		return nil, false, err
	}
	return out, !bytes.Equal(out, groupPubkey), nil
}
