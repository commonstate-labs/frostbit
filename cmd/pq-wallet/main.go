package main

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const usageText = `FrostBit v1.1 原生抗量子命令行钱包（ML-DSA-65 / pq1...）

用法:
  pq-wallet <子命令> [选项]

钱包与查询子命令:
  keygen              生成 Argon2id + AES-256-GCM 加密 ML-DSA-65 Keystore (0600)
  address             查看 Keystore 对应的 pq1... 地址与公钥
  balance             通过 --rpc 查询账户各资产余额 (/getaccountbalances)

交易子命令（均支持 --rpc 在线广播或 --offline 离线输出 protobuf hex/base64/json）:
  transfer            原生/桥接资产转账
  order               现货下单 (--op add) 或撤单 (--op remove)
  future-order        永续合约开仓/平仓下单
  future-cancel       撤销永续合约未成交挂单
  future-add-margin   永续仓位追加保证金
  future-remove-margin 永续仓位提取保证金
  withdraw            跨链 FROST 提现请求
  frost-withdraw-cancel 取消尚处于 QUEUED 状态的跨链提现
  recharge-request    手动申报 BTC / 账户链跨链充值入账见证
  miner-register      pq1 矿工首次注册（生成/加载 secp256k1 传输密钥，自动签双 PoP）
  miner-add-stake     已注册 pq1 矿工追加质押（FB raw）
  miner-exit          pq1 矿工主动退出
  witness-stake       见证者质押 (--op add) / 解质押 (--op remove)
  gov-propose         提交 PoS 参数 / 预言机 / 回购治理提案
  gov-vote            PoS 治理投票 (YES / NO)
  session-create      签发受限 Session Key（支持 secp256k1 或 mldsa65）
  session-fund        向托管 Session 子账本追加划拨资金
  session-withdraw    从托管 Session 子账本提取空闲余额（不填 --funds 则全提）
  session-revoke      立即撤销受限 Session Key

通用交易选项:
  --keystore <path>      加密 Keystore JSON 路径
  --passphrase <pwd>     Keystore 解密口令（也支持环境变量 PQ_WALLET_PASSPHRASE）
  --chain-id <id>        链 ID（默认 51025）
  --nonce <n>            交易 Nonce
  --fee <raw>            交易手续费（默认 1000）
  --rpc <url>            节点 HTTP RPC 基地址（广播至 /tx）
  --offline              强制离线模式，不发送网络请求
  --format <fmt>         离线输出格式: json | hex | base64（默认 json）

交易对写法说明（--pair / --pairs）:
  支持显式前缀 spot:<BASE>_<QUOTE>（强制现货）与 perp:<SYMBOL|SYMBOL_ETH.DAI>（强制永续）；
  未加前缀时，重叠区 {ARB,BNB,BTC,ETH}_ETH.DAI 在 future-order 与 max-leverage>0 下默认永续，
  在 max-leverage=0 下默认现货。

查看单子命令详细参数: pq-wallet <子命令> --help
`

                                                                                    
func QueryAccountBalances(ctx context.Context, client *http.Client, rpcURL, address string) (*pb.GetAccountBalancesResponse, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	reqBytes, err := proto.Marshal(&pb.GetAccountBalancesRequest{Address: address})
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(strings.TrimSpace(rpcURL), "/") + "/getaccountbalances"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("rpc /getaccountbalances HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out pb.GetAccountBalancesResponse
	if err := proto.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode GetAccountBalancesResponse: %w", err)
	}
	if out.Error != "" {
		return nil, fmt.Errorf("rpc /getaccountbalances error: %s", out.Error)
	}
	return &out, nil
}

                                                                                    
func BroadcastTx(ctx context.Context, client *http.Client, rpcURL string, tx *pb.AnyTx) (*pb.StatusResponse, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	raw, err := proto.Marshal(tx)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(strings.TrimSpace(rpcURL), "/") + "/tx"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("rpc /tx HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var status pb.StatusResponse
	if err := proto.Unmarshal(body, &status); err != nil {
		return nil, fmt.Errorf("decode StatusResponse: %w", err)
	}
	return &status, nil
}

type commonTxFlags struct {
	keystore   string
	passphrase string
	chainID    uint64
	nonce      uint64
	fee        string
	rpcURL     string
	offline    bool
	format     string
}

func bindCommonTxFlags(fs *flag.FlagSet) *commonTxFlags {
	c := &commonTxFlags{}
	fs.StringVar(&c.keystore, "keystore", "", "加密 Keystore JSON 文件路径")
	fs.StringVar(&c.passphrase, "passphrase", "", "Keystore 解密口令（默认读取环境变量 PQ_WALLET_PASSPHRASE）")
	fs.Uint64Var(&c.chainID, "chain-id", protocol.ProductionChainID, "链 ID")
	fs.Uint64Var(&c.nonce, "nonce", 0, "交易 Nonce")
	fs.StringVar(&c.fee, "fee", strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10), "手续费（FB raw）")
	fs.StringVar(&c.rpcURL, "rpc", "", "节点 RPC 地址（在线广播至 /tx）")
	fs.BoolVar(&c.offline, "offline", false, "离线模式（仅输出签名交易，不广播）")
	fs.StringVar(&c.format, "format", "json", "离线输出格式: json | hex | base64")
	return c
}

