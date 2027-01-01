package main

import (
	"crypto/mldsa"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"dex/assetid"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"

	"github.com/btcsuite/btcd/btcec/v2"
	"google.golang.org/protobuf/proto"
)

                                                              
type TxBaseOpts struct {
	ChainID uint64
	Nonce   uint64
	Fee     string
}

var assetAliases = map[string]string{
	"FB":        assetid.FB,
	"ETH":       assetid.ETH,
	"BTC":       assetid.BTC,
	"BNB":       assetid.BNB,
	"TRX":       assetid.TRX,
	"BASE":      assetid.BASE,
	"ARB":       assetid.ARB,
	"ETH.DAI":   assetid.ETHDAI,
	"ETHDAI":    assetid.ETHDAI,
	"DAI":       assetid.ETHDAI,
	"ETH.USDT":  assetid.ETHUSDT,
	"ETH.USDC":  assetid.ETHUSDC,
	"TRX.USDT":  assetid.TRXUSDT,
	"BASE.USDC": assetid.BASEUSDC,
	"ARB.USDT":  assetid.ARBUSDT,
	"ARB.USDC":  assetid.ARBUSDC,
	"BNB.USDC":  assetid.BNBUSDC,
	"BNB.USDT":  assetid.BNBUSDT,
}

                                                                                                                       
func ResolveAssetID(input string) (string, error) {
	s := strings.TrimSpace(input)
	if id, ok := assetAliases[strings.ToUpper(s)]; ok {
		return id, nil
	}
	if assetid.Valid(s) {
		return s, nil
	}
	return "", fmt.Errorf("invalid asset id %q", input)
}

func splitPairPrefix(s string) (prefix, rest string) {
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "perp:"):
		return "perp", strings.TrimSpace(s[len("perp:"):])
	case strings.HasPrefix(lower, "spot:"):
		return "spot", strings.TrimSpace(s[len("spot:"):])
	default:
		return "", s
	}
}

func resolveExplicitSpotPair(spec string) (string, error) {
	base, quote, ok := strings.Cut(spec, "_")
	if !ok || strings.Contains(quote, "_") {
		return "", fmt.Errorf("spot pair %q must have format BASE_QUOTE", spec)
	}
	bID, err := ResolveAssetID(base)
	if err != nil {
		return "", fmt.Errorf("invalid spot base asset %q: %w", base, err)
	}
	qID, err := ResolveAssetID(quote)
	if err != nil {
		return "", fmt.Errorf("invalid spot quote asset %q: %w", quote, err)
	}
	if bID == qID {
		return "", fmt.Errorf("spot pair base and quote must differ: %q", spec)
	}
	return bID + "_" + qID, nil
}

func resolveExplicitPerpPair(spec string) (string, error) {
	if spec == "" {
		return "", fmt.Errorf("empty perpetual pair")
	}
	if !strings.Contains(spec, "_") {
		code := strings.ToUpper(spec)
		if !protocol.IsValidOracleBaseCode(code) {
			return "", fmt.Errorf("invalid perpetual base code %q", spec)
		}
		return protocol.OraclePerpPair(code), nil
	}
	base, quote, ok := strings.Cut(spec, "_")
	if !ok || strings.Contains(quote, "_") {
		return "", fmt.Errorf("invalid perpetual pair %q", spec)
	}
	qID, err := ResolveAssetID(quote)
	if err != nil {
		return "", fmt.Errorf("invalid perpetual quote asset %q: %w", quote, err)
	}
	code := strings.ToUpper(base)
	if qID != assetid.ETHDAI || !protocol.IsValidOracleBaseCode(code) {
		return "", fmt.Errorf("perpetual pair %q must be <BASE_CODE>_ETH.DAI (excluding FB)", spec)
	}
	return protocol.OraclePerpPair(code), nil
}

                                                                                                          
                                                                                                      
