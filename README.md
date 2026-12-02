[简体中文](README.zh-CN.md) | **English**

# FrostBit DEX

FrostBit is a fully decentralized blockchain and on-chain trading system. It features decentralized order matching and custody of funds, with a design that supports large node networks and high transaction throughput. It includes spot and perpetual trading, FROST cross-chain vaults, an Explorer, and integration with MetaMask and OKX Wallet.

[Open Explorer](https://frostbit.io/) · [Docs Center](https://frostbit.io/#docs_center/docs-home) · [Download a release](https://github.com/commonstate-labs/frostbit/releases/latest)

## Run a node

[v1.0.0](https://github.com/commonstate-labs/frostbit/releases/tag/v1.0.0) provides a native Linux `amd64` bundle (`dex-v1.0.0-linux-amd64.zip`). For Docker quick start, obtain the image digest and runtime configuration separately from the target network.

### Native Linux node (verified workflow)

1. **Download and extract the release archive**

```bash
unzip dex-v1.0.0-linux-amd64.zip
# Or without unzip installed:
# python3 -m zipfile -e dex-v1.0.0-linux-amd64.zip .
cd dex
chmod +x dex explorer frost-ceremony miner-register node-key start-dex-node frostbit-node
```

2. **Install and validate the mainnet configuration**

This repository includes the frozen public FrostBit mainnet (`Chain ID 51025`) five-file configuration set under [`config/env/prod/`](config/env/prod/) (`config.json`, `genesis.json`, `frost_default.json`, `witness_default.json`, and `peers.json`).

If your extracted release bundle contains `CONFIGURATION_REQUIRED`, copy those five files from `config/env/prod/` into `./config/runtime/`, remove `CONFIGURATION_REQUIRED`, and run the offline preflight checks:

```bash
cp /path/to/frostbit/config/env/prod/{config.json,genesis.json,frost_default.json,witness_default.json,peers.json} ./config/runtime/
rm -f ./CONFIGURATION_REQUIRED
./dex --check-config --config-dir ./config/runtime
./dex --upgrade-info --config-dir ./config/runtime
```

3. **Prepare an encrypted node keystore**

Prepare a `0600` file containing a single 64-character hex private key (or generate a fresh one), import it into an encrypted Geth V3 keystore (minimum 12-byte passphrase), and verify the derived `0x` address:

```bash
# Optional: generate a fresh 64-hex key file with 0600 permissions
umask 077 && python3 -c 'import secrets; print(secrets.token_hex(32))' > miner.key

./node-key import --private-key-file miner.key --out miner.keystore
./node-key address --keystore miner.keystore
```

For non-interactive / service startup, pass the passphrase via a dedicated file descriptor (`--password-fd 3 3< passphrase.txt`), or start `./dex` directly with `--private-key-fd=3 3< miner.key`. Remove plaintext key files once your encrypted keystore is safely backed up.

4. **Start the node in `latejoin` mode and verify sync**

Allow inbound TCP and UDP on the node port configured in `config/runtime/config.json` (`BasePort`, e.g. `19000`; to listen on another port, also pass `--base-port=<PORT>`). Advertise a directly reachable public IPv4 endpoint, and run at most one public service peer per public IP:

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

5. **Restart an existing synced node**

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

The Linux bundle includes `explorer` and `explorer_web/dist/`. Connect MetaMask or OKX Wallet from the Explorer wallet menu. See the [Explorer Backend guide](https://frostbit.io/#docs_center/explorer-backend) and the [Wallet guide](https://frostbit.io/#docs_center/wallet-setup).

## Develop from source

Use Go 1.24 and Node.js 22. Run `bash scripts/verify-public.sh` from the source root to build and test. To create a separate development network, see `go run ./cmd/network-init --help`. See the [publication and deployment guide](https://github.com/commonstate-labs/frostbit/blob/main/deploy/PUBLICATION.md).

Except where stated otherwise, project source is licensed under [GPL-3.0-only](LICENSE). See [NOTICE](NOTICE) for component licenses.
