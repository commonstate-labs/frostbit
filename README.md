[简体中文](README.zh-CN.md) | **English**

# FrostBit DEX

FrostBit is a fully decentralized blockchain and on-chain trading system. It features decentralized order matching and custody of funds, with a design that supports large node networks and high transaction throughput. It includes spot and perpetual trading, FROST cross-chain vaults, an Explorer, and integration with MetaMask and OKX Wallet.

[Open Explorer](https://frostbit.io/) · [Docs Center](https://frostbit.io/#docs_center/docs-home) · [Whitepaper Video](https://www.youtube.com/watch?v=mDWFXoIRVmU) · [Download a release](https://github.com/commonstate-labs/frostbit/releases/latest)

## Run a node & mine

[v1.1.1](https://github.com/commonstate-labs/frostbit/releases/tag/v1.1.1) provides a native Linux `amd64` bundle (`dex-v1.1.1-linux-amd64.zip`) with the frozen mainnet (`Chain ID 51025`) runtime config pre-bundled, plus a standalone `dex-node-v1.1.1-linux-amd64` binary for in-place upgrades and the `pq-wallet` CLI for native post-quantum (`pq1...` / `ML-DSA-65`) accounts. This release activates the v1.1 protocol bundle on mainnet at height `H = 200,000`: native `pq1...` post-quantum addresses (preserving existing `0x` compatibility), restricted Session Key escrow sub-accounts (`session:<32-hex>`), a batched multi-source price oracle and governance-gated perpetual markets (`ETH.DAI` Quanto settlement, 33 `ACTIVE` markets / 192 keyless public sources, per-block settlement, scheduled-closed pause with Yahoo fallback, and multi-position isolated margin with FIFO closing and a 100-position cap), and real-time FB buyback-and-burn. Starting at mainnet height `H = 245,000`, `v1.1.1` switches block rewards (base reward + distributable runtime fees) and slashing dividends from `50%/50%` to **`10%` proposer / `90%` shared equally by other active miners** (with rounding remainder to the proposer), adds `miner-register add-stake`, the Explorer deposit status page (`/bridge/deposit`), global miner distribution map, and consensus/P2P/oracle reliability fixes. **Existing `v1.1.0` nodes must upgrade to `v1.1.1` before height `245,000`** (also replace `miner-register` from the bundle); earlier scheduled mainnet milestones remain at `H = 100,000` (EVM/TVM V4 vault activation), `H = 103,680` (Epoch 6 churn quota `2 -> 4` and BLS12-381 Phase A), and `H = 120,000` (BLS12-381 consensus/CertChain V4 cutover). For Docker quick start, obtain the image digest separately from the target network.

### Requirements

- **Minimum host**: 4 vCPU, 8 GB RAM, **200 GB SSD (SSD is mandatory — do not use HDD)**, Linux `x86_64` (Ubuntu 24.04 LTS recommended), and a reachable public IPv4 with `19000/TCP` and `19000/UDP` open.
- **Recommended (high load / long-term)**: 10 cores, 64 GB RAM, ≥ 1.5 TB NVMe SSD, ≥ 100 Mbps public bandwidth ([Hardware & Capacity guide](https://frostbit.io/#docs_center/node-mining-hardware)).
- **Stake to mine**: **32 FB minimum** plus a small fee buffer (e.g., ≥ 32.1 FB) on your node hot address. You can acquire FB on [frostbit.io](https://frostbit.io/) by connecting MetaMask or OKX Wallet, bridging assets (with optional auto-buy FB on deposit) or buying FB on the spot orderbook, and transferring it to your node address.

### Native Linux node (verified workflow)

1. **Download and extract the release archive**

```bash
curl -fLO https://github.com/commonstate-labs/frostbit/releases/download/v1.1.1/dex-v1.1.1-linux-amd64.zip
unzip dex-v1.1.1-linux-amd64.zip
# Or without unzip installed:
# python3 -m zipfile -e dex-v1.1.1-linux-amd64.zip .
cd dex
chmod +x dex explorer frost-ceremony miner-register node-key pq-wallet start-dex-node frostbit-node
```

2. **Validate the mainnet configuration (`Chain ID 51025`)**

`dex-v1.1.1-linux-amd64.zip` already includes the frozen public FrostBit mainnet (`Chain ID 51025`) five-file configuration under `./config/runtime/` (`config.json`, `genesis.json`, `frost_default.json`, `witness_default.json`, and `peers.json`). Create `./logs` and run the offline preflight checks (if you are starting from a template bundle without bundled config, copy the five files from [`config/env/prod/`](config/env/prod/) into `./config/runtime/` and remove `CONFIGURATION_REQUIRED` first):

```bash
mkdir -p ./logs
./dex --check-config --config-dir ./config/runtime
./dex --upgrade-info --config-dir ./config/runtime
```

3. **Prepare an encrypted node keystore**

Prepare a `0600` file containing a single 64-character hex private key (or generate a fresh one), import it into an encrypted Geth V3 keystore (minimum 12-byte passphrase), and record the derived `0x` node address:

```bash
# Optional: generate a fresh 64-hex key file with 0600 permissions
umask 077 && python3 -c 'import secrets; print(secrets.token_hex(32))' > miner.key

./node-key import --private-key-file miner.key --out miner.keystore
./node-key address --keystore miner.keystore
```

For non-interactive / service startup, pass the passphrase via a dedicated file descriptor (`--password-fd 3 3< passphrase.txt`), or start `./dex` directly with `--private-key-fd=3 3< miner.key`. Remove plaintext key files once your encrypted keystore is safely backed up.

4. **Start the node in `latejoin` mode and verify sync**

Allow inbound TCP and UDP on the node port configured in `config/runtime/config.json` (`BasePort`, e.g. `19000`; to listen on another port, also pass `--base-port=<PORT>`). Advertise a directly reachable public IPv4 endpoint, and run at most one public service peer per public IP.

> **`v1.1.1` fresh-sync workaround (Linux hosts, required until the next bootstrap patch):** Three historical genesis endpoints in the signed `config/runtime/peers.json` (`52.128.238.74:19000`, `84.32.49.226:19000`, and `52.128.238.102:19000`) have migrated on-chain to `119.42.150.2:19000`, `78.17.93.160:19000`, and `82.158.200.171:19000`. **Do not edit `peers.json`** (it is bound to the signed genesis manifest and height-0 state root). On a fresh Linux `latejoin` start from height `0`, add these temporary outbound NAT redirects before starting `./dex` so initial discovery can reach ≥ 3 live genesis validators (all chain signatures, `CertChain`, and state roots remain fully verified):
>
> ```bash
> sudo iptables -t nat -A OUTPUT -p tcp -d 52.128.238.74 --dport 19000 -j DNAT --to-destination 119.42.150.2:19000
> sudo iptables -t nat -A OUTPUT -p udp -d 52.128.238.74 --dport 19000 -j DNAT --to-destination 119.42.150.2:19000
> sudo iptables -t nat -A OUTPUT -p tcp -d 84.32.49.226 --dport 19000 -j DNAT --to-destination 78.17.93.160:19000
> sudo iptables -t nat -A OUTPUT -p udp -d 84.32.49.226 --dport 19000 -j DNAT --to-destination 78.17.93.160:19000
> sudo iptables -t nat -A OUTPUT -p tcp -d 52.128.238.102 --dport 19000 -j DNAT --to-destination 82.158.200.171:19000
> sudo iptables -t nat -A OUTPUT -p udp -d 52.128.238.102 --dport 19000 -j DNAT --to-destination 82.158.200.171:19000
> ```
>
> Once your node has caught up to the network tip (check `LastAccepted` in `./logs/node.log`), its local StateDB already has the live endpoints and you can remove those 6 rules by replacing `-A` with `-D` (note: check current live endpoints anytime via `https://frostbit.io/api/nodes`).

```bash
DEX_LOG_FILE=./logs/node.log \
./dex \
  --env=prod \
  --config-dir=./config/runtime \
  --peers=./config/runtime/peers.json \
  --data-dir=./data \
  --bootstrap-mode=latejoin \
  --resume=false \
  --listen-addr=0.0.0.0:19000 \
  --advertise-addr=<PUBLIC_IPV4>:19000 \
  --keystore=./miner.keystore \
  --no-simulator \
  --auto-register-witness=false
```

- For non-interactive keystore unlock, append `--keystore-password-fd=3 3< passphrase.txt` (or replace `--keystore` with `--private-key-fd=3 3< miner.key`).
- Confirm local health with `curl -sk https://127.0.0.1:19000/status`, and check `./logs/node.log` for `StateDB checkpoint sync complete` followed by `LastAccepted` advancing in lockstep with the network tip.

5. **Stake 32 FB and register as a validator (once synced)**

Send at least **32.1 FB** (32 FB stake + fee buffer) to your node hot address printed in Step 3. While `./dex` is running and synced, open a second terminal in `./dex` — the running node automatically creates `./data/miner-cli.json` with your local RPC endpoint, chain ID, keystore path, and advertised endpoint:

```bash
# Submit the 32 FB miner registration tx (prompts for your keystore passphrase)
# Use an independent long-lived 0x address for --reward-address (or omit to pay the hot address)
./miner-register register \
  --config ./data/miner-cli.json \
  --reward-address <FIXED_0X_REWARD_ADDRESS>

# Verify the finalized receipt and live mining status (read-only, no key needed)
./miner-register status --config ./data/miner-cli.json --tx-id <TX_ID>
./miner-register status --config ./data/miner-cli.json --watch
```

- Default stake is `--amount 3200000000` (`32 FB`). If your node uses a raw key FD instead of `--keystore`, pass `--private-key-fd=3 3< miner.key`.
- A newly registered validator starts in **Probation** and transitions to **Active** automatically once protocol conditions are met — keep the node synced and `19000/TCP+UDP` publicly reachable.
- Already registered nodes never need to register again after restart. To exit voluntarily later, run `./miner-register exit --config ./data/miner-cli.json`.

6. **Restart an existing synced node**

After stopping cleanly (`SIGTERM`), restart with `--resume=true` while keeping the same `--data-dir` and `--keystore`:

```bash
DEX_LOG_FILE=./logs/node.log \
./dex \
  --env=prod \
  --config-dir=./config/runtime \
  --peers=./config/runtime/peers.json \
  --data-dir=./data \
  --bootstrap-mode=latejoin \
  --resume=true \
  --listen-addr=0.0.0.0:19000 \
  --advertise-addr=<PUBLIC_IPV4>:19000 \
  --keystore=./miner.keystore \
  --no-simulator \
  --auto-register-witness=false
```

| Common flags | Purpose |
| --- | --- |
| `--bootstrap-mode=latejoin`, `--resume=false\|true` | Join an existing network on first boot (`false`), or reuse persisted finalized data on subsequent restarts (`true`). |
| `--base-port`, `--listen-addr`, `--advertise-addr` | Set the node port (must match `--listen-addr` when overriding `config.json`), bind address, and public endpoint advertised to peers. |
| `--keystore`, `--keystore-password-fd`, `--private-key-fd` | Unlock an encrypted Geth V3 keystore interactively or via inherited FD, or supply the raw key via inherited FD. |
| `--keystore-import-from`, `--delete-keystore-import-source` | Import an existing key file on first boot and optionally delete the plaintext source after startup verification. |
| `--auto-update` | Enabled by default to check for compatible official releases. Set `--auto-update=false` to disable automatic update checks. |

[Miner Keystore and Manual Unlock](https://frostbit.io/#docs_center/node-mining-keystore) · [Upgrades, Backup, and Recovery](https://frostbit.io/#docs_center/node-mining-maintenance) · [Auto-update flags](https://github.com/commonstate-labs/frostbit/blob/main/deploy/updater/README.md)

### Docker quick start

On Linux, prepare Docker, the release bundle's `frostbit-node` script, the published `image:version@sha256:digest`, and the five public mainnet configuration files (included in this repository under [`config/env/prod/`](config/env/prod/): `config.json`, `genesis.json`, `frost_default.json`, `witness_default.json`, and `peers.json`). Store the 64-character hex miner key in a separate file and choose a separate, fixed `0x` reward address. Once the image and configuration are available, set the variables below and run one command from the extracted release directory to start syncing.

```bash
sudo ./frostbit-node up \
  --image "$IMAGE" \
  --network-dir "$NETWORK_DIR" \
  --private-key-file "$MINER_KEY_FILE" \
  --reward-address "$REWARD_ADDRESS" \
  --explorer-url "$EXPLORER_URL"
```

Allow inbound TCP and UDP on the node port. On a host behind NAT or with multiple public IPs, set the reachable public endpoint with `--advertise-endpoint`. When FROST is enabled, add `--frost-wrap-key-file` and keep the original wrap key for existing nodes.

After syncing, verify the block ID at a common height and confirm public TCP and UDP reachability before registering for the first time. The current default minimum total stake is 32 FB. You also need enough balance for the transaction fee.

```bash
sudo ./frostbit-node register --confirm-ready
```

[See the quick deployment and registration checks](https://frostbit.io/#docs_center/node-mining-deploy-join)

## Explorer and wallet

The Linux bundle includes `explorer`, `explorer_web/dist/`, and the standalone `pq-wallet` CLI. Connect MetaMask or OKX Wallet from the Explorer wallet menu (Session Keys stay in browser `sessionStorage`; Explorer provides read-only views for `pq1...` addresses without browser PQ key custody). Use `./pq-wallet` to manage `ML-DSA-65` (`pq1...`) accounts locally; when registering a `pq1...` miner, pass `--secp-key-file` (or `--secp-key-hex`) so the companion `secp256k1` transport key is preserved. See the [Explorer Backend guide](https://frostbit.io/#docs_center/explorer-backend) and the [Wallet guide](https://frostbit.io/#docs_center/wallet-setup).

## AI Agent Skills

Ready-to-use `SKILL.md` guides live under [`skills/`](skills/) for Antigravity, Claude Code, Codex, and other `SKILL.md`-compatible agents:

- [`skills/frostbit-node-ops/SKILL.md`](skills/frostbit-node-ops/SKILL.md) — `v1.1.1+` download/verify, encrypted `node-key` keystore, `latejoin` setup, `miner-register` (`register`, `add-stake`, `exit`, `gov-*`), and public health APIs.
- [`skills/frostbit-agent-trading/SKILL.md`](skills/frostbit-agent-trading/SKILL.md) — public read-only market/oracle/buyback/bridge APIs, least-privilege escrowed Session Keys (`session:<32-hex>`), and `pq-wallet` (`pq1...` / `ML-DSA-65`) workflows.

## Develop from source

Use Go 1.27.5 and Node.js 22. Run `bash scripts/verify-public.sh` from the source root to build and test. To create a separate development network, see `go run ./cmd/network-init --help`. See the [publication and deployment guide](https://github.com/commonstate-labs/frostbit/blob/main/deploy/PUBLICATION.md).

Except where stated otherwise, project source is licensed under [GPL-3.0-only](LICENSE). See [NOTICE](NOTICE) for component licenses.