func ResolvePerpPair(input string) (string, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return "", fmt.Errorf("empty perpetual pair")
	}
	prefix, rest := splitPairPrefix(s)
	if prefix == "spot" {
		return "", fmt.Errorf("perpetual pair cannot use spot: prefix (%q)", input)
	}
	if prefix == "perp" {
		return resolveExplicitPerpPair(rest)
	}
	if protocol.IsValidSessionPair(s) {
		return s, nil
	}
	if !strings.Contains(s, "_") {
		return resolveExplicitPerpPair(s)
	}
	base, quote, ok := strings.Cut(s, "_")
	if !ok || strings.Contains(quote, "_") {
		return "", fmt.Errorf("invalid perpetual pair %q", input)
	}
	qID, err := ResolveAssetID(quote)
	if err != nil {
		return "", fmt.Errorf("invalid perpetual quote asset %q: %w", quote, err)
	}
	code := strings.ToUpper(base)
	if qID == assetid.ETHDAI && protocol.IsValidOracleBaseCode(code) {
		return protocol.OraclePerpPair(code), nil
	}
	bID, err := ResolveAssetID(base)
	if err != nil || bID == qID {
		return "", fmt.Errorf("invalid perpetual pair %q", input)
	}
	return bID + "_" + qID, nil
}

                                                                                  
                                                                                                    
                                                                      
                                                                                                      
                                                                                   
                                                                                                 
                                                                                                                 
func ResolveSessionPair(input string, maxLeverage uint64) (string, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return "", fmt.Errorf("empty session pair")
	}
	prefix, rest := splitPairPrefix(s)
	switch prefix {
	case "perp":
		return resolveExplicitPerpPair(rest)
	case "spot":
		return resolveExplicitSpotPair(rest)
	}
	if protocol.IsValidSessionPair(s) {
		return s, nil
	}
	if !strings.Contains(s, "_") {
		code := strings.ToUpper(s)
		if !protocol.IsValidOracleBaseCode(code) {
			return "", fmt.Errorf("invalid session pair %q (use spot:BASE_QUOTE or perp:SYMBOL)", input)
		}
		if maxLeverage == 0 {
			return "", fmt.Errorf("single symbol %q denotes a perpetual pair and requires --max-leverage > 0 (or specify spot:<BASE>_<QUOTE> / perp:%s)", input, code)
		}
		return protocol.OraclePerpPair(code), nil
	}

	base, quote, ok := strings.Cut(s, "_")
	if !ok || strings.Contains(quote, "_") {
		return "", fmt.Errorf("invalid session pair %q", input)
	}
	qID, err := ResolveAssetID(quote)
	if err != nil {
		return "", fmt.Errorf("invalid session pair quote %q: %w", quote, err)
	}
	code := strings.ToUpper(base)
	baseIsOracle := protocol.IsValidOracleBaseCode(code)
	bID, baseErr := ResolveAssetID(base)
	baseIsAsset := baseErr == nil

	if qID != assetid.ETHDAI || !baseIsOracle {
		if baseIsAsset && bID != qID {
			return bID + "_" + qID, nil
		}
		return "", fmt.Errorf("invalid session pair %q", input)
	}
	                                 
	if !baseIsAsset {
		return protocol.OraclePerpPair(code), nil
	}
	                                               
	if maxLeverage > 0 {
		return protocol.OraclePerpPair(code), nil
	}
	if bID == qID {
		return "", fmt.Errorf("invalid session pair %q", input)
	}
	return bID + "_" + qID, nil
}

                                                                         
func ParseTokenAmounts(spec string) ([]*pb.SessionTokenAmount, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	parts := strings.Split(spec, ",")
	out := make([]*pb.SessionTokenAmount, 0, len(parts))
	for _, item := range parts {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		tok, amt, ok := strings.Cut(item, ":")
		if !ok || strings.TrimSpace(amt) == "" {
			return nil, fmt.Errorf("invalid token:amount entry %q", item)
		}
		assetID, err := ResolveAssetID(tok)
		if err != nil {
			return nil, err
		}
		out = append(out, &pb.SessionTokenAmount{Token: assetID, Amount: strings.TrimSpace(amt)})
	}
	return out, nil
}

