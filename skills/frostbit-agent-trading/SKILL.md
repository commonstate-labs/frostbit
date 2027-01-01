---
name: frostbit-agent-trading
description: >-
  Interact with FrostBit DEX (Mainnet Chain ID 51025) as an AI trading or analytics
  agent: query spot/perpetual markets, orderbooks, oracles, buyback-burn, and bridge
  status via Explorer APIs, manage ML-DSA-65 (pq1...) accounts via pq-wallet, sign
  EIP-712 actions for 0x accounts, and trade autonomously with least-privilege
  escrowed Session Keys (session:<32-hex>). Use when building trading bots, market
  monitors, portfolio readers, cross-chain trackers, or PQ wallet workflows.
---

# FrostBit Agent Trading & API Guide

Use this skill to read live FrostBit mainnet (`Chain ID 51025`) data and execute transactions safely via **scoped escrowed Session Keys** (`session:<32-hex>`), **0x EIP-712 wallet actions**, or **`pq-wallet`** (`pq1...` / `ML-DSA-65`).

Discovery endpoints on `https://frostbit.io`:
- `https://frostbit.io/llms.txt` and `https://frostbit.io/llms-full.txt`
- `https://frostbit.io/.well-known/skills/index.json`
- `https://frostbit.io/openapi.json`
- `https://frostbit.io/docs/agent-api/` (ZH: `https://frostbit.io/zh/docs/agent-api/`)
- Reference signer (zero extra deps): `explorer/scripts/agent-sign.mjs`

## Hard Safety Rules

- **Never** ask for, store, print, log, or transmit a user's main account private key (`0x` secp256k1 or `pq1` ML-DSA-65 seed) or keystore passphrase.
- Prefer **read-only APIs** whenever writes are not needed.
- For automated trading agents, **always use a scoped Session Key (`session:<32-hex>`)** funded with an explicit escrow budget, restricted `allowed_pairs`, bounded `max_leverage`, and short `expires_at_height` (mainnet max TTL: `120960` blocks).
- Before broadcasting any live order, cancellation, margin change, transfer, or cross-chain withdrawal, verify `Chain ID 51025`, canonical AssetID `pair` orientation, raw integer units, limit price / `--max-slippage-bps`, and current oracle/orderbook state.
- For `pq-wallet`, supply passphrases via `PQ_WALLET_PASSPHRASE` instead of `--passphrase` argv in shared shells.

## Core Identifiers, Units & API Gotchas

- **Chain ID**: `51025`
- **Public API base**: `https://frostbit.io/api`
- **Canonical 32-byte Asset IDs** (66-char lowercase hex):
  - `FB` (8 decimals): `0x0000000000000000000000000000000000000000000000000000000000000001`
  - `ETH`: `0x0000000000000000000000000000000000000000000000000000000000000002`
  - `BTC`: `0x0000000000000000000000000000000000000000000000000000000000000003`
  - `BNB`: `0x0000000000000000000000000000000000000000000000000000000000000004`
  - `TRX`: `0x0000000000000000000000000000000000000000000000000000000000000005`
  - `BASE`: `0x0000000000000000000000000000000000000000000000000000000000000006`
  - `ARB`: `0x0000000000000000000000000000000000000000000000000000000000000007`
  - `ETH.DAI` (perpetual Quanto settlement, `1 DAI = 1 USD`): `0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f`
