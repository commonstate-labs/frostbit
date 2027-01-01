---
name: frostbit-node-ops
description: >-
  Operate, upgrade, inspect, and govern a FrostBit DEX node (Mainnet Chain ID 51025)
  using the official release binaries, encrypted keystores, miner-register CLI, and
  public read-only Explorer APIs. Use when deploying a latejoin node, upgrading to
  v1.1.1+, registering or adding stake as a miner, checking node/network health, or
  querying/voting on PoS governance proposals.
---

# FrostBit Node & Miner Operations

Use this skill for all FrostBit mainnet (`Chain ID 51025`) node setup, upgrades, miner lifecycle, and PoS governance tasks.

Discovery endpoints on `https://frostbit.io`:
- `https://frostbit.io/llms.txt` and `https://frostbit.io/llms-full.txt`
- `https://frostbit.io/.well-known/skills/index.json`
- `https://frostbit.io/openapi.json`
- `https://frostbit.io/docs/agent-api/` (ZH: `https://frostbit.io/zh/docs/agent-api/`)

## Hard Safety Rules

- **Never** ask for, read, print, log, upload, or pass plaintext private keys, mnemonics, or keystore passphrases in argv, environment logs, chat output, or repo files.
- Always pass passphrases and raw keys via interactive TTY or inherited file descriptors (`--password-fd >= 3`, `--private-key-fd >= 3`, `--keystore-password-fd >= 3`).
- Always verify `Chain ID 51025` and check binary SHA256 against the official release manifest before starting or replacing a node.
- Before submitting any state-changing miner transaction (`register`, `add-stake`, `exit`, `gov-propose`, `gov-vote`), print the exact public address, amount in raw units (`1 FB = 100000000 raw`), fee, endpoint, and target proposal/parameters and confirm with the human operator.
- Public Explorer (`https://frostbit.io/api/...`) is strictly read-only for monitoring; never send operator credentials to external endpoints.

## Key Network Facts

- **Chain ID**: `51025` (`FB` base unit: `10^8` raw; minimum miner stake: `32 FB = 3200000000 raw`)
- **Official repo & releases**: `https://github.com/commonstate-labs/frostbit/releases`
- **Explorer & docs**: `https://frostbit.io/` · `https://frostbit.io/docs/`
- **Active release (`v1.1.1`)**: Required before mainnet height **`H = 245,000`**, where block rewards (base reward + distributable runtime fees) and slashing dividends switch from `50%/50%` to **`10%` proposer / `90%` shared equally by other active miners** (rounding remainder to proposer). Earlier milestones: `H = 100,000` (EVM/TVM V4 vaults), `H = 103,680` (churn quota `2 -> 4`, BLS12-381 Phase A), `H = 120,000` (BLS12-381 cutover), `H = 200,000` (v1.1 PQ/Session/Oracle/Buyback).
- **Hardware floor**: 4 vCPU, 8 GB RAM, **200 GB SSD (mandatory; do not use HDD)**, Linux `x86_64`, reachable public IPv4 (e.g. `203.0.113.10`) with `19000/TCP` and `19000/UDP` open.

## 1. Download, Verify & Preflight

```bash
# Latest official Linux amd64 bundle (includes frozen 5-file config under ./config/runtime/)
curl -fLO https://github.com/commonstate-labs/frostbit/releases/download/v1.1.1/dex-v1.1.1-linux-amd64.zip
curl -fLO https://github.com/commonstate-labs/frostbit/releases/download/v1.1.1/dex-update-linux-amd64.json
unzip dex-v1.1.1-linux-amd64.zip
cd dex
chmod +x dex explorer frost-ceremony miner-register node-key pq-wallet start-dex-node frostbit-node

# For in-place node upgrades, verify standalone dex-node SHA256 against dex-update-linux-amd64.json:
curl -fLO https://github.com/commonstate-labs/frostbit/releases/download/v1.1.1/dex-node-v1.1.1-linux-amd64
sha256sum dex-node-v1.1.1-linux-amd64

# Offline preflight checks
mkdir -p ./logs
./dex --check-config --config-dir ./config/runtime
./dex --upgrade-info --config-dir ./config/runtime
```