func makeBaseMessage(priv *mldsa.PrivateKey, opts TxBaseOpts) (*pb.BaseMessage, string, error) {
	if priv == nil {
		return nil, "", fmt.Errorf("nil ML-DSA-65 private key")
	}
	addr, ok := protocol.DerivePQAddress(protocol.PQAddressVersionMLDSA65, priv.PublicKey().Bytes())
	if !ok {
		return nil, "", fmt.Errorf("derive pq address failed")
	}
	chainID := opts.ChainID
	if chainID == 0 {
		chainID = protocol.ProductionChainID
	}
	fee := strings.TrimSpace(opts.Fee)
	if fee == "" {
		fee = strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10)
	}
	return &pb.BaseMessage{
		FromAddress: addr,
		ChainId:     chainID,
		Nonce:       opts.Nonce,
		Fee:         fee,
	}, addr, nil
}

func signPQTx(tx *pb.AnyTx, priv *mldsa.PrivateKey) (*pb.AnyTx, string, error) {
	txID, err := txverify.SignWithMLDSA65(tx, priv)
	if err != nil {
		return nil, "", err
	}
	return tx, txID, nil
}

                                                                
func BuildTransferTx(priv *mldsa.PrivateKey, opts TxBaseOpts, to, token, amount string) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	tokenID, err := ResolveAssetID(token)
	if err != nil {
		return nil, "", err
	}
	to = strings.TrimSpace(to)
	if !protocol.IsCanonicalAccountAddress(to) {
		return nil, "", fmt.Errorf("transfer destination must be canonical 0x or pq1 address")
	}
	if strings.TrimSpace(amount) == "" {
		return nil, "", fmt.Errorf("transfer amount is required")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base:         base,
		To:           to,
		TokenAddress: tokenID,
		Amount:       strings.TrimSpace(amount),
	}}}
	return signPQTx(tx, priv)
}

                                                   
type OrderParams struct {
	Op             pb.OrderOp
	OpTargetID     string
	BaseToken      string
	QuoteToken     string
	Side           pb.OrderSide
	Amount         string
	Price          string
	IsMarket       bool
	MaxSlippageBps uint32
}

                                                           
func BuildOrderTx(priv *mldsa.PrivateKey, opts TxBaseOpts, p OrderParams) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	order := &pb.OrderTx{
		Base:           base,
		Op:             p.Op,
		OpTargetId:     strings.TrimSpace(p.OpTargetID),
		Side:           p.Side,
		Amount:         strings.TrimSpace(p.Amount),
		Price:          strings.TrimSpace(p.Price),
		IsMarket:       p.IsMarket,
		MaxSlippageBps: p.MaxSlippageBps,
	}
	if p.Op == pb.OrderOp_ADD {
		bID, err := ResolveAssetID(p.BaseToken)
		if err != nil {
			return nil, "", fmt.Errorf("base token: %w", err)
		}
		qID, err := ResolveAssetID(p.QuoteToken)
		if err != nil {
			return nil, "", fmt.Errorf("quote token: %w", err)
		}
		order.BaseToken = bID
		order.QuoteToken = qID
		if order.Amount == "" {
			return nil, "", fmt.Errorf("order amount is required")
		}
	} else if order.OpTargetId == "" {
		return nil, "", fmt.Errorf("cancel order requires target order id")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: order}}
	return signPQTx(tx, priv)
}

                                                                                         
type FutureOrderParams struct {
	Pair            string
	Side            int32
	Quantity        string
	Price           string
	Leverage        uint64
	IsClose         bool
	ClosePositionID string
	IsMarket        bool
	MaxSlippageBps  uint32
}

                                                                
func BuildFutureOrderTx(priv *mldsa.PrivateKey, opts TxBaseOpts, p FutureOrderParams) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	pair, err := ResolvePerpPair(p.Pair)
	if err != nil {
		return nil, "", err
	}
	if p.Side != 1 && p.Side != 2 {
		return nil, "", fmt.Errorf("future side must be 1 (BUY) or 2 (SELL)")
	}
	if strings.TrimSpace(p.Quantity) == "" {
		return nil, "", fmt.Errorf("future order quantity is required")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base:            base,
		Pair:            pair,
		Side:            p.Side,
		Quantity:        strings.TrimSpace(p.Quantity),
		Price:           strings.TrimSpace(p.Price),
		Leverage:        p.Leverage,
		IsClose:         p.IsClose,
		ClosePositionId: strings.TrimSpace(p.ClosePositionID),
		IsMarket:        p.IsMarket,
		MaxSlippageBps:  p.MaxSlippageBps,
	}}}
	return signPQTx(tx, priv)
}

                                                                 
func BuildFutureCancelTx(priv *mldsa.PrivateKey, opts TxBaseOpts, orderID string) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	orderID = strings.TrimSpace(orderID)
	if orderID == "" {
		return nil, "", fmt.Errorf("future order id is required")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_FutureOrderCancelTx{FutureOrderCancelTx: &pb.FutureOrderCancelTx{
		Base:    base,
		OrderId: orderID,
	}}}
	return signPQTx(tx, priv)
}

                                                                       
func BuildFutureAddMarginTx(priv *mldsa.PrivateKey, opts TxBaseOpts, positionID, amount string) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(positionID) == "" || strings.TrimSpace(amount) == "" {
		return nil, "", fmt.Errorf("position_id and amount are required")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_FutureAddMarginTx{FutureAddMarginTx: &pb.FutureAddMarginTx{
		Base:       base,
		PositionId: strings.TrimSpace(positionID),
		Amount:     strings.TrimSpace(amount),
	}}}
	return signPQTx(tx, priv)
}

                                                                          
func BuildFutureRemoveMarginTx(priv *mldsa.PrivateKey, opts TxBaseOpts, positionID, amount string) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(positionID) == "" || strings.TrimSpace(amount) == "" {
		return nil, "", fmt.Errorf("position_id and amount are required")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_FutureRemoveMarginTx{FutureRemoveMarginTx: &pb.FutureRemoveMarginTx{
		Base:       base,
		PositionId: strings.TrimSpace(positionID),
		Amount:     strings.TrimSpace(amount),
	}}}
	return signPQTx(tx, priv)
}

                                                    
type WithdrawParams struct {
	Chain              string
	Asset              string
	To                 string
	Amount             string
	BtcProtocolVersion uint32
	BtcMaxTotalFee     string
	BtcMaxParts        uint32
}

                                                             
func BuildWithdrawTx(priv *mldsa.PrivateKey, opts TxBaseOpts, p WithdrawParams) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	assetID, err := ResolveAssetID(p.Asset)
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(p.Chain) == "" || strings.TrimSpace(p.To) == "" || strings.TrimSpace(p.Amount) == "" {
		return nil, "", fmt.Errorf("chain, to, and amount are required")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
		Base:               base,
		Chain:              strings.ToLower(strings.TrimSpace(p.Chain)),
		Asset:              assetID,
		To:                 strings.TrimSpace(p.To),
		Amount:             strings.TrimSpace(p.Amount),
		BtcProtocolVersion: p.BtcProtocolVersion,
		BtcMaxTotalFee:     strings.TrimSpace(p.BtcMaxTotalFee),
		BtcMaxParts:        p.BtcMaxParts,
	}}}
	return signPQTx(tx, priv)
}

                                                                            
type MinerRegisterParams struct {
	Amount        string
	Endpoint      string
	RewardAddress string
	SecpKeyHex    string
	SecpKeyFile   string
}

                                                                                          
type MinerRegisterResult struct {
	Tx              *pb.AnyTx
	TxID            string
	Secp256k1PubHex string
	BLS12381PubHex  string
	GeneratedSecp   bool
	SavedSecpPath   string
}

                                                                                                                      
                                                                                             
