<script setup lang="ts">
import { ArrowDownToLine, ArrowUpFromLine, ListPlus, RefreshCw, Send, Square, Users } from 'lucide-vue-next'
import { computed, onUnmounted, shallowRef, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { FB_ASSET_ID, builtinAssetForAddress } from '../../../shared/assetMetadata.mjs'
import { fetchAddress, fetchTokens } from '../api'
import { assetIconUrl } from '../assetIcons'
import { bridgeSourceForAddress, assetDisplayLabel, assetIdentityLabel, assetMetadataForAddress, formatAssetAmount, needsAssetIdentity } from '../assetMetadata'
import { bridgeRechargeHash, bridgeWithdrawHash, isBridgeAssetRouteID } from '../bridgeRechargeRoute'
import { detailRouteHref } from '../detailRoutes'
import { baseHttp } from '../explorerStore'
import { activeWalletChainHex, activeWalletChainId, activeWalletNetworkName, getLocal20Network, isLocal20Node } from '../local20Network'
import { getLocal20WalletName, importLocal20Assets, local20Wallet, local20WalletErrorMessage, type Local20ImportAsset, type Local20WalletID } from '../local20Wallet'
import { evaluateAccountRentBanner } from '../rentWarning'
import type { AccountInfo, TokenBalance } from '../types'
import { fmtAmt } from '../utils'
import AssetIcon from './AssetIcon.vue'
import AssetTransferDialog from './AssetTransferDialog.vue'
import SessionKeyPanel from './SessionKeyPanel.vue'

const props = defineProps<{ node: string }>()
const emit = defineEmits<{ 'open-futures': [] }>()
const { locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))
const gatewayOrigin = computed(() => getLocal20Network()?.rpcOrigin)
const walletNetworkName = computed(() => activeWalletNetworkName())
const isLocal20Chain = computed(() => activeWalletChainId() === 50120)

interface ImportAsset {
  assetId: string
  address: string
  name: string
  symbol: string
  decimals: number
  sourceChain: string
  image?: string
}

const lockFields = [
  { key: 'miner_locked_balance', zh: '矿工', en: 'Mining' },
  { key: 'witness_locked_balance', zh: '见证', en: 'Witness' },
  { key: 'liquid_locked_balance', zh: '流动性', en: 'Liquidity' },
  { key: 'leverage_locked_balance', zh: '杠杆', en: 'Leverage' },
] as const

const account = shallowRef<AccountInfo>()
const loading = ref(false)
const loadError = ref('')
const reload = ref(0)
const registry = shallowRef(new Map<string, ImportAsset>())
const registryError = ref(false)
const importing = ref(false)
const importStatus = ref('')
const importError = ref(false)
const activeBatch = shallowRef<{ controller: AbortController; walletId: Local20WalletID }>()
const transfer = shallowRef<{
  assetId: string; title: string; decimals?: number; balance: string; fbBalance: string; controller: AbortController
}>()

const text = (chinese: string, english: string) => zh.value ? chinese : english
const isLocalBackend = computed(() => !baseHttp() || baseHttp() === window.location.origin)
const isLocalNode = computed(() => isLocalBackend.value && isLocal20Node(props.node))
const onLocalChain = computed(() => local20Wallet.chainId === activeWalletChainHex())
const canRead = computed(() => isLocalNode.value && onLocalChain.value)
const connectedWallet = computed(() => {
  const id = local20Wallet.walletId
  if (!id || !local20Wallet.address) return undefined
  return { id, name: getLocal20WalletName(id) }
})
const rentBanner = computed(() => evaluateAccountRentBanner(account.value))
const available = computed(() => account.value && account.value.exists !== false)
const possiblyTruncated = computed(() => Object.keys(account.value?.balances ?? {}).length >= 100)

function validImage(image: unknown): image is string {
  if (typeof image !== 'string') return false
  try {
    const url = new URL(image)
    return !url.username && !url.password && (url.origin === gatewayOrigin.value || url.origin === window.location.origin)
  } catch { return false }
}

