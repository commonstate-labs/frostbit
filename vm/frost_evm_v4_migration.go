package vm

import (
	"bytes"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"dex/config"
	chainpkg "dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

                                                                                                       
var evmV4AccountChains = []string{
	chainpkg.ChainARB,
	chainpkg.ChainBASE,
	chainpkg.ChainBNB,
	chainpkg.ChainETH,
	chainpkg.ChainTRX,
}

const sweepFundsLotPrefix = "sweep|"

func accountSignAlgoForProtocol(authorityProtocol uint32) pb.SignAlgo {
	switch authorityProtocol {
	case protocol.AuthorityProtocolV3:
		return pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128
	case protocol.AuthorityProtocolV4:
		return pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM
	default:
		return pb.SignAlgo_SIGN_ALGO_UNSPECIFIED
	}
}

                                                                                                                                                                                   
func resolveAccountVaultSpec(cfg *pb.FrostVaultConfig, vaultID uint32) (*pb.FrostVaultSpec, bool) {
	spec, ok := protocol.ResolveVaultSpec(cfg, vaultID)
	if !ok {
		return nil, false
	}
	if len(cfg.VaultSpecs) == 0 && spec.SignAlgo == pb.SignAlgo_SIGN_ALGO_UNSPECIFIED {
		spec.SignAlgo = accountSignAlgoForProtocol(spec.AuthorityProtocol)
	}
	return spec, true
}

func validateAccountGuardianPubkey(algo pb.SignAlgo, pub []byte) ([]byte, error) {
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128:
		canon, err := evm.CanonicalBN128PublicKey(pub)
		if err != nil || len(pub) != 64 || !bytes.Equal(canon, pub) {
			return nil, fmt.Errorf("invalid V3 BN128 guardian pubkey")
		}
		return canon, nil
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM:
		canon, err := evm.CanonicalEVMSecp256k1PublicKey(pub)
		if err != nil || len(pub) != 32 || !bytes.Equal(canon, pub) {
			return nil, fmt.Errorf("invalid V4 secp256k1 guardian pubkey")
		}
		return canon, nil
	default:
		return nil, fmt.Errorf("unsupported account guardian algo: %v", algo)
	}
}

func validateAccountVaultGroupPubkey(spec *pb.FrostVaultSpec, pub []byte) error {
	if spec == nil {
		return fmt.Errorf("missing vault spec")
	}
	guardian, err := validateAccountGuardianPubkey(spec.SignAlgo, spec.GuardianPubkey)
	if err != nil {
		return err
	}
	switch spec.SignAlgo {
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128:
		if len(pub) != 64 {
			return fmt.Errorf("invalid V3 operator pubkey length %d", len(pub))
		}
		canon, err := evm.CanonicalBN128PublicKey(pub)
		if err != nil {
			return err
		}
		if bytes.Equal(canon, guardian) {
			return fmt.Errorf("operator and guardian keys must be distinct")
		}
		return nil
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM:
		canon, err := evm.CanonicalEVMSecp256k1PublicKey(pub)
		if err != nil {
			return err
		}
		if bytes.Equal(canon, guardian) {
			return fmt.Errorf("operator and guardian keys must be distinct")
		}
		return nil
	default:
		return fmt.Errorf("unsupported account vault sign algo: %v", spec.SignAlgo)
	}
}

func isDualV3V4AccountConfig(cfg *pb.FrostVaultConfig) bool {
	if cfg == nil || cfg.VaultCount != 2 || len(cfg.VaultSpecs) != 2 {
		return false
	}
	spec0, ok0 := protocol.ResolveVaultSpec(cfg, 0)
	spec1, ok1 := protocol.ResolveVaultSpec(cfg, 1)
	return ok0 && ok1 &&
		spec0.SignAlgo == pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128 &&
		spec0.AuthorityProtocol == protocol.AuthorityProtocolV3 &&
		spec1.SignAlgo == pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM &&
		spec1.AuthorityProtocol == protocol.AuthorityProtocolV4
}

func encodeSweepFundsLotRef(jobID string, gross *big.Int) string {
	return sweepFundsLotPrefix + jobID + "|" + gross.String()
}