func BuildMinerRegisterTx(priv *mldsa.PrivateKey, opts TxBaseOpts, p MinerRegisterParams) (*MinerRegisterResult, error) {
	base, hotAddr, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.Amount) == "" || strings.TrimSpace(p.Endpoint) == "" {
		return nil, fmt.Errorf("miner-register requires amount and endpoint")
	}
	reward := strings.TrimSpace(p.RewardAddress)
	if reward != "" && !protocol.IsCanonicalAccountAddress(reward) {
		return nil, fmt.Errorf("reward_address must be canonical 0x or pq1 address")
	}

	if strings.TrimSpace(p.SecpKeyFile) == "" && strings.TrimSpace(p.SecpKeyHex) == "" {
		return nil, fmt.Errorf("miner-register requires --secp-key-file <path> (saves 0600 transport key) or --secp-key-hex")
	}
	transportKM, generated, savedPath, err := loadOrGenerateSecp256k1Key(p.SecpKeyHex, p.SecpKeyFile)
	if err != nil {
		return nil, err
	}
	defer transportKM.Zeroize()

	secpPub := transportKM.PublicKeyBytes()
	secpProof, err := utils.SignMinerSecp256k1PoP(transportKM, base.ChainId, hotAddr)
	if err != nil {
		return nil, fmt.Errorf("sign miner secp256k1 PoP: %w", err)
	}
	bls12381Pub := transportKM.GetBLS12381PublicKeyBytes()
	bls12381Proof, err := transportKM.SignBLS12381PoP(base.ChainId, hotAddr)
	if err != nil {
		return nil, fmt.Errorf("sign miner BLS12-381 PoP: %w", err)
	}

	tx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{
		Base:               base,
		Op:                 pb.OrderOp_ADD,
		Amount:             strings.TrimSpace(p.Amount),
		MinerAddress:       hotAddr,
		RewardAddress:      reward,
		Endpoint:           strings.TrimSpace(p.Endpoint),
		Bls12381PublicKey:  bls12381Pub,
		Bls12381Proof:      bls12381Proof,
		Secp256K1PublicKey: secpPub,
		Secp256K1Proof:     secpProof,
	}}}
	signed, txID, err := signPQTx(tx, priv)
	if err != nil {
		return nil, err
	}
	return &MinerRegisterResult{
		Tx:              signed,
		TxID:            txID,
		Secp256k1PubHex: hex.EncodeToString(secpPub),
		BLS12381PubHex:  hex.EncodeToString(bls12381Pub),
		GeneratedSecp:   generated,
		SavedSecpPath:   savedPath,
	}, nil
}

                                                                                       
func BuildMinerAddStakeTx(priv *mldsa.PrivateKey, opts TxBaseOpts, amount string) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	amount = strings.TrimSpace(amount)
	if amount == "" || amount[0] < '1' || amount[0] > '9' {
		return nil, "", fmt.Errorf("miner-add-stake amount must be a positive canonical uint64")
	}
	if n, err := strconv.ParseUint(amount, 10, 64); err != nil || strconv.FormatUint(n, 10) != amount {
		return nil, "", fmt.Errorf("miner-add-stake amount must be a positive canonical uint64")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{
		Base:   base,
		Op:     pb.OrderOp_ADD,
		Amount: amount,
	}}}
	return signPQTx(tx, priv)
}