func (c *commonTxFlags) resolvePassphrase() string {
	if c.passphrase != "" {
		return c.passphrase
	}
	return os.Getenv("PQ_WALLET_PASSPHRASE")
}

func (c *commonTxFlags) loadKey() (*mldsa.PrivateKey, TxBaseOpts, error) {
	if strings.TrimSpace(c.keystore) == "" {
		return nil, TxBaseOpts{}, fmt.Errorf("--keystore is required")
	}
	priv, _, _, err := LoadPrivateKeyFromKeystore(c.keystore, c.resolvePassphrase())
	if err != nil {
		return nil, TxBaseOpts{}, err
	}
	return priv, TxBaseOpts{ChainID: c.chainID, Nonce: c.nonce, Fee: c.fee}, nil
}

func emitSignedTx(stdout io.Writer, c *commonTxFlags, tx *pb.AnyTx, txID string, extra map[string]any) error {
	raw, err := proto.Marshal(tx)
	if err != nil {
		return err
	}
	if !c.offline && strings.TrimSpace(c.rpcURL) != "" {
		status, err := BroadcastTx(context.Background(), nil, c.rpcURL, tx)
		if err != nil {
			return err
		}
		res := map[string]any{
			"tx_id":       txID,
			"from":        tx.GetBase().GetFromAddress(),
			"broadcasted": true,
			"rpc_status":  status.GetStatus(),
			"rpc_info":    status.GetInfo(),
		}
		for k, v := range extra {
			res[k] = v
		}
		return writeJSON(stdout, res)
	}

	switch strings.ToLower(strings.TrimSpace(c.format)) {
	case "hex":
		_, err = fmt.Fprintln(stdout, hex.EncodeToString(raw))
		return err
	case "base64":
		_, err = fmt.Fprintln(stdout, base64.StdEncoding.EncodeToString(raw))
		return err
	case "", "json":
		res := map[string]any{
			"tx_id":       txID,
			"from":        tx.GetBase().GetFromAddress(),
			"chain_id":    tx.GetBase().GetChainId(),
			"nonce":       tx.GetBase().GetNonce(),
			"broadcasted": false,
			"tx_hex":      hex.EncodeToString(raw),
			"tx_base64":   base64.StdEncoding.EncodeToString(raw),
		}
		for k, v := range extra {
			res[k] = v
		}
		return writeJSON(stdout, res)
	default:
		return fmt.Errorf("unsupported --format %q (want json, hex, or base64)", c.format)
	}
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func parseOrderOp(s string) (pb.OrderOp, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "add", "buy", "sell", "stake":
		return pb.OrderOp_ADD, nil
	case "remove", "cancel", "unstake":
		return pb.OrderOp_REMOVE, nil
	default:
		return 0, fmt.Errorf("invalid --op %q (want add or remove)", s)
	}
}