func parseSweepFundsLotAmount(ref string) (*big.Int, bool, error) {
	if !strings.HasPrefix(ref, sweepFundsLotPrefix) {
		return nil, false, nil
	}
	idx := strings.LastIndexByte(ref, '|')
	if idx <= len(sweepFundsLotPrefix) || idx == len(ref)-1 {
		return nil, true, fmt.Errorf("malformed sweep funds lot ref")
	}
	amount, err := chainpkg.ParseWithdrawAmount(ref[idx+1:])
	if err != nil {
		return nil, true, fmt.Errorf("invalid sweep funds lot amount: %w", err)
	}
	return amount, true, nil
}

                                                                                                                                                     
func creditSweepTargetVault(sv StateView, chainName, asset string, targetVaultID uint32, jobID string, gross *big.Int, height uint64) error {
	if gross == nil || gross.Sign() <= 0 {
		return fmt.Errorf("sweep target credit must be positive")
	}
	if err := addVaultAvailableBalance(sv, chainName, asset, targetVaultID, gross); err != nil {
		return err
	}
	sweepInKey := keys.KeyFrostVaultSweepIn(chainName, asset, targetVaultID)
	curSweepIn := big.NewInt(0)
	if raw, exists, err := sv.Get(sweepInKey); err != nil {
		return err
	} else if exists && len(raw) > 0 {
		parsed, parseErr := parseStateUint256(raw)
		if parseErr != nil {
			return fmt.Errorf("invalid vault sweep-in aggregate: %w", parseErr)
		}
		curSweepIn = parsed
	}
	nextSweepIn, err := SafeAdd(curSweepIn, gross)
	if err != nil || nextSweepIn.BitLen() > 256 {
		return fmt.Errorf("vault sweep-in aggregate overflow")
	}
	sv.Set(sweepInKey, []byte(nextSweepIn.String()))
	if err := addVaultCreditedFundsLedger(sv, chainName, asset, targetVaultID, gross); err != nil {
		return err
	}
	lotHeight := height
	if lotHeight == 0 {
		lotHeight = 1
	}
	seq := IncrFundsLotSeq(sv, chainName, asset, targetVaultID, lotHeight)
	sv.Set(keys.KeyFrostFundsLotIndex(chainName, asset, targetVaultID, lotHeight, seq), []byte(encodeSweepFundsLotRef(jobID, gross)))
	includeFundsLotInHead(sv, chainName, asset, targetVaultID, lotHeight, seq)
	return nil
}

                                                                        
                                                                                                                                                          