func BuildFrostWithdrawCancelTx(priv *mldsa.PrivateKey, opts TxBaseOpts, withdrawID string, originalRequestTx []byte) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	withdrawID = strings.TrimSpace(withdrawID)
	if withdrawID == "" {
		return nil, "", fmt.Errorf("withdraw_id is required")
	}
	if len(originalRequestTx) > 0 {
		var orig pb.AnyTx
		if err := proto.Unmarshal(originalRequestTx, &orig); err != nil || orig.GetFrostWithdrawRequestTx() == nil {
			return nil, "", fmt.Errorf("original_request_tx must be a valid AnyTx_FrostWithdrawRequestTx protobuf")
		}
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawCancelTx{FrostWithdrawCancelTx: &pb.FrostWithdrawCancelTx{
		Base:              base,
		WithdrawId:        withdrawID,
		OriginalRequestTx: append([]byte(nil), originalRequestTx...),
	}}}
	return signPQTx(tx, priv)
}

type RechargeRequestParams struct {
	Chain             string
	NativeTxHash      string
	NativeVout        uint32
	NativeScriptHex   string
	NativeContract    string
	Receiver          string
	Amount            string
	RechargeFee       string
	Memo              string
	VaultID           uint32
	DepositEventIndex uint32
	DepositProtocol   uint32
	HasVaultID        bool
	HasEventIndex     bool
	HasProtocol       bool
}