let registryController: AbortController | undefined
async function loadRegistry(origin: string) {
  registryController?.abort()
  const controller = new AbortController()
  registryController = controller
  registryError.value = false
  try {
    const response = await fetch(`${origin}/api/local-assets`, { signal: controller.signal, credentials: 'omit' })
    if (!response.ok) throw new Error(String(response.status))
    const body: { chainId?: number; assets?: ImportAsset[] } = await response.json()
    if (body.chainId !== activeWalletChainId() || !Array.isArray(body.assets) || body.assets.length > 100) throw new Error('Invalid wallet asset registry')
    const entries = new Map<string, ImportAsset>()
    for (const asset of body.assets) {
      if (!asset || typeof asset.assetId !== 'string' || !isBridgeAssetRouteID(asset.assetId)
        || typeof asset.address !== 'string' || !/^0x[0-9a-fA-F]{40}$/.test(asset.address)
        || typeof asset.symbol !== 'string' || !/^[A-Za-z0-9]{2,11}$/.test(asset.symbol)
        || typeof asset.name !== 'string' || !Number.isInteger(asset.decimals) || asset.decimals < 0 || asset.decimals > 255
        || typeof asset.sourceChain !== 'string' || entries.has(asset.assetId)) throw new Error('Invalid Local20 asset')
      entries.set(asset.assetId, { ...asset, image: validImage(asset.image) ? asset.image : undefined })
    }
    if (!controller.signal.aborted) registry.value = entries
  } catch {
    if (!controller.signal.aborted) registryError.value = true
  }
}
watch(gatewayOrigin, origin => {
  if (origin) void loadRegistry(origin)
  else { registryController?.abort(); registry.value = new Map(); registryError.value = false }
}, { immediate: true })
onUnmounted(() => {
  registryController?.abort()
  activeBatch.value?.controller.abort()
  transfer.value?.controller.abort()
})

let balanceGeneration = 0
const accountContext = computed(() => [local20Wallet.address, local20Wallet.chainId, local20Wallet.walletId, props.node, baseHttp()] as const)
watch(accountContext, () => {
  activeBatch.value?.controller.abort()
  closeTransfer()
}, { flush: 'sync' })
watch(() => [...accountContext.value, canRead.value, reload.value] as const,
  async ([address, , , node], _previous, onCleanup) => {
    const generation = ++balanceGeneration
    const controller = new AbortController()
    onCleanup(() => controller.abort())
    account.value = undefined
    loadError.value = ''
    importStatus.value = ''
    loading.value = false
    if (!/^0x[0-9a-f]{40}$/.test(address) || !canRead.value) return

    loading.value = true
    try {
      const result = await fetchAddress({ node, address }, controller.signal)
      if (controller.signal.aborted || generation !== balanceGeneration) return
      if (result.error) throw new Error(result.error)
      if (!result.account || result.account.address?.toLowerCase() !== address
        || (result.account.balances !== undefined && (!result.account.balances || typeof result.account.balances !== 'object' || Array.isArray(result.account.balances)))) {
        throw new Error(text('节点返回了无效账户数据。', 'The node returned invalid account data.'))
      }
      account.value = result.account
      const missing = Object.keys(result.account.balances || {}).filter(needsAssetIdentity)
      if (missing.length) {
        try { await fetchTokens(node, { addresses: missing }, controller.signal) } catch {                                }
      }
    } catch (error) {
      if (!controller.signal.aborted && generation === balanceGeneration) {
        loadError.value = error instanceof Error ? error.message : text('账户查询失败。', 'Account lookup failed.')
      }
    } finally {
      if (!controller.signal.aborted && generation === balanceGeneration) loading.value = false
    }
  }, { immediate: true })

const rows = computed(() => {
  if (!available.value) return []
  const balances = account.value?.balances ?? {}
  const assetIds = new Set([FB_ASSET_ID, ...Object.keys(balances)])
  return Array.from(assetIds).map(assetId => {
    const native = assetId === FB_ASSET_ID
    const entry = registry.value.get(assetId)
    const metadata = assetMetadataForAddress(assetId)
    const builtin = builtinAssetForAddress(assetId)
    const balance: TokenBalance = balances[assetId] ?? { balance: possiblyTruncated.value ? '' : '0' }
    const title = assetIdentityLabel(assetId) || entry?.symbol || `${assetId.slice(0, 11)}…${assetId.slice(-5)}`
    return {
      assetId, native, entry, balance, title, bridged: Boolean(bridgeSourceForAddress(assetId)), name: native ? '' : metadata?.name || entry?.name || '',
      decimals: metadata?.source ? metadata.decimals : builtin?.metadata.decimals ?? entry?.decimals,
      source: native || metadata?.native_token ? (metadata?.source === 'legacy' ? text('FrostBit · 未登记', 'FrostBit · unregistered') : 'FrostBit') : (bridgeSourceForAddress(assetId)?.chain || entry?.sourceChain || builtin?.native_chain)?.toUpperCase() || '—',
      locks: lockFields.flatMap(field => {
        const amount = balance[field.key]
        return amount && /^\d+$/.test(amount) && BigInt(amount) !== 0n
          ? [{ label: text(field.zh, field.en), amount }] : []
      }),
    }
  }).sort((a, b) => Number(b.native) - Number(a.native) || a.title.localeCompare(b.title) || a.assetId.localeCompare(b.assetId))
})