func parseGovChanges(spec string) ([]*pb.GovParamChange, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	var out []*pb.GovParamChange
	for _, item := range strings.Split(spec, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		k, v, ok := strings.Cut(item, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("invalid param change %q (want key=value)", item)
		}
		out = append(out, &pb.GovParamChange{Key: strings.TrimSpace(k), Value: strings.TrimSpace(v)})
	}
	return out, nil
}

func parseGovOracleActions(jsonOrFile string) ([]*pb.GovOracleAction, error) {
	s := strings.TrimSpace(jsonOrFile)
	if s == "" {
		return nil, nil
	}
	var raw []byte
	if strings.HasPrefix(s, "[") || strings.HasPrefix(s, "{") {
		raw = []byte(s)
	} else {
		var err error
		raw, err = os.ReadFile(s)
		if err != nil {
			return nil, err
		}
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var items []json.RawMessage
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("parse oracle actions array: %w", err)
		}
	} else {
		items = []json.RawMessage{trimmed}
	}
	out := make([]*pb.GovOracleAction, 0, len(items))
	for i, item := range items {
		act := &pb.GovOracleAction{}
		if err := protojson.Unmarshal(item, act); err != nil {
			return nil, fmt.Errorf("parse oracle_action[%d]: %w", i, err)
		}
		out = append(out, act)
	}
	return out, nil
}