func migrateEVMV4Init(sv StateView, chainID, height uint64) error {
	initCfg, ok := protocol.LookupEVMV4InitConfig(chainID)
	if !ok {
		return fmt.Errorf("missing EVM V4 init config for chain %d", chainID)
	}
	if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(initCfg.AccountSecp256k1GuardianPubkey); err != nil {
		return fmt.Errorf("invalid EVM V4 guardian pubkey: %w", err)
	}
	guardianPx := append([]byte(nil), initCfg.AccountSecp256k1GuardianPubkey...)

	                                                                                              
	readKeys := make([]string, 0, len(evmV4AccountChains)*2+2)
	readKeys = append(readKeys, keys.KeyFrostVaultConfig(chainpkg.ChainBTC, 0), keys.KeyFrostActiveMiners())
	for _, c := range evmV4AccountChains {
		readKeys = append(readKeys, keys.KeyFrostVaultConfig(c, 0), keys.KeyFrostVaultState(c, 0))
	}
	batch, err := frostStateGetMany(sv, readKeys)
	if err != nil {
		return fmt.Errorf("prefetch EVM V4 init state: %w", err)
	}

	if btcRaw := batch[keys.KeyFrostVaultConfig(chainpkg.ChainBTC, 0)]; len(btcRaw) > 0 {
		var btcCfg pb.FrostVaultConfig
		if err := unmarshalProtoCompat(btcRaw, &btcCfg); err != nil {
			return fmt.Errorf("decode BTC vault config: %w", err)
		}
		if len(btcCfg.GuardianPubkey) > 0 {
			btcXOnly, normErr := utils.NormalizeSecp256k1XOnlyPubKey(btcCfg.GuardianPubkey)
			if normErr != nil {
				return fmt.Errorf("normalize BTC guardian pubkey: %w", normErr)
			}
			if bytes.Equal(btcXOnly, guardianPx) {
				return fmt.Errorf("EVM V4 guardian pubkey must be distinct from BTC guardian pubkey")
			}
		}
	}

	var top *pb.FrostActiveMiners
	if topRaw := batch[keys.KeyFrostActiveMiners()]; len(topRaw) > 0 {
		var parsed pb.FrostActiveMiners
		if err := unmarshalProtoCompat(topRaw, &parsed); err == nil && validateFrostCandidateSnapshot(&parsed) == nil {
			top = &parsed
		}
	}

	for _, c := range evmV4AccountChains {
		cfgKey := keys.KeyFrostVaultConfig(c, 0)
		cfgRaw := batch[cfgKey]
		if len(cfgRaw) == 0 {
			continue
		}
		var cfg pb.FrostVaultConfig
		if err := unmarshalProtoCompat(cfgRaw, &cfg); err != nil {
			return fmt.Errorf("decode vault config %s: %w", c, err)
		}
		if cfg.SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128 || cfg.AuthorityProtocol != protocol.AuthorityProtocolV3 {
			continue
		}
		if isDualV3V4AccountConfig(&cfg) {
			continue
		}
		if len(cfg.VaultRefs) == 0 || strings.TrimSpace(cfg.VaultRefs[0]) == "" {
			return fmt.Errorf("account chain %s missing V3 vault_refs[0]", c)
		}
		if _, err := validateAccountGuardianPubkey(pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, cfg.GuardianPubkey); err != nil {
			return fmt.Errorf("account chain %s invalid V3 guardian pubkey: %w", c, err)
		}

		v0Ref := strings.TrimSpace(cfg.VaultRefs[0])
		cfg.VaultSpecs = []*pb.FrostVaultSpec{
			{
				VaultId:           0,
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				AuthorityProtocol: protocol.AuthorityProtocolV3,
				GuardianPubkey:    append([]byte(nil), cfg.GuardianPubkey...),
				VaultRef:          v0Ref,
				DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
			},
			{
				VaultId:           1,
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
				AuthorityProtocol: protocol.AuthorityProtocolV4,
				GuardianPubkey:    append([]byte(nil), guardianPx...),
				VaultRef:          "",
				DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED,
			},
		}
		cfg.VaultCount = 2
		cfg.VaultRefs = []string{v0Ref, ""}

		var v0 *pb.FrostVaultState
		if v0Raw := batch[keys.KeyFrostVaultState(c, 0)]; len(v0Raw) > 0 {
			var parsed pb.FrostVaultState
			if err := unmarshalProtoCompat(v0Raw, &parsed); err != nil {
				return fmt.Errorf("decode vault state %s/0: %w", c, err)
			}
			v0 = &parsed
		}

		committee, err := selectInitialV4Committee(&cfg, v0, top, c)
		if err != nil {
			return fmt.Errorf("select V4 initial committee for %s: %w", c, err)
		}
		threshold, err := config.ComputeVaultCommitteeThreshold(len(committee))
		if err != nil {
			return fmt.Errorf("compute V4 threshold for %s: %w", c, err)
		}

		cfgBytes, err := proto.Marshal(&cfg)
		if err != nil {
			return fmt.Errorf("encode vault config %s: %w", c, err)
		}
		sv.Set(cfgKey, cfgBytes)

		v1 := &pb.FrostVaultState{
			Chain:              c,
			VaultId:            1,
			KeyEpoch:           0,
			SignAlgo:           pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
			Status:             VaultStatusPending,
			CommitteeMembers:   append([]string(nil), committee...),
			CommitteeThreshold: uint32(threshold),
		}
		if err := persistFrostVaultState(sv, v1); err != nil {
			return fmt.Errorf("persist V4 vault state %s/1: %w", c, err)
		}

		ts, err := buildAutoTransitionState(
			c, 1, 1, 1,
			pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, height+1,
			append([]string(nil), committee...), append([]string(nil), committee...), nil,
			&cfg,
		)
		if err != nil {
			return fmt.Errorf("build V4 initial DKG transition for %s: %w", c, err)
		}
		if err := setTransitionStateWithIndex(sv, keys.KeyFrostVaultTransition(c, 1, 1), ts); err != nil {
			return fmt.Errorf("persist V4 initial DKG transition for %s: %w", c, err)
		}
	}
	return nil
}