const depositCatalog = computed(() => {
  const held = new Set(rows.value.map(row => row.assetId))
  return Array.from(registry.value.values()).filter(asset => !held.has(asset.assetId))
})

function amount(raw: string | undefined, assetId: string, entry?: ImportAsset): string {
  if (!raw || !/^\d+$/.test(raw)) return '—'
  if (assetMetadataForAddress(assetId)?.source) return formatAssetAmount(raw, assetId)
  return entry ? fmtAmt(raw, entry.decimals) : formatAssetAmount(raw, assetId)
}

function depositLabel(asset: string): string {
  return text(`充值 ${asset}`, `Deposit ${asset}`)
}

function openTransfer(row: (typeof rows.value)[number]) {
  if (transfer.value || !canRead.value || !connectedWallet.value || loading.value || importing.value) return
  transfer.value = {
    assetId: row.assetId, title: row.title, decimals: row.decimals, balance: row.balance.balance,
    fbBalance: account.value?.balances?.[FB_ASSET_ID]?.balance ?? (possiblyTruncated.value ? '' : '0'),
    controller: new AbortController(),
  }
}

function closeTransfer() {
  transfer.value?.controller.abort()
  transfer.value = undefined
}

function walletAsset(asset: ImportAsset): Local20ImportAsset {
  const icon = assetIconUrl(assetMetadataForAddress(asset.assetId)?.icon_asset)
  const imageUrl = icon ? new URL(icon, window.location.origin).href : undefined
  return {
    address: asset.address, symbol: asset.symbol, decimals: asset.decimals,
    image: asset.image || (validImage(imageUrl) ? imageUrl : undefined),
  }
}

function stopBatch() {
  activeBatch.value?.controller.abort()
  importStatus.value = text('正在停止。请先处理钱包中已经打开的确认。', 'Stopping. Respond to the current confirmation in your wallet.')
}

async function watchAllAssets() {
  const wallet = connectedWallet.value
  if (!wallet || importing.value || !canRead.value || !local20Wallet.address || !registry.value.size) return
  const generation = balanceGeneration
  const controller = new AbortController()
  const assets = Array.from(registry.value.values()).sort((a, b) => a.assetId.localeCompare(b.assetId)).map(walletAsset)
  activeBatch.value = { controller, walletId: wallet.id }
  importing.value = true
  importError.value = false
  importStatus.value = wallet.id === 'metamask'
    ? text('请在 MetaMask 中核对资产清单并确认。', 'Review the asset list and confirm in MetaMask.')
    : text(`正在准备 ${wallet.name}。请按钱包提示逐项确认。`, `Preparing ${wallet.name}. Follow the wallet prompts to confirm each asset.`)
  try {
    const result = await importLocal20Assets(wallet.id, assets, {
      signal: controller.signal,
      onProgress: ({ completed, total }) => {
        if (generation !== balanceGeneration || controller.signal.aborted) return
        importStatus.value = text(`已处理 ${completed}/${total} 项。请在 ${wallet.name} 中确认。`, `Processed ${completed}/${total}. Confirm in ${wallet.name}.`)
      },
    })
    if (generation !== balanceGeneration) return
    const remaining = result.total - result.completed
    const summary = text(
      `钱包已接收 ${result.accepted} 项，未确认 ${result.failed} 项，未请求 ${remaining} 项。`,
      `Wallet accepted ${result.accepted}, did not confirm ${result.failed}, and was not asked about ${remaining}.`,
    )
    const prefix = result.stopped ? text('批量导入已停止。', 'Batch import stopped.') : ''
    importStatus.value = `${prefix}${summary}${result.error ? ` ${local20WalletErrorMessage(result.error, !zh.value)}` : ''}`
  } catch (error) {
    if (generation !== balanceGeneration) return
    importError.value = true
    importStatus.value = local20WalletErrorMessage(error, !zh.value)
  } finally {
    activeBatch.value = undefined
    importing.value = false
  }
}
</script>

