package withdrawresult

import (
	"bytes"
	"context"
	"encoding/hex"
	"math/big"
	"net/http"
	"strconv"
	"strings"

	"dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
)

                                                                              
                                                                           
type HandoverCertificate struct {
	FromEpoch          string `json:"from_epoch"`
	ToEpoch            string `json:"to_epoch"`
	NewPX              string `json:"new_px"`
	NewPY              string `json:"new_py,omitempty"`
	FrozenNextBatchSeq string `json:"frozen_next_batch_seq"`
	RX                 string `json:"rx,omitempty"`
	RY                 string `json:"ry,omitempty"`
	E                  string `json:"e,omitempty"`
	S                  string `json:"s"`
	GuardianRX         string `json:"guardian_rx,omitempty"`
	GuardianRY         string `json:"guardian_ry,omitempty"`
	GuardianE          string `json:"guardian_e,omitempty"`
	GuardianS          string `json:"guardian_s"`
}

type HandoverPage struct {
	AuthorityProtocol uint32                `json:"authority_protocol"`
	DexChainID        string                `json:"dex_chain_id"`
	ChainID           string                `json:"chain_id"`
	Contract          string                `json:"contract"`
	Chain             string                `json:"chain"`
	VaultID           uint32                `json:"vault_id"`
	FromEpoch         string                `json:"from_epoch"`
	TargetEpoch       string                `json:"target_epoch"`
	NextEpoch         string                `json:"next_epoch"`
	HasMore           bool                  `json:"has_more"`
	Certificates      []HandoverCertificate `json:"certificates"`
	Calldata          string                `json:"calldata,omitempty"`
}

