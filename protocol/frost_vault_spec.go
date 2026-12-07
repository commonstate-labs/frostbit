package protocol

import (
	"strings"

	"dex/pb"
)

const (
	                                                                     
	AuthorityProtocolV3 uint32 = 3
	                                                                                           
	AuthorityProtocolV4 uint32 = 4
)

                                                                     
                                                              
                                                                                    
func ResolveVaultSpec(cfg *pb.FrostVaultConfig, vaultID uint32) (*pb.FrostVaultSpec, bool) {
	if cfg == nil {
		return nil, false
	}
	if len(cfg.VaultSpecs) > 0 {
		for _, spec := range cfg.VaultSpecs {
			if spec != nil && spec.VaultId == vaultID {
				return &pb.FrostVaultSpec{
					VaultId:             spec.VaultId,
					SignAlgo:            spec.SignAlgo,
					AuthorityProtocol:   spec.AuthorityProtocol,
					GuardianPubkey:      append([]byte(nil), spec.GuardianPubkey...),
					VaultRef:            spec.VaultRef,
					DepositPolicy:       spec.DepositPolicy,
					DepositCutoffHeight: spec.DepositCutoffHeight,
					SweepActivateHeight: spec.SweepActivateHeight,
				}, true
			}
		}
		return nil, false
	}
	if vaultID >= cfg.VaultCount {
		return nil, false
	}
	var ref string
	if int(vaultID) < len(cfg.VaultRefs) {
		ref = cfg.VaultRefs[vaultID]
	}
	return &pb.FrostVaultSpec{
		VaultId:           vaultID,
		SignAlgo:          cfg.SignAlgo,
		AuthorityProtocol: cfg.AuthorityProtocol,
		GuardianPubkey:    append([]byte(nil), cfg.GuardianPubkey...),
		VaultRef:          ref,
		DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
	}, true
}

                                                                                                
func DepositAllowedAt(spec *pb.FrostVaultSpec, height uint64) bool {
	if spec == nil {
		return false
	}
	switch spec.DepositPolicy {
	case pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN:
		return true
	case pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY:
		return spec.DepositCutoffHeight > 0 && height <= spec.DepositCutoffHeight
	case pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED:
		return false
	default:
		return false
	}
}

                                                                                                              
func IsAccountSignAlgo(algo pb.SignAlgo) bool {
	return algo == pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128 ||
		algo == pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM
}

                                                                                              
func IsEVMV4AccountChain(chain string) bool {
	switch strings.ToLower(strings.TrimSpace(chain)) {
	case "arb", "base", "bnb", "eth", "trx":
		return true
	default:
		return false
	}
}

                                                                                           
func AuthorityProtocolForAlgo(algo pb.SignAlgo) uint32 {
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128:
		return AuthorityProtocolV3
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM:
		return AuthorityProtocolV4
	default:
		return 0
	}
}

                                                                                    
func AccountSignatureSize(algo pb.SignAlgo) int {
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128:
		return 96
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
		pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340:
		return 64
	default:
		return 0
	}
}

                                                                                                           
func AccountHandoverProofSize(algo pb.SignAlgo) int {
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128:
		return 192
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM:
		return 128
	default:
		return 0
	}
}
