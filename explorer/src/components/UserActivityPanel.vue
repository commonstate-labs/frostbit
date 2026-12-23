<script setup lang="ts">
import { computed, ref, watch, onUnmounted, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { wallet } from '../walletStore'
import { assetDisplayLabel, formatAssetAmount } from '../assetMetadata'
import { baseHttp } from '../explorerStore'
import { activeWalletChainHex, isLocal20Node } from '../local20Network'
import { local20Wallet } from '../local20Wallet'
import { createSubscriptionTimeout, refreshSubscription, subscribe, unsubscribe } from '../useWebSocket'
import { USER_ACTIVITY_KIND_OPTIONS } from '../userActivityKinds'
import { detailRouteHref } from '../detailRoutes'
import { messageHistory } from '../userMessageHistory'
import { historySyncNotice } from '../historySyncUi'
import { readCachedMessages, messageScope, cacheMessagePage } from '../userMessageCache'
import AssetIcon from './AssetIcon.vue'
import Pagination from './Pagination.vue'

const { t, locale } = useI18n()
const props = defineProps<{ node: string }>()
const historyHintId = useId()

interface ActivityRec {
  kind: string
  height: number
  tx_id?: string
  amount?: string
  token?: string
  ref?: string
  note?: string
}
interface ActivityItem {
  key: string
  seq?: number
  record: ActivityRec
}

const items = ref<ActivityItem[]>([])
const total = ref(0)
const loading = ref(false)
const errorMsg = ref('')
const completeFrom = ref<number>()
const historySync = ref<unknown>()
const coverageNotice = computed(() => historySyncNotice(historySync.value, locale.value, completeFrom.value))
const selectedKind = ref<string>('ALL')
const PAGE_SIZE = 50
const page = ref(1)
const offset = computed(() => (page.value - 1) * PAGE_SIZE)
const cacheActive = computed(() => !!messageHistory.network && messageHistory.address === activityAddress.value.toLowerCase())
const activityAddress = computed(() => wallet.connected ? wallet.address : '')
const walletNotice = computed(() => {
  if (!activityAddress.value) return 'userActivity.connectFirst'
  if (local20Wallet.chainId !== activeWalletChainHex()) return 'userActivity.switchLocalNetwork'
  const backend = baseHttp()
  if ((backend && backend !== window.location.origin) || !isLocal20Node(props.node)) {
    return 'userActivity.selectLocalNode'
  }
  return ''
})
const cacheQuery = computed(() => {
  const address = activityAddress.value.toLowerCase()
  const network = messageHistory.network
  const kind = selectedKind.value === 'ALL' ? '' : selectedKind.value
  const scopeKey = JSON.stringify([baseHttp(), props.node, address, network, kind])
  return { address, network, kind, offset: offset.value, scopeKey, key: JSON.stringify([scopeKey, offset.value, walletNotice.value]) }
})
let displayVersion = 0
let disposed = false
let rowsQuery = ''
let rowsFromCache = false
let knownCacheTotal = 0
let knownCacheScope = ''
let liveFirstPage: ActivityItem[] = []
let cacheReadRunning = false
let cacheReadQueued = false
let cacheReadVersion = 0
const cacheLoading = ref(false)

function isCurrentQuery(key: string, version: number) {
  return !disposed && key === cacheQuery.value.key && version === displayVersion
}

function messageOrder(item: ActivityItem): string | undefined {
  if (!Number.isSafeInteger(item.record.height) || !Number.isSafeInteger(item.seq)) return
  return `${String(item.record.height).padStart(20, '0')}/${item.record.kind}/${String(item.seq).padStart(20, '0')}`
}

function cacheIncludesLivePage(saved: ActivityItem[]): boolean {
  const keys = new Set(saved.map(item => item.key))
  const oldest = saved.length === PAGE_SIZE ? messageOrder(saved[saved.length - 1]!) : undefined
  return liveFirstPage.every(item => {
    if (keys.has(item.key)) return true
    const order = messageOrder(item)
                                                                         
                                                                          
    return oldest !== undefined && order !== undefined && order < oldest
  })
}

async function loadCached() {
  if (disposed || !cacheActive.value || walletNotice.value || !props.node) return
  cacheReadVersion++
  cacheReadQueued = true
  if (cacheReadRunning) return
  cacheReadRunning = true
  cacheLoading.value = true
  try {
    while (cacheReadQueued && !disposed) {
      cacheReadQueued = false
      if (!cacheActive.value || walletNotice.value || !props.node) break
      const query = cacheQuery.value
      const version = displayVersion
      const readVersion = cacheReadVersion
      try {
        const saved = await readCachedMessages(messageScope(query.network, query.address), query.kind, query.offset, PAGE_SIZE)
        if (!isCurrentQuery(query.key, version) || readVersion !== cacheReadVersion || !cacheActive.value) continue
        const cachedRows = saved.items.slice(0, PAGE_SIZE)
        knownCacheTotal = Math.max(knownCacheTotal, saved.total)
        total.value = Math.max(total.value, knownCacheTotal)
        if (query.offset === 0 && !cacheIncludesLivePage(cachedRows)) continue
        if (cachedRows.length === 0 && !rowsFromCache && rowsQuery === query.key && items.value.length > 0) continue
        items.value = cachedRows
        rowsQuery = query.key
        rowsFromCache = true
      } catch {
        if (isCurrentQuery(query.key, version) && readVersion === cacheReadVersion) messageHistory.error = 'userActivity.cacheUnavailable'
      }
    }
  } finally {
    cacheReadRunning = false
    cacheLoading.value = false
  }
}

                                                                           
                                                                           
watch(() => cacheQuery.value.key, () => {
  displayVersion++
  rowsQuery = ''
  rowsFromCache = false
  completeFrom.value = undefined
  historySync.value = undefined
  liveFirstPage = []
  items.value = []
  if (knownCacheScope !== cacheQuery.value.scopeKey || walletNotice.value || !cacheActive.value) {
    knownCacheScope = cacheQuery.value.scopeKey
    knownCacheTotal = 0
  }
  total.value = knownCacheTotal
}, { immediate: true, flush: 'sync' })
const requestTimeout = createSubscriptionTimeout(() => {
  loading.value = false
  errorMsg.value = t('userActivity.timeout')
})

function onPush(data: any) {
  if (walletNotice.value || !props.node) return
  if (!data?.error && (data?.address !== activityAddress.value || data?.offset !== offset.value)) return
  requestTimeout.clear()
  const query = cacheQuery.value
  const version = ++displayVersion
  if (data?.error) { errorMsg.value = data.error; if (!cacheActive.value) { items.value = []; total.value = 0 } }
  else {
    errorMsg.value = ''
    historySync.value = data?.history_sync
    completeFrom.value = data?.partial ? data.complete_from_height : undefined
    const serverRows: ActivityItem[] = Array.isArray(data?.items) ? data.items.slice(0, PAGE_SIZE) : []
    const useCache = data?.network_id && cacheActive.value && data.network_id === query.network
    const keepHistoryPage = useCache && query.offset > 0 && rowsFromCache && rowsQuery === query.key && items.value.length > 0
    if (!keepHistoryPage) {
      items.value = serverRows
      rowsQuery = query.key
      rowsFromCache = false
    }
    if (query.offset === 0) liveFirstPage = serverRows
    const serverTotal = typeof data?.total === 'number' ? data.total : serverRows.length
    total.value = useCache ? Math.max(serverTotal, knownCacheTotal) : serverTotal
    if (useCache) {
                                                                            
                                                                           
      void cacheMessagePage({ ...data, items: serverRows }).then(() => {
        if (isCurrentQuery(query.key, version)) void loadCached()
      }).catch(() => {
        if (isCurrentQuery(query.key, version)) messageHistory.error = 'userActivity.cacheUnavailable'
      })
    }
  }
  loading.value = false
}

function load(forceRefresh = false) {
  errorMsg.value = ''
  if (walletNotice.value || !props.node) {
    unsubscribe('user_activity', onPush)
    requestTimeout.clear()
    loading.value = false
    return
  }
  loading.value = true
  requestTimeout.restart()
  const kind = selectedKind.value === 'ALL' ? '' : selectedKind.value
  const send = forceRefresh ? refreshSubscription : subscribe
  send('user_activity', { node: props.node, address: activityAddress.value, kind, offset: String(offset.value), limit: String(PAGE_SIZE) }, onPush)
}

watch([activityAddress, walletNotice, () => props.node, selectedKind, page, () => baseHttp(), () => messageHistory.network], ([address, notice, node, kind, , backend, network], previous) => {
  const [previousAddress, previousNotice, previousNode, previousKind, , previousBackend, previousNetwork] = previous
  if (address !== previousAddress || notice !== previousNotice || node !== previousNode || kind !== previousKind || backend !== previousBackend || network !== previousNetwork) {
    if (page.value !== 1) {
      page.value = 1
      return
    }
  }
  load(!!previous.length && (network !== previousNetwork || backend !== previousBackend))
}, { immediate: true })
watch([() => messageHistory.version, cacheActive, () => cacheQuery.value.key], () => { void loadCached() }, { immediate: true })
onUnmounted(() => {
  disposed = true
  displayVersion++
  cacheReadQueued = false
  requestTimeout.clear()
  unsubscribe('user_activity', onPush)
})

function kindLabel(k: string): string {
  return t(`userActivity.kind.${k}`, k)
}
function kindClass(k: string): string {
  if (k === 'TRANSFER_IN') return 'kind-good'
  if (k === 'SLASH_PENALTY' || k === 'KICKED' || k === 'LIQUIDATION' || k === 'ADL' || k === 'DKG_DISQUALIFIED' || k === 'RECHARGE_REJECTED' || k === 'RENT_SWEEP') return 'kind-bad'
  if (k === 'BLOCK_REWARD_PROPOSER' || k === 'BLOCK_REWARD_ACTIVE' || k === 'SLASH_DIVIDEND' || k === 'MINER_EXIT_UNLOCK' || k === 'RECHARGE_FINALIZED' || k === 'TRANSITION_JOIN' || k === 'FEE_REFUND') return 'kind-good'
  return 'kind-neutral'
}
function fmtAmount(rec: ActivityRec): string {
  if (!rec.amount) return '-'
  const sign = rec.kind === 'TRANSFER_IN' ? '+' : rec.kind === 'TRANSFER_OUT' || rec.kind === 'SLASH_PENALTY' || rec.kind === 'LIQUIDATION' || rec.kind === 'RECHARGE_REJECTED' ? '-' : ''
  return `${sign}${formatAssetAmount(rec.amount, rec.token)} ${assetDisplayLabel(rec.token)}`.trim()
}
</script>

<template>
  <div class="ua-panel">
    <div class="ua-toolbar">
      <div class="ua-title">
        <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"><path d="M4 4h16c1.1 0 2 .9 2 2v12c0 1.1-.9 2-2 2H4c-1.1 0-2-.9-2-2V6c0-1.1.9-2 2-2z"/><polyline points="22,6 12,13 2,6"/></svg>
        <div class="ua-title-text">
          <span class="ua-title-heading">
            <span>{{ t('userActivity.title') }}</span>
            <span v-if="!walletNotice && (cacheActive || messageHistory.gap || coverageNotice)" class="ua-history-hint">
              <button type="button" class="ua-history-help" :aria-label="t('userActivity.historyInfo')" :aria-describedby="historyHintId">?</button>
              <span :id="historyHintId" class="ua-history-tooltip" role="tooltip">
                <span class="ua-history-note">{{ t('userActivity.cachePolicy') }}</span>
                <span v-if="coverageNotice" class="ua-history-note">{{ coverageNotice }}</span>
                <span v-if="messageHistory.gap" class="ua-history-note">{{ t('userActivity.cacheGap') }}</span>
              </span>
            </span>
          </span>
          <span class="ua-subtitle">{{ t('userActivity.subtitle') }}</span>
        </div>
      </div>

      <div class="ua-controls">
        <div class="ctrl-group">
          <label>{{ t('userActivity.filter') }}</label>
          <select v-model="selectedKind" class="ua-select type-select">
            <option v-for="k in USER_ACTIVITY_KIND_OPTIONS" :key="k" :value="k">
              {{ k === 'ALL' ? t('userActivity.all') : kindLabel(k) }}
            </option>
          </select>
        </div>

        <button class="ua-btn" :disabled="loading || !!walletNotice" @click="load(true)">
          <svg v-if="!loading" xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-9-9c2.52 0 4.93 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/></svg>
          <svg v-else xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" class="spin"><path d="M21 12a9 9 0 1 1-9-9"/></svg>
          {{ loading ? t('userActivity.loading') : t('userActivity.refresh') }}
        </button>
      </div>
    </div>

    <div v-if="walletNotice" class="ua-empty">{{ t(walletNotice) }}</div>
    <div v-if="!walletNotice && messageHistory.error" class="ua-error">{{ t(messageHistory.error) }}</div>
    <div v-if="!walletNotice && errorMsg" class="ua-error">{{ errorMsg }}</div>
    <div v-if="!walletNotice && !errorMsg && items.length === 0 && cacheLoading" class="ua-cache-loading" role="status">{{ t('userActivity.loading') }}</div>
    <div v-if="!walletNotice && !errorMsg && items.length === 0 && !loading && !cacheLoading" class="ua-empty">{{ t(coverageNotice || messageHistory.gap ? 'userActivity.emptyRetained' : 'userActivity.empty') }}</div>

    <div v-if="total > 0" class="ua-count-badge">{{ total }}</div>

    <div v-if="items.length > 0" class="ua-table-wrap">
      <table class="ua-table">
        <thead>
          <tr>
            <th>{{ t('userActivity.height') }}</th>
            <th>{{ t('userActivity.kindCol') }}</th>
            <th>{{ t('userActivity.amount') }}</th>
            <th>{{ t('userActivity.ref') }}</th>
            <th>{{ t('userActivity.note') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="it in items" :key="it.key" class="ua-row">
            <td class="mono ua-c-height">{{ it.record.height }}</td>
            <td class="ua-c-kind"><span class="kind-tag" :class="kindClass(it.record.kind)">{{ kindLabel(it.record.kind) }}</span></td>
            <td class="mono val ua-c-amount" :data-label="t('userActivity.amount')">
              <span class="ua-asset-amount">
                <AssetIcon v-if="it.record.token" :asset="it.record.token" :size="18" />
                <span>{{ fmtAmount(it.record) }}</span>
              </span>
            </td>
            <td class="mono addr trunc ua-c-ref" :data-label="t('userActivity.ref')" :title="it.record.ref || ''">
              <a v-if="/^0x[0-9a-f]{64}$/i.test(it.record.tx_id || '')" :href="detailRouteHref('tx', it.record.tx_id!, props.node)">{{ it.record.ref || it.record.tx_id }}</a>
              <span v-else>{{ it.record.ref || '-' }}</span>
            </td>
            <td class="addr trunc ua-c-note" :data-label="t('userActivity.note')" :title="it.record.note || ''">{{ it.record.note || '-' }}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <Pagination :page="page" :page-size="PAGE_SIZE" :total="total" @update:page="p => page = p" />
  </div>
</template>

<style scoped>
.ua-panel {
  width: 100%;
  background: rgba(13, 17, 23, 0.6);
  border: 1px solid rgba(255, 255, 255, 0.07);
  border-radius: 20px;
  padding: 24px;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.ua-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 16px;
}

.ua-title-text { display: flex; flex-direction: column; line-height: 1.25; }
.ua-title-heading { position: relative; display: flex; align-items: center; gap: 7px; }
.ua-history-hint { display: inline-flex; }
.ua-history-help {
  display: inline-flex; align-items: center; justify-content: center;
  width: 17px; height: 17px; padding: 0; border: 1px solid #64748b;
  border-radius: 50%; background: transparent; color: #94a3b8;
  font-size: 11px; font-weight: 600; line-height: 1; cursor: help;
}
.ua-history-help:hover, .ua-history-help:focus-visible { color: #cbd5e1; border-color: #94a3b8; }
.ua-history-help:focus-visible { outline: 2px solid #818cf8; outline-offset: 3px; }
.ua-history-tooltip {
  position: absolute; z-index: 30; top: calc(100% + 8px); left: 0;
  width: min(320px, calc(100vw - 100px)); padding: 10px 12px;
  border: 1px solid #334155; border-radius: 8px; background: #0f172a;
  color: #cbd5e1; box-shadow: 0 8px 24px #0005;
  font-size: 12px; font-weight: 400; line-height: 1.6; white-space: normal;
  opacity: 0; visibility: hidden; transition: opacity .15s;
}
.ua-history-hint:hover .ua-history-tooltip,
.ua-history-hint:focus-within .ua-history-tooltip { opacity: 1; visibility: visible; }
.ua-history-note { display: block; }
.ua-history-note + .ua-history-note { margin-top: 8px; }
.ua-subtitle { font-size: 0.68rem; font-weight: 500; color: #64748b; margin-top: 2px; }
.ua-title {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 1rem;
  font-weight: 800;
  color: #e2e8f0;
}

.ua-controls { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.ctrl-group { display: flex; align-items: center; gap: 6px; }
.ctrl-group label {
  font-size: 0.65rem; font-weight: 800; color: #475569;
  text-transform: uppercase; letter-spacing: 0.04em; white-space: nowrap;
}

.ua-select {
  background: #000;
  border: 1px solid rgba(255, 255, 255, 0.12);
  border-radius: 8px;
  color: #e2e8f0;
  font-size: 0.8rem;
  padding: 6px 10px;
  outline: none;
  cursor: pointer;
  transition: border-color 0.2s;
}
.ua-select:hover { border-color: rgba(99, 102, 241, 0.4); }
.type-select { min-width: 200px; }

.ua-btn {
  display: flex; align-items: center; gap: 6px;
  background: #6366f1; color: #fff;
  border: none; border-radius: 10px;
  padding: 8px 16px; font-size: 0.85rem; font-weight: 700;
  cursor: pointer; transition: all 0.2s;
}
.ua-btn:hover:not(:disabled) { background: #4f46e5; transform: translateY(-1px); }
.ua-btn:disabled { opacity: 0.6; cursor: default; }

.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }

.ua-error {
  color: #f87171; font-size: 0.8rem;
  background: rgba(239, 68, 68, 0.08);
  border: 1px solid rgba(239, 68, 68, 0.2);
  border-radius: 8px; padding: 10px 14px;
}
.ua-empty { color: #475569; font-size: 0.8rem; text-align: center; padding: 40px 0; }
.ua-count-badge { font-size: 0.65rem; font-weight: 800; color: #6366f1; text-align: right; }

.ua-table-wrap {
  overflow-x: auto;
  border-radius: 12px;
  border: 1px solid rgba(255, 255, 255, 0.05);
}

.ua-table { width: 100%; border-collapse: collapse; font-size: 0.75rem; }
.ua-table th {
  background: rgba(0, 0, 0, 0.3);
  color: #475569;
  font-size: 0.6rem; font-weight: 800;
  text-transform: uppercase; letter-spacing: 0.05em;
  padding: 10px 14px; text-align: left; white-space: nowrap;
}
.ua-row { border-top: 1px solid rgba(255, 255, 255, 0.03); transition: background 0.15s; }
.ua-row:hover { background: rgba(99, 102, 241, 0.07); }
.ua-table td { padding: 9px 14px; color: #94a3b8; white-space: nowrap; }

.mono { font-family: 'JetBrains Mono', monospace; }
.addr { color: #64748b; }
.val { color: #e2e8f0; }
.ua-asset-amount { display: inline-flex; align-items: center; gap: 7px; min-width: 0; }
.ua-asset-amount > span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.trunc { max-width: 240px; overflow: hidden; text-overflow: ellipsis; }

.kind-tag {
  display: inline-block;
  font-size: 0.6rem; font-weight: 700;
  padding: 2px 6px; border-radius: 4px;
  border: 1px solid;
  white-space: nowrap;
}
.kind-good { color: #34d399; border-color: rgba(52, 211, 153, 0.35); background: rgba(52, 211, 153, 0.08); }
.kind-bad  { color: #f87171; border-color: rgba(248, 113, 113, 0.35); background: rgba(248, 113, 113, 0.08); }
.kind-neutral { color: #a5b4fc; border-color: rgba(165, 180, 252, 0.35); background: rgba(165, 180, 252, 0.08); }

@media (max-width: 768px) {
  .ua-panel { padding: 10px; gap: 8px; border-radius: 12px; box-sizing: border-box; }
  .ua-toolbar { gap: 8px; }
  .ua-subtitle, .ctrl-group label { display: none; }
  .ua-controls { width: 100%; display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 6px; }
  .ctrl-group { min-width: 0; }
  .type-select { min-width: 0; width: 100%; }
  .ua-select { height: 34px; padding: 0 8px; }
  .ua-btn { height: 34px; padding: 0 10px; font-size: 0.78rem; justify-content: center; }
  .ua-table-wrap { overflow: visible; border: 0; border-radius: 0; }
  .ua-table, .ua-table tbody { display: block; width: 100%; }
  .ua-table thead { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0,0,0,0); white-space: nowrap; border: 0; }
  .ua-table tbody { display: flex; flex-direction: column; gap: 7px; }
  .ua-row {
    display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); row-gap: 5px; column-gap: 0;
    padding: 8px 10px; border-radius: 10px; background: rgba(15, 23, 42, 0.6); border: 1px solid rgba(148, 163, 184, 0.14);
  }
  .ua-table td { display: block; padding: 0; white-space: normal; min-width: 0; max-width: none; overflow-wrap: anywhere; font-size: 0.75rem; }
  .ua-table td[data-label]::before {
    content: attr(data-label); display: block; font-family: var(--font-main, sans-serif);
    font-size: 10px; line-height: 1.2; color: #64748b; margin-bottom: 1px;
  }
  .ua-c-kind { order: 1; padding-right: 6px; padding-bottom: 5px; border-bottom: 1px solid rgba(148, 163, 184, 0.12); align-self: center; }
  .ua-c-height { order: 2; padding-left: 6px; padding-bottom: 5px; border-bottom: 1px solid rgba(148, 163, 184, 0.12); text-align: right; color: #94a3b8; align-self: center; }
  .ua-c-amount {
    order: 3; grid-column: 1 / -1; display: flex!important; justify-content: space-between; align-items: center; gap: 8px;
    font-size: 0.86rem; font-weight: 700;
  }
  .ua-c-amount::before { display: inline!important; margin-bottom: 0!important; flex-shrink: 0; }
  .ua-c-ref { order: 4; padding-right: 6px; }
  .ua-c-note { order: 5; padding-left: 6px; }
}
</style>
