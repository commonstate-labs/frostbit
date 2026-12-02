**简体中文** | [English](README.md)

# FrostBit DEX

FrostBit 是一个完全去中心化的区块链与链上交易系统，特点是撮合系统的去中心化和托管资金的去中心化，以及大规模节点和高性能tps设计。系统提供现货、永续合约、FROST 跨链金库、Explorer 及 MetaMask、OKX 钱包接入。

[打开 Explorer](https://frostbit.io/) · [文档中心](https://frostbit.io/#docs_center/docs-home) · [下载正式发布](https://github.com/commonstate-labs/frostbit/releases/latest)

## 启动节点

[v1.0.0](https://github.com/commonstate-labs/frostbit/releases/tag/v1.0.0) 提供 Linux `amd64` 原生发布包（`dex-v1.0.0-linux-amd64.zip`）。Docker 快速部署需另外取得目标网络的镜像摘要和运行配置。

### Linux 原生节点（实测流程）

1. **下载并解压发布包**

```bash
unzip dex-v1.0.0-linux-amd64.zip
# 若系统未安装 unzip，可直接用 python3 解压：
# python3 -m zipfile -e dex-v1.0.0-linux-amd64.zip .
cd dex
chmod +x dex explorer frost-ceremony miner-register node-key start-dex-node frostbit-node
```

2. **放入主网公开配置并做离线预检**

本仓库 [`config/env/prod/`](config/env/prod/) 目录已直接包含冻结后的 FrostBit 主网（`Chain ID 51025`）公开 5 件套配置（`config.json`、`genesis.json`、`frost_default.json`、`witness_default.json`、`peers.json`）。

若解压的发布包内带有 `CONFIGURATION_REQUIRED`，将 `config/env/prod/` 下的 5 个文件复制到 `./config/runtime/`，删除 `CONFIGURATION_REQUIRED` 并执行预检：

```bash
cp /path/to/frostbit/config/env/prod/{config.json,genesis.json,frost_default.json,witness_default.json,peers.json} ./config/runtime/
rm -f ./CONFIGURATION_REQUIRED
./dex --check-config --config-dir ./config/runtime
./dex --upgrade-info --config-dir ./config/runtime
```

3. **生成或导入加密节点 Keystore**

准备一个权限为 `0600`、仅含 64 位十六进制私钥的文件（或新生成一把），用 `./node-key import` 生成加密 Geth V3 keystore（口令至少 12 字节），并核对派生的 `0x` 节点地址：

```bash
# 可选：生成权限为 0600 的新 64 位十六进制私钥文件
umask 077 && python3 -c 'import secrets; print(secrets.token_hex(32))' > miner.key

./node-key import --private-key-file miner.key --out miner.keystore
./node-key address --keystore miner.keystore
```

非交互/服务化启动可通过文件描述符传入密码（`--password-fd 3 3< passphrase.txt`），也可直接用 `--private-key-fd=3 3< miner.key` 启动 `./dex`。完成 keystore 备份后请删除明文私钥文件。

4. **以 `latejoin` 模式首次启动并验证同步**

开放 `config/runtime/config.json` 中配置的节点端口（`BasePort`，例如 `19000`）的入站 TCP 和 UDP（如需改用其他端口，须同时传入 `--base-port=<PORT>`），并通告公网可达 IPv4 端点（每个公网 IP 至多运行一个对外服务节点）：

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

- 非交互解锁 keystore 可追加 `--keystore-password-fd=3 3< passphrase.txt`（或将 `--keystore` 替换为 `--private-key-fd=3 3< miner.key`）。
- 用 `curl -sk https://127.0.0.1:19000/status` 检查监听存活；在 `./logs/node.log` 中确认出现 `StateDB checkpoint sync complete` 且 `LastAccepted` 高度追平并随全网持续递增。

5. **停机后热重启续跑**

通过 `SIGTERM` 优雅停机后，保持原 `--data-dir` 与 `--keystore` 不变，将 `--resume` 改为 `true` 即可从本地已最终化状态继续同步：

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

| 常用参数 | 用途 |
| --- | --- |
| `--bootstrap-mode=latejoin`、`--resume=false\|true` | 首次加入已有网络使用 `false`，后续重启复用本地已同步数据使用 `true`。 |
| `--base-port`、`--listen-addr`、`--advertise-addr` | 覆盖节点端口（改端口时需与 `--listen-addr` 一致）、设置本机监听地址和对外通告端点。 |
| `--keystore`、`--keystore-password-fd`、`--private-key-fd` | 交互或经 FD 解锁加密 Geth V3 keystore，或直接经继承 FD 传入私钥。 |
| `--keystore-import-from`、`--delete-keystore-import-source` | 首次启动自动导入已有明文私钥文件，验证通过后可选自动删除明文源。 |
| `--auto-update` | 默认开启，检查兼容的官方发布。用 `--auto-update=false` 停止自动升级检查。 |

[矿工私钥加密与人工解锁](https://frostbit.io/#docs_center/node-mining-keystore) · [升级、备份与换机恢复](https://frostbit.io/#docs_center/node-mining-maintenance) · [自动升级参数](https://github.com/commonstate-labs/frostbit/blob/main/deploy/updater/README.md)

### Docker 快速部署

在 Linux 上准备 Docker、发布包里的 `frostbit-node`、目标网络发布的 `镜像:版本@sha256:摘要` 和主网五个配套公开配置文件（已包含在本仓库 [`config/env/prod/`](config/env/prod/)：`config.json`、`genesis.json`、`frost_default.json`、`witness_default.json`、`peers.json`）。单独保管含 64 位十六进制私钥的文件，并准备一个独立、固定的 `0x` 奖励地址。镜像与配置齐备后，在解压目录里按实际值填写以下变量，一条命令启动同步。

```bash
sudo ./frostbit-node up \
  --image "$IMAGE" \
  --network-dir "$NETWORK_DIR" \
  --private-key-file "$MINER_KEY_FILE" \
  --reward-address "$REWARD_ADDRESS" \
  --explorer-url "$EXPLORER_URL"
```

开放节点端口的入站 TCP 和 UDP。NAT 或多公网 IP 主机用 `--advertise-endpoint` 指定可入站的公网端点。启用 FROST 时加 `--frost-wrap-key-file`，已有节点沿用原 wrap key。

同步完成后，先核对同高区块 ID 和公网 TCP/UDP 可达性，再执行首次登记。最低总质押当前默认 32 FB，另需交易费。

```bash
sudo ./frostbit-node register --confirm-ready
```

[查看快速部署和登记前的检查步骤](https://frostbit.io/#docs_center/node-mining-deploy-join)

## Explorer 与钱包

Linux 发布包带有 `explorer` 和 `explorer_web/dist/`。在 Explorer 钱包菜单中选择 MetaMask 或 OKX 钱包进行连接。详见[运行 Explorer 后端](https://frostbit.io/#docs_center/explorer-backend)和[连接与使用钱包](https://frostbit.io/#docs_center/wallet-setup)。

## 从源码开发

使用 Go 1.24 和 Node.js 22。在源码根目录运行 `bash scripts/verify-public.sh` 完成构建与测试。创建独立开发网络可用 `go run ./cmd/network-init --help` 查看参数。部署边界见[发布与部署说明](https://github.com/commonstate-labs/frostbit/blob/main/deploy/PUBLICATION.md)。

除另有注明外，项目源码遵循 [GPL-3.0-only](LICENSE)。各组件许可见 [NOTICE](NOTICE)。
