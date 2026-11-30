package vm

import (
	"dex/config"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"encoding/json"
	"google.golang.org/protobuf/proto"
	"os"
	"testing"
)

                                                                              
                                                                           
func TestTokenMetadataMigrationHistoricalGenesis(t *testing.T) {
	raw, err := os.ReadFile("../config/genesis.json")
	if err != nil {
		t.Fatal(err)
	}
	var genesis config.GenesisConfig
	if err := json.Unmarshal(raw, &genesis); err != nil {
		t.Fatal(err)
	}
	view := NewStateView(func(string) ([]byte, error) { return nil, nil }, nil)
	before := make(map[string]*pb.Token, len(genesis.Tokens))
	for _, seed := range genesis.Tokens {
		typeID := pb.TokenType_TOKEN_BRIDGED
		if seed.Type == "SYSTEM" {
			typeID = pb.TokenType_TOKEN_SYSTEM
		}
		token := &pb.Token{Address: seed.Address, Owner: seed.Owner, TotalSupply: seed.TotalSupply, CanMint: seed.CanMint, Type: typeID, NativeChain: seed.NativeChain, NativeContract: seed.NativeContract}
		before[token.Address] = token
		view.Set(keys.KeyToken(token.Address), mustMarshalProto(t, token))
	}
	if len(before) != 16 {
		t.Fatalf("historical fixed assets=%d", len(before))
	}
	if err := (&Executor{networkChainID: protocol.Local20ChainID}).applyTokenMetadataMigration(view, protocol.Local20TokenMetadataActivationHeight); err != nil {
		t.Fatal(err)
	}
	for id, old := range before {
		var next pb.Token
		value, ok, err := view.Get(keys.KeyToken(id))
		if err != nil || !ok {
			t.Fatal(err)
		}
		if err := proto.Unmarshal(value, &next); err != nil {
			t.Fatal(err)
		}
		if err := pb.ValidateTokenMetadata(next.Metadata); err != nil {
			t.Fatal(err)
		}
		next.Metadata = nil
		if !proto.Equal(&next, old) {
			t.Fatalf("changed non-metadata genesis fields: %s", id)
		}
	}
}
