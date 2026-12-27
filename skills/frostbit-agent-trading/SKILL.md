---
name: frostbit-agent-trading
description: >-
  Interact with FrostBit DEX (Mainnet Chain ID 51025) as an AI trading or analytics
  agent: query spot/perpetual markets, orderbooks, oracles, buyback-burn, and bridge
  status via public read-only Explorer APIs, manage ML-DSA-65 (pq1...) accounts via
  pq-wallet, and trade autonomously with least-privilege escrowed Session Keys
  (session:<32-hex>). Use when building trading bots, market monitors, portfolio
  readers, or PQ wallet workflows on FrostBit.
---

# FrostBit Agent Trading & Read-Only Data

Use this skill to read live FrostBit mainnet (`Chain ID 51025`) data and execute autonomous trades safely using **escrowed Session Keys** instead of exposing a main account's private key.

## Hard Safety Rules

- **Never** ask for, store, print, or transmit a user's main account private key (`0x` secp256k1 or `pq1` ML-DSA-65 seed) or keystore passphrase.
- Prefer **read-only APIs** whenever writes are not needed.
- For automated trading agents, **always use a scoped Session Key (`session:<32-hex>`)** funded with an explicit escrow budget, restricted `allowed_pairs`, bounded `max_leverage`, and short `expires_at_height` (mainnet max TTL: `120960` blocks).
- Before broadcasting any live order, margin change, transfer, or withdrawal, double-check `Chain ID 51025`, canonical market direction, raw integer units, limit price / `--max-slippage-bps`, and current oracle/orderbook state.
- For `pq-wallet`, pass passphrases via the `PQ_WALLET_PASSPHRASE` environment variable rather than `--passphrase` argv in shared shells.

## Core Identifiers & Units

- **Chain ID**: `51025`
- **Public API base**: `https://frostbit.io/api`
- **Canonical Asset IDs** (fixed system & settlement slots):
  - `FB`: `0x0000000000000000000000000000000000000000000000000000000000000001`
  - `ETH`: `0x0000000000000000000000000000000000000000000000000000000000000002`
  - `BTC`: `0x0000000000000000000000000000000000000000000000000000000000000003`
  - `BNB`: `0x0000000000000000000000000000000000000000000000000000000000000004`
  - `TRX`: `0x0000000000000000000000000000000000000000000000000000000000000005`
  - `BASE`: `0x0000000000000000000000000000000000000000000000000000000000000006`
  - `ARB`: `0x0000000000000000000000000000000000000000000000000000000000000007`
  - `ETH.DAI` (perpetual Quanto settlement, `1 DAI = 1 USD`): `0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f`
- **Market orientation**: Pairs use semantic order `base_quote`. Always query `/api/market/orientation` or `/api/tradingpairs` before quoting or signing; never invert assets client-side.
- **Pair prefixes in `pq-wallet`**: Use explicit `spot:<BASE>_<QUOTE>` or `perp:<SYMBOL_ETH.DAI>` for overlapping symbols (`ARB`, `BNB`, `BTC`, `ETH`).
- **Default runtime fee**: `1000` raw FB (verify current `min_runtime_fee_raw` via `GET /api/gov/params`).

## 1. Public Read-Only APIs (`https://frostbit.io/api`)

### Chain, Accounts & Assets
- `GET /api/summary`, `GET /api/recentblocks`, `GET /api/recenttxs`
- `GET /api/block`, `GET /api/tx`, `GET /api/address`, `GET /api/txhistory`, `GET /api/user/activity`
- `GET /api/tokens`, `GET /api/token`, `GET /api/tokenregistry`, `GET /api/token/holders`, `GET /api/token/transactions`

### Spot & Perpetual Markets
- `GET /api/tradingpairs`, `GET /api/market/orientation`
- `GET /api/spot/markets/hot`, `GET /api/spot/markets/search`
- `GET /api/trades`, `GET /api/klines`, `GET /api/myorders`
- `GET /api/future/markets/hot`, `GET /api/future/markets/search`, `GET /api/future/market`
- `GET /api/future/orderbook`, `GET /api/future/trades`, `GET /api/future/klines`
- `GET /api/future/myorders`, `GET /api/future/positions`

### Oracles, Buyback-Burn, Governance & Cross-Chain
- `GET /api/oracle/markets`, `GET /api/oracle/feeds`, `GET /api/oracle/feed-history?feed_id=<ID>&limit=<N>`, `GET /api/oracle/module?module_id=<ID>`
- `GET /api/buyback/summary`, `GET /api/buyback/history?limit=<N>`
- `GET /api/gov/params`, `GET /api/gov/proposals`, `GET /api/gov/proposal?id=<ID>`
- `GET /api/frost/withdraw/availability`, `GET /api/frost/withdraw/queue`, `GET /api/frost/withdraw/detail`, `GET /api/frost/vault/list`, `GET /api/witness/config`, `GET /api/witness/requests`
- `GET /api/referral/info`, `GET /api/referral/rebates`
- `GET /api/campaigns`, `GET /api/campaigns/leaderboard`, `GET /api/campaigns/address`

## 2. Scoped Session Keys (`session:<32-hex>`) — Recommended for AI Trading

