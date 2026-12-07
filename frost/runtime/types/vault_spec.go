package types

import (
	"dex/frost/chain"
	"dex/pb"
	"dex/protocol"
)

                                                                              
                                                                                                   
                                                                                                      
func ResolveVaultSpec(cfg *pb.FrostVaultConfig, vaultID uint32) (*pb.FrostVaultSpec, bool) {
	if cfg == nil {
		return nil, false
	}
	spec, ok := protocol.ResolveVaultSpec(cfg, vaultID)
	if len(cfg.VaultSpecs) > 0 {
		return spec, ok
	}
	if !ok {
		if cfg.VaultCount != 0 {
			return nil, false
		}
		var ref string
		if int(vaultID) < len(cfg.VaultRefs) {
			ref = cfg.VaultRefs[vaultID]
		}
		spec = &pb.FrostVaultSpec{
			VaultId:           vaultID,
			SignAlgo:          cfg.SignAlgo,
			AuthorityProtocol: cfg.AuthorityProtocol,
			GuardianPubkey:    append([]byte(nil), cfg.GuardianPubkey...),
			VaultRef:          ref,
			DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
		}
	}
	if spec.SignAlgo == pb.SignAlgo_SIGN_ALGO_UNSPECIFIED {
		if chain.NormalizeChain(cfg.Chain) == chain.ChainBTC {
			spec.SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340
		} else if spec.AuthorityProtocol == protocol.AuthorityProtocolV4 {
			spec.SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM
		} else if spec.AuthorityProtocol == protocol.AuthorityProtocolV3 {
			spec.SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128
		}
	}
	return spec, true
}