## 2. Encrypted Node Keystore (`node-key`)

```bash
# Import an existing 0600 64-hex private key file into an encrypted Geth V3 keystore (min 12-byte passphrase)
./node-key import --private-key-file <0600-key-file> --out miner.keystore

# Inspect metadata without decrypting
./node-key inspect --keystore miner.keystore

# Derive the canonical 0x DEX address (interactive or --password-fd 3)
./node-key address --keystore miner.keystore
```

Remove plaintext key files only after verifying the encrypted keystore and backing it up safely.

## 3. Run / Restart a `latejoin` Node

- First join: `--bootstrap-mode=latejoin --resume=false`
- **Important (`v1.1.1` fresh Linux sync from height `0`)**: Three historical endpoints in the signed `config/runtime/peers.json` (`52.128.238.74:19000`, `84.32.49.226:19000`, `52.128.238.102:19000`) migrated on-chain to `119.42.150.2:19000`, `78.17.93.160:19000`, and `82.158.200.171:19000`. Do **not** edit `peers.json`. Before first boot on Linux, add temporary outbound DNAT rules so initial sync reaches ≥ 3 live validators (all cryptographic proofs and `CertChain` checks remain enforced), then remove them (`-D`) once caught up to the network tip:
  ```bash
  sudo iptables -t nat -A OUTPUT -p tcp -d 52.128.238.74 --dport 19000 -j DNAT --to-destination 119.42.150.2:19000
  sudo iptables -t nat -A OUTPUT -p udp -d 52.128.238.74 --dport 19000 -j DNAT --to-destination 119.42.150.2:19000
  sudo iptables -t nat -A OUTPUT -p tcp -d 84.32.49.226 --dport 19000 -j DNAT --to-destination 78.17.93.160:19000
  sudo iptables -t nat -A OUTPUT -p udp -d 84.32.49.226 --dport 19000 -j DNAT --to-destination 78.17.93.160:19000
  sudo iptables -t nat -A OUTPUT -p tcp -d 52.128.238.102 --dport 19000 -j DNAT --to-destination 82.158.200.171:19000
  sudo iptables -t nat -A OUTPUT -p udp -d 52.128.238.102 --dport 19000 -j DNAT --to-destination 82.158.200.171:19000
  ```
- Subsequent restarts: `--bootstrap-mode=latejoin --resume=true`
- Key options: `--base-port`, `--listen-addr`, `--advertise-addr`, `--keystore`, `--keystore-password-fd`, `--private-key-fd`, `--auto-update=true|false`
- Note: When using `dex-node-v1.1.1-linux-amd64` with `--resume=true`, back up the previous binary first and keep existing `config/runtime/` and data directory intact.
- Docker alternative: run `./frostbit-node up` and `./frostbit-node register --confirm-ready` with a pinned `image:version@sha256:digest` (see repo `README.md`).

## 4. Miner Lifecycle (`miner-register`)

Run from the node data directory (reads `miner-cli.json` or `DEX_MINER_CONFIG`), or pass `--config <path>`.

```bash
# Read-only status (add --json for machine-readable output)
./miner-register status --json

# First-time registration (default --amount is 3200000000 = 32 FB; --fee default 1000 raw)
./miner-register register \
  --keystore miner.keystore \
  --endpoint <PUBLIC_IP>:<PORT> \
  --amount 3200000000 \
  --reward-address <0x_REWARD_ADDRESS>

# Top up stake for an existing active/probation 0x miner (positive raw FB integer)
./miner-register add-stake \
  --keystore miner.keystore \
  --amount <RAW_FB_TO_ADD> \
  --fee 1000 \
  --json

# Update public endpoint (requires --expected-current-endpoint)
./miner-register --update-endpoint \
  --keystore miner.keystore \
  --expected-current-endpoint <OLD_HOST:PORT> \
  --endpoint <NEW_HOST:PORT>

# Bind BLS12-381 consensus key & PoP while keeping current endpoint
./miner-register register-bls12381 --keystore miner.keystore

# Voluntary exit (check local receipt confirmation before removing data/keys)
./miner-register exit --keystore miner.keystore --json

# Inspect config helpers
./miner-register --print-chain-id --config-dir ./config/runtime
./miner-register --print-node-port --config-dir ./config/runtime
./miner-register --print-frost-enabled --config-dir ./config/runtime
```