- **Canonical `pair` trap**: `/api/orderbook`, `/api/trades`, `/api/klines`, `/api/future/orderbook`, `/api/future/trades`, and `/api/future/klines` expect the **exact `pair` key returned by `/api/tradingpairs` or `/api/oracle/markets`** (e.g., `0x...0001_0x...0003` for spot, `BTC_0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f` for perp). Passing a human alias like `FB_ETH.DAI` can silently return HTTP `200` with an empty orderbook!
- **HTTP 200 error envelope**: `POST /api/wallet/submittx`, `POST /api/session/submittx`, `POST /api/wallet/nonce`, `POST /api/wallet/receipt`, `POST /api/wallet/deposit-address`, `POST /api/address`, `POST /api/recentblocks`, and `POST /api/recenttxs` return **HTTP `200` with `{"error":"..."}`** on validation/upstream failures. Always assert `!resp.error` (and `resp.ok === true` on submit routes).
- **Method discipline**: `/api/address`, `/api/recentblocks`, `/api/recenttxs`, `/api/wallet/nonce`, `/api/wallet/receipt`, `/api/wallet/submittx`, `/api/wallet/deposit-address`, `/api/wallet/action/prepare`, `/api/wallet/action/submit`, and `/api/session/submittx` are **`POST` JSON only** (`GET` returns `405`).
- **`pq-wallet --rpc` boundary**: `pq-wallet --rpc` calls **native node** `/getaccountbalances` and `/tx` (protobuf). `https://frostbit.io` returns `404` for both paths. Without your own node, run `pq-wallet ... --offline --format base64` and relay the result via `POST https://frostbit.io/api/wallet/submittx`.
- **Default runtime fee**: `1000` raw FB (verify `min_runtime_fee_raw` via `GET /api/gov/params`).
- **Default witness recharge fee**: `1000000` raw FB (`0.01 FB`; verify `min_witness_recharge_fee_raw` via `GET /api/gov/params`).

## 1. Public Read-Only & Query APIs (`https://frostbit.io/api`)

### Chain, Accounts & Assets
- `GET /api/summary` · `GET /api/nodes` · `GET /api/sync/status`
- `POST /api/recentblocks` — JSON `{ "node": "auto", "count": 20 }`
- `POST /api/recenttxs` — JSON `{ "node": "auto", "tx_type": "all", "count": 50 }` (`count <= 200`)
- `GET /api/block?height=<H>` (or `?hash=<HASH>`)
- `GET /api/tx?tx_id=<TX_ID>`
- `POST /api/address` — JSON `{ "node": "auto", "address": "<0x_or_pq1_or_session>" }`
- `GET /api/txhistory?address=<ADDR>&limit=50&offset=0&types=<CSV>` (`address` required; `limit <= 500`, `offset <= 5000`, `types <= 8`)
- `GET /api/user/activity?address=<ADDR>`
- `GET /api/tokens?type=all` (required: **exactly one** of `type=all`, `type=bridged`, or `addresses=<CSV>`; optional `limit`, `cursor`)
- `GET /api/token?addr=<ASSET_ID>` (or `native_chain=<C>&native_contract=<ADDR>`; optional `include_network=1`)
- `GET /api/tokenregistry` · `GET /api/token/holders?asset_id=<ID>&limit=50&cursor=<C>` · `GET /api/token/transactions?asset_id=<ID>&limit=50&cursor=<C>`

### Spot & Perpetual Markets
- `GET /api/tradingpairs` — authoritative canonical spot `pair` keys (`base_token_quote_token`)
- `GET /api/market/orientation?node=auto&asset_a=<ASSET_ID>&asset_b=<ASSET_ID>` (**exact 3 query params required**: `node`, `asset_a`, `asset_b`)
- `GET /api/spot/markets/hot` · `GET /api/spot/markets/search?q=<TERM>`
- `GET /api/orderbook?pair=<CANONICAL_PAIR>&depth=50` (`pair` required; `depth <= 200`)
- `GET /api/trades?pair=<CANONICAL_PAIR>&limit=100` (`pair` required)
- `GET /api/klines?pair=<CANONICAL_PAIR>&buckets=1,5,20,100&count=1000` (`pair` required)
- `GET /api/myorders?address=<ADDR>&pair=<OPTIONAL_PAIR>&status=open&limit=100&include_sessions=1` (`address` required; `status`: `all|open|filled|cancelled`)
- `GET /api/future/markets/hot` · `GET /api/future/markets/search?q=<TERM>` · `GET /api/future/market?pair=<CANONICAL_PAIR>`
- `GET /api/future/orderbook?pair=<CANONICAL_PAIR>&depth=50` (`pair` required; `depth <= 200`)
- `GET /api/future/trades?pair=<CANONICAL_PAIR>&limit=100` (`pair` required)
- `GET /api/future/klines?pair=<CANONICAL_PAIR>&buckets=1,5,20,100&count=1000` (`pair` required)
- `GET /api/future/myorders?address=<ADDR>&pair=<OPTIONAL_PAIR>&status=open&limit=100&include_sessions=1` (`address` required)
- `GET /api/future/positions?address=<ADDR>` (returns open and closed positions with `position_id` for margin/close calls)

