**简体中文** | [English](README.md)

# FrostBit DEX

FrostBit 是一个完全去中心化的区块链与链上交易系统，特点是撮合系统的去中心化和托管资金的去中心化，以及大规模节点和高性能tps设计。系统提供现货、永续合约、FROST 跨链金库、Explorer 及 MetaMask、OKX 钱包接入。

[打开 Explorer](https://frostbit.io/) · [文档中心](https://frostbit.io/#docs_center/docs-home) · [白皮书解读视频](https://www.youtube.com/watch?v=N6YDcq_SE0Y) · [下载正式发布](https://github.com/commonstate-labs/frostbit/releases/latest)

## 启动节点与挖矿

[v1.1.1](https://github.com/commonstate-labs/frostbit/releases/tag/v1.1.1) 提供 Linux `amd64` 原生发布包（`dex-v1.1.1-linux-amd64.zip`，已内置主网 `Chain ID 51025` 五件套运行配置）、用于原地升级的单体二进制 `dex-node-v1.1.1-linux-amd64`，以及原生抗量子账户（`pq1...` / `ML-DSA-65`）命令行钱包 `pq-wallet`。本版本将在主网高度 `H = 200,000` 激活 v1.1 四合一协议升级：原生抗量子 `pq1...` 地址（兼容保留现有 `0x`）、受限 Session Key 托管子账本（`session:<32-hex>`）、批量多源价格预言机与治理准入永续市场（`ETH.DAI` Quanto 结算、33 个 `ACTIVE` 市场 / 192 免 Key 公开源、每块结算、休市停采与 Yahoo 兜底、多仓位独立逐仓 FIFO 平仓与 100 仓上限）以及 FB 实时自动回购销毁。`v1.1.1` 将在主网高度 `H = 245,000` 把出块奖励（基础奖励 + 可分配运行费）与罚没分红由 `50%/50%` 切换为 **出块者 `10%` / 其他活跃矿工平分 `90%`**（取整余数归出块者），并包含 `miner-register add-stake` 追加质押、Explorer 独立充值状态页（`/bridge/deposit`）、全网矿工地理分布地图及共识/P2P/预言机稳定性修复。**现有 `v1.1.0` 节点须在高度 `245,000` 之前升级至 `v1.1.1`**（并同步替换新版 `miner-register`）；此前主网排期节点保持为 `H = 100,000`（EVM/TVM V4 金库激活）、`H = 103,680`（Epoch 6 转正配额 `2 → 4` 与 BLS12-381 Phase A）与 `H = 120,000`（BLS12-381 共识/CertChain V4 切流）。Docker 快速部署需另外取得目标网络的镜像摘要。

### 硬件与质押要求

- **最低配置**：4 核 CPU、8 GB 内存、**200 GB SSD（必须使用 SSD 硬盘，严禁使用机械硬盘 HDD）**，Linux `x86_64`（推荐 Ubuntu 24.04 LTS），具备公网可达 IPv4 并开放 `19000/TCP` 与 `19000/UDP`。
- **高负载 / 长期推荐配置**：10 核、64 GB 内存、≥ 1.5 TB NVMe SSD、≥ 100 Mbps 公网带宽（详见[推荐配置与容量规划](https://frostbit.io/#docs_center/node-mining-hardware)）。
- **挖矿质押门槛**：最低 **32 FB**，另预留少量可用 FB 付手续费（建议节点热地址至少备齐 `32.1 FB`）。可在 [frostbit.io](https://frostbit.io/) 连接 MetaMask / OKX 钱包，通过跨链充值（支持顺手自动购入 FB）或在现货盘口买入 FB 后转入节点热地址。

### Linux 原生节点（实测流程）

1. **下载并解压发布包**

```bash
curl -fLO https://github.com/commonstate-labs/frostbit/releases/download/v1.1.1/dex-v1.1.1-linux-amd64.zip
unzip dex-v1.1.1-linux-amd64.zip
# 若系统未安装 unzip，可直接用 python3 解压：
# python3 -m zipfile -e dex-v1.1.1-linux-amd64.zip .
cd dex
chmod +x dex explorer frost-ceremony miner-register node-key pq-wallet start-dex-node frostbit-node
```

2. **校验主网公开配置（`Chain ID 51025`）并做离线预检**

`dex-v1.1.1-linux-amd64.zip` 已在 `./config/runtime/` 目录内置冻结后的 FrostBit 主网（`Chain ID 51025`）公开 5 件套配置（`config.json`、`genesis.json`、`frost_default.json`、`witness_default.json`、`peers.json`）。创建 `./logs` 并执行离线预检即可（若使用未内置配置的模板包，请先从本仓库 [`config/env/prod/`](config/env/prod/) 获取这 5 个文件放入 `./config/runtime/` 并删除 `CONFIGURATION_REQUIRED`）：

```bash
mkdir -p ./logs
./dex --check-config --config-dir ./config/runtime
./dex --upgrade-info --config-dir ./config/runtime
```

3. **生成或导入加密节点 Keystore**

准备一个权限为 `0600`、仅含 64 位十六进制私钥的文件（或新生成一把），用 `./node-key import` 生成加密 Geth V3 keystore（口令至少 12 字节），并记录派生的 `0x` 节点热地址：

```bash
# 可选：生成权限为 0600 的新 64 位十六进制私钥文件
umask 077 && python3 -c 'import secrets; print(secrets.token_hex(32))' > miner.key

./node-key import --private-key-file miner.key --out miner.keystore
./node-key address --keystore miner.keystore
```

非交互/服务化启动可通过文件描述符传入密码（`--password-fd 3 3< passphrase.txt`），也可直接用 `--private-key-fd=3 3< miner.key` 启动 `./dex`。完成 keystore 备份后请删除明文私钥文件。

4. **以 `latejoin` 模式首次启动并验证同步**

开放 `config/runtime/config.json` 中配置的节点端口（`BasePort`，例如 `19000`）的入站 TCP 和 UDP（如需改用其他端口，须同时传入 `--base-port=<PORT>`），并通告公网可达 IPv4 端点（每个公网 IP 至多运行一个对外服务节点）。

> **`v1.1.1` 首次同步临时引导说明（Linux 宿主机，从高度 `0` 起步必看）：** 创世签名清单 `config/runtime/peers.json` 中有三个历史地址（`52.128.238.74:19000`、`84.32.49.226:19000` 和 `52.128.238.102:19000`）已在链上迁移至 `119.42.150.2:19000`、`78.17.93.160:19000` 和 `82.158.200.171:19000`。**切勿修改 `peers.json`**（它绑定创世部署签名和高度 0 状态根）。在首次以 `latejoin` 启动前，请先在 Linux 宿主机添加以下 6 条临时出站转发规则，以便凑够 ≥ 3 个在线创世验证者响应（链上公钥签名、`CertChain` 与状态根校验不受影响）：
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
> 等节点同步追平主网高度后（在 `./logs/node.log` 中确认 `LastAccepted` 持续推进），本地 StateDB 中已记录最新链上地址，可将上面 6 条命令中的 `-A` 改为 `-D` 执行撤掉（当前在线观察节点列表可随时查看 `https://frostbit.io/api/nodes`）。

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

5. **质押 32 FB 并注册成为矿工（同步完成后执行）**

向第 3 步输出的节点热地址转入至少 **32.1 FB**（32 FB 质押 + 手续费余量）。保持 `./dex` 处于运行且同步完成状态，新开一个终端进入 `./dex` 目录——运行中的节点已自动在 `./data/miner-cli.json` 写好本地 RPC、链 ID、Keystore 路径与公网端点：

```bash
# 提交 32 FB 矿工注册交易（终端会提示输入 keystore 解锁密码）
# 建议为 --reward-address 指定长期可控的独立 0x 收款地址（省略则发放到热地址）
./miner-register register \
  --config ./data/miner-cli.json \
  --reward-address <固定0x收款地址>

# 查询最终化回执与链上矿工状态（只读，无需私钥）
./miner-register status --config ./data/miner-cli.json --tx-id <TX_ID>
./miner-register status --config ./data/miner-cli.json --watch
```

- 默认锁仓 `--amount 3200000000`（即 `32 FB`）；若使用明文私钥 FD 启动而非 keystore，注册时追加 `--private-key-fd=3 3< miner.key`。
- 首次注册成功后进入 **Probation（考察期）**，保持同步与 `19000/TCP+UDP` 公网可达，满足协议条件后自动转正为 **Active** 开始参与共识与出块奖励。
- 已登记节点重启无需再次注册；后续如需主动退出，执行 `./miner-register exit --config ./data/miner-cli.json`。

6. **停机后热重启续跑**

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

Linux 发布包带有 `explorer`、`explorer_web/dist/` 和独立命令行钱包 `pq-wallet`。在 Explorer 钱包菜单中选择 MetaMask 或 OKX 钱包进行连接（Session Key 仅驻留浏览器 `sessionStorage`；Explorer 对 `pq1...` 地址仅提供只读展示与查询，不托管浏览器 PQ 私钥）。使用 `./pq-wallet` 在本地管理 `ML-DSA-65`（`pq1...`）账户；注册 `pq1...` 矿工时务必传入 `--secp-key-file`（或 `--secp-key-hex`）保存配套的 `secp256k1` 传输密钥。详见[运行 Explorer 后端](https://frostbit.io/#docs_center/explorer-backend)和[连接与使用钱包](https://frostbit.io/#docs_center/wallet-setup)。

## AI Agent 技能包

仓库顶层 [`skills/`](skills/) 提供符合通用 `SKILL.md` 规范的技能文件，可直接被 Antigravity、Claude Code、Codex 等 AI Agent 加载使用：

- [`skills/frostbit-node-ops/SKILL.md`](skills/frostbit-node-ops/SKILL.md) — `v1.1.1+` 下载与校验、`node-key` 加密 keystore、`latejoin` 节点运维、`miner-register`（注册 / `add-stake` / 退出 / 治理投票）及公开监控接口。
- [`skills/frostbit-agent-trading/SKILL.md`](skills/frostbit-agent-trading/SKILL.md) — 只读行情/预言机/回购/跨链公开 API、最小权限受限 Session Key 托管交易（`session:<32-hex>`）与 `pq-wallet`（`pq1...` / `ML-DSA-65`）用法。

## 从源码开发

使用 Go 1.27.5 和 Node.js 22。在源码根目录运行 `bash scripts/verify-public.sh` 完成构建与测试。创建独立开发网络可用 `go run ./cmd/network-init --help` 查看参数。部署边界见[发布与部署说明](https://github.com/commonstate-labs/frostbit/blob/main/deploy/PUBLICATION.md)。

除另有注明外，项目源码遵循 [GPL-3.0-only](LICENSE)。各组件许可见 [NOTICE](NOTICE)。