func BuildRechargeRequestTx(priv *mldsa.PrivateKey, opts TxBaseOpts, p RechargeRequestParams) (*pb.AnyTx, string, error) {
	base, selfAddr, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	chain := strings.ToLower(strings.TrimSpace(p.Chain))
	txHash := strings.TrimSpace(p.NativeTxHash)
	amount := strings.TrimSpace(p.Amount)
	fee := strings.TrimSpace(p.RechargeFee)
	receiver := strings.TrimSpace(p.Receiver)
	if receiver == "" {
		receiver = selfAddr
	}
	if !protocol.IsCanonicalAccountAddress(receiver) {
		return nil, "", fmt.Errorf("receiver must be canonical 0x or pq1 address")
	}
	if txHash == "" || amount == "" || amount[0] < '1' || amount[0] > '9' {
		return nil, "", fmt.Errorf("native_tx_hash and positive canonical amount are required")
	}
	for i := 0; i < len(amount); i++ {
		if amount[i] < '0' || amount[i] > '9' {
			return nil, "", fmt.Errorf("amount must be digits only")
		}
	}
	if fee == "" {
		fee = strconv.FormatInt(protocol.MinWitnessRechargeFeeRaw, 10)
	}
	if len(fee) == 0 || (len(fee) > 1 && fee[0] == '0') {
		return nil, "", fmt.Errorf("recharge_fee must be a canonical non-negative integer")
	}
	for i := 0; i < len(fee); i++ {
		if fee[i] < '0' || fee[i] > '9' {
			return nil, "", fmt.Errorf("recharge_fee must be digits only")
		}
	}
	req := &pb.WitnessRequestTx{
		Base:            base,
		NativeChain:     chain,
		NativeTxHash:    txHash,
		Amount:          amount,
		ReceiverAddress: receiver,
		Memo:            strings.TrimSpace(p.Memo),
		RechargeFee:     fee,
	}
	switch chain {
	case "btc":
		if p.NativeContract != "" || p.HasVaultID || p.HasEventIndex || p.HasProtocol || p.VaultID != 0 || p.DepositEventIndex != 0 || p.DepositProtocol != 0 {
			return nil, "", fmt.Errorf("btc recharge must not set native_contract, vault_id, deposit_event_index, or deposit_protocol")
		}
		if len(txHash) != 64 || strings.ToLower(txHash) != txHash {
			return nil, "", fmt.Errorf("btc native_tx_hash must be 64-char lowercase hex")
		}
		if _, err := hex.DecodeString(txHash); err != nil {
			return nil, "", fmt.Errorf("btc native_tx_hash must be valid hex")
		}
		scriptHex := strings.TrimPrefix(strings.TrimSpace(p.NativeScriptHex), "0x")
		script, err := hex.DecodeString(scriptHex)
		if err != nil || len(script) == 0 {
			return nil, "", fmt.Errorf("btc recharge requires non-empty hex native_script")
		}
		req.NativeVout = p.NativeVout
		req.NativeScript = script
	case "eth", "bnb", "base", "arb", "trx":
		if p.NativeVout != 0 || strings.TrimSpace(p.NativeScriptHex) != "" {
			return nil, "", fmt.Errorf("account-chain recharge must not set native_vout or native_script")
		}
		protoVer := p.DepositProtocol
		if !p.HasProtocol {
			protoVer = protocol.DepositProtocolVault
		}
		if protoVer != protocol.DepositProtocolVault {
			return nil, "", fmt.Errorf("account-chain deposit_protocol must be %d", protocol.DepositProtocolVault)
		}
		req.NativeContract = strings.TrimSpace(p.NativeContract)
		req.VaultId = p.VaultID
		req.DepositEventIndex = p.DepositEventIndex
		req.DepositProtocol = protoVer
	default:
		return nil, "", fmt.Errorf("unsupported recharge chain %q (want btc, eth, bnb, base, arb, or trx)", chain)
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: req}}
	return signPQTx(tx, priv)
}