func selectInitialV4Committee(cfg *pb.FrostVaultConfig, v0 *pb.FrostVaultState, top *pb.FrostActiveMiners, chainName string) ([]string, error) {
	baseSize := int(cfg.CommitteeSize)
	if v0 != nil && len(v0.CommitteeMembers) > baseSize {
		baseSize = len(v0.CommitteeMembers)
	}
	if top != nil && cfg.CommitteeScaleMinerMultiplier > 0 && cfg.CommitteeMaxSize > 0 {
		if targetSize, err := targetVaultCommitteeSize(top, cfg, baseSize); err == nil {
			targetCfg := proto.Clone(cfg).(*pb.FrostVaultConfig)
			targetCfg.CommitteeSize = uint32(targetSize)
			if committee, selErr := expectedTransitionCommitteeFromActiveMiners(top, targetCfg, chainName, 1, 1); selErr == nil && len(committee) > 0 {
				return committee, nil
			}
		}
	}
	if top != nil && baseSize > 0 {
		targetCfg := proto.Clone(cfg).(*pb.FrostVaultConfig)
		targetCfg.CommitteeSize = uint32(baseSize)
		if committee, selErr := expectedTransitionCommitteeFromActiveMiners(top, targetCfg, chainName, 1, 1); selErr == nil && len(committee) > 0 {
			return committee, nil
		}
	}
	if v0 != nil && len(v0.CommitteeMembers) > 0 {
		if _, err := config.ComputeVaultCommitteeThreshold(len(v0.CommitteeMembers)); err == nil {
			return append([]string(nil), v0.CommitteeMembers...), nil
		}
	}
	return nil, fmt.Errorf("no eligible committee candidates for %s/1", chainName)
}

                                                                                
                                                                                                                                               
func migrateEVMV4Activate(sv StateView, chainID, height uint64) error {
	activateCfg, ok := protocol.LookupEVMV4ActivateConfig(chainID)
	if !ok {
		return fmt.Errorf("missing EVM V4 activate config for chain %d", chainID)
	}
	if height > math.MaxUint64-activateCfg.DepositGraceBlocks {
		return fmt.Errorf("EVM V4 deposit grace height overflow")
	}
	cutoff := height + activateCfg.DepositGraceBlocks
	if cutoff > math.MaxUint64-activateCfg.SweepActivateDelayBlocks {
		return fmt.Errorf("EVM V4 sweep activate height overflow")
	}
	sweepActivate := cutoff + activateCfg.SweepActivateDelayBlocks

	readKeys := make([]string, 0, len(evmV4AccountChains)*2)
	for _, c := range evmV4AccountChains {
		readKeys = append(readKeys, keys.KeyFrostVaultConfig(c, 0), keys.KeyFrostVaultState(c, 1))
	}
	batch, err := frostStateGetMany(sv, readKeys)
	if err != nil {
		return fmt.Errorf("prefetch EVM V4 activate state: %w", err)
	}

	for _, c := range evmV4AccountChains {
		cfgKey := keys.KeyFrostVaultConfig(c, 0)
		cfgRaw := batch[cfgKey]
		v1Raw := batch[keys.KeyFrostVaultState(c, 1)]
		if len(cfgRaw) == 0 || len(v1Raw) == 0 {
			continue
		}
		var cfg pb.FrostVaultConfig
		if err := unmarshalProtoCompat(cfgRaw, &cfg); err != nil {
			logs.Warn("[VM][EVMV4Activate] skip chain=%s: decode config failed: %v", c, err)
			continue
		}
		if !isDualV3V4AccountConfig(&cfg) {
			continue
		}
		spec0 := cfg.VaultSpecs[0]
		spec1 := cfg.VaultSpecs[1]

		var v1 pb.FrostVaultState
		if err := unmarshalProtoCompat(v1Raw, &v1); err != nil {
			logs.Warn("[VM][EVMV4Activate] skip chain=%s: decode v1 state failed: %v", c, err)
			continue
		}
		                                                                                     
		if v1.Status != VaultStatusKeyReady || v1.KeyEpoch != 1 || v1.SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM {
			logs.Warn("[VM][EVMV4Activate] fail-closed skip chain=%s: status=%s epoch=%d algo=%v", c, v1.Status, v1.KeyEpoch, v1.SignAlgo)
			continue
		}
		if len(v1.CommitteeMembers) == 0 || v1.CommitteeThreshold == 0 {
			logs.Warn("[VM][EVMV4Activate] fail-closed skip chain=%s: empty v1 committee", c)
			continue
		}
		if err := validateAccountVaultGroupPubkey(spec1, v1.GroupPubkey); err != nil {
			logs.Warn("[VM][EVMV4Activate] fail-closed skip chain=%s: invalid v1 group pubkey: %v", c, err)
			continue
		}
		rawRef := strings.TrimSpace(activateCfg.VaultRefs[c])
		if rawRef == "" {
			logs.Warn("[VM][EVMV4Activate] fail-closed skip chain=%s: empty v4 vault_ref", c)
			continue
		}
		canonicalRef, err := evm.NormalizeAccountAddress(c, rawRef, false)
		if err != nil {
			logs.Warn("[VM][EVMV4Activate] fail-closed skip chain=%s: invalid v4 vault_ref %q: %v", c, rawRef, err)
			continue
		}
		canonicalV0Ref, err := evm.NormalizeAccountAddress(c, spec0.VaultRef, false)
		if err != nil || canonicalRef == canonicalV0Ref {
			logs.Warn("[VM][EVMV4Activate] fail-closed skip chain=%s: v4 vault_ref conflicts with v0", c)
			continue
		}

		                                                  
		spec1.VaultRef = canonicalRef
		spec1.DepositPolicy = pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN
		if len(cfg.VaultRefs) < 2 {
			cfg.VaultRefs = []string{spec0.VaultRef, canonicalRef}
		} else {
			cfg.VaultRefs[1] = canonicalRef
		}
		spec0.DepositPolicy = pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY
		spec0.DepositCutoffHeight = cutoff
		spec0.SweepActivateHeight = sweepActivate

		cfgBytes, err := proto.Marshal(&cfg)
		if err != nil {
			return fmt.Errorf("encode activated vault config %s: %w", c, err)
		}
		v1.Status = VaultStatusActive
		if err := activateVaultCommitteeTerm(&v1, height); err != nil {
			return fmt.Errorf("activate V4 term for %s: %w", c, err)
		}
		sv.Set(cfgKey, cfgBytes)
		if err := persistFrostVaultState(sv, &v1); err != nil {
			return fmt.Errorf("persist activated V4 vault %s/1: %w", c, err)
		}
		logs.Info("[VM][EVMV4Activate] activated chain=%s v1_ref=%s cutoff=%d sweep_activate=%d", c, canonicalRef, cutoff, sweepActivate)
	}
	return nil
}

                                                                                                                                                        
                                                                                                                                                