FrostBit v1.1 enforces Session Keys at the consensus/VM layer with isolated escrow sub-accounts:
- **Strict 5-kind allowlist**: `order`, `future_order`, `future_order_cancel`, `future_add_margin`, `future_remove_margin`. Transfers, withdrawals, governance, and stake operations are rejected.
- **No implicit drain**: Trades can spend only funds explicitly deposited into `session:<32-hex>`. External transfers into a session address are blocked.
- **Protocol caps**: `MaxSessionsPerOwner = 16`, `MaxSessionAllowedPairs = 32`, `MaxSessionFundsPerTx = 16`, `MaxSessionTTLBlocks = 120960`.
- **Safe wind-down**: On revoke or expiry, open perpetual positions move the session to `CLOSING` — the Session Key is immediately invalidated, while the owner account can top up margin or close positions until remaining balances sweep back.
- **Algorithms**: `secp256k1` (`SIGN_ALGO_ECDSA_SECP256K1_DEX`) or `mldsa65` (`SIGN_ALGO_ML_DSA_65`).

### Query Session State
- `GET https://frostbit.io/api/session/list?owner=<0x_or_pq1_address>`
- `GET https://frostbit.io/api/session/get?id=<32_hex_session_id>`

### Submit a Session-Signed Transaction
`POST https://frostbit.io/api/session/submittx` with JSON body:
```json
{
  "tx": "<base64-encoded canonical AnyTx protobuf signed by the Session Key>",
  "node": "<optional allowlisted node>"
}
```
The relay accepts only transactions whose `base.from_address` is a canonical `session:<32-hex>` and whose kind is in the 5-kind allowlist.

### Manage Sessions from a `pq1...` Account (`pq-wallet`)
```bash
# 1. Create & fund a restricted Session Key (omit --session-pubkey to auto-generate)
pq-wallet session-create \
  --keystore pq.keystore \
  --chain-id 51025 \
  --nonce <N> \
  --algo secp256k1 \
  --pairs spot:FB_ETH.DAI,perp:BTC_ETH.DAI \
  --max-leverage 5 \
  --expires-at <CURRENT_HEIGHT_PLUS_TTL> \
  --funds FB:10000000,ETH.DAI:50000000000000000000 \
  --rpc <NODE_RPC_URL>

# 2. Top up escrow funds
pq-wallet session-fund \
  --keystore pq.keystore --chain-id 51025 --nonce <N> \
  --session-id <32_HEX_ID> \
  --funds ETH.DAI:10000000000000000000 \
  --rpc <NODE_RPC_URL>

# 3. Withdraw idle funds (omit --funds to withdraw all idle balance)
pq-wallet session-withdraw \
  --keystore pq.keystore --chain-id 51025 --nonce <N> \
  --session-id <32_HEX_ID> \
  --rpc <NODE_RPC_URL>

# 4. Immediately revoke the Session Key
pq-wallet session-revoke \
  --keystore pq.keystore --chain-id 51025 --nonce <N> \
  --session-id <32_HEX_ID> \
  --rpc <NODE_RPC_URL>
```
Check decimals of each asset via `GET /api/tokens` or `GET /api/token` before converting human-readable amounts to raw integers (`FB` is 8 decimals; bridged ERC-20 tokens follow their contract decimals).

## 3. Native Post-Quantum Wallet (`pq-wallet`, `ML-DSA-65` / `pq1...`)

Download `pq-wallet` from `https://github.com/commonstate-labs/frostbit/releases/tag/v1.1.1`. All tx subcommands support `--rpc <NODE_RPC_URL>` (broadcasts protobuf to `/tx`) or `--offline --format json|hex|base64`.

```bash
# Create an Argon2id + AES-256-GCM encrypted keystore (0600) & view address
pq-wallet keygen
pq-wallet address --keystore pq.keystore

# Check balances via node RPC (/getaccountbalances)
pq-wallet balance --rpc <NODE_RPC_URL> --address <pq1...>

# Spot limit/market order (--op add | remove)
pq-wallet order --keystore pq.keystore --nonce <N> --op add \
  --base FB --quote ETH.DAI --side buy --amount <RAW> --price <PRICE> \
  --max-slippage-bps 100 --rpc <NODE_RPC_URL>

# Perpetual open/close, cancel, and margin adjustment
pq-wallet future-order --keystore pq.keystore --nonce <N> \
  --pair perp:BTC_ETH.DAI --side buy --quantity <RAW_1E8> --price <PRICE> \
  --leverage 5 --rpc <NODE_RPC_URL>
pq-wallet future-cancel --keystore pq.keystore --nonce <N> --order-id <ORDER_ID> --rpc <NODE_RPC_URL>
pq-wallet future-add-margin --keystore pq.keystore --nonce <N> --position-id <POS_ID> --amount <RAW> --rpc <NODE_RPC_URL>
pq-wallet future-remove-margin --keystore pq.keystore --nonce <N> --position-id <POS_ID> --amount <RAW> --rpc <NODE_RPC_URL>

# Transfer & cross-chain FROST withdrawal (btc | eth | bnb | base | arb | trx)
pq-wallet transfer --keystore pq.keystore --nonce <N> --to <0x_OR_pq1> --token FB --amount <RAW> --rpc <NODE_RPC_URL>
pq-wallet withdraw --keystore pq.keystore --nonce <N> --chain eth --asset ETH.DAI --to <EXT_ADDR> --amount <RAW> --rpc <NODE_RPC_URL>
```

For `0x` accounts (MetaMask / OKX Wallet), connect via `https://frostbit.io/` where Session Keys are held strictly in browser `sessionStorage` and `POST /api/wallet/submittx` relays EIP-712 / native signed payloads. Always query `GET /api/wallet/nonce` and `GET /api/wallet/receipt` before retrying any transaction.