func run(args []string, stdout, stderr io.Writer) error {
	if err := hardenProcessMemory(); err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		_, err := io.WriteString(stdout, usageText)
		return err
	}
	cmd := args[0]
	subArgs := args[1:]
	newFS := func(name string) *flag.FlagSet {
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		fs.SetOutput(stderr)
		return fs
	}

	switch cmd {
	case "keygen":
		fs := newFS("keygen")
		ksPath := fs.String("keystore", "pq-wallet.json", "输出加密 Keystore 文件路径")
		pass := fs.String("passphrase", "", "加密口令（默认读取环境变量 PQ_WALLET_PASSPHRASE）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		pwd := *pass
		if pwd == "" {
			pwd = os.Getenv("PQ_WALLET_PASSPHRASE")
		}
		ks, err := CreateKeystoreFile(*ksPath, pwd)
		if err != nil {
			return err
		}
		return writeJSON(stdout, map[string]any{
			"keystore":   *ksPath,
			"version":    ks.Version,
			"algorithm":  ks.Algorithm,
			"address":    ks.Address,
			"public_key": ks.PublicKeyHex,
		})

	case "address":
		fs := newFS("address")
		ksPath := fs.String("keystore", "", "Keystore JSON 文件路径")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		ks, err := LoadKeystoreFile(*ksPath)
		if err != nil {
			return err
		}
		return writeJSON(stdout, map[string]any{
			"version":    ks.Version,
			"algorithm":  ks.Algorithm,
			"address":    ks.Address,
			"public_key": ks.PublicKeyHex,
		})

	case "balance":
		fs := newFS("balance")
		rpcURL := fs.String("rpc", "", "节点 RPC 地址")
		addr := fs.String("address", "", "待查询的 pq1... 或 0x... 地址")
		ksPath := fs.String("keystore", "", "从 Keystore 读取地址（当未传 --address 时）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if strings.TrimSpace(*rpcURL) == "" {
			return fmt.Errorf("--rpc is required for balance query")
		}
		target := strings.TrimSpace(*addr)
		if target == "" && strings.TrimSpace(*ksPath) != "" {
			ks, err := LoadKeystoreFile(*ksPath)
			if err != nil {
				return err
			}
			target = ks.Address
		}
		if target == "" {
			return fmt.Errorf("--address or --keystore is required")
		}
		resp, err := QueryAccountBalances(context.Background(), nil, *rpcURL, target)
		if err != nil {
			return err
		}
		tokens := make([]string, 0, len(resp.Balances))
		for tok := range resp.Balances {
			tokens = append(tokens, tok)
		}
		sort.Strings(tokens)
		items := make([]map[string]string, 0, len(tokens))
		for _, tok := range tokens {
			b := resp.Balances[tok]
			items = append(items, map[string]string{
				"token":         tok,
				"balance":       b.GetBalance(),
				"order_frozen":  b.GetOrderFrozenBalance(),
				"miner_locked":  b.GetMinerLockedBalance(),
				"witness_locked": b.GetWitnessLockedBalance(),
			})
		}
		return writeJSON(stdout, map[string]any{"address": target, "balances": items})

	case "transfer":
		fs := newFS("transfer")
		c := bindCommonTxFlags(fs)
		to := fs.String("to", "", "收款地址（0x... 或 pq1...）")
		token := fs.String("token", "FB", "资产简称或规范 0x... AssetID")
		amount := fs.String("amount", "", "转账金额（raw 整数）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildTransferTx(priv, base, *to, *token, *amount)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "order":
		fs := newFS("order")
		c := bindCommonTxFlags(fs)
		opStr := fs.String("op", "add", "操作类型: add | remove")
		targetID := fs.String("target-id", "", "撤单目标订单 ID（--op remove 时必填）")
		baseTok := fs.String("base", "FB", "基础资产简称或 AssetID")
		quoteTok := fs.String("quote", "ETH.DAI", "报价资产简称或 AssetID")
		sideStr := fs.String("side", "buy", "方向: buy | sell")
		amount := fs.String("amount", "", "数量（base raw）")
		price := fs.String("price", "", "价格（限价或市价参考价）")
		isMarket := fs.Bool("market", false, "是否市价单")
		slipBps := fs.Uint("max-slippage-bps", 0, "市价单滑点上限 bps")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		op, err := parseOrderOp(*opStr)
		if err != nil {
			return err
		}
		side := pb.OrderSide_BUY
		switch strings.ToLower(strings.TrimSpace(*sideStr)) {
		case "buy":
			side = pb.OrderSide_BUY
		case "sell":
			side = pb.OrderSide_SELL
		default:
			return fmt.Errorf("invalid --side %q (want buy or sell)", *sideStr)
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildOrderTx(priv, base, OrderParams{
			Op: op, OpTargetID: *targetID, BaseToken: *baseTok, QuoteToken: *quoteTok,
			Side: side, Amount: *amount, Price: *price, IsMarket: *isMarket, MaxSlippageBps: uint32(*slipBps),
		})
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "future-order":
		fs := newFS("future-order")
		c := bindCommonTxFlags(fs)
		pair := fs.String("pair", "", "永续交易对（如 BTC、BTC_ETH.DAI 或规范对）")
		sideStr := fs.String("side", "buy", "方向: buy | sell")
		qty := fs.String("quantity", "", "合约数量（1e8 raw）")
		price := fs.String("price", "", "限价或市价参考价")
		leverage := fs.Uint64("leverage", 5, "开仓杠杆倍数")
		isClose := fs.Bool("close", false, "是否为平仓单")
		closePosID := fs.String("close-position-id", "", "平仓目标仓位 ID")
		isMarket := fs.Bool("market", false, "是否市价单")
		slipBps := fs.Uint("max-slippage-bps", 0, "市价单滑点上限 bps")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		var side int32
		switch strings.ToLower(strings.TrimSpace(*sideStr)) {
		case "buy", "1":
			side = 1
		case "sell", "2":
			side = 2
		default:
			return fmt.Errorf("invalid --side %q (want buy or sell)", *sideStr)
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildFutureOrderTx(priv, base, FutureOrderParams{
			Pair: *pair, Side: side, Quantity: *qty, Price: *price, Leverage: *leverage,
			IsClose: *isClose, ClosePositionID: *closePosID, IsMarket: *isMarket, MaxSlippageBps: uint32(*slipBps),
		})
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "future-cancel":
		fs := newFS("future-cancel")
		c := bindCommonTxFlags(fs)
		orderID := fs.String("order-id", "", "待撤永续订单 ID")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildFutureCancelTx(priv, base, *orderID)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "future-add-margin":
		fs := newFS("future-add-margin")
		c := bindCommonTxFlags(fs)
		posID := fs.String("position-id", "", "仓位 ID")
		amount := fs.String("amount", "", "追加保证金（ETH.DAI raw）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildFutureAddMarginTx(priv, base, *posID, *amount)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "future-remove-margin":
		fs := newFS("future-remove-margin")
		c := bindCommonTxFlags(fs)
		posID := fs.String("position-id", "", "仓位 ID")
		amount := fs.String("amount", "", "提取保证金（ETH.DAI raw）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildFutureRemoveMarginTx(priv, base, *posID, *amount)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "withdraw":
		fs := newFS("withdraw")
		c := bindCommonTxFlags(fs)
		chain := fs.String("chain", "", "目标外链: btc | eth | bnb | base | arb | trx")
		asset := fs.String("asset", "", "资产简称或规范 AssetID")
		to := fs.String("to", "", "外链收款地址")
		amount := fs.String("amount", "", "提现金额（raw）")
		btcVer := fs.Uint("btc-protocol-version", 0, "BTC 提现协议版本（可选）")
		btcMaxFee := fs.String("btc-max-total-fee", "", "BTC 最大矿工费 sats（可选）")
		btcMaxParts := fs.Uint("btc-max-parts", 0, "BTC 最大拆单数（可选）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildWithdrawTx(priv, base, WithdrawParams{
			Chain: *chain, Asset: *asset, To: *to, Amount: *amount,
			BtcProtocolVersion: uint32(*btcVer), BtcMaxTotalFee: *btcMaxFee, BtcMaxParts: uint32(*btcMaxParts),
		})
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "frost-withdraw-cancel":
		fs := newFS("frost-withdraw-cancel")
		c := bindCommonTxFlags(fs)
		withdrawID := fs.String("withdraw-id", "", "待取消提现 ID（必填）")
		origFile := fs.String("original-request-tx-file", "", "可选：历史无 requester 提现的原始 AnyTx protobuf 文件路径")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		var origBytes []byte
		if strings.TrimSpace(*origFile) != "" {
			var err error
			origBytes, err = os.ReadFile(*origFile)
			if err != nil {
				return err
			}
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildFrostWithdrawCancelTx(priv, base, *withdrawID, origBytes)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "recharge-request":
		fs := newFS("recharge-request")
		c := bindCommonTxFlags(fs)
		chain := fs.String("chain", "", "来源链: btc | eth | bnb | base | arb | trx")
		nativeHash := fs.String("native-tx-hash", "", "外链充值交易哈希（BTC 须 64 位小写 hex）")
		nativeVout := fs.Uint("native-vout", 0, "BTC 输出索引 vout")
		nativeScript := fs.String("native-script", "", "BTC Taproot scriptPubKey hex（BTC 必填）")
		nativeContract := fs.String("native-contract", "", "账户链代币合约地址（原生币留空）")
		receiver := fs.String("receiver", "", "收款 DEX 地址（默认自身 pq1 地址）")
		amount := fs.String("amount", "", "充值金额（raw 整数）")
		rechargeFee := fs.String("recharge-fee", strconv.FormatInt(protocol.MinWitnessRechargeFeeRaw, 10), "见证费用（FB raw，主网默认 1000000 = 0.01 FB）")
		memo := fs.String("memo", "", "可选备注")
		vaultID := fs.Uint("vault-id", 0, "账户链目标 Vault ID")
		eventIdx := fs.Uint("deposit-event-index", 0, "账户链交易回执日志内 0-based Deposited 事件序号")
		depositProto := fs.Uint("deposit-protocol", 0, "账户链充值协议版本（默认 2）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		seen := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { seen[f.Name] = true })
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildRechargeRequestTx(priv, base, RechargeRequestParams{
			Chain: *chain, NativeTxHash: *nativeHash, NativeVout: uint32(*nativeVout),
			NativeScriptHex: *nativeScript, NativeContract: *nativeContract,
			Receiver: *receiver, Amount: *amount, RechargeFee: *rechargeFee, Memo: *memo,
			VaultID: uint32(*vaultID), DepositEventIndex: uint32(*eventIdx), DepositProtocol: uint32(*depositProto),
			HasVaultID: seen["vault-id"], HasEventIndex: seen["deposit-event-index"], HasProtocol: seen["deposit-protocol"],
		})
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "miner-add-stake":
		fs := newFS("miner-add-stake")
		c := bindCommonTxFlags(fs)
		amount := fs.String("amount", "", "追加质押金额（FB raw，正整数）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildMinerAddStakeTx(priv, base, *amount)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "miner-register":
		fs := newFS("miner-register")
		c := bindCommonTxFlags(fs)
		amount := fs.String("amount", "", "质押金额（FB raw）")
		endpoint := fs.String("endpoint", "", "矿工对外路由端点 host:port")
		reward := fs.String("reward-address", "", "可选固定收益地址（留空默认自身 pq1 地址）")
		secpHex := fs.String("secp-key-hex", "", "已有 secp256k1 传输私钥 hex（可选）")
		secpFile := fs.String("secp-key-file", "", "加载或保存配套 secp256k1 传输密钥文件路径 (0600)")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if strings.TrimSpace(*secpFile) == "" && strings.TrimSpace(*secpHex) == "" {
			return fmt.Errorf("miner-register requires --secp-key-file <path> (saves 0600 transport key) or --secp-key-hex")
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		res, err := BuildMinerRegisterTx(priv, base, MinerRegisterParams{
			Amount: *amount, Endpoint: *endpoint, RewardAddress: *reward,
			SecpKeyHex: *secpHex, SecpKeyFile: *secpFile,
		})
		if err != nil {
			return err
		}
		extra := map[string]any{
			"secp256k1_public_key": res.Secp256k1PubHex,
			"bls12381_public_key":  res.BLS12381PubHex,
			"generated_secp_key":   res.GeneratedSecp,
		}
		if res.SavedSecpPath != "" {
			extra["secp_key_file"] = res.SavedSecpPath
		}
		return emitSignedTx(stdout, c, res.Tx, res.TxID, extra)

	case "miner-exit":
		fs := newFS("miner-exit")
		c := bindCommonTxFlags(fs)
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildMinerExitTx(priv, base)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "witness-stake":
		fs := newFS("witness-stake")
		c := bindCommonTxFlags(fs)
		opStr := fs.String("op", "add", "操作: add | remove")
		amount := fs.String("amount", "", "质押/解质押金额（FB raw）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		op, err := parseOrderOp(*opStr)
		if err != nil {
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildWitnessStakeTx(priv, base, op, *amount)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "gov-propose":
		fs := newFS("gov-propose")
		c := bindCommonTxFlags(fs)
		title := fs.String("title", "", "提案标题")
		desc := fs.String("description", "", "提案说明")
		paramsStr := fs.String("params", "", "参数变更列表 key=val,key2=val2")
		oracleJSON := fs.String("oracle-actions-json", "", "预言机/回购 GovOracleAction JSON 字符串或文件路径")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		changes, err := parseGovChanges(*paramsStr)
		if err != nil {
			return err
		}
		oracleActs, err := parseGovOracleActions(*oracleJSON)
		if err != nil {
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildGovProposeTx(priv, base, *title, *desc, changes, oracleActs)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "gov-vote":
		fs := newFS("gov-vote")
		c := bindCommonTxFlags(fs)
		propID := fs.Uint64("proposal-id", 0, "提案 ID")
		optStr := fs.String("option", "", "投票选项: yes | no")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		var opt pb.GovVoteOption
		switch strings.ToLower(strings.TrimSpace(*optStr)) {
		case "yes", "1":
			opt = pb.GovVoteOption_GOV_VOTE_YES
		case "no", "2":
			opt = pb.GovVoteOption_GOV_VOTE_NO
		default:
			return fmt.Errorf("invalid --option %q (want yes or no)", *optStr)
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildGovVoteTx(priv, base, *propID, opt)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "session-create":
		fs := newFS("session-create")
		c := bindCommonTxFlags(fs)
		algoStr := fs.String("algo", "secp256k1", "Session Key 算法: secp256k1 | mldsa65")
		pubHex := fs.String("session-pubkey", "", "已有 Session 公钥 hex（留空自动生成）")
		pairsStr := fs.String("pairs", "", "白名单交易对列表（逗号分隔，支持 spot:BASE_QUOTE / perp:SYMBOL_ETH.DAI，如 FB_ETH.DAI,perp:BTC_ETH.DAI,spot:BTC_ETH.DAI）")
		maxLev := fs.Uint64("max-leverage", 0, "允许最大永续杠杆（0=禁永续）")
		expiresAt := fs.Uint64("expires-at", 0, "过期区块高度（含该高度）")
		fundsStr := fs.String("funds", "", "可选初始划拨资金（TOKEN:AMOUNT,TOKEN2:AMOUNT2）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		var algo pb.SignAlgo
		switch strings.ToLower(strings.TrimSpace(*algoStr)) {
		case "secp256k1", "ecdsa":
			algo = pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX
		case "mldsa65", "ml-dsa-65", "pq":
			algo = pb.SignAlgo_SIGN_ALGO_ML_DSA_65
		default:
			return fmt.Errorf("invalid --algo %q (want secp256k1 or mldsa65)", *algoStr)
		}
		var pubBytes []byte
		if s := strings.TrimSpace(*pubHex); s != "" {
			var err error
			pubBytes, err = hex.DecodeString(strings.TrimPrefix(s, "0x"))
			if err != nil {
				return fmt.Errorf("decode --session-pubkey: %w", err)
			}
		}
		var pairs []string
		for _, item := range strings.Split(*pairsStr, ",") {
			if item = strings.TrimSpace(item); item != "" {
				pairs = append(pairs, item)
			}
		}
		funds, err := ParseTokenAmounts(*fundsStr)
		if err != nil {
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		res, err := BuildSessionCreateTx(priv, base, SessionCreateParams{
			SessionAlgo: algo, SessionPublicKey: pubBytes, AllowedPairs: pairs,
			MaxLeverage: *maxLev, ExpiresAtHeight: *expiresAt, InitialFunds: funds,
		})
		if err != nil {
			return err
		}
		extra := map[string]any{
			"session_id":         res.SessionID,
			"session_address":    res.SessionAddress,
			"session_algo":       res.SessionAlgo.String(),
			"session_public_key": res.SessionPublicKeyHex,
			"allowed_pairs":      res.AllowedPairs,
		}
		if res.GeneratedPrivSeedHex != "" {
			extra["generated_session_secret_hex"] = res.GeneratedPrivSeedHex
		}
		return emitSignedTx(stdout, c, res.Tx, res.TxID, extra)

	case "session-fund":
		fs := newFS("session-fund")
		c := bindCommonTxFlags(fs)
		sid := fs.String("session-id", "", "32-hex Session ID")
		fundsStr := fs.String("funds", "", "划拨资金（TOKEN:AMOUNT,TOKEN2:AMOUNT2）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		funds, err := ParseTokenAmounts(*fundsStr)
		if err != nil {
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildSessionFundTx(priv, base, *sid, funds)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "session-withdraw":
		fs := newFS("session-withdraw")
		c := bindCommonTxFlags(fs)
		sid := fs.String("session-id", "", "32-hex Session ID")
		fundsStr := fs.String("funds", "", "提取资金（留空表示全额提取闲置余额）")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		funds, err := ParseTokenAmounts(*fundsStr)
		if err != nil {
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildSessionWithdrawTx(priv, base, *sid, funds)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	case "session-revoke":
		fs := newFS("session-revoke")
		c := bindCommonTxFlags(fs)
		sid := fs.String("session-id", "", "32-hex Session ID")
		if err := fs.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		priv, base, err := c.loadKey()
		if err != nil {
			return err
		}
		tx, txID, err := BuildSessionRevokeTx(priv, base, *sid)
		if err != nil {
			return err
		}
		return emitSignedTx(stdout, c, tx, txID, nil)

	default:
		return fmt.Errorf("unknown subcommand %q (run 'pq-wallet --help' for usage)", cmd)
	}
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