func processLegacyV3VaultDrainAndRetire(sv StateView, height uint64) error {
	if sv == nil {
		return nil
	}
	probeKeys := make([]string, 0, len(evmV4AccountChains)*2)
	for _, c := range evmV4AccountChains {
		probeKeys = append(probeKeys, keys.KeyFrostVaultConfig(c, 0), keys.KeyFrostVaultState(c, 0))
	}
	probe, err := frostStateGetMany(sv, probeKeys)
	if err != nil {
		return fmt.Errorf("probe legacy V3 vault states: %w", err)
	}

	type workItem struct {
		chain string
		cfg   *pb.FrostVaultConfig
		v0    *pb.FrostVaultState
	}
	items := make([]workItem, 0, len(evmV4AccountChains))
	for _, c := range evmV4AccountChains {
		cfgRaw := probe[keys.KeyFrostVaultConfig(c, 0)]
		v0Raw := probe[keys.KeyFrostVaultState(c, 0)]
		if len(cfgRaw) == 0 || len(v0Raw) == 0 {
			continue
		}
		var cfg pb.FrostVaultConfig
		if unmarshalProtoCompat(cfgRaw, &cfg) != nil || !isDualV3V4AccountConfig(&cfg) {
			continue
		}
		var v0 pb.FrostVaultState
		if unmarshalProtoCompat(v0Raw, &v0) != nil || v0.Status == VaultStatusRetired {
			continue
		}
		items = append(items, workItem{chain: c, cfg: &cfg, v0: &v0})
	}
	if len(items) == 0 {
		return nil
	}

	                                                                                         
	detailKeys := make([]string, 0, len(items)*5)
	for _, item := range items {
		detailKeys = append(detailKeys,
			keys.KeyFrostVaultState(item.chain, 1),
			keys.KeyFrostWithdrawActiveVaultJob(item.chain, 0),
			keys.KeyFrostWithdrawLivePending(item.chain, 0),
			keys.KeyFrostWithdrawLiveHead(item.chain, 0),
			keys.KeyFrostWithdrawLiveTail(item.chain, 0),
		)
	}
	details, err := frostStateGetMany(sv, detailKeys)
	if err != nil {
		return fmt.Errorf("prefetch legacy V3 drain context: %w", err)
	}

	for _, item := range items {
		c, cfg, v0 := item.chain, item.cfg, item.v0
		spec0, spec1 := cfg.VaultSpecs[0], cfg.VaultSpecs[1]

		                                      
		if spec0.DepositPolicy == pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY &&
			spec0.DepositCutoffHeight > 0 && height > spec0.DepositCutoffHeight {
			spec0.DepositPolicy = pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED
			cfgBytes, marshalErr := proto.Marshal(cfg)
			if marshalErr != nil {
				return fmt.Errorf("marshal closed V3 config %s: %w", c, marshalErr)
			}
			sv.Set(keys.KeyFrostVaultConfig(c, 0), cfgBytes)
		}

		activeJob := strings.TrimSpace(string(details[keys.KeyFrostWithdrawActiveVaultJob(c, 0)]))
		livePending, err := parseOptionalUint64(details[keys.KeyFrostWithdrawLivePending(c, 0)])
		if err != nil {
			return fmt.Errorf("parse live pending for %s/0: %w", c, err)
		}

		var v1 *pb.FrostVaultState
		if v1Raw := details[keys.KeyFrostVaultState(c, 1)]; len(v1Raw) > 0 {
			var parsed pb.FrostVaultState
			if unmarshalProtoCompat(v1Raw, &parsed) == nil {
				v1 = &parsed
			}
		}

		                                                                                         
		if spec0.DepositPolicy == pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED &&
			spec0.SweepActivateHeight > 0 && height >= spec0.SweepActivateHeight &&
			v0.Status == VaultStatusActive {
			if v1 == nil || v1.Status != VaultStatusActive || strings.TrimSpace(spec1.VaultRef) == "" {
				continue
			}
			if activeJob != "" || livePending > 0 {
				continue
			}
			hasTrans, err := hasActiveVaultTransition(sv, c, 0, v0.KeyEpoch)
			if err != nil {
				return err
			}
			if hasTrans {
				continue
			}
			hasRecharge, err := hasActiveVaultRecharge(sv, c, 0)
			if err != nil {
				return err
			}
			if hasRecharge {
				continue
			}
			v0.Status = VaultStatusDrainingOut
			if err := persistFrostVaultState(sv, v0); err != nil {
				return fmt.Errorf("persist DRAINING_OUT for %s/0: %w", c, err)
			}
		}

		                                                                                                                                           
		if v0.Status != VaultStatusDrainingOut {
			continue
		}
		if activeJob != "" || livePending > 0 {
			continue
		}
		targetAddr, err := evm.NormalizeAccountAddress(c, spec1.VaultRef, false)
		if err != nil {
			return fmt.Errorf("invalid V4 sweep target for %s: %w", c, err)
		}

		type sweepAsset struct {
			asset string
			avail *big.Int
		}
		availPrefix := keys.KeyFrostVaultAvailablePrefix(c)
		availRows, err := sv.Scan(availPrefix)
		if err != nil {
			return fmt.Errorf("scan vault available %s: %w", c, err)
		}
		sweepable := make([]sweepAsset, 0)
		has1WeiDust := false
		one := big.NewInt(1)
		for k, v := range availRows {
			asset, vid, ok := parseVaultBalanceKeySuffix(k, availPrefix)
			if !ok || vid != 0 || len(v) == 0 {
				continue
			}
			avail, parseErr := parseStateUint256(v)
			if parseErr != nil {
				return fmt.Errorf("invalid available balance %s: %w", k, parseErr)
			}
			cmp := avail.Cmp(one)
			if cmp == 0 {
				has1WeiDust = true
			} else if cmp > 0 {
				sweepable = append(sweepable, sweepAsset{asset: asset, avail: avail})
			}
		}
		sort.Slice(sweepable, func(i, j int) bool { return sweepable[i].asset < sweepable[j].asset })

		if len(sweepable) > 0 {
			batchN := len(sweepable)
			if batchN > chainpkg.MaxWithdrawalsPerBatch {
				batchN = chainpkg.MaxWithdrawalsPerBatch
			}
			selected := sweepable[:batchN]
			resKeys := make([]string, batchN)
			for i, item := range selected {
				resKeys[i] = keys.KeyFrostVaultReservedBalance(c, item.asset, 0)
			}
			resMap, err := frostStateGetMany(sv, resKeys)
			if err != nil {
				return fmt.Errorf("prefetch sweep reserved balances for %s/0: %w", c, err)
			}
			tail, err := parseOptionalUint64(details[keys.KeyFrostWithdrawLiveTail(c, 0)])
			if err != nil {
				return fmt.Errorf("parse live tail for %s/0: %w", c, err)
			}
			if tail > math.MaxUint64-uint64(batchN) {
				return fmt.Errorf("live FIFO tail overflow for %s/0", c)
			}
			firstSeq := tail + 1
			ops := make([]WriteOp, 0, batchN*7+3)
			for i, sItem := range selected {
				reserved, parseErr := parseStateUint256(resMap[resKeys[i]])
				if parseErr != nil {
					return fmt.Errorf("invalid reserved balance %s: %w", resKeys[i], parseErr)
				}
				nextReserved, addErr := SafeAdd(reserved, sItem.avail)
				if addErr != nil || nextReserved.BitLen() > 256 {
					return fmt.Errorf("reserved balance overflow for %s/%s", c, sItem.asset)
				}
				fee := accountWithdrawBroadcastFee(sItem.avail)
				if fee.Sign() <= 0 || fee.Cmp(sItem.avail) >= 0 {
					return fmt.Errorf("invalid sweep fee for %s/%s amount=%s", c, sItem.asset, sItem.avail)
				}
				net := new(big.Int).Sub(new(big.Int).Set(sItem.avail), fee) // safe-math-ok: 已验证 0 < fee < avail
				seq := firstSeq + uint64(i)
				wid := generateAccountWithdrawID(c, 0, seq, height)
				wReq := &FrostWithdrawRequest{
					WithdrawID:         wid,
					TxID:               "vault_sweep:" + c + ":0:" + strconv.FormatUint(seq, 10),
					Seq:                seq,
					Chain:              c,
					Asset:              sItem.asset,
					To:                 targetAddr,
					Amount:             sItem.avail.String(),
					BroadcastFee:       fee.String(),
					NetAmount:          net.String(),
					FeeVersion:         accountWithdrawFeeVersion,
					LiveSeq:            seq,
					KeyEpoch:           v0.KeyEpoch,
					RequestHeight:      height,
					Status:             WithdrawStatusQueued,
					VaultID:            0,
					IsVaultSweep:       true,
					SweepTargetVaultID: 1,
				}
				wBytes, marshalErr := marshalWithdrawRequest(wReq)
				if marshalErr != nil {
					return fmt.Errorf("marshal sweep withdraw %s: %w", wid, marshalErr)
				}
				ops = append(ops,
					WriteOp{Key: keys.KeyFrostWithdraw(wid), Value: wBytes, Category: "frost_withdraw"},
					WriteOp{Key: keys.KeyFrostVaultAvailableBalance(c, sItem.asset, 0), Value: []byte("0"), Category: "frost_vault_available"},
					WriteOp{Key: keys.KeyFrostVaultReservedBalance(c, sItem.asset, 0), Value: []byte(nextReserved.String()), Category: "frost_vault_reserved"},
					WriteOp{Key: keys.KeyFrostWithdrawLiveIndex(c, 0, seq), Value: []byte(wid), Category: "frost_withdraw_live"},
					WriteOp{Key: keys.KeyFrostWithdrawQueryGlobalState(false, height, seq, wid), Value: []byte(wid), Category: "frost_withdraw_query"},
					WriteOp{Key: keys.KeyFrostWithdrawQueryChainState(c, false, height, seq, wid), Value: []byte(wid), Category: "frost_withdraw_query"},
					WriteOp{Key: keys.KeyFrostWithdrawQueryChainVaultState(c, 0, false, height, seq, wid), Value: []byte(wid), Category: "frost_withdraw_query"},
				)
			}
			ops = append(ops,
				WriteOp{Key: keys.KeyFrostWithdrawLiveHead(c, 0), Value: []byte(strconv.FormatUint(firstSeq, 10)), Category: "frost_withdraw_live"},
				WriteOp{Key: keys.KeyFrostWithdrawLiveTail(c, 0), Value: []byte(strconv.FormatUint(tail+uint64(batchN), 10)), Category: "frost_withdraw_live"},
				WriteOp{Key: keys.KeyFrostWithdrawLivePending(c, 0), Value: []byte(strconv.FormatUint(uint64(batchN), 10)), Category: "frost_withdraw_live"},
			)
			applyFrostWithdrawTransactionOps(sv, ops)
			continue
		}

		                                                                             
		if has1WeiDust {
			continue
		}

		                                                   
		if spec0.DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED {
			continue
		}
		hasTrans, err := hasActiveVaultTransition(sv, c, 0, v0.KeyEpoch)
		if err != nil {
			return err
		}
		if hasTrans {
			continue
		}
		hasRecharge, err := hasActiveVaultRecharge(sv, c, 0)
		if err != nil {
			return err
		}
		if hasRecharge {
			continue
		}
		hasReserved, err := hasNonZeroVaultReservedBalance(sv, c, 0)
		if err != nil {
			return err
		}
		if hasReserved {
			continue
		}
		v0.Status = VaultStatusRetired
		if err := persistFrostVaultState(sv, v0); err != nil {
			return fmt.Errorf("persist RETIRED for %s/0: %w", c, err)
		}
		logs.Info("[VM][EVMV4Migration] legacy vault retired: chain=%s vault=0 height=%d", c, height)
	}
	return nil
}