If a transaction submission returns an unresolved status, re-run with `--resubmit-unresolved` (and the recorded `--state-file`) rather than signing a new nonce blindly.

For `pq1...` (`ML-DSA-65`) miners, use `pq-wallet miner-register`, `pq-wallet miner-add-stake`, and `pq-wallet miner-exit` (keep the companion `secp256k1` transport key backed up). When relaying without your own node, pass `--offline --format base64` and `POST` to `https://frostbit.io/api/wallet/submittx`.

## 5. On-Chain PoS Governance (`miner-register` or Explorer API)

```bash
# Query current effective parameters & proposals (read-only)
./miner-register gov-params --json
./miner-register gov-proposals --status open --limit 20 --json
./miner-register gov-proposal --id <PROPOSAL_ID> --include-votes --json

# Submit a parameter proposal (--set is repeatable; validate bounds against gov-params first)
./miner-register gov-propose \
  --keystore miner.keystore \
  --title "<TITLE>" \
  --description "<DESCRIPTION>" \
  --set <param_key>=<uint64_value>

# Vote on an open proposal (yes | no)
./miner-register gov-vote --keystore miner.keystore --id <PROPOSAL_ID> --vote yes
```

Public read-only equivalents:
- `GET https://frostbit.io/api/gov/params`
- `GET https://frostbit.io/api/gov/proposals?status=open&limit=20&after=0`
- `GET https://frostbit.io/api/gov/proposal?id=<PROPOSAL_ID>`

## 6. Public Health & Monitoring APIs (`https://frostbit.io`)

- `GET /api/summary` — chain height and network overview
- `GET /api/nodes` — connected node snapshot
- `GET /api/miner/list` — registered miners, stake, endpoints, and reported `dex_version` (prober cache refreshes every 3–5 min)
- `GET /api/miner/status` — miner lifecycle status
- `GET /api/miner/distribution` — geographic distribution summary
- `GET /api/miner/earnings` — miner earnings read model
- `GET /api/frost/withdraw/availability` — `current_height` and per-chain vault status (`arb`, `base`, `bnb`, `btc`, `eth`, `trx`)
- `GET /api/cert/summary` — checkpoint certificate summary
- `GET /api/block?height=<H>` (or `?hash=<HASH>`) · `GET /api/tx?tx_id=<TX_ID>`
- **`POST`-only JSON endpoints** (`GET` returns `405`; always check `!resp.error` even on HTTP `200`):
  - `POST /api/recentblocks` — `{ "node": "auto", "count": 20 }`
  - `POST /api/recenttxs` — `{ "node": "auto", "tx_type": "all", "count": 50 }`
  - `POST /api/address` — `{ "node": "auto", "address": "<0x_or_pq1_or_session>" }`

## 7. Quick Checks When Debugging

- Miner shows `dev` version in Explorer: confirm the binary was built with release ldflags (`version=v1.1.1`) or replace with the official `dex-node-v1.1.1-linux-amd64` asset; wait 3–5 minutes for the Explorer version prober cache to refresh.
- Before any protocol activation height (e.g., `H = 245,000`), verify `current_height` leaves safe rolling headroom and confirm every validator upgraded cleanly and advances finalized height.
- For trading, cross-chain deposits/withdrawals, Session Keys, and `pq-wallet` workflows, load `frostbit-agent-trading`.
