package vm

import (
	"fmt"
	"sort"
	"strings"

	"dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

func buildCanonicalAccountTemplate(
	sv StateView,
	chainName string,
	asset string,
	vaultID uint32,
	keyEpoch uint64,
	withdrawIDs []string,
) (*chain.TemplateResult, uint64, error) {
	normalizedChain := chain.NormalizeChain(chainName)
	params, spec, evmChainID, firstSeq, err := buildAccountTemplateParams(sv, normalizedChain, vaultID, keyEpoch, withdrawIDs)
	if err != nil {
		return nil, 0, err
	}
	adapter, err := accountChainTemplateAdapter(normalizedChain, evmChainID, spec.SignAlgo)
	if err != nil {
		return nil, 0, err
	}
	result, err := adapter.BuildWithdrawTemplate(params)
	if err != nil {
		return nil, 0, err
	}
	return result, firstSeq, nil
}

type accountTemplateItem struct {
	WithdrawID string
	LiveSeq    uint64
	Asset      string
	To         string
	Gross      string
}

                                                                                                                      
                                                           
func buildAccountTemplateParams(
	sv StateView,
	normalizedChain string,
	vaultID uint32,
	keyEpoch uint64,
	withdrawIDs []string,
) (chain.WithdrawTemplateParams, *pb.FrostVaultSpec, uint64, uint64, error) {
	if sv == nil || len(withdrawIDs) == 0 || len(withdrawIDs) > chain.MaxWithdrawalsPerBatch {
		return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("invalid withdraw_ids length")
	}
	if !isSupportedAccountSigningChain(normalizedChain) {
		return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("unsupported account template chain: %s", normalizedChain)
	}

	withdrawKeys := make([]string, 0, len(withdrawIDs)+2)
	for _, wid := range withdrawIDs {
		withdrawKeys = append(withdrawKeys, keys.KeyFrostWithdraw(wid))
	}
	cfgKey := keys.KeyFrostVaultConfig(normalizedChain, 0)
	batchSeqKey := keys.KeyFrostVaultDEXNextBatchSeq(normalizedChain, vaultID)
	withdrawKeys = append(withdrawKeys, cfgKey, batchSeqKey)
	firstBatch, err := frostStateGetMany(sv, withdrawKeys)
	if err != nil {
		return chain.WithdrawTemplateParams{}, nil, 0, 0, err
	}

	items := make([]accountTemplateItem, 0, len(withdrawIDs))
	tokenKeys := make([]string, 0, len(withdrawIDs))
	tokenSeen := make(map[string]struct{}, len(withdrawIDs))
	for _, wid := range withdrawIDs {
		data := firstBatch[keys.KeyFrostWithdraw(wid)]
		if len(data) == 0 {
			return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("withdraw not found: %s", wid)
		}
		var state pb.FrostWithdrawState
		if err := proto.Unmarshal(data, &state); err != nil {
			return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("parse withdraw state %s: %w", wid, err)
		}
		if state.WithdrawId != wid || chain.NormalizeChain(state.Chain) != normalizedChain || state.VaultId != vaultID || state.LiveSeq == 0 || strings.TrimSpace(state.To) == "" {
			return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("withdraw scope mismatch: %s", wid)
		}
		gross, err := chain.ParseWithdrawAmount(state.GrossAmount)
		if err != nil {
			return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("invalid withdraw gross for %s: %w", wid, err)
		}
		fee := accountWithdrawBroadcastFee(gross)
		net, err := SafeSub(gross, fee)
		if err != nil || state.FeeVersion != accountWithdrawFeeVersion || state.FeeAmount != fee.String() || state.NetAmount != net.String() || net.Sign() <= 0 {
			return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("withdraw fee fields mismatch: %s", wid)
		}
		items = append(items, accountTemplateItem{WithdrawID: wid, LiveSeq: state.LiveSeq, Asset: state.Asset, To: state.To, Gross: gross.String()})
		if _, ok := tokenSeen[state.Asset]; !ok {
			tokenSeen[state.Asset] = struct{}{}
			tokenKeys = append(tokenKeys, keys.KeyToken(state.Asset))
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].LiveSeq == items[j].LiveSeq {
			return items[i].WithdrawID < items[j].WithdrawID
		}
		return items[i].LiveSeq < items[j].LiveSeq
	})
	for i := 1; i < len(items); i++ {
		if items[i].LiveSeq <= items[i-1].LiveSeq {
			return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("duplicate or unordered live sequence")
		}
	}

	tokenValues, err := frostStateGetMany(sv, tokenKeys)
	if err != nil {
		return chain.WithdrawTemplateParams{}, nil, 0, 0, err
	}
	nativeContracts := make(map[string]string, len(tokenSeen))
	for tokenAddr := range tokenSeen {
		data := tokenValues[keys.KeyToken(tokenAddr)]
		if len(data) == 0 {
			return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("token not found: %s", tokenAddr)
		}
		var token pb.Token
		if proto.Unmarshal(data, &token) != nil || token.Address != tokenAddr || token.Type != pb.TokenType_TOKEN_BRIDGED || chain.NormalizeChain(token.NativeChain) != normalizedChain {
			return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("token metadata mismatch: %s", tokenAddr)
		}
		nativeContracts[tokenAddr] = strings.TrimSpace(token.NativeContract)
	}

	cfgData := firstBatch[cfgKey]
	if len(cfgData) == 0 {
		return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("vault config unavailable for %s/%d", normalizedChain, vaultID)
	}
	var cfg pb.FrostVaultConfig
	if err := unmarshalProtoCompat(cfgData, &cfg); err != nil {
		return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("invalid vault config for %s: %w", normalizedChain, err)
	}
	spec, ok := resolveAccountVaultSpec(&cfg, vaultID)
	if !ok || !protocol.IsAccountSignAlgo(spec.SignAlgo) || strings.TrimSpace(spec.VaultRef) == "" {
		return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("vault spec unavailable for %s/%d", normalizedChain, vaultID)
	}
	wantProto := protocol.AuthorityProtocolForAlgo(spec.SignAlgo)
	if spec.AuthorityProtocol != wantProto || cfg.DepositDexChainId == 0 {
		return chain.WithdrawTemplateParams{}, nil, 0, 0, fmt.Errorf("invalid dual-authority protocol config for %s/%d", normalizedChain, vaultID)
	}
	guardianPub, err := validateAccountGuardianPubkey(spec.SignAlgo, spec.GuardianPubkey)
	if err != nil {
		return chain.WithdrawTemplateParams{}, nil, 0, 0, err
	}

	sortedWithdrawIDs := make([]string, len(items))
	outputs := make([]chain.WithdrawOutput, len(items))
	for i, item := range items {
		sortedWithdrawIDs[i] = item.WithdrawID
		outputs[i] = chain.WithdrawOutput{WithdrawID: item.WithdrawID, To: item.To, Amount: item.Gross, Token: nativeContracts[item.Asset]}
	}
	batchSeq := "1"
	if raw := firstBatch[batchSeqKey]; len(raw) > 0 {
		batchSeq = string(raw)
	}
	evmChainID := cfg.EvmChainId
	if evmChainID == 0 {
		evmChainID = evm.DefaultChainID(normalizedChain)
	}
	params := chain.WithdrawTemplateParams{
		Chain:             normalizedChain,
		VaultID:           vaultID,
		KeyEpoch:          keyEpoch,
		WithdrawIDs:       sortedWithdrawIDs,
		Outputs:           outputs,
		Nonce:             items[0].LiveSeq,
		BatchSeq:          batchSeq,
		AuthorityProtocol: spec.AuthorityProtocol,
		DexChainID:        cfg.DepositDexChainId,
		GuardianPubkey:    guardianPub,
		ContractAddr:      strings.TrimSpace(spec.VaultRef),
	}
	return params, spec, evmChainID, items[0].LiveSeq, nil
}

func accountChainTemplateAdapter(normalized string, evmChainID uint64, signAlgo pb.SignAlgo) (chain.ChainAdapter, error) {
	if !isSupportedAccountSigningChain(normalized) {
		return nil, fmt.Errorf("unsupported account template chain: %s", normalized)
	}
	return evm.NewEVMAdapterWithAlgo(normalized, evmChainID, signAlgo), nil
}