func BuildMinerExitTx(priv *mldsa.PrivateKey, opts TxBaseOpts) (*pb.AnyTx, string, error) {
	base, hotAddr, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{
		Base:         base,
		Op:           pb.OrderOp_REMOVE,
		MinerAddress: hotAddr,
	}}}
	return signPQTx(tx, priv)
}

                                                                        
func BuildWitnessStakeTx(priv *mldsa.PrivateKey, opts TxBaseOpts, op pb.OrderOp, amount string) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(amount) == "" {
		return nil, "", fmt.Errorf("witness-stake amount is required")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_WitnessStakeTx{WitnessStakeTx: &pb.WitnessStakeTx{
		Base:   base,
		Op:     op,
		Amount: strings.TrimSpace(amount),
	}}}
	return signPQTx(tx, priv)
}

                                                                                      
func BuildGovProposeTx(priv *mldsa.PrivateKey, opts TxBaseOpts, title, description string, changes []*pb.GovParamChange, oracleActions []*pb.GovOracleAction) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(title) == "" {
		return nil, "", fmt.Errorf("governance proposal title is required")
	}
	if len(changes) == 0 && len(oracleActions) == 0 {
		return nil, "", fmt.Errorf("governance proposal requires at least one param change or oracle action")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:          base,
		Title:         strings.TrimSpace(title),
		Description:   strings.TrimSpace(description),
		Changes:       changes,
		OracleActions: oracleActions,
	}}}
	return signPQTx(tx, priv)
}

                                                           
func BuildGovVoteTx(priv *mldsa.PrivateKey, opts TxBaseOpts, proposalID uint64, option pb.GovVoteOption) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	if proposalID == 0 {
		return nil, "", fmt.Errorf("proposal_id must be > 0")
	}
	if option != pb.GovVoteOption_GOV_VOTE_YES && option != pb.GovVoteOption_GOV_VOTE_NO {
		return nil, "", fmt.Errorf("vote option must be YES or NO")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base:       base,
		ProposalId: proposalID,
		Option:     option,
	}}}
	return signPQTx(tx, priv)
}

                                                                                              
type SessionCreateParams struct {
	SessionAlgo      pb.SignAlgo
	SessionPublicKey []byte                                                    
	AllowedPairs     []string
	MaxLeverage      uint64
	ExpiresAtHeight  uint64
	InitialFunds     []*pb.SessionTokenAmount
}

                                                                                                           
type SessionCreateResult struct {
	Tx                   *pb.AnyTx
	TxID                 string
	SessionID            string
	SessionAddress       string
	SessionAlgo          pb.SignAlgo
	SessionPublicKeyHex  string
	AllowedPairs         []string
	GeneratedPrivSeedHex string                                                                                            
}

                                                                                                                   
func BuildSessionCreateTx(priv *mldsa.PrivateKey, opts TxBaseOpts, p SessionCreateParams) (*SessionCreateResult, error) {
	base, ownerAddr, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, err
	}
	if len(p.AllowedPairs) == 0 || len(p.AllowedPairs) > protocol.MaxSessionAllowedPairs {
		return nil, fmt.Errorf("allowed_pairs count must be in [1, %d]", protocol.MaxSessionAllowedPairs)
	}
	if p.ExpiresAtHeight == 0 {
		return nil, fmt.Errorf("expires_at_height must be > 0")
	}
	if len(p.InitialFunds) > protocol.MaxSessionFundsPerTx {
		return nil, fmt.Errorf("initial_funds count exceeds %d", protocol.MaxSessionFundsPerTx)
	}

	pairs := make([]string, 0, len(p.AllowedPairs))
	for _, raw := range p.AllowedPairs {
		pair, err := ResolveSessionPair(raw, p.MaxLeverage)
		if err != nil {
			return nil, err
		}
		pairs = append(pairs, pair)
	}

	pubKey := append([]byte(nil), p.SessionPublicKey...)
	var generatedPrivHex string
	switch p.SessionAlgo {
	case pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX:
		if len(pubKey) == 0 {
			sk, err := btcec.NewPrivateKey()
			if err != nil {
				return nil, err
			}
			raw := sk.Serialize()
			generatedPrivHex = hex.EncodeToString(raw)
			pubKey = sk.PubKey().SerializeCompressed()
			zeroBytes(raw)
			sk.Zero()
		} else if len(pubKey) != protocol.Secp256k1CompressedSize {
			return nil, fmt.Errorf("secp256k1 session public key must be %d bytes", protocol.Secp256k1CompressedSize)
		}
	case pb.SignAlgo_SIGN_ALGO_ML_DSA_65:
		if len(pubKey) == 0 {
			_, seed, pub, _, err := utils.GenerateMLDSA65Key()
			if err != nil {
				return nil, err
			}
			generatedPrivHex = hex.EncodeToString(seed)
			pubKey = pub
			zeroBytes(seed)
		} else if len(pubKey) != protocol.MLDSA65PublicKeySize {
			return nil, fmt.Errorf("ML-DSA-65 session public key must be %d bytes", protocol.MLDSA65PublicKeySize)
		}
	default:
		return nil, fmt.Errorf("unsupported session algo %v (use secp256k1 or mldsa65)", p.SessionAlgo)
	}

	tx := &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{
		Base:             base,
		SessionAlgo:      p.SessionAlgo,
		SessionPublicKey: pubKey,
		AllowedPairs:     pairs,
		MaxLeverage:      p.MaxLeverage,
		ExpiresAtHeight:  p.ExpiresAtHeight,
		InitialFunds:     p.InitialFunds,
	}}}
	signed, txID, err := signPQTx(tx, priv)
	if err != nil {
		return nil, err
	}
	sid := protocol.DeriveSessionID(base.ChainId, ownerAddr, base.Nonce, byte(p.SessionAlgo), pubKey)
	return &SessionCreateResult{
		Tx:                   signed,
		TxID:                 txID,
		SessionID:            sid,
		SessionAddress:       protocol.SessionAddressFromID(sid),
		SessionAlgo:          p.SessionAlgo,
		SessionPublicKeyHex:  hex.EncodeToString(pubKey),
		AllowedPairs:         pairs,
		GeneratedPrivSeedHex: generatedPrivHex,
	}, nil
}

                                                                                              
func BuildSessionFundTx(priv *mldsa.PrivateKey, opts TxBaseOpts, sessionID string, funds []*pb.SessionTokenAmount) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || len(funds) == 0 {
		return nil, "", fmt.Errorf("session_id and non-empty funds are required")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_SessionFundTx{SessionFundTx: &pb.SessionFundTx{
		Base:      base,
		SessionId: sessionID,
		Funds:     funds,
	}}}
	return signPQTx(tx, priv)
}

                                                                                                                                      
func BuildSessionWithdrawTx(priv *mldsa.PrivateKey, opts TxBaseOpts, sessionID string, funds []*pb.SessionTokenAmount) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, "", fmt.Errorf("session_id is required")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_SessionWithdrawTx{SessionWithdrawTx: &pb.SessionWithdrawTx{
		Base:      base,
		SessionId: sessionID,
		Funds:     funds,
	}}}
	return signPQTx(tx, priv)
}

                                                                                  
func BuildSessionRevokeTx(priv *mldsa.PrivateKey, opts TxBaseOpts, sessionID string) (*pb.AnyTx, string, error) {
	base, _, err := makeBaseMessage(priv, opts)
	if err != nil {
		return nil, "", err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, "", fmt.Errorf("session_id is required")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_SessionRevokeTx{SessionRevokeTx: &pb.SessionRevokeTx{
		Base:      base,
		SessionId: sessionID,
	}}}
	return signPQTx(tx, priv)
}
