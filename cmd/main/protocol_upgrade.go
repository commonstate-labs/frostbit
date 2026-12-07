package main

import (
	"bytes"
	"fmt"
	"math"
	"strings"

	"dex/certchain"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

type protocolStateReader interface {
	Read(key string) (string, error)
}

type protocolHeightReader interface {
	GetFinalizedStateHeight() (uint64, bool, error)
}

type protocolStartupState struct {
	Version uint64
	Pending *protocol.Upgrade
}

func readPersistedProtocolVersion(reader protocolStateReader) (uint64, error) {
	if reader == nil {
		return 0, fmt.Errorf("protocol state reader is unavailable")
	}
	raw, err := reader.Read(keys.KeyProtocolVersion())
	if err != nil {
		if isNotFoundError(err) {
			return protocol.LegacyVersion, nil
		}
		return 0, err
	}
	return protocol.ParseStateVersion([]byte(raw))
}

                                                                         
                                                                     
func validatePersistedProtocolUpgradeState(reader protocolStateReader, chainID, finalizedHeight uint64) (protocolStartupState, error) {
	if chainID == 0 {
		return protocolStartupState{}, fmt.Errorf("protocol upgrade validation requires a network chain ID")
	}
	if err := protocol.ValidateUpgradeSchedule(chainID); err != nil {
		return protocolStartupState{}, err
	}
	if err := validatePersistedBLS12381CutoverState(reader, chainID, finalizedHeight, certchain.DefaultConfig().CheckpointInterval); err != nil {
		return protocolStartupState{}, err
	}
	if activationHeight := protocol.TokenMetadataActivationHeight(chainID); activationHeight > 0 {
		receipt, err := reader.Read(keys.KeyTokenMetadataUpgradeReceipt())
		exists := err == nil
		if err != nil && !isNotFoundError(err) {
			return protocolStartupState{}, fmt.Errorf("read token metadata receipt: %w", err)
		}
		if finalizedHeight < activationHeight {
			if exists {
				return protocolStartupState{}, fmt.Errorf("token metadata receipt exists before activation")
			}
		} else if !exists || receipt != protocol.TokenMetadataReceiptValue(chainID) {
			return protocolStartupState{}, fmt.Errorf("token metadata activation receipt missing or conflicting at finalized height %d", finalizedHeight)
		}
	}
	version, err := readPersistedProtocolVersion(reader)
	if err != nil {
		return protocolStartupState{}, fmt.Errorf("read protocol version: %w", err)
	}
	if version > protocol.CurrentVersion {
		return protocolStartupState{}, fmt.Errorf("state protocol version %d is newer than binary support %d", version, protocol.CurrentVersion)
	}
	status := protocolStartupState{Version: version}
	for _, upgrade := range protocol.UpgradeSchedule(chainID) {
		receipt, receiptErr := reader.Read(keys.KeyProtocolUpgradeReceipt(upgrade.Version))
		receiptExists := receiptErr == nil
		if receiptErr != nil && !isNotFoundError(receiptErr) {
			return protocolStartupState{}, fmt.Errorf("read protocol upgrade receipt v%d: %w", upgrade.Version, receiptErr)
		}
		if receiptExists && receipt != protocol.UpgradeReceiptValue(upgrade) {
			return protocolStartupState{}, fmt.Errorf("conflicting protocol upgrade receipt v%d", upgrade.Version)
		}
		if receiptExists && version < upgrade.Version {
			return protocolStartupState{}, fmt.Errorf("protocol upgrade receipt v%d exists while state version is v%d", upgrade.Version, version)
		}
		if finalizedHeight >= upgrade.ActivationHeight {
			if version < upgrade.Version || !receiptExists {
				return protocolStartupState{}, fmt.Errorf(
					"protocol upgrade v%d (%s) was not applied at height %d; state is v%d at finalized height %d",
					upgrade.Version, upgrade.ID, upgrade.ActivationHeight, version, finalizedHeight,
				)
			}
			continue
		}
		if version < upgrade.Version && status.Pending == nil {
			copyUpgrade := upgrade
			status.Pending = &copyUpgrade
		}
	}
	return status, nil
}

                                                                                                                                     
func validatePersistedBLS12381CutoverState(reader protocolStateReader, chainID, finalizedHeight, checkpointInterval uint64) error {
	if reader == nil {
		return fmt.Errorf("protocol state reader is unavailable")
	}
	if err := protocol.ValidateBLS12381Schedule(chainID, checkpointInterval); err != nil {
		return err
	}
	receipt, err := reader.Read(keys.KeyBLS12381CutoverReceipt())
	exists := err == nil
	if err != nil && !isNotFoundError(err) {
		return fmt.Errorf("read BLS12-381 cutover receipt: %w", err)
	}
	hCut := protocol.BLS12381ActivationHeight(chainID)
	if hCut == 0 {
		if exists {
			return fmt.Errorf("unexpected BLS12-381 cutover receipt for chain %d without configured schedule", chainID)
		}
		return nil
	}
	if finalizedHeight < hCut {
		if exists {
			return fmt.Errorf("BLS12-381 cutover receipt exists before activation height %d (finalized=%d)", hCut, finalizedHeight)
		}
		return nil
	}
	want := protocol.BLS12381CutoverReceiptValue(chainID)
	if !exists || receipt != want {
		return fmt.Errorf("BLS12-381 cutover receipt missing or conflicting at finalized height %d (activation=%d)", finalizedHeight, hCut)
	}
	return nil
}

func currentProtocolHeight(reader protocolStateReader) (uint64, error) {
	if heights, ok := reader.(protocolHeightReader); ok {
		height, _, err := heights.GetFinalizedStateHeight()
		return height, err
	}
	return 0, nil
}

func pendingLegacyBTCFeeCompatibility(reader protocolStateReader, chainID uint64) (bool, error) {
	version, err := readPersistedProtocolVersion(reader)
	if err != nil {
		return false, err
	}
	finalizedHeight, err := currentProtocolHeight(reader)
	if err != nil {
		return false, fmt.Errorf("read finalized protocol height: %w", err)
	}
	return protocol.UpgradePending(
		chainID,
		finalizedHeight,
		version,
		protocol.UpgradeBTCFeeConfigV2,
	), nil
}

func frostVaultConfigMatchesProtocol(stateConfig, expectedStateConfig *pb.FrostVaultConfig, allowLegacyBTCFee bool) bool {
	if stateConfig == nil || expectedStateConfig == nil {
		return false
	}
	if proto.Equal(stateConfig, expectedStateConfig) {
		return true
	}
	if !allowLegacyBTCFee || stateConfig.BtcFeeSatsPerVbyte != 0 ||
		expectedStateConfig.BtcFeeSatsPerVbyte != protocol.BTCFeeSatsPerVByteV2 {
		return false
	}
	legacy := proto.Clone(stateConfig).(*pb.FrostVaultConfig)
	legacy.BtcFeeSatsPerVbyte = expectedStateConfig.BtcFeeSatsPerVbyte
	return proto.Equal(legacy, expectedStateConfig)
}

type evmV4UpgradeStatus struct {
	StateVersion       uint64
	FinalizedHeight    uint64
	HasFinalizedHeight bool
	InitApplied        bool
	InitHeight         uint64
	InitGuardianPubkey []byte
	ActivateApplied    bool
	ActivateHeight     uint64
	ActivateCfg        protocol.EVMV4ActivateConfig
}

type vaultConfigMatchResult struct {
	Matched             bool
	V4Activated         bool
	V4DepositClosed     bool
	SweepActivateHeight uint64
}

                                                                                                                
func readPersistedEVMV4UpgradeStatus(reader protocolStateReader, chainID uint64) (evmV4UpgradeStatus, error) {
	if err := protocol.ValidateUpgradeSchedule(chainID); err != nil {
		return evmV4UpgradeStatus{}, err
	}
	version, err := readPersistedProtocolVersion(reader)
	if err != nil {
		return evmV4UpgradeStatus{}, fmt.Errorf("read protocol version: %w", err)
	}
	if version > protocol.CurrentVersion {
		return evmV4UpgradeStatus{}, fmt.Errorf("state protocol version %d is newer than binary support %d", version, protocol.CurrentVersion)
	}
	status := evmV4UpgradeStatus{StateVersion: version}
	if heights, ok := reader.(protocolHeightReader); ok {
		height, exists, err := heights.GetFinalizedStateHeight()
		if err != nil {
			return evmV4UpgradeStatus{}, fmt.Errorf("read finalized protocol height: %w", err)
		}
		status.FinalizedHeight = height
		status.HasFinalizedHeight = exists
	}

	var initUp, actUp *protocol.Upgrade
	for _, upgrade := range protocol.UpgradeSchedule(chainID) {
		switch upgrade.ID {
		case protocol.UpgradeEVMV4Init:
			u := upgrade
			initUp = &u
		case protocol.UpgradeEVMV4Activate:
			u := upgrade
			actUp = &u
		}
	}
	if initUp != nil {
		receipt, err := reader.Read(keys.KeyProtocolUpgradeReceipt(initUp.Version))
		exists := err == nil
		if err != nil && !isNotFoundError(err) {
			return evmV4UpgradeStatus{}, fmt.Errorf("read EVM V4 init receipt v%d: %w", initUp.Version, err)
		}
		if exists {
			if receipt != protocol.UpgradeReceiptValue(*initUp) {
				return evmV4UpgradeStatus{}, fmt.Errorf("conflicting EVM V4 init receipt v%d", initUp.Version)
			}
			if version < initUp.Version {
				return evmV4UpgradeStatus{}, fmt.Errorf("EVM V4 init receipt v%d exists while state version is v%d", initUp.Version, version)
			}
			initCfg, ok := protocol.LookupEVMV4InitConfig(chainID)
			if !ok {
				return evmV4UpgradeStatus{}, fmt.Errorf("missing EVM V4 init config for chain %d", chainID)
			}
			if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(initCfg.AccountSecp256k1GuardianPubkey); err != nil {
				return evmV4UpgradeStatus{}, fmt.Errorf("invalid EVM V4 guardian pubkey: %w", err)
			}
			btcRaw, btcErr := reader.Read(keys.KeyFrostVaultConfig("btc", 0))
			if btcErr != nil && !isNotFoundError(btcErr) {
				return evmV4UpgradeStatus{}, fmt.Errorf("read BTC vault config: %w", btcErr)
			}
			if btcErr == nil && len(btcRaw) > 0 {
				var btcCfg pb.FrostVaultConfig
				if err := proto.Unmarshal([]byte(btcRaw), &btcCfg); err != nil {
					return evmV4UpgradeStatus{}, fmt.Errorf("decode BTC vault config: %w", err)
				}
				if len(btcCfg.GuardianPubkey) > 0 {
					btcXOnly, normErr := utils.NormalizeSecp256k1XOnlyPubKey(btcCfg.GuardianPubkey)
					if normErr != nil {
						return evmV4UpgradeStatus{}, fmt.Errorf("normalize BTC guardian pubkey: %w", normErr)
					}
					if bytes.Equal(btcXOnly, initCfg.AccountSecp256k1GuardianPubkey) {
						return evmV4UpgradeStatus{}, fmt.Errorf("EVM V4 guardian pubkey must be distinct from BTC guardian pubkey")
					}
				}
			}
			status.InitApplied = true
			status.InitHeight = initUp.ActivationHeight
			status.InitGuardianPubkey = append([]byte(nil), initCfg.AccountSecp256k1GuardianPubkey...)
		} else if version >= initUp.Version {
			return evmV4UpgradeStatus{}, fmt.Errorf("state protocol version v%d is missing EVM V4 init receipt v%d", version, initUp.Version)
		}
	}
	if actUp != nil {
		receipt, err := reader.Read(keys.KeyProtocolUpgradeReceipt(actUp.Version))
		exists := err == nil
		if err != nil && !isNotFoundError(err) {
			return evmV4UpgradeStatus{}, fmt.Errorf("read EVM V4 activate receipt v%d: %w", actUp.Version, err)
		}
		if exists {
			if !status.InitApplied {
				return evmV4UpgradeStatus{}, fmt.Errorf("EVM V4 activate receipt v%d exists without init receipt", actUp.Version)
			}
			if receipt != protocol.UpgradeReceiptValue(*actUp) {
				return evmV4UpgradeStatus{}, fmt.Errorf("conflicting EVM V4 activate receipt v%d", actUp.Version)
			}
			if version < actUp.Version {
				return evmV4UpgradeStatus{}, fmt.Errorf("EVM V4 activate receipt v%d exists while state version is v%d", actUp.Version, version)
			}
			actCfg, ok := protocol.LookupEVMV4ActivateConfig(chainID)
			if !ok {
				return evmV4UpgradeStatus{}, fmt.Errorf("missing EVM V4 activate config for chain %d", chainID)
			}
			if actUp.ActivationHeight > math.MaxUint64-actCfg.DepositGraceBlocks ||
				actUp.ActivationHeight+actCfg.DepositGraceBlocks > math.MaxUint64-actCfg.SweepActivateDelayBlocks {
				return evmV4UpgradeStatus{}, fmt.Errorf("EVM V4 activate cutoff/sweep height overflow")
			}
			status.ActivateApplied = true
			status.ActivateHeight = actUp.ActivationHeight
			status.ActivateCfg = actCfg
		} else if version >= actUp.Version {
			return evmV4UpgradeStatus{}, fmt.Errorf("state protocol version v%d is missing EVM V4 activate receipt v%d", version, actUp.Version)
		}
	}
	return status, nil
}

                                                                                               
                                                                                                  
func frostVaultConfigMatchesPersistedProtocol(
	stateConfig, expectedStateConfig *pb.FrostVaultConfig,
	chainName string,
	allowLegacyBTCFee bool,
	status evmV4UpgradeStatus,
) vaultConfigMatchResult {
	if stateConfig == nil || expectedStateConfig == nil {
		return vaultConfigMatchResult{}
	}
	chainKey := strings.ToLower(strings.TrimSpace(chainName))
	isV3AccountTarget := protocol.IsEVMV4AccountChain(chainKey) &&
		expectedStateConfig.SignAlgo == pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128 &&
		expectedStateConfig.AuthorityProtocol == protocol.AuthorityProtocolV3
	if !isV3AccountTarget || !status.InitApplied {
		return vaultConfigMatchResult{
			Matched: frostVaultConfigMatchesProtocol(stateConfig, expectedStateConfig, allowLegacyBTCFee),
		}
	}
	if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(status.InitGuardianPubkey); err != nil {
		return vaultConfigMatchResult{}
	}
	if expectedStateConfig.VaultCount != 1 || len(expectedStateConfig.VaultRefs) != 1 || len(expectedStateConfig.VaultSpecs) != 0 {
		return vaultConfigMatchResult{}
	}
	v0Ref := strings.TrimSpace(expectedStateConfig.VaultRefs[0])
	if v0Ref == "" {
		return vaultConfigMatchResult{}
	}
	                                                                       
	if stateConfig.VaultCount != 2 || len(stateConfig.VaultRefs) != 2 || len(stateConfig.VaultSpecs) != 2 {
		return vaultConfigMatchResult{}
	}
	spec0, spec1 := stateConfig.VaultSpecs[0], stateConfig.VaultSpecs[1]
	if spec0 == nil || spec1 == nil {
		return vaultConfigMatchResult{}
	}
	                                                                                                                  
	base := proto.Clone(stateConfig).(*pb.FrostVaultConfig)
	base.VaultCount = expectedStateConfig.VaultCount
	base.VaultRefs = append([]string(nil), expectedStateConfig.VaultRefs...)
	base.VaultSpecs = nil
	if !proto.Equal(base, expectedStateConfig) {
		return vaultConfigMatchResult{}
	}

	expectedSpec0 := &pb.FrostVaultSpec{
		VaultId:           0,
		SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
		AuthorityProtocol: protocol.AuthorityProtocolV3,
		GuardianPubkey:    expectedStateConfig.GuardianPubkey,
		VaultRef:          v0Ref,
		DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
	}
	expectedSpec1 := &pb.FrostVaultSpec{
		VaultId:           1,
		SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
		AuthorityProtocol: protocol.AuthorityProtocolV4,
		GuardianPubkey:    status.InitGuardianPubkey,
		VaultRef:          "",
		DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED,
	}
	matchesInitPhase := stateConfig.VaultRefs[0] == v0Ref &&
		stateConfig.VaultRefs[1] == "" &&
		proto.Equal(spec0, expectedSpec0) &&
		proto.Equal(spec1, expectedSpec1)
	if !status.ActivateApplied {
		return vaultConfigMatchResult{Matched: matchesInitPhase}
	}
	if matchesInitPhase {
		                                                                                                    
		return vaultConfigMatchResult{Matched: true}
	}

	rawV4Ref := strings.TrimSpace(status.ActivateCfg.VaultRefs[chainKey])
	if rawV4Ref == "" {
		return vaultConfigMatchResult{}
	}
	canonicalV4Ref, err := evm.NormalizeAccountAddress(chainKey, rawV4Ref, false)
	if err != nil {
		return vaultConfigMatchResult{}
	}
	canonicalV0Ref, err := evm.NormalizeAccountAddress(chainKey, v0Ref, false)
	if err != nil || canonicalV4Ref == canonicalV0Ref {
		return vaultConfigMatchResult{}
	}
	if status.ActivateHeight == 0 ||
		status.ActivateHeight > math.MaxUint64-status.ActivateCfg.DepositGraceBlocks {
		return vaultConfigMatchResult{}
	}
	expectedCutoff := status.ActivateHeight + status.ActivateCfg.DepositGraceBlocks
	if expectedCutoff > math.MaxUint64-status.ActivateCfg.SweepActivateDelayBlocks {
		return vaultConfigMatchResult{}
	}
	expectedSweep := expectedCutoff + status.ActivateCfg.SweepActivateDelayBlocks

	if spec0.DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY &&
		spec0.DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED {
		return vaultConfigMatchResult{}
	}
	if status.HasFinalizedHeight {
		if status.FinalizedHeight <= expectedCutoff && spec0.DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY {
			return vaultConfigMatchResult{}
		}
		if status.FinalizedHeight > expectedCutoff && spec0.DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED {
			return vaultConfigMatchResult{}
		}
	}

	expectedSpec0.DepositPolicy = spec0.DepositPolicy
	expectedSpec0.DepositCutoffHeight = expectedCutoff
	expectedSpec0.SweepActivateHeight = expectedSweep
	expectedSpec1.VaultRef = canonicalV4Ref
	expectedSpec1.DepositPolicy = pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN
	if stateConfig.VaultRefs[0] != v0Ref ||
		stateConfig.VaultRefs[1] != canonicalV4Ref ||
		!proto.Equal(spec0, expectedSpec0) ||
		!proto.Equal(spec1, expectedSpec1) {
		return vaultConfigMatchResult{}
	}
	return vaultConfigMatchResult{
		Matched:             true,
		V4Activated:         true,
		V4DepositClosed:     spec0.DepositPolicy == pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED,
		SweepActivateHeight: expectedSweep,
	}
}