func resolveWithdrawVaultSpec(cfg *pb.FrostVaultConfig, vaultID uint32) (*pb.FrostVaultSpec, bool) {
	if cfg == nil {
		return nil, false
	}
	spec, ok := protocol.ResolveVaultSpec(cfg, vaultID)
	if len(cfg.VaultSpecs) > 0 {
		return spec, ok
	}
	if !ok {
		if cfg.VaultCount != 0 || int(vaultID) >= len(cfg.VaultRefs) {
			return nil, false
		}
		spec = &pb.FrostVaultSpec{
			VaultId:           vaultID,
			SignAlgo:          cfg.SignAlgo,
			AuthorityProtocol: cfg.AuthorityProtocol,
			GuardianPubkey:    append([]byte(nil), cfg.GuardianPubkey...),
			VaultRef:          cfg.VaultRefs[vaultID],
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

func accountConfig(get Get, name string, vault uint32) (*pb.FrostVaultConfig, *pb.FrostVaultSpec, error) {
	name = chain.NormalizeChain(name)
	switch name {
	case chain.ChainETH, chain.ChainBNB, chain.ChainBASE, chain.ChainARB, chain.ChainTRX:
	default:
		return nil, nil, fail(http.StatusBadRequest, "unsupported account chain")
	}
	var cfg pb.FrostVaultConfig
	if err := readProto(get, &cfg, keys.KeyFrostVaultConfig(name, 0), keys.KeyFrostVaultConfig(strings.ToUpper(name), 0)); err != nil {
		return nil, nil, err
	}
	spec, ok := resolveWithdrawVaultSpec(&cfg, vault)
	if chain.NormalizeChain(cfg.Chain) != name || cfg.EvmChainId == 0 || !ok || strings.TrimSpace(spec.VaultRef) == "" {
		return nil, nil, fail(http.StatusConflict, "account vault configuration mismatch")
	}
	return &cfg, spec, nil
}

                                                                            
                                                                             
func signedHandover(get Get, cfg *pb.FrostVaultConfig, name string, vault uint32, target uint64) (*pb.FrostVaultMigrationState, evm.SignedHandover, error) {
	var marker pb.FrostVaultMigrationState
	var empty evm.SignedHandover
	spec, ok := resolveWithdrawVaultSpec(cfg, vault)
	if !ok || (spec.AuthorityProtocol != protocol.AuthorityProtocolV3 && spec.AuthorityProtocol != protocol.AuthorityProtocolV4) {
		return nil, empty, fail(http.StatusConflict, "vault handover protocol unsupported")
	}
	if err := readProto(get, &marker, keys.KeyFrostVaultMigration(name, vault, target)); err != nil {
		return nil, empty, err
	}
	if marker.Status != "SIGNED" || chain.NormalizeChain(marker.Chain) != name || marker.VaultId != vault || marker.OldEpoch == 0 || marker.OldEpoch == ^uint64(0) || marker.NewEpoch != marker.OldEpoch+1 || marker.NewEpoch != target || marker.MigrationId != chain.MigrationID(name, vault, target) || marker.AuthorityProtocol != spec.AuthorityProtocol {
		return nil, empty, fail(http.StatusConflict, "invalid signed handover marker")
	}
	canonical, _, err := evm.CanonicalMigrationTemplate(cfg, &marker)
	if err != nil || !bytes.Equal(canonical.TemplateHash, marker.TemplateHash) || (len(marker.TemplateData) != 0 && !bytes.Equal(marker.TemplateData, canonical.TemplateData)) || len(canonical.SigHashes) != 1 || !bytes.Equal(canonical.SigHashes[0], marker.IntentHash) {
		return nil, empty, fail(http.StatusConflict, "handover template differs from consensus intent")
	}
	sigSize := protocol.AccountSignatureSize(spec.SignAlgo)
	proofSize := protocol.AccountHandoverProofSize(spec.SignAlgo)
	signature, found, err := get(keys.KeyFrostVaultHandoverProof(name, vault, target))
	if err != nil {
		return nil, empty, err
	}
	if !found || proofSize == 0 || len(signature) != proofSize {
		return nil, empty, fail(http.StatusConflict, "handover signature unavailable")
	}
	adapter := evm.NewEVMAdapterWithAlgo(name, cfg.EvmChainId, spec.SignAlgo)
	valid, err := adapter.VerifySignature(marker.OldGroupPubkey, marker.IntentHash, signature[:sigSize])
	if err != nil || !valid {
		return nil, empty, fail(http.StatusConflict, "handover signature mismatch")
	}
	guardianOK, guardianErr := adapter.VerifySignature(spec.GuardianPubkey, marker.IntentHash, signature[sigSize:])
	if guardianErr != nil || !guardianOK {
		return nil, empty, fail(http.StatusConflict, "invalid guardian handover proof")
	}
	var key []byte
	switch spec.AuthorityProtocol {
	case protocol.AuthorityProtocolV3:
		key, err = evm.CanonicalBN128PublicKey(marker.NewGroupPubkey)
		if err != nil || len(key) != 64 {
			return nil, empty, fail(http.StatusConflict, "invalid handover authority")
		}
	case protocol.AuthorityProtocolV4:
		key, err = evm.CanonicalEVMSecp256k1PublicKey(marker.NewGroupPubkey)
		if err != nil || len(key) != 32 {
			return nil, empty, fail(http.StatusConflict, "invalid handover authority")
		}
	}
	return &marker, evm.SignedHandover{
		FromEpoch:          marker.OldEpoch,
		ToEpoch:            marker.NewEpoch,
		NewGroupPubkey:     append([]byte(nil), key...),
		FrozenNextBatchSeq: marker.FrozenNextBatchSeq,
		Signature:          append([]byte(nil), signature[:sigSize]...),
		GuardianSignature:  append([]byte(nil), signature[sigSize:]...),
	}, nil
}

func certificateJSON(authorityProtocol uint32, cert evm.SignedHandover) HandoverCertificate {
	word := func(b []byte) string { return new(big.Int).SetBytes(b).String() }
	if authorityProtocol == protocol.AuthorityProtocolV4 {
		return HandoverCertificate{
			FromEpoch:          strconv.FormatUint(cert.FromEpoch, 10),
			ToEpoch:            strconv.FormatUint(cert.ToEpoch, 10),
			NewPX:              word(cert.NewGroupPubkey[:32]),
			FrozenNextBatchSeq: cert.FrozenNextBatchSeq,
			E:                  word(cert.Signature[:32]),
			S:                  word(cert.Signature[32:64]),
			GuardianE:          word(cert.GuardianSignature[:32]),
			GuardianS:          word(cert.GuardianSignature[32:64]),
		}
	}
	return HandoverCertificate{
		FromEpoch:          strconv.FormatUint(cert.FromEpoch, 10),
		ToEpoch:            strconv.FormatUint(cert.ToEpoch, 10),
		NewPX:              word(cert.NewGroupPubkey[:32]),
		NewPY:              word(cert.NewGroupPubkey[32:]),
		FrozenNextBatchSeq: cert.FrozenNextBatchSeq,
		RX:                 word(cert.Signature[:32]),
		RY:                 word(cert.Signature[32:64]),
		S:                  word(cert.Signature[64:]),
		GuardianRX:         word(cert.GuardianSignature[:32]),
		GuardianRY:         word(cert.GuardianSignature[32:64]),
		GuardianS:          word(cert.GuardianSignature[64:]),
	}
}

                                                                               
                                                                             
func ResolveHandoverPage(ctx context.Context, get Get, name string, vault uint32, from, target uint64) (*HandoverPage, error) {
	name = chain.NormalizeChain(name)
	if from == 0 || target < from {
		return nil, fail(http.StatusBadRequest, "invalid handover epoch range")
	}
	cfg, spec, err := accountConfig(get, name, vault)
	if err != nil {
		return nil, err
	}
	if (spec.AuthorityProtocol != protocol.AuthorityProtocolV3 && spec.AuthorityProtocol != protocol.AuthorityProtocolV4) || cfg.DepositDexChainId == 0 {
		return nil, fail(http.StatusConflict, "vault does not support V3/V4 handovers")
	}
	var state pb.FrostVaultState
	if err := readProto(get, &state, keys.KeyFrostVaultState(name, vault)); err != nil {
		return nil, err
	}
	if chain.NormalizeChain(state.Chain) != name || state.VaultId != vault || state.KeyEpoch < target {
		return nil, fail(http.StatusConflict, "handover target is not a finalized active authority")
	}
	contract, err := evm.NormalizeAccountAddress(name, spec.VaultRef, false)
	if err != nil {
		return nil, fail(http.StatusConflict, "invalid vault contract")
	}
	page := &HandoverPage{
		AuthorityProtocol: spec.AuthorityProtocol,
		DexChainID:        strconv.FormatUint(cfg.DepositDexChainId, 10),
		ChainID:           strconv.FormatUint(cfg.EvmChainId, 10),
		Contract:          contract,
		Chain:             name,
		VaultID:           vault,
		FromEpoch:         strconv.FormatUint(from, 10),
		TargetEpoch:       strconv.FormatUint(target, 10),
		Certificates:      []HandoverCertificate{},
	}
	rawCerts := make([]evm.SignedHandover, 0, evm.MaxHandoversPerCall)
	current := from
	var previousKey []byte
	for current < target && len(page.Certificates) < evm.MaxHandoversPerCall {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		marker, cert, err := signedHandover(get, cfg, name, vault, current+1)
		if err != nil {
			return nil, err
		}
		if previousKey != nil {
			var old []byte
			if spec.AuthorityProtocol == protocol.AuthorityProtocolV4 {
				old, err = evm.CanonicalEVMSecp256k1PublicKey(marker.OldGroupPubkey)
			} else {
				old, err = evm.CanonicalBN128PublicKey(marker.OldGroupPubkey)
			}
			if err != nil || !bytes.Equal(old, previousKey) {
				return nil, fail(http.StatusConflict, "handover authority chain is discontinuous")
			}
		}
		previousKey = cert.NewGroupPubkey
		rawCerts = append(rawCerts, cert)
		page.Certificates = append(page.Certificates, certificateJSON(spec.AuthorityProtocol, cert))
		current++
	}
	if spec.AuthorityProtocol == protocol.AuthorityProtocolV4 && len(rawCerts) > 0 {
		calldata, err := evm.EncodeCatchUpAuthorityV4Call(rawCerts)
		if err != nil {
			return nil, fail(http.StatusConflict, "failed to encode V4 catchUpAuthority calldata")
		}
		page.Calldata = "0x" + hex.EncodeToString(calldata)
	}
	page.NextEpoch = strconv.FormatUint(current, 10)
	page.HasMore = current < target
	return page, nil
}

                                                                           
                                                                             
func ResolveBatch(ctx context.Context, get Get, name string, vault uint32, sequence string) (*Result, error) {
	name = chain.NormalizeChain(name)
	if _, err := evm.ParseBatchSeq(sequence); err != nil {
		return nil, fail(http.StatusBadRequest, "invalid batch_seq")
	}
	if _, _, err := accountConfig(get, name, vault); err != nil {
		return nil, err
	}
	raw, found, err := get(keys.KeyFrostWithdrawBatch(name, vault, sequence))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fail(http.StatusNotFound, "signed batch unavailable")
	}
	id := string(raw)
	if !ValidID(id) || strings.TrimSpace(id) != id {
		return nil, fail(http.StatusConflict, "invalid permanent batch index")
	}
	result, err := Resolve(ctx, get, id, "")
	if err != nil {
		return nil, err
	}
	if result.Status != "SIGNED" || chain.NormalizeChain(result.Chain) != name || result.VaultID != vault || result.BatchSeq != sequence {
		return nil, fail(http.StatusConflict, "permanent batch index scope mismatch")
	}
	return result, nil
}
