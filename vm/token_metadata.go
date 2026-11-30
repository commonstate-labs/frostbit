package vm

import (
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"fmt"
	"google.golang.org/protobuf/proto"
)

func (x *Executor) applyTokenMetadataMigration(sv StateView, height uint64) error {
	activationHeight := protocol.TokenMetadataActivationHeight(x.networkChainID)
	if activationHeight == 0 {
		return nil
	}
	wantReceipt := protocol.TokenMetadataReceiptValue(x.networkChainID)
	receiptKey := keys.KeyTokenMetadataUpgradeReceipt()
	raw, exists, err := sv.Get(receiptKey)
	if err != nil {
		return fmt.Errorf("load token metadata receipt: %w", err)
	}
	if height < activationHeight {
		if exists {
			return fmt.Errorf("token metadata receipt exists before activation")
		}
		return nil
	}
	if exists {
		if string(raw) != wantReceipt {
			return fmt.Errorf("conflicting token metadata receipt")
		}
		return nil
	}
	if height != activationHeight {
		return fmt.Errorf("token metadata activation receipt missing after activation")
	}
	seeds := protocol.Local20TokenMetadataSeeds()
	stateKeys := make([]string, len(seeds))
	for i, seed := range seeds {
		stateKeys[i] = keys.KeyToken(seed.Address)
	}
	values, err := getStateMany(sv, stateKeys)
	if err != nil {
		return fmt.Errorf("read token metadata workset: %w", err)
	}
	ops := make([]WriteOp, 0, len(seeds))
	for i, seed := range seeds {
		var token pb.Token
		if len(values[stateKeys[i]]) == 0 {
			return fmt.Errorf("token metadata genesis asset missing: %s", seed.Address)
		}
		if err := proto.Unmarshal(values[stateKeys[i]], &token); err != nil {
			return fmt.Errorf("decode token metadata asset %s: %w", seed.Address, err)
		}
		if token.Address != seed.Address || int32(token.Type) != seed.Type || token.NativeChain != seed.NativeChain || token.NativeContract != seed.NativeContract {
			return fmt.Errorf("token metadata genesis identity mismatch: %s", seed.Address)
		}
		metadata := &pb.TokenMetadata{Version: seed.Version, Name: seed.Name, Symbol: seed.Symbol, Decimals: proto.Uint32(seed.Decimals)}
		if token.Metadata != nil {
			if !proto.Equal(token.Metadata, metadata) {
				return fmt.Errorf("token metadata genesis conflict: %s", seed.Address)
			}
			continue
		}
		token.Metadata = metadata
		encoded, err := proto.Marshal(&token)
		if err != nil {
			return err
		}
		ops = append(ops, WriteOp{Key: stateKeys[i], Value: encoded, Category: "token"})
	}
	                                                                        
	applyWriteOpsToStateView(sv, ops)
	sv.Set(receiptKey, []byte(wantReceipt))
	return nil
}

func validateIssueTokenMetadata(issue *pb.IssueTokenTx, sv StateView) error {
	chainID := issue.Base.ChainId
	if context, ok := sv.(interface{ NetworkChainID() uint64 }); ok && context.NetworkChainID() != 0 {
		chainID = context.NetworkChainID()
	}
	if protocol.TokenMetadataActivationHeight(chainID) == 0 {
		if issue.Metadata != nil {
			return fmt.Errorf("token metadata is not active on this chain")
		}
		return nil
	}
	context, ok := sv.(interface{ ExecutionHeight() (uint64, bool) })
	if !ok {
		return fmt.Errorf("token metadata requires trusted execution height")
	}
	height, bound := context.ExecutionHeight()
	if !bound {
		return fmt.Errorf("token metadata requires trusted execution height")
	}
	if !protocol.TokenMetadataActive(chainID, height) {
		if issue.Metadata != nil {
			return fmt.Errorf("token metadata is not active before activation height")
		}
		return nil
	}
	return pb.ValidateIssueTokenMetadata(issue.Metadata)
}
