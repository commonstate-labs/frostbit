package vm

import (
	"bytes"
	"fmt"
	"strings"

	"dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

                                                                            
                                                                              
                                                                                
func packageAccountWithdrawal(
	sv StateView,
	chainName string,
	vaultID uint32,
	withdrawTemplateData []byte,
	withdrawalSignature []byte,
	guardianSignature []byte,
	includesHandover bool,
) (*chain.SignedPackage, error) {
	template, err := evm.FromJSON(withdrawTemplateData)
	if err != nil {
		return nil, evm.ErrInvalidTemplateData
	}
	signAlgo := accountSignAlgoForProtocol(template.AuthorityProtocol)
	if !protocol.IsAccountSignAlgo(signAlgo) {
		return nil, evm.ErrInvalidTemplateData
	}
	adapter := evm.NewEVMAdapterWithAlgo(chainName, template.ChainID, signAlgo)
	if !includesHandover {
		return adapter.PackageSigned(withdrawTemplateData, [][]byte{withdrawalSignature}, [][]byte{guardianSignature})
	}
	migrationData, found, err := sv.Get(keys.KeyFrostVaultMigration(chainName, vaultID, template.KeyEpoch))
	if err != nil {
		return nil, fmt.Errorf("read account migration marker: %w", err)
	}
	if !found {
		return nil, fmt.Errorf("account migration marker is unavailable")
	}
	if len(migrationData) == 0 {
		return nil, fmt.Errorf("empty account migration marker")
	}

	var marker pb.FrostVaultMigrationState
	if err := proto.Unmarshal(migrationData, &marker); err != nil {
		return nil, fmt.Errorf("decode account migration marker: %w", err)
	}
	if marker.Status != migrationStatusSigned || marker.MigrationId == "" ||
		!strings.EqualFold(marker.Chain, chainName) || marker.VaultId != vaultID ||
		marker.NewEpoch != template.KeyEpoch || marker.OldEpoch == ^uint64(0) ||
		marker.NewEpoch != marker.OldEpoch+1 || marker.AuthorityProtocol != template.AuthorityProtocol {
		return nil, fmt.Errorf("account migration marker does not match withdrawal epoch")
	}

	signature, found, err := sv.Get(keys.KeyFrostVaultHandoverProof(chainName, vaultID, template.KeyEpoch))
	if err != nil {
		return nil, fmt.Errorf("read account handover proof: %w", err)
	}
	if !found || len(signature) == 0 {
		return nil, fmt.Errorf("account migration proof is unavailable")
	}

	cfg := &pb.FrostVaultConfig{
		EvmChainId:        template.ChainID,
		DepositDexChainId: template.DexChainID,
		VaultCount:        vaultID + 1,
		VaultSpecs: []*pb.FrostVaultSpec{{
			VaultId:           vaultID,
			SignAlgo:          signAlgo,
			AuthorityProtocol: template.AuthorityProtocol,
			GuardianPubkey:    append([]byte(nil), template.GuardianPubkey...),
			VaultRef:          template.ContractAddr,
		}},
	}
	canonical, _, err := evm.CanonicalMigrationTemplate(cfg, &marker)
	if err != nil || !bytes.Equal(canonical.TemplateHash, marker.TemplateHash) || len(canonical.SigHashes) != 1 ||
		!bytes.Equal(canonical.SigHashes[0], marker.IntentHash) {
		return nil, fmt.Errorf("account migration proof is not canonical")
	}
	sigSize := protocol.AccountSignatureSize(signAlgo)
	proofSize := protocol.AccountHandoverProofSize(signAlgo)
	if sigSize == 0 || len(signature) != proofSize {
		return nil, fmt.Errorf("account migration dual proof size invalid")
	}
	valid, verifyErr := adapter.VerifySignature(marker.OldGroupPubkey, marker.IntentHash, signature[:sigSize])
	if verifyErr != nil || !valid {
		return nil, fmt.Errorf("account migration proof signature is invalid")
	}
	valid, verifyErr = adapter.VerifySignature(template.GuardianPubkey, marker.IntentHash, signature[sigSize:])
	if verifyErr != nil || !valid {
		return nil, fmt.Errorf("account migration guardian proof is invalid")
	}
	return adapter.PackageSignedWithHandover(
		withdrawTemplateData,
		withdrawalSignature,
		guardianSignature,
		canonical.TemplateData,
		signature[:sigSize],
		signature[sigSize:],
	)
}

                                                                               
                                                                                
func accountEpochAuthorityReady(sv StateView, chainName string, vaultID uint32, epoch uint64, cfg *pb.FrostVaultConfig) (bool, error) {
	spec, ok := resolveAccountVaultSpec(cfg, vaultID)
	if !ok || !protocol.IsAccountSignAlgo(spec.SignAlgo) || spec.AuthorityProtocol != protocol.AuthorityProtocolForAlgo(spec.SignAlgo) {
		return false, fmt.Errorf("unsupported authority protocol")
	}
	if epoch <= 1 {
		return epoch == 1, nil
	}
	raw, found, err := sv.Get(keys.KeyFrostVaultMigration(chainName, vaultID, epoch))
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	var m pb.FrostVaultMigrationState
	if proto.Unmarshal(raw, &m) != nil || m.Status != migrationStatusSigned || m.AuthorityProtocol != spec.AuthorityProtocol ||
		m.MigrationId != chain.MigrationID(chainName, vaultID, epoch) || !strings.EqualFold(m.Chain, chainName) ||
		m.VaultId != vaultID || m.NewEpoch != epoch || m.OldEpoch != epoch-1 {
		return false, fmt.Errorf("invalid migration marker")
	}
	canonical, _, err := evm.CanonicalMigrationTemplate(cfg, &m)
	if err != nil || !bytes.Equal(canonical.TemplateHash, m.TemplateHash) || len(canonical.SigHashes) != 1 || !bytes.Equal(canonical.SigHashes[0], m.IntentHash) {
		return false, fmt.Errorf("noncanonical migration marker")
	}
	proof, found, err := sv.Get(keys.KeyFrostVaultHandoverProof(chainName, vaultID, epoch))
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	sigSize := protocol.AccountSignatureSize(spec.SignAlgo)
	if sigSize == 0 || len(proof) != protocol.AccountHandoverProofSize(spec.SignAlgo) {
		return false, fmt.Errorf("invalid authority signature size")
	}
	valid, err := evm.VerifySignatureForAlgo(spec.SignAlgo, m.OldGroupPubkey, m.IntentHash, proof[:sigSize])
	if err != nil || !valid {
		return false, fmt.Errorf("invalid authority signature")
	}
	valid, err = evm.VerifySignatureForAlgo(spec.SignAlgo, spec.GuardianPubkey, m.IntentHash, proof[sigSize:])
	if err != nil || !valid {
		return false, fmt.Errorf("invalid guardian authority signature")
	}
	return true, nil
}