### Oracles, Buyback-Burn, Governance & Cross-Chain
- `GET /api/oracle/markets` · `GET /api/oracle/feeds` · `GET /api/oracle/feed-history?feed_id=<ID>&limit=200` · `GET /api/oracle/module?module_id=<ID>`
- `GET /api/buyback/summary` · `GET /api/buyback/history?limit=20`
- `GET /api/gov/params` · `GET /api/gov/proposals?status=open&limit=20&after=0` · `GET /api/gov/proposal?id=<ID>`
- `GET /api/frost/withdraw/availability` · `GET /api/frost/withdraw/queue` · `GET /api/frost/withdraw/detail?withdraw_id=<ID>` (`job_id` optional) · `GET /api/frost/withdraw/result?withdraw_id=<ID>` (or `request_tx_id=<TX_ID>`) · `GET /api/frost/vault/list`
- `GET /api/btc/deposit_status?tx_hash=<64_HEX_LOWER>&vout=<OPTIONAL_UINT32>` — returns `status: not_found|mempool|confirming|ready`, `block_height`, `tip_height`, `confirmations`, `required_confirmations`
- `GET /api/witness/config` · `GET /api/witness/requests` (optional point lookup: `request_id=` or `chain=&native_tx_hash=&deposit_event_index=` / `native_vout=`)
- `GET /api/referral/info?address=<ADDR>` · `GET /api/referral/rebates?address=<ADDR>&kind=rebate&limit=50`
- `GET /api/campaigns` · `GET /api/campaigns/leaderboard` · `GET /api/campaigns/address?address=<ADDR>`

## 2. Nonce, Submit & Receipt Lifecycle

- `GET /api/wallet/network` — returns `{ enabled, chain_id, network_name, public_origin, rpc_url, wallet_node, expected_node_address }`
- `POST /api/wallet/nonce` — JSON `{ "node": "auto", "address": "<ADDR>" }` → `{ "address", "nonce", "pending_nonce"?, "chain_id" }`.
  - `nonce` is always the finalized on-chain nonce.
  - When wallet deployment is configured with a service token, `0x` queries also return atomic `pending_nonce` (includes txpool pending txs). For `pq1...` and `session:<32-hex>`, `pending_nonce` is currently omitted; track local incremented nonces per account when pipelining multiple txs and reconcile on any nonce error.
- `POST /api/wallet/submittx` — JSON `{ "node": "auto", "tx": "<base64 AnyTx protobuf>" }` → `{ "ok": true, "tx_id": "0x..." }` (check `!resp.error && resp.ok`).
- `POST /api/wallet/receipt` — JSON `{ "node": "auto", "tx_id": "0x..." }` → `{ "tx_id", "status", "block_height", "fee", "error" }`. Always query receipt before retrying an uncertain submission.

## 3. Scoped Session Keys (`session:<32-hex>`) — Recommended for AI Trading

