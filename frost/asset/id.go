package asset

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"dex/assetid"
	"dex/frost/chain"
	"dex/frost/chain/evm"

	"github.com/btcsuite/btcd/btcutil/base58"
)

                                                                       
                                                                     
var sources = map[string]struct {
	coin      string
	namespace uint32
}{
	chain.ChainBTC:  {coin: assetid.BTC},
	chain.ChainETH:  {assetid.ETH, 1},
	chain.ChainBNB:  {assetid.BNB, 56},
	chain.ChainBASE: {assetid.BASE, 8453},
	chain.ChainARB:  {assetid.ARB, 42161},
	chain.ChainTRX:  {assetid.TRX, 728126428},
}

                                                                           
                                                               
type Identity struct {
	Chain    string
	Contract string
	ID       string
}

                                                                           
                                                                               
func Resolve(chainName, contract string) (Identity, error) {
	chainName = chain.NormalizeChain(chainName)
	source, known := sources[chainName]
	if !known {
		return Identity{}, fmt.Errorf("unsupported native chain: %s", chainName)
	}
	contract = strings.TrimSpace(contract)
	if contract == "" {
		return Identity{Chain: chainName, ID: source.coin}, nil
	}
	var id [32]byte
	binary.BigEndian.PutUint32(id[8:12], source.namespace)
	switch chainName {
	case chain.ChainBTC:
		return Identity{}, fmt.Errorf("BTC native asset cannot have a contract")
	case chain.ChainTRX:
		if len(contract) != 34 {
			return Identity{}, fmt.Errorf("invalid TRX asset contract length")
		}
		payload, version, err := base58.CheckDecode(contract)
		if err != nil || version != 0x41 || len(payload) != 20 || [20]byte(payload) == [20]byte{} {
			return Identity{}, fmt.Errorf("invalid TRX asset contract")
		}
		copy(id[12:], payload)
	default:
		canonical, err := evm.NormalizeAddress(contract, false)
		if err != nil {
			return Identity{}, fmt.Errorf("invalid %s asset contract: %w", chainName, err)
		}
		contract = canonical
		                                                                  
		_, _ = hex.Decode(id[12:], []byte(contract[2:]))
	}
	var encoded [66]byte
	copy(encoded[:2], "0x")
	hex.Encode(encoded[2:], id[:])
	return Identity{Chain: chainName, Contract: contract, ID: string(encoded[:])}, nil
}