func parseVaultBalanceKeySuffix(key, prefix string) (asset string, vaultID uint32, ok bool) {
	if !strings.HasPrefix(key, prefix) {
		return "", 0, false
	}
	suffix := strings.TrimPrefix(key, prefix)
	idx := strings.LastIndexByte(suffix, '_')
	if idx <= 0 || idx == len(suffix)-1 {
		return "", 0, false
	}
	vid, err := strconv.ParseUint(suffix[idx+1:], 10, 32)
	if err != nil {
		return "", 0, false
	}
	return suffix[:idx], uint32(vid), true
}

func hasActiveVaultTransition(sv StateView, chainName string, vaultID uint32, currentEpoch uint64) (bool, error) {
	prefix := fmt.Sprintf("%s%s_%d_", keys.KeyFrostVaultTransitionActivePrefix(), chainName, vaultID)
	rows, err := sv.Scan(prefix)
	if err != nil {
		return false, fmt.Errorf("scan active vault transitions %s/%d: %w", chainName, vaultID, err)
	}
	if len(rows) > 0 {
		return true, nil
	}
	if currentEpoch < math.MaxUint64 {
		raw, exists, err := sv.Get(keys.KeyFrostVaultTransition(chainName, vaultID, currentEpoch+1))
		if err != nil {
			return false, err
		}
		if exists && len(raw) > 0 {
			var ts pb.VaultTransitionState
			if unmarshalProtoCompat(raw, &ts) != nil || isActiveFrostTransitionState(&ts) {
				return true, nil
			}
		}
	}
	return false, nil
}

                                                                                                                                                
func hasActiveVaultRecharge(sv StateView, chainName string, vaultID uint32) (bool, error) {
	prefix := keys.KeyRechargeEventPendingPrefix() + chainName + "_"
	pendingRows, err := sv.Scan(prefix)
	if err != nil {
		return false, fmt.Errorf("scan pending recharge events %s: %w", chainName, err)
	}
	if len(pendingRows) == 0 {
		return false, nil
	}
	reqKeys := make([]string, 0, len(pendingRows))
	for _, v := range pendingRows {
		if reqID := strings.TrimSpace(string(v)); reqID != "" {
			reqKeys = append(reqKeys, keys.KeyRechargeRequest(reqID))
		}
	}
	if len(reqKeys) == 0 {
		return false, nil
	}
	sortedReqKeys := uniqueSortedStateKeys(reqKeys)
	reqValues, err := frostStateGetMany(sv, sortedReqKeys)
	if err != nil {
		return false, fmt.Errorf("prefetch pending recharge requests %s: %w", chainName, err)
	}
	for _, k := range sortedReqKeys {
		raw := reqValues[k]
		if len(raw) == 0 {
			continue
		}
		var req pb.RechargeRequest
		if err := unmarshalProtoCompat(raw, &req); err != nil {
			return true, nil                                                             
		}
		if !rechargeRequestTerminal(req.Status) && chainpkg.NormalizeChain(req.NativeChain) == chainName && req.VaultId == vaultID {
			return true, nil
		}
	}
	return false, nil
}

func hasNonZeroVaultReservedBalance(sv StateView, chainName string, vaultID uint32) (bool, error) {
	reservedPrefix := strings.TrimSuffix(keys.KeyFrostVaultReservedBalance(chainName, "", 0), "_0")
	rows, err := sv.Scan(reservedPrefix)
	if err != nil {
		return false, fmt.Errorf("scan vault reserved %s: %w", chainName, err)
	}
	for k, v := range rows {
		_, vid, ok := parseVaultBalanceKeySuffix(k, reservedPrefix)
		if !ok || vid != vaultID || len(v) == 0 {
			continue
		}
		val, parseErr := parseStateUint256(v)
		if parseErr != nil || val.Sign() > 0 {
			return true, nil
		}
	}
	return false, nil
}