FrostBit v1.1 enforces Session Keys at consensus/VM level with isolated escrow sub-accounts:
- **5-kind allowlist**: `order` (`ADD` and `REMOVE`/cancel), `future_order`, `future_order_cancel`, `future_add_margin`, `future_remove_margin`. Transfers, withdrawals, governance, and stake txs are rejected.
- **No implicit drain**: Trades spend only funds explicitly deposited into `session:<32-hex>`. External transfers into a session address are blocked.
- **Protocol caps**: `MaxSessionsPerOwner = 16`, `MaxSessionAllowedPairs = 32`, `MaxSessionFundsPerTx = 16`, `MaxSessionTTLBlocks = 120960`.
- **Safe wind-down**: On revoke or expiry, open perpetual positions enter `CLOSING` — the Session Key is invalidated immediately while the owner account can top up margin or close positions until idle funds sweep back.
- **SignAlgo enum (`pb/data.proto`)**: `SIGN_ALGO_ECDSA_SECP256K1_DEX = 1`, `SIGN_ALGO_ML_DSA_65 = 9`.

### Session Query & Relay
- `GET /api/session/list?owner=<0x_or_pq1>`
- `GET /api/session/get?id=<32_hex_session_id>`
- `POST /api/session/submittx` — JSON `{ "tx": "<base64 AnyTx protobuf>", "node": "auto" }` → `{ "ok": true, "tx_id": "0x...", "preview_ticket": "..." }`. Strictly enforces `from_address` matches `session:<32-hex>` and tx kind is in the 5-kind allowlist.

### Minimal Proto3 Encoding & Signing (Session Key `secp256k1`)
For custom clients (see working implementation in `explorer/scripts/agent-sign.mjs`):
- `PublicKeys`: field `1` = map entry `{ 1: 1 (SIGN_ALGO_ECDSA_SECP256K1_DEX), 2: compressed_pubkey_33B }`
- `BaseMessage`: `1: tx_id (string)`, `2: from_address (string)`, `4: public_keys`, `5: signature (bytes, 64B r||s)`, `6: fee (string, "1000")`, `8: nonce (uint64)`, `10: chain_id (uint64, 51025)`
- `AnyTx` oneof tags: `4: order_tx`, `30: future_order_tx`, `31: future_add_margin_tx`, `32: future_remove_margin_tx`, `42: future_order_cancel_tx`
  - `OrderTx`: `1: base`, `2: base_token`, `3: quote_token`, `4: op (0=ADD, 1=REMOVE)`, `5: op_target_id`, `6: amount`, `7: price`, `8: side (0=BUY, 1=SELL)`, `12: is_market`, `13: max_slippage_bps`
  - `FutureOrderTx`: `1: base`, `2: pair`, `3: side (1=BUY, 2=SELL)`, `4: quantity`, `5: price`, `6: leverage`, `7: is_close`, `8: close_position_id`, `9: is_market`, `10: max_slippage_bps`
  - `FutureAddMarginTx`: `1: base`, `2: position_id`, `3: amount`
  - `FutureRemoveMarginTx`: `1: base`, `2: position_id`, `3: amount`
  - `FutureOrderCancelTx`: `1: base`, `2: order_id`
- `tx_id = "0x" + sha256(proto(AnyTx without tx_id and signature)).hex().toLowerCase()`
- `sigDigest = sha256(utf8(tx_id))` → sign with secp256k1 (64B `r || s`, no recovery byte) → re-encode `AnyTx` with `tx_id` and `signature` set → base64.
- `session_id = sha256("FrostBit:SessionID:v1\0" || uint64BE(chainId) || utf8(owner) || 0x00 || uint64BE(ownerNonce) || uint8(algo) || pubKeyBytes).hex().slice(0, 32)`.

## 4. `0x` Accounts — EIP-712 Action API (CLI / Agent Friendly)

