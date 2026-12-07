package vm

import (
	"fmt"
	"sort"
	"strings"

	"dex/keys"
	"dex/pb"
)

                                                                       
                                                                                
                                                                              
                                                                          
                                                                           
  
                                                                              
                                                                               
func minerCustodyProtectedMembers(sv StateView) (map[string]struct{}, error) {
	protected, err := pendingHandoverMembers(sv)
	if err != nil {
		return nil, err
	}
	vaults, err := sv.Scan(keys.KeyFrostVaultStatePrefix())
	if err != nil {
		return nil, fmt.Errorf("scan serving vault custody: %w", err)
	}
	vaultKeys := make([]string, 0, len(vaults))
	for key := range vaults {
		vaultKeys = append(vaultKeys, key)
	}
	sort.Strings(vaultKeys)
	for _, key := range vaultKeys {
		var vault pb.FrostVaultState
		if len(vaults[key]) == 0 {
			return nil, fmt.Errorf("serving vault %s has empty state", key)
		}
		if err := unmarshalProtoCompat(vaults[key], &vault); err != nil {
			return nil, fmt.Errorf("decode serving vault %s: %w", key, err)
		}
		if vault.Chain == "" || key != keys.KeyFrostVaultState(vault.Chain, vault.VaultId) {
			return nil, fmt.Errorf("serving vault identity mismatch: %s", key)
		}
		if vault.Status == VaultStatusRetired {
			                                                                                                                                 
			continue
		}
		if len(vault.GroupPubkey) > 0 && len(vault.CommitteeMembers) == 0 {
			return nil, fmt.Errorf("serving vault %s has a key but no custody committee", key)
		}
		                                                                    
		                                                                    
		for _, member := range vault.CommitteeMembers {
			if member == "" || strings.TrimSpace(member) != member {
				return nil, fmt.Errorf("serving vault %s has an invalid custody member", key)
			}
			protected[member] = struct{}{}
		}
	}
	return protected, nil
}