<template>
  <section class="my-assets" aria-labelledby="my-assets-title">
    <header class="assets-header">
      <div>
        <h2 id="my-assets-title">{{ text('我的资产', 'My Assets') }}</h2>
        <p v-if="local20Wallet.address" class="account-address"><code>{{ local20Wallet.address }}</code></p>
      </div>
      <div v-if="local20Wallet.address && canRead" class="assets-header-actions">
        <button class="asset-button asset-icon-button" type="button" :disabled="loading || importing"
          :aria-busy="loading" :aria-label="text('刷新余额', 'Refresh balances')"
          :title="text('刷新余额', 'Refresh balances')" @click="reload++">
          <RefreshCw class="asset-refresh-icon" :class="{ 'is-spinning': loading }" :size="17" aria-hidden="true" />
        </button>
        <button v-if="connectedWallet" class="asset-button asset-icon-button" type="button" :disabled="importing || !registry.size"
          :aria-label="text('一键导入全部资产', 'Import all assets')"
          :title="text(`一键导入全部资产到 ${connectedWallet.name}`, `Import all assets in ${connectedWallet.name}`)" @click="watchAllAssets">
          <ListPlus :size="17" aria-hidden="true" />
        </button>
        <button v-if="activeBatch && activeBatch.walletId !== 'metamask'" class="asset-button" type="button" :disabled="activeBatch.controller.signal.aborted"
          :aria-label="text('停止批量导入', 'Stop batch import')" :title="text('停止批量导入', 'Stop batch import')" @click="stopBatch">
          <Square :size="15" aria-hidden="true" />
        </button>
      </div>
    </header>

    <p v-if="!local20Wallet.address" class="panel-message" role="status">{{ text(`连接钱包后查看 ${walletNetworkName} 余额。`, `Connect a wallet to view your ${walletNetworkName} balances.`) }}</p>
    <p v-else-if="!onLocalChain" class="panel-message" role="status">{{ text(`请将钱包切换到 ${walletNetworkName}。`, `Switch your wallet to ${walletNetworkName}.`) }}</p>
    <p v-else-if="!isLocalBackend || (node && !isLocalNode)" class="panel-message" role="status">{{ isLocal20Chain ? text('请选择本机 local20 节点。', 'Select a local20 node on this computer.') : text('请选择已配置的本机节点。', 'Select the configured local node.') }}</p>
    <p v-else-if="!node || loading" class="panel-message" role="status">{{ text('正在读取余额…', 'Loading balances…') }}</p>
    <p v-else-if="loadError" class="panel-message is-error" role="alert">{{ text('无法读取余额', 'Could not load balances') }} · {{ loadError }}</p>
    <p v-else-if="!rows.length" class="panel-message" role="status">{{ text(`这个账户在 ${walletNetworkName} 暂无资产。`, `This account has no assets on ${walletNetworkName} yet.`) }}</p>

    <p v-if="account && registryError" class="panel-message is-error" role="status">{{ text('暂时无法读取代币导入信息，链内余额仍可查看。', 'Token import information is unavailable. On-chain balances are still shown.') }}</p>
    <p v-if="importStatus" class="panel-message" :class="{ 'is-error': importError }" role="status">{{ importStatus }}</p>
    <p v-if="possiblyTruncated" class="panel-message" role="status">{{ text('节点本次最多返回 100 种余额，列表可能不完整。', 'The node returns up to 100 balances per request. This list may be incomplete.') }}</p>
    <div v-if="rentBanner && account" class="rent-status-banner" :class="'is-' + rentBanner.severity" role="status">
      <template v-if="rentBanner.kind === 'exempt'">
        {{ text(`状态租金：已免租（名义 FB ${fmtAmt(rentBanner.nominalFbRaw, 8)} ≥ 10 FB 门槛）`, `State Rent: Exempt (nominal FB ${fmtAmt(rentBanner.nominalFbRaw, 8)} ≥ 10 FB floor)`) }}
      </template>
      <template v-else-if="rentBanner.kind === 'exempt_by_asset'">
        {{ text(`状态租金：由创世资产免租（当前名义 FB ${fmtAmt(rentBanner.nominalFbRaw, 8)}，若转出免租资产将触发收租）`, `State Rent: Exempt via genesis asset (nominal FB ${fmtAmt(rentBanner.nominalFbRaw, 8)}; moving it activates rent)`) }}
      </template>
      <template v-else-if="rentBanner.kind === 'sweeping' || rentBanner.kind === 'needs_funding'">
        {{ text(`状态租金紧急预警：名义 FB 仅剩 ${fmtAmt(rentBanner.nominalFbRaw, 8)} FB，账户已触发待清理/补缴状态，请尽快补充至 ≥ 10 FB 避免余额被回收！`, `Urgent State Rent warning: nominal FB is ${fmtAmt(rentBanner.nominalFbRaw, 8)} FB. Top up to ≥ 10 FB immediately to prevent account sweep.`) }}
      </template>
      <template v-else>
        {{ text(
          `状态租金预警：名义 FB ${fmtAmt(rentBanner.nominalFbRaw, 8)} < 10 FB 免租线，正按块收租${rentBanner.blocksRemaining !== undefined ? `（剩余约 ${rentBanner.blocksRemaining} 块 / ~${rentBanner.approxHours} 小时）` : ''}。建议保持 ≥ 10 FB 免租。`,
          `State Rent warning: nominal FB ${fmtAmt(rentBanner.nominalFbRaw, 8)} is below the 10 FB rent-free floor${rentBanner.blocksRemaining !== undefined ? ` (~${rentBanner.blocksRemaining} blocks / ~${rentBanner.approxHours}h left)` : ''}. Keep ≥ 10 FB to stay exempt.`,
        ) }}
      </template>
    </div>
    <template v-if="rows.length">
      <div class="asset-table" role="table" :aria-label="text(`${walletNetworkName} 资产`, `${walletNetworkName} assets`)">
        <div class="asset-row asset-columns" role="row">
          <div role="columnheader">{{ text('资产', 'Asset') }}</div>
          <div role="columnheader">{{ text('可用余额', 'Available') }}</div>
          <div role="columnheader">{{ text('挂单冻结', 'Order frozen') }}</div>
          <div role="columnheader">{{ text('锁定明细', 'Locked') }}</div>
          <div role="columnheader">{{ text('操作', 'Actions') }}</div>
        </div>
        <div v-for="row in rows" :key="row.assetId" class="asset-row" role="row">
          <div class="asset-identity" role="cell" :title="row.assetId">
            <AssetIcon :asset="row.assetId" :size="30" />
            <div>
              <strong>{{ row.title }}</strong>
              <small>{{ row.name ? `${row.name} · ${row.source}` : row.source }}</small>
            </div>
          </div>
          <div class="asset-value" role="cell">
            <span class="mobile-label">{{ text('可用余额', 'Available') }}</span>
            <strong>{{ amount(row.balance.balance, row.assetId, row.entry) }}</strong>
          </div>
          <div class="asset-value" role="cell">
            <span class="mobile-label">{{ text('挂单冻结', 'Order frozen') }}</span>
            <span>{{ amount(row.balance.order_frozen_balance ?? (row.balance.balance ? '0' : undefined), row.assetId, row.entry) }}</span>
          </div>
          <div class="asset-locks" role="cell">
            <span class="mobile-label">{{ text('锁定明细', 'Locked') }}</span>
            <span v-if="!row.locks.length">—</span>
            <span v-for="lock in row.locks" :key="lock.label">{{ lock.label }} <strong>{{ amount(lock.amount, row.assetId, row.entry) }}</strong></span>
          </div>
          <div class="asset-actions held-actions" role="cell">
            <a v-if="row.bridged" class="asset-button asset-icon-button"
              :href="bridgeRechargeHash(row.assetId)" :aria-label="depositLabel(row.title)" :title="depositLabel(row.title)">
              <ArrowDownToLine :size="18" aria-hidden="true" />
              <span class="mobile-action-label">{{ text('充值', 'Deposit') }}</span>
            </a>
            <a v-if="row.bridged" class="asset-button asset-icon-button"
              :href="bridgeWithdrawHash(row.assetId)" :aria-label="text(`提现 ${row.title}`, `Withdraw ${row.title}`)"
              :title="text(`提现 ${row.title}`, `Withdraw ${row.title}`)">
              <ArrowUpFromLine :size="18" aria-hidden="true" />
              <span class="mobile-action-label">{{ text('提现', 'Withdraw') }}</span>
            </a>
            <button class="asset-button asset-icon-button" type="button" :disabled="!connectedWallet || importing || loading"
              :aria-label="text(`转账 ${row.title}`, `Transfer ${row.title}`)" :title="text(`转账 ${row.title}`, `Transfer ${row.title}`)"
              aria-haspopup="dialog" @click="openTransfer(row)">
              <Send :size="18" aria-hidden="true" />
              <span class="mobile-action-label">{{ text('转账', 'Transfer') }}</span>
            </button>
            <a class="asset-button asset-icon-button" :href="detailRouteHref('asset', row.assetId, node)"
              :aria-label="text(`查看 ${row.title} 资产详情`, `View ${row.title} asset details`)"
              :title="text(`查看 ${row.title} 资产详情`, `View ${row.title} asset details`)">
              <Users :size="18" aria-hidden="true" />
            </a>
          </div>
        </div>
      </div>
    </template>

    <section v-if="account && depositCatalog.length" class="deposit-catalog" aria-labelledby="deposit-assets-title">
      <h3 id="deposit-assets-title">{{ text('可充值资产', 'Available to deposit') }}</h3>
      <ul>
        <li v-for="asset in depositCatalog" :key="asset.assetId">
          <div class="asset-identity" :title="asset.assetId">
            <AssetIcon :asset="asset.assetId" :size="26" />
            <div><strong>{{ assetDisplayLabel(asset.assetId) || asset.symbol }}</strong><small>{{ asset.sourceChain.toUpperCase() }}</small></div>
          </div>
          <div class="asset-actions">
            <a class="asset-button asset-icon-button" :href="bridgeRechargeHash(asset.assetId)"
              :aria-label="depositLabel(assetDisplayLabel(asset.assetId) || asset.symbol)"
              :title="depositLabel(assetDisplayLabel(asset.assetId) || asset.symbol)">
              <ArrowDownToLine :size="18" aria-hidden="true" />
            </a>
          </div>
        </li>
      </ul>
    </section>
    <AssetTransferDialog v-if="transfer" :asset-id="transfer.assetId" :title="transfer.title" :decimals="transfer.decimals"
      :balance="transfer.balance" :fb-balance="transfer.fbBalance" :node="node" :signal="transfer.controller.signal"
      :account="account" @close="closeTransfer" @submitted="reload++" />
    <SessionKeyPanel v-if="local20Wallet.address && canRead" :node="node" :owner="local20Wallet.address"
      :disabled="!connectedWallet || importing" @changed="reload++" @open-futures="emit('open-futures')" />
  </section>
