package config

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"

	"dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/protocol"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
)

const (
	FrostDualCustodyProtocol   uint32 = 3
	FrostDualCustodyProtocolV4 uint32 = 4
)

                                                                                                           
                                                                                                                             
func (c FrostConfig) AccountSecp256k1GuardianPublicKey() ([]byte, error) {
	raw := strings.TrimSpace(c.Guardian.AccountSecp256k1PublicKey)
	if raw == "" {
		return nil, nil
	}
	key, err := hex.DecodeString(strings.TrimPrefix(strings.TrimPrefix(raw, "0x"), "0X"))
	if err != nil {
		return nil, fmt.Errorf("guardian.accountSecp256k1PublicKey: %w", err)
	}
	canonical, err := evm.CanonicalEVMSecp256k1PublicKey(key)
	if err != nil || len(key) != 32 || !bytes.Equal(key, canonical) {
		return nil, fmt.Errorf("guardian.accountSecp256k1PublicKey must be a canonical 32-byte EVM secp256k1 x-only public key")
	}
	if btcRaw := strings.TrimSpace(c.Guardian.BTCPublicKey); btcRaw != "" {
		btcKey, err := hex.DecodeString(strings.TrimPrefix(strings.TrimPrefix(btcRaw, "0x"), "0X"))
		if err == nil && bytes.Equal(key, btcKey) {
			return nil, fmt.Errorf("guardian.accountSecp256k1PublicKey must differ from guardian.btcPublicKey")
		}
	}
	return key, nil
}

                                                                                                           
                                                                                                                   
                                                                                                     
func (c FrostConfig) ResolveAccountSecp256k1GuardianPublicKey() ([]byte, error) {
	explicit, err := c.AccountSecp256k1GuardianPublicKey()
	if err != nil {
		return nil, err
	}
	var dexChainID uint64
	for name, chainCfg := range c.Chains {
		if !protocol.IsEVMV4AccountChain(name) || chainCfg.DepositDexChainID == 0 {
			continue
		}
		if dexChainID == 0 {
			dexChainID = chainCfg.DepositDexChainID
		} else if dexChainID != chainCfg.DepositDexChainID {
			return nil, fmt.Errorf("inconsistent depositDexChainId across account chains: %d vs %d", dexChainID, chainCfg.DepositDexChainID)
		}
	}
	if dexChainID == 0 {
		return explicit, nil
	}
	initCfg, ok := protocol.LookupEVMV4InitConfig(dexChainID)
	if !ok || len(initCfg.AccountSecp256k1GuardianPubkey) == 0 {
		return explicit, nil
	}
	protoCanonical, err := evm.CanonicalEVMSecp256k1PublicKey(initCfg.AccountSecp256k1GuardianPubkey)
	if err != nil || len(initCfg.AccountSecp256k1GuardianPubkey) != 32 || !bytes.Equal(initCfg.AccountSecp256k1GuardianPubkey, protoCanonical) {
		return nil, fmt.Errorf("protocol EVM V4 guardian key for chain %d is invalid", dexChainID)
	}
	if btcRaw := strings.TrimSpace(c.Guardian.BTCPublicKey); btcRaw != "" {
		if btcKey, decErr := hex.DecodeString(strings.TrimPrefix(strings.TrimPrefix(btcRaw, "0x"), "0X")); decErr == nil && bytes.Equal(protoCanonical, btcKey) {
			return nil, fmt.Errorf("protocol EVM V4 guardian key for chain %d must differ from guardian.btcPublicKey", dexChainID)
		}
	}
	if len(explicit) != 0 && !bytes.Equal(explicit, protoCanonical) {
		return nil, fmt.Errorf("guardian.accountSecp256k1PublicKey conflicts with protocol EVM V4 guardian key for chain %d", dexChainID)
	}
	return protoCanonical, nil
}

                                                                           
                                                                                 
func (c FrostConfig) GuardianPublicKey(name string) ([]byte, error) {
	name = chain.NormalizeChain(name)
	if !chain.IsValidChain(name) {
		return nil, fmt.Errorf("unsupported guardian chain %q", name)
	}
	encoded := c.Guardian.AccountPublicKey
	if name == chain.ChainBTC {
		encoded = c.Guardian.BTCPublicKey
	}
	key, err := hex.DecodeString(strings.TrimPrefix(strings.TrimSpace(encoded), "0x"))
	if err != nil {
		return nil, fmt.Errorf("guardian public key for %s: %w", name, err)
	}
	if name == chain.ChainBTC {
		if len(key) != 32 {
			return nil, fmt.Errorf("guardian.btcPublicKey must be a 32-byte BIP340 public key")
		}
		if _, err := schnorr.ParsePubKey(key); err != nil {
			return nil, fmt.Errorf("invalid guardian.btcPublicKey: %w", err)
		}
	} else {
		canonical, err := evm.CanonicalBN128PublicKey(key)
		if err != nil || !bytes.Equal(key, canonical) {
			return nil, fmt.Errorf("guardian.accountPublicKey must be a canonical 64-byte BN128 public key")
		}
	}
	return key, nil
}

func ValidateFrostGuardianConfig(c FrostConfig) error {
	if !c.Enabled {
		return nil
	}
	v4Key, err := c.AccountSecp256k1GuardianPublicKey()
	if err != nil {
		return err
	}
	for _, name := range chain.SupportedChains {
		chainCfg, enabled := c.Chains[name]
		if !enabled {
			continue
		}
		if _, err := c.GuardianPublicKey(name); err != nil {
			return err
		}
		if name != chain.ChainBTC && (chainCfg.SignAlgo == "SCHNORR_SECP256K1_EVM" || chainCfg.AuthorityProtocol == FrostDualCustodyProtocolV4) && len(v4Key) == 0 {
			return fmt.Errorf("chain %s V4 requires guardian.accountSecp256k1PublicKey", name)
		}
	}
	return nil
}