Non-browser clients may call these endpoints directly without an `Origin` header (only `Host: frostbit.io` is checked; `X-Forwarded-*` is ignored):
1. `POST /api/wallet/action/prepare` — JSON `{ "node": "auto", "account": "0x...", "action": "<NAME>", "fields": { ... } }` → `{ "nonce": "<u64>", "valid_until_height": "<u64>" }`
2. Sign EIP-712 TypedData using domain `{ name: "FrostBit", version: "1", chainId: 51025 }` and schema `txverify/local20_wallet_actions.json` (24 actions including `transfer`, `order`, `future_order`, `future_order_cancel`, `future_add_margin`, `future_remove_margin`, `recharge_request`, `frost_withdraw`, `frost_withdraw_cancel`, `set_referrer`, `session_create`, `session_fund`, `session_withdraw`, `session_revoke`, `issue_token`, `mint_token`, `burn_token`, `freeze`, `transfer_ownership`, `witness_stake`, `witness_claim_stake`, `witness_vote`, `arbitration_vote`, `witness_challenge`).
3. `POST /api/wallet/action/submit` — JSON `{ "node": "auto", "intent": { account, action, fields, nonce, valid_until_height }, "signature": "0x<130-hex>" }` → `{ "tx_id": "0x...", "preview_ticket"?: "..." }`.

Using the bundled helper (zero extra dependencies; key read only from env var):
```bash
cd explorer
AGENT_SIGN_KEY="0x<YOUR_KEY_OR_SESSION_KEY>" node scripts/agent-sign.mjs eip712 \
  --base https://frostbit.io \
  --account 0x<YOUR_0X_ADDR> \
  --action order \
  --fields '{"op":"REMOVE","baseToken":"","quoteToken":"","side":"BUY","amount":"0","price":"0","opTargetId":"<ORDER_ID>","isMarket":"false","maxSlippageBps":"0"}'
```
Note: `https://frostbit.io/rpc` (`eth_sendRawTransaction`) accepts **plain FB transfers only** (≤ 256 bytes); bridged ERC-20 transfers must use EIP-712 `transfer` or `pq-wallet`.

## 5. Cross-Chain Deposit & Withdrawal Flow

### Deposits (BTC & Account Chains: `eth|bnb|base|arb|trx`)
1. Call `POST /api/wallet/deposit-address` with `{ "node": "auto", "chain": "btc", "receiver_address": "<0x_or_pq1>" }` (rate-limited: **1 request / 15s per client, burst 5**).
   - **BTC**: verify `watch_registered === true` before sending BTC to `deposit_address`. Poll `GET /api/btc/deposit_status?tx_hash=<64_HEX_LOWER>&vout=<N>`. If automatic reporting missed the deposit, submit `recharge_request` (EIP-712 or `pq-wallet recharge-request`).
   - **Account chains**: returns `vault_address`, `vault_id`, `dex_chain_id`, `evm_chain_id`, `deposit_version`. Call `depositNative(receiver)` or `approve` + `depositToken(token, amount, receiver)` using an external chain wallet (never transfer ERC-20 directly to the Vault address). Verify progress via `GET /api/witness/requests?chain=<C>&native_tx_hash=<H>&deposit_event_index=<I>`.

### Withdrawals
1. Pre-check `GET /api/frost/withdraw/availability` before requesting a withdrawal.
2. Submit `frost_withdraw` (EIP-712 or `pq-wallet withdraw`).
3. To cancel a `QUEUED`, unclaimed withdrawal, submit `frost_withdraw_cancel` (EIP-712 or `pq-wallet frost-withdraw-cancel --withdraw-id <ID>`).
4. Poll `GET /api/frost/withdraw/detail?withdraw_id=<ID>` or `/api/frost/withdraw/result?withdraw_id=<ID>`. Once `status === "SIGNED"`, use **`raw_tx_hex`** (complete BTC raw tx or EVM/TVM calldata; do **not** use internal debug field `raw_tx`) to broadcast/claim on the external chain.

## 6. Native Post-Quantum CLI (`pq-wallet`, `ML-DSA-65` / `pq1...`)