</template>

<style scoped>
.my-assets { max-width: 1120px; margin: 0 auto; padding: 20px; color: #e2e8f0; }
.assets-header { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: 18px; }
.assets-header-actions { display: flex; align-items: center; justify-content: flex-end; flex-wrap: wrap; gap: 6px; }
.assets-header h2 { font-size: 1.4rem; font-weight: 700; }
.account-address { margin: 6px 0 0; color: #94a3b8; font-size: .85rem; overflow-wrap: anywhere; }
.asset-table { border: 1px solid #263345; border-radius: 14px; background: #0f172a; }
.asset-row { display: grid; grid-template-columns: minmax(140px, 1.25fr) minmax(78px, .7fr) minmax(78px, .7fr) minmax(110px, 1fr) minmax(172px, .8fr); align-items: center; gap: 14px; padding: 13px 16px; }
.asset-row + .asset-row { border-top: 1px solid #263345; }
.asset-columns { border-radius: 13px 13px 0 0; background: #151f31; color: #94a3b8; font-size: .83rem; }
.asset-identity { display: flex; gap: 9px; align-items: center; min-width: 0; }
.asset-identity small { display: block; color: #94a3b8; margin-top: 2px; }
.asset-value, .asset-locks { min-width: 0; overflow-wrap: anywhere; font-variant-numeric: tabular-nums; }
.asset-locks { display: grid; gap: 2px; color: #b8c8da; font-size: .85rem; }
.asset-actions { display: flex; flex-wrap: wrap; gap: 6px; }
.asset-button { min-height: 34px; padding: 5px 9px; border: 1px solid #334762; border-radius: 7px; color: #dbeafe; background: #192a42; font-size: .8rem; cursor: pointer; }
.asset-icon-button { display: inline-grid; place-items: center; }
.asset-refresh-icon.is-spinning { animation: asset-refresh-spin .8s linear infinite; }
@keyframes asset-refresh-spin { to { transform: rotate(360deg); } }
@media (prefers-reduced-motion: reduce) {
  .asset-refresh-icon.is-spinning { animation: none; }
}
.asset-button:hover:not(:disabled) { background: #243a57; }
.asset-button:focus-visible { outline: 2px solid #93c5fd; outline-offset: 2px; }
.asset-button:disabled { opacity: .55; cursor: default; }
.panel-message { color: #94a3b8; font-size: .88rem; }
.panel-message { margin: 0 0 12px; }
.rent-status-banner { margin: 0 0 12px; padding: 9px 12px; border-radius: 9px; font-size: .84rem; line-height: 1.45; }
.rent-status-banner.is-ok { background: rgba(16, 185, 129, 0.08); border: 1px solid rgba(16, 185, 129, 0.28); color: #a7f3d0; }
.rent-status-banner.is-warn { background: rgba(245, 158, 11, 0.12); border: 1px solid rgba(245, 158, 11, 0.38); color: #fcd34d; }
.rent-status-banner.is-danger { background: rgba(239, 68, 68, 0.14); border: 1px solid rgba(239, 68, 68, 0.45); color: #fca5a5; }
.is-error { color: #fda4af; }
.mobile-label, .mobile-action-label { display: none; }
.deposit-catalog { margin-top: 22px; }
.deposit-catalog h3 { margin-bottom: 10px; font-size: 1.05rem; font-weight: 650; }
.deposit-catalog ul { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; }
.deposit-catalog li { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; padding: 10px 12px; border: 1px solid #263345; border-radius: 8px; background: #0f172a; }
@media (max-width: 780px) {
  .my-assets { padding: 4px 0; }
  .assets-header { gap: 8px; margin-bottom: 10px; }
  .assets-header h2 { font-size: 1.08rem; }
  .account-address { margin-top: 2px; font-size: 0.72rem; }
  .panel-message { margin-bottom: 8px; font-size: 0.78rem; }
  .rent-status-banner { margin-bottom: 8px; padding: 6px 9px; font-size: 0.75rem; line-height: 1.4; }
  .asset-table { border-radius: 10px; }
  .asset-columns { display: none; }
  .asset-row { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px 8px; padding: 8px 10px; font-size: 0.82rem; }
  .asset-row .asset-locks { grid-column: 1 / -1; display: flex; flex-wrap: wrap; align-items: baseline; gap: 3px 10px; font-size: 0.76rem; }
  .asset-row .asset-locks .mobile-label { margin-bottom: 0; }
  .asset-row .asset-identity { grid-column: 1 / -1; gap: 7px; }
  .asset-identity small { font-size: 0.7rem; margin-top: 0; }
  .held-actions { grid-column: 1 / -1; gap: 5px; }
  .held-actions .asset-button { display: inline-flex; align-items: center; gap: 4px; min-height: 32px; padding: 4px 8px; font-size: 0.74rem; }
  .mobile-action-label { display: inline; }
  .mobile-label { display: block; color: #94a3b8; margin-bottom: 1px; font-size: 0.66rem; }
  .deposit-catalog { margin-top: 12px; }
  .deposit-catalog h3 { margin-bottom: 6px; font-size: 0.92rem; }
  .deposit-catalog ul { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px; }
  .deposit-catalog li { padding: 7px 8px; gap: 6px; flex-wrap: nowrap; }
  .deposit-catalog .asset-identity { gap: 6px; }
  .deposit-catalog .asset-identity strong { font-size: 0.78rem; }
  .deposit-catalog .asset-button { min-height: 30px; padding: 4px 6px; }
}
</style>
