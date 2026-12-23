package protocol

import (
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const (
	                                                                             
	                                                
	LegacyVersion uint64 = 1

	                                                                           
	                                                                          
	                                                                  
	CurrentVersion uint64 = 5

	UpgradeBTCFeeConfigV2 = "btc-fee-config-v2"
	BTCFeeSatsPerVByteV2  = uint64(25)
	UpgradeBTCIsolationV3 = "btc-withdraw-isolation-v3"
	UpgradeLocal20EVMFee  = "local20-evm-native-fee"
	UpgradeEVMV4Init      = "evm-vault-v4-init"
	UpgradeEVMV4Activate  = "evm-vault-v4-activate"
	UpgradeV11            = "v1.1-pq-session-oracle-buyback"

	                                                                           
	Local20EVMFeeActivationHeight uint64 = 1
	                                                                                                           
	Local20V11ActivationHeight uint64 = 2

	                                                                                                                                
	ProductionEVMV4InitActivationHeight uint64 = 40000
	                                                                                                                                                            
	ProductionEVMV4ActivateActivationHeight uint64 = 100000
	                                                                                                                                                                                                     
	ProductionV11ActivationHeight uint64 = 200000
	                                                                                                                     
	ProductionEVMV4DepositGraceBlocks uint64 = 180
	                                                                                                                                      
	ProductionEVMV4SweepActivateDelayBlocks uint64 = 60
	                                                                                                                      
	ProductionEVMV4AccountGuardianPubkeyHex = "33b48ce266f6805c7b5602c11bc82bfe63f07c8d10fe68b835641c297e41f586"
)

                                                                                          
type EVMV4InitConfig struct {
	AccountSecp256k1GuardianPubkey []byte
	VaultRefs                      map[string]string
	DepositGraceBlocks             uint64
	SweepActivateDelayBlocks       uint64
}

                                                                                                  
type EVMV4ActivateConfig struct {
	AccountSecp256k1GuardianPubkey []byte
	VaultRefs                      map[string]string
	DepositGraceBlocks             uint64
	SweepActivateDelayBlocks       uint64
}

func mustDecodeHex32(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 32 {
		panic("protocol: invalid 32-byte hex constant: " + s)
	}
	return b
}

var (
	evmV4ConfigMu         sync.RWMutex
	compiledEVMV4InitCfgs = map[uint64]EVMV4InitConfig{
		ProductionChainID: {
			AccountSecp256k1GuardianPubkey: mustDecodeHex32(ProductionEVMV4AccountGuardianPubkeyHex),
		},
	}
	compiledEVMV4ActiveCfgs = map[uint64]EVMV4ActivateConfig{
		ProductionChainID: {
			AccountSecp256k1GuardianPubkey: mustDecodeHex32(ProductionEVMV4AccountGuardianPubkeyHex),
			VaultRefs: map[string]string{
				"arb":  "0x481C90A2C1644d7CC7a759D7DC2eA164f1eA2Bc9",
				"base": "0x0B6A545B415BFb16CeaFc34FeFF345cD7bAB9463",
				"bnb":  "0x999212E730D89e196D3c9c83fDB464EF8ED7E424",
				"eth":  "0x1Ca300EDbAa68159bc29a87636Cc2713bBe300d1",
				"trx":  "0x7BDCEaC1B9E42Ed9CACEdC125F65B27d94b45c5A",                                      
			},
			DepositGraceBlocks:       ProductionEVMV4DepositGraceBlocks,
			SweepActivateDelayBlocks: ProductionEVMV4SweepActivateDelayBlocks,
		},
	}
)

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneEVMV4InitConfig(in EVMV4InitConfig) EVMV4InitConfig {
	return EVMV4InitConfig{
		AccountSecp256k1GuardianPubkey: append([]byte(nil), in.AccountSecp256k1GuardianPubkey...),
		VaultRefs:                      cloneStringMap(in.VaultRefs),
		DepositGraceBlocks:             in.DepositGraceBlocks,
		SweepActivateDelayBlocks:       in.SweepActivateDelayBlocks,
	}
}

func cloneEVMV4ActivateConfig(in EVMV4ActivateConfig) EVMV4ActivateConfig {
	return EVMV4ActivateConfig{
		AccountSecp256k1GuardianPubkey: append([]byte(nil), in.AccountSecp256k1GuardianPubkey...),
		VaultRefs:                      cloneStringMap(in.VaultRefs),
		DepositGraceBlocks:             in.DepositGraceBlocks,
		SweepActivateDelayBlocks:       in.SweepActivateDelayBlocks,
	}
}

                                                                                   
func LookupEVMV4InitConfig(chainID uint64) (EVMV4InitConfig, bool) {
	evmV4ConfigMu.RLock()
	cfg, ok := compiledEVMV4InitCfgs[chainID]
	evmV4ConfigMu.RUnlock()
	if !ok {
		return EVMV4InitConfig{}, false
	}
	return cloneEVMV4InitConfig(cfg), true
}

                                                                                           
func LookupEVMV4ActivateConfig(chainID uint64) (EVMV4ActivateConfig, bool) {
	evmV4ConfigMu.RLock()
	cfg, ok := compiledEVMV4ActiveCfgs[chainID]
	evmV4ConfigMu.RUnlock()
	if !ok {
		return EVMV4ActivateConfig{}, false
	}
	return cloneEVMV4ActivateConfig(cfg), true
}

                                                                                                               
func SetEVMV4InitConfigForTest(chainID uint64, cfg *EVMV4InitConfig) func() {
	evmV4ConfigMu.Lock()
	prev, hadPrev := compiledEVMV4InitCfgs[chainID]
	if cfg == nil {
		delete(compiledEVMV4InitCfgs, chainID)
	} else {
		compiledEVMV4InitCfgs[chainID] = cloneEVMV4InitConfig(*cfg)
	}
	evmV4ConfigMu.Unlock()
	return func() {
		evmV4ConfigMu.Lock()
		if hadPrev {
			compiledEVMV4InitCfgs[chainID] = prev
		} else {
			delete(compiledEVMV4InitCfgs, chainID)
		}
		evmV4ConfigMu.Unlock()
	}
}

                                                                                                                       
func SetEVMV4ActivateConfigForTest(chainID uint64, cfg *EVMV4ActivateConfig) func() {
	evmV4ConfigMu.Lock()
	prev, hadPrev := compiledEVMV4ActiveCfgs[chainID]
	if cfg == nil {
		delete(compiledEVMV4ActiveCfgs, chainID)
	} else {
		compiledEVMV4ActiveCfgs[chainID] = cloneEVMV4ActivateConfig(*cfg)
	}
	evmV4ConfigMu.Unlock()
	return func() {
		evmV4ConfigMu.Lock()
		if hadPrev {
			compiledEVMV4ActiveCfgs[chainID] = prev
		} else {
			delete(compiledEVMV4ActiveCfgs, chainID)
		}
		evmV4ConfigMu.Unlock()
	}
}

                                                                            
                                                                         
                                                                             
                                                       
type Upgrade struct {
	Version          uint64 `json:"version"`
	ActivationHeight uint64 `json:"activation_height"`
	ID               string `json:"id"`
}

                                                                              
                                                                                 
                                                                               
var (
	upgradeScheduleMu        sync.RWMutex
	compiledUpgradeSchedules = map[uint64][]Upgrade{
		Local20ChainID: {
			{Version: 2, ActivationHeight: Local20EVMFeeActivationHeight, ID: UpgradeLocal20EVMFee},
			{Version: 3, ActivationHeight: Local20V11ActivationHeight, ID: UpgradeV11},
		},
		ProductionChainID: {
			{Version: 2, ActivationHeight: ProductionEVMV4InitActivationHeight, ID: UpgradeEVMV4Init},
			{Version: 3, ActivationHeight: ProductionEVMV4ActivateActivationHeight, ID: UpgradeEVMV4Activate},
			{Version: 4, ActivationHeight: ProductionV11ActivationHeight, ID: UpgradeV11},
		},
	}
)

                                                                                                
func IsKnownUpgradeID(id string) bool {
	switch id {
	case UpgradeBTCFeeConfigV2, UpgradeBTCIsolationV3, UpgradeLocal20EVMFee, UpgradeEVMV4Init, UpgradeEVMV4Activate, UpgradeV11:
		return true
	default:
		return false
	}
}

                                                                                                 
func V11ActivationHeight(chainID uint64) uint64 {
	for _, up := range UpgradeSchedule(chainID) {
		if up.ID == UpgradeV11 {
			return up.ActivationHeight
		}
	}
	return 0
}

                                                                                     
func V11Active(chainID, height uint64) bool {
	h := V11ActivationHeight(chainID)
	return h > 0 && height >= h
}

                                                                              
func UpgradeSchedule(chainID uint64) []Upgrade {
	upgradeScheduleMu.RLock()
	schedule := append([]Upgrade(nil), compiledUpgradeSchedules[chainID]...)
	upgradeScheduleMu.RUnlock()
	sort.Slice(schedule, func(i, j int) bool { return schedule[i].Version < schedule[j].Version })
	return schedule
}

                                                                                                           
func SetUpgradeScheduleForTest(chainID uint64, schedule []Upgrade) func() {
	upgradeScheduleMu.Lock()
	prev, hadPrev := compiledUpgradeSchedules[chainID]
	if len(schedule) == 0 {
		delete(compiledUpgradeSchedules, chainID)
	} else {
		compiledUpgradeSchedules[chainID] = append([]Upgrade(nil), schedule...)
	}
	upgradeScheduleMu.Unlock()
	return func() {
		upgradeScheduleMu.Lock()
		if hadPrev {
			compiledUpgradeSchedules[chainID] = prev
		} else {
			delete(compiledUpgradeSchedules, chainID)
		}
		upgradeScheduleMu.Unlock()
	}
}

func ValidateUpgradeSchedule(chainID uint64) error {
	return ValidateUpgradeScheduleEntries(chainID, UpgradeSchedule(chainID))
}

                                                                                 
func ValidateUpgradeScheduleEntries(chainID uint64, schedule []Upgrade) error {
	previousVersion := LegacyVersion
	previousHeight := uint64(0)
	seenIDs := make(map[string]bool, len(schedule))
	for _, upgrade := range schedule {
		if upgrade.Version != previousVersion+1 {
			return fmt.Errorf("protocol upgrade versions must be consecutive: chain=%d have=%d want=%d", chainID, upgrade.Version, previousVersion+1)
		}
		if upgrade.Version > CurrentVersion {
			return fmt.Errorf("protocol upgrade version %d exceeds binary support %d", upgrade.Version, CurrentVersion)
		}
		if upgrade.ActivationHeight == 0 || upgrade.ActivationHeight <= previousHeight {
			return fmt.Errorf("protocol upgrade heights must be positive and increasing: chain=%d version=%d height=%d", chainID, upgrade.Version, upgrade.ActivationHeight)
		}
		if upgrade.ID == "" {
			return fmt.Errorf("protocol upgrade ID is empty: chain=%d version=%d", chainID, upgrade.Version)
		}
		if !IsKnownUpgradeID(upgrade.ID) {
			return fmt.Errorf("unknown protocol upgrade ID %q: chain=%d version=%d", upgrade.ID, chainID, upgrade.Version)
		}
		if seenIDs[upgrade.ID] {
			return fmt.Errorf("duplicate protocol upgrade ID %q: chain=%d version=%d", upgrade.ID, chainID, upgrade.Version)
		}
		if upgrade.ID == UpgradeBTCIsolationV3 && upgrade.Version < uint64(BTCIsolationVersion) {
			return fmt.Errorf("protocol upgrade %s requires version >= %d: chain=%d have=%d", upgrade.ID, BTCIsolationVersion, chainID, upgrade.Version)
		}
		if upgrade.ID == UpgradeEVMV4Activate && !seenIDs[UpgradeEVMV4Init] {
			return fmt.Errorf("protocol upgrade %s requires %s before it: chain=%d version=%d", upgrade.ID, UpgradeEVMV4Init, chainID, upgrade.Version)
		}
		seenIDs[upgrade.ID] = true
		previousVersion = upgrade.Version
		previousHeight = upgrade.ActivationHeight
	}
	return nil
}

                                                                               
                                                                            
                                                                          
                
func UpgradePending(chainID, finalizedHeight, stateVersion uint64, upgradeID string) bool {
	for _, upgrade := range UpgradeSchedule(chainID) {
		if upgrade.ID == upgradeID {
			return stateVersion < upgrade.Version && finalizedHeight < upgrade.ActivationHeight
		}
	}
	return false
}

func UpgradeReceiptValue(upgrade Upgrade) string {
	return fmt.Sprintf("version=%d;activation_height=%d;id=%s", upgrade.Version, upgrade.ActivationHeight, upgrade.ID)
}

                                                                                                                                                  
func ParseUpgradeReceipt(expectedVersion uint64, raw []byte) (Upgrade, error) {
	if expectedVersion <= LegacyVersion || expectedVersion > CurrentVersion {
		return Upgrade{}, fmt.Errorf("unsupported protocol upgrade receipt version %d", expectedVersion)
	}
	text := string(raw)
	prefix := fmt.Sprintf("version=%d;activation_height=", expectedVersion)
	if !strings.HasPrefix(text, prefix) {
		return Upgrade{}, fmt.Errorf("invalid protocol upgrade receipt prefix for v%d", expectedVersion)
	}
	heightRaw, id, ok := strings.Cut(strings.TrimPrefix(text, prefix), ";id=")
	if !ok {
		return Upgrade{}, fmt.Errorf("missing protocol upgrade receipt id for v%d", expectedVersion)
	}
	height, err := strconv.ParseUint(heightRaw, 10, 64)
	if err != nil || height == 0 || strconv.FormatUint(height, 10) != heightRaw {
		return Upgrade{}, fmt.Errorf("invalid protocol upgrade receipt height %q for v%d", heightRaw, expectedVersion)
	}
	if !IsKnownUpgradeID(id) {
		return Upgrade{}, fmt.Errorf("unknown protocol upgrade receipt id %q for v%d", id, expectedVersion)
	}
	parsed := Upgrade{Version: expectedVersion, ActivationHeight: height, ID: id}
	if UpgradeReceiptValue(parsed) != text {
		return Upgrade{}, fmt.Errorf("non-canonical protocol upgrade receipt for v%d", expectedVersion)
	}
	return parsed, nil
}

                                                                          
                                                                           
func ParseStateVersion(raw []byte) (uint64, error) {
	value := string(raw)
	if value == "" || strings.TrimSpace(value) != value {
		return 0, fmt.Errorf("protocol version marker is empty or non-canonical")
	}
	version, err := strconv.ParseUint(value, 10, 64)
	if err != nil || version == 0 || strconv.FormatUint(version, 10) != value {
		return 0, fmt.Errorf("invalid protocol version marker %q", value)
	}
	return version, nil
}