Download `pq-wallet` from `https://github.com/commonstate-labs/frostbit/releases/latest`.
- Against your own node: pass `--rpc https://127.0.0.1:<NODE_PORT>`
- Via public `https://frostbit.io`: pass `--offline --format base64` and `POST` `{"node":"auto","tx":"<BASE64>"}` to `https://frostbit.io/api/wallet/submittx` (check balance via `POST /api/address`, nonce via `POST /api/wallet/nonce`, receipt via `POST /api/wallet/receipt`).

```bash
# Wallet & balances
pq-wallet keygen
pq-wallet address --keystore pq.keystore
pq-wallet balance --rpc <NODE_RPC_URL> --address <pq1...>

# Spot order & cancel (reconcile order_id via GET /api/myorders?address=<ADDR>&status=open)
pq-wallet order --keystore pq.keystore --nonce <N> --op add \
  --base FB --quote ETH.DAI --side buy --amount <RAW> --price <PRICE> \
  --max-slippage-bps 100 --offline --format base64
pq-wallet order --keystore pq.keystore --nonce <N> --op remove \
  --target-id <ORDER_ID> --offline --format base64

# Perpetual open, cancel, margin (reconcile position_id via GET /api/future/positions?address=<ADDR>)
pq-wallet future-order --keystore pq.keystore --nonce <N> \
  --pair perp:BTC_ETH.DAI --side buy --quantity <RAW_1E8> --price <PRICE> --leverage 5 --offline --format base64
pq-wallet future-cancel --keystore pq.keystore --nonce <N> --order-id <ORDER_ID> --offline --format base64
pq-wallet future-add-margin --keystore pq.keystore --nonce <N> --position-id <POS_ID> --amount <RAW> --offline --format base64
pq-wallet future-remove-margin --keystore pq.keystore --nonce <N> --position-id <POS_ID> --amount <RAW> --offline --format base64

# Transfer, cross-chain withdraw, cancel, and manual deposit report
pq-wallet transfer --keystore pq.keystore --nonce <N> --to <0x_OR_pq1> --token FB --amount <RAW> --offline --format base64
pq-wallet withdraw --keystore pq.keystore --nonce <N> --chain eth --asset ETH.DAI --to <EXT_ADDR> --amount <RAW> --offline --format base64
pq-wallet frost-withdraw-cancel --keystore pq.keystore --nonce <N> --withdraw-id <WITHDRAW_ID> --offline --format base64
pq-wallet recharge-request --keystore pq.keystore --nonce <N> --chain btc \
  --native-tx-hash <64_HEX_LOWER> --native-vout 0 --native-script <SCRIPT_HEX> \
  --amount <RAW> --recharge-fee 1000000 --offline --format base64
pq-wallet recharge-request --keystore pq.keystore --nonce <N> --chain eth \
  --native-tx-hash <TX_HASH> --native-contract <ERC20_OR_EMPTY> \
  --vault-id 0 --deposit-event-index 0 --deposit-protocol 2 \
  --amount <RAW> --recharge-fee 1000000 --offline --format base64

# Scoped Session Key lifecycle (create, fund, withdraw, revoke)
pq-wallet session-create --keystore pq.keystore --chain-id 51025 --nonce <N> \
  --algo secp256k1 --pairs spot:FB_ETH.DAI,perp:BTC_ETH.DAI --max-leverage 5 \
  --expires-at <HEIGHT_PLUS_TTL> --funds FB:10000000,ETH.DAI:50000000000000000000 --offline --format base64
pq-wallet session-fund --keystore pq.keystore --chain-id 51025 --nonce <N> --session-id <32_HEX_ID> --funds ETH.DAI:10000000000000000000 --offline --format base64
pq-wallet session-withdraw --keystore pq.keystore --chain-id 51025 --nonce <N> --session-id <32_HEX_ID> --offline --format base64
pq-wallet session-revoke --keystore pq.keystore --chain-id 51025 --nonce <N> --session-id <32_HEX_ID> --offline --format base64

# Miner stake top-up (for already registered pq1 miners)
pq-wallet miner-add-stake --keystore pq.keystore --nonce <N> --amount <RAW_FB> --offline --format base64
```
