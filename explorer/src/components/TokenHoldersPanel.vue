<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronLeft, ChevronRight, ChevronsLeft, RefreshCw, Users } from 'lucide-vue-next'
import { APIRequestError, fetchToken, fetchTokenHolders } from '../api'
import { isCanonicalSessionAddress, isCanonicalUserAddress } from '../dexAccountAddress'
import { detailRouteHref } from '../detailRoutes'
import { baseHttp } from '../explorerStore'
import { fmtAmt } from '../utils'
import type { TokenHoldersPage } from '../tokenHolders'

const props = defineProps<{ node: string; assetId: string }>()
const { locale } = useI18n()
const text = (zh: string, en: string) => locale.value === 'en' ? en : zh
const page = shallowRef<TokenHoldersPage>()
const loading = ref(false)
const error = ref('')
const invalidCursor = ref(false)
const limit = ref(50)
const pageNumber = ref(1)
const cursors = ref([''])
const cursorIndex = ref(0)
const metadata = shallowRef<{ name?: string; symbol?: string; decimals?: number; chain?: string; contract?: string }>()
const metadataError = ref(false)
const lockFields = [
  ['miner_locked_balance', '矿工质押', 'Miner stake'],
  ['liquid_locked_balance', '流动性锁定', 'Liquidity lock'],
  ['witness_locked_balance', '见证者质押', 'Witness stake'],
  ['leverage_locked_balance', '杠杆锁定', 'Leverage lock'],
  ['order_frozen_balance', '挂单冻结', 'Order frozen'],
] as const
const rows = computed(() => (page.value?.items || []).map(holder => ({
  ...holder,
  locked: lockFields.reduce((sum, [field]) => sum + BigInt(holder[field]), 0n).toString(),
  isAccount: isCanonicalUserAddress(holder.address) || isCanonicalSessionAddress(holder.address),
})))
let request: AbortController | undefined
let generation = 0
let lastAttempt = { cursor: '', direction: 'first' as 'first' | 'same' | 'previous' | 'next' }

function copy(value: string) { void navigator.clipboard.writeText(value) }

function amount(raw: string): string {
                                                                            
                                                                      
  return metadata.value?.decimals === undefined ? `${raw} raw` : fmtAmt(raw, metadata.value.decimals)
}

async function load(cursor = cursors.value[cursorIndex.value] || '', direction = 'same' as typeof lastAttempt.direction) {
  request?.abort()
  const controller = new AbortController()
  request = controller
  const sequence = ++generation
  const assetID = props.assetId
  lastAttempt = { cursor, direction }
  loading.value = true
  error.value = ''
  invalidCursor.value = false
  const timeout = setTimeout(() => controller.abort(), 20_000)
  try {
    const result = await fetchTokenHolders(assetID, { limit: limit.value, cursor, signal: controller.signal })
    if (sequence !== generation || controller.signal.aborted) return
    if (result.asset_id !== assetID) throw new Error('Unexpected AssetID in holder page')
    page.value = result
    if (direction === 'first') { cursors.value = ['']; cursorIndex.value = 0; pageNumber.value = 1 }
    if (direction === 'previous') { cursorIndex.value--; pageNumber.value-- }
    if (direction === 'next') {
      cursors.value = [...cursors.value.slice(0, cursorIndex.value + 1), cursor]
                                                                    
      if (cursors.value.length > 100) cursors.value.shift()
      cursorIndex.value = cursors.value.length - 1
      pageNumber.value++
    }
  } catch (cause) {
    if (sequence !== generation) return
    invalidCursor.value = cause instanceof APIRequestError && cause.status === 409
    error.value = controller.signal.aborted
      ? text('查询超时，请刷新重试。', 'The request timed out. Refresh to retry.')
      : invalidCursor.value
        ? text('持有者索引已更新，请刷新第一页。', 'The holder index has changed. Refresh the first page.')
        : cause instanceof APIRequestError && cause.status === 503
          ? text('持有者索引暂不可用，请稍后刷新。', 'The holder index is unavailable. Refresh again shortly.')
          : (cause instanceof Error ? cause.message : String(cause))
  } finally {
    clearTimeout(timeout)
    if (sequence === generation) loading.value = false
  }
}

function firstPage() {
  page.value = undefined
  cursors.value = ['']
  cursorIndex.value = 0
  pageNumber.value = 1
  void load('', 'first')
}

watch(() => [props.assetId, props.node, baseHttp()] as const, ([assetID, node], _old, onCleanup) => {
  generation++
  request?.abort()
  metadata.value = undefined
  metadataError.value = false
  firstPage()
  const controller = new AbortController()
  const timeout = setTimeout(() => controller.abort(), 15_000)
  onCleanup(() => { controller.abort(); clearTimeout(timeout) })
  void fetchToken(node, assetID, { signal: controller.signal }).then(result => {
    if (controller.signal.aborted) return
    if (result.error || !result.token || result.token.address !== assetID) throw new Error('Token metadata unavailable')
    const token = result.token
    metadata.value = {
      chain: ['bridged', 'TOKEN_BRIDGED'].includes(token.type) ? token.native_chain : undefined,
      contract: ['bridged', 'TOKEN_BRIDGED'].includes(token.type) ? token.native_contract : undefined,
      name: typeof token.name === 'string' ? token.name : undefined,
      symbol: typeof token.symbol === 'string' ? token.symbol : undefined,
      decimals: Number.isInteger(token.decimals) && token.decimals >= 0 && token.decimals <= 255 ? token.decimals : undefined,
    }
  }).catch(() => { if (!controller.signal.aborted) metadataError.value = true }).finally(() => clearTimeout(timeout))
}, { immediate: true, flush: 'sync' })
watch(limit, firstPage)
onUnmounted(() => { generation++; request?.abort() })
</script>

<template>
  <section class="holders-panel" aria-labelledby="holders-title" data-testid="token-holders">
    <header class="holders-heading">
      <div class="holders-title-row">
        <span class="holders-orb"><Users :size="24" aria-hidden="true" /></span>
        <div><h2 id="holders-title">{{ metadata?.symbol || metadata?.name || text('Token', 'Token') }} · {{ text('持有者', 'Holders') }}</h2>
          <p>{{ text('总持有量为已落账数量：账户余额、冻结与质押，加上仓位保证金、挑战贡献等归属资产；不含未结算盈亏或资金费。', 'Holdings are posted amounts: account balances, frozen funds and stakes, plus claims such as position margin and challenge contributions. Unsettled P&L and funding are excluded.') }}</p>
        </div>
      </div>
      <button class="holders-icon" :disabled="loading" :aria-busy="loading" :title="text('刷新持有者', 'Refresh holders')" :aria-label="text('刷新持有者', 'Refresh holders')" @click="firstPage">
        <RefreshCw :size="19" :class="{ spinning: loading }" aria-hidden="true" />
      </button>
    </header>
    <p class="holders-asset-id"><span>AssetID</span><code>{{ assetId }}</code> <button @click="copy(assetId)">{{ text('复制', 'Copy') }}</button></p>
    <p v-if="metadata?.chain" class="holders-asset-id"><span>{{ metadata.chain.toUpperCase() }}</span><template v-if="metadata.contract"><code>{{ metadata.contract }}</code> <button @click="copy(metadata.contract)">{{ text('复制原链合约', 'Copy source contract') }}</button></template><span v-else>{{ text('原生币', 'Native coin') }}</span></p>
    <p v-if="metadataError || (metadata && metadata.decimals === undefined)" class="holders-note">{{ text('暂未取得资产精度，数量按原始最小单位显示。', 'Asset precision is unavailable; amounts are shown in raw smallest units.') }}</p>
    <div class="holders-toolbar">
      <label>{{ text('每页', 'Per page') }} <select v-model.number="limit" :disabled="loading" :aria-label="text('每页持有者数', 'Holders per page')"><option v-for="size in [25, 50, 100, 200]" :key="size" :value="size">{{ size }}</option></select></label>
      <span>{{ text(`第 ${pageNumber} 页`, `Page ${pageNumber}`) }}<template v-if="page && !loading && !error"> · {{ text(`${page.items.length} 位持有者`, `${page.items.length} holders`) }}</template></span>
    </div>
    <div v-if="loading" class="holders-state" role="status">{{ text('正在查询持有者…', 'Loading holders…') }}</div>
    <div v-else-if="error" class="holders-state holders-error" role="alert">{{ error }}
      <button @click="invalidCursor ? firstPage() : load(lastAttempt.cursor, lastAttempt.direction)">{{ text('重试', 'Retry') }}</button>
    </div>
    <div v-else-if="page?.items.length" class="holders-table-scroll">
      <table><thead><tr>
        <th>{{ text('持有者', 'Holder') }}</th><th>{{ text('总持有量', 'Total holdings') }}</th>
        <th>{{ text('账户余额', 'Account balance') }}</th><th>{{ text('冻结 / 质押', 'Frozen / staked') }}</th>
        <th>{{ text('保证金等归属资产', 'Margin and other claims') }}</th>
      </tr></thead><tbody>
        <tr v-for="holder in rows" :key="holder.address" data-testid="holder-row">
          <td class="holder-address"><a v-if="holder.isAccount" :href="detailRouteHref('address', holder.address, node)"><code>{{ holder.address }}</code></a>
            <template v-else><code>{{ holder.address }}</code><small class="protocol-label">{{ text('协议账户', 'Protocol account') }}</small></template>
          </td>
          <td class="holder-amount holder-total" :title="holder.total">{{ amount(holder.total) }}</td>
          <td class="holder-amount" :title="holder.balance">{{ amount(holder.balance) }}</td>
          <td class="holder-amount"><details v-if="holder.locked !== '0'"><summary :title="holder.locked">{{ amount(holder.locked) }}</summary>
            <dl><template v-for="[field, zh, en] in lockFields" :key="field"><template v-if="holder[field] !== '0'"><dt>{{ text(zh, en) }}</dt><dd :title="holder[field]">{{ amount(holder[field]) }}</dd></template></template></dl>
          </details><span v-else>{{ amount('0') }}</span></td>
          <td class="holder-amount" :title="holder.claim_total">{{ amount(holder.claim_total) }}</td>
        </tr>
      </tbody></table>
    </div>
    <div v-else-if="page" class="holders-state" role="status">{{ text('此页暂无持有者。', 'There are no holders on this page.') }}</div>
    <footer class="holders-footer">
      <div><p>{{ text('按地址排序；翻页时显示当前状态，各页可能对应不同区块高度。', 'Ordered by address. Pages show current state and may reflect different block heights.') }}</p>
        <p v-if="page" class="holders-coverage">{{ text('索引高度', 'Indexed height') }} #{{ page.indexed_height }}<span :title="page.source_node"> · {{ text('来源', 'Source') }} {{ page.source_node }}</span></p>
      </div>
      <div class="holders-pager">
        <button :disabled="loading || pageNumber === 1" :aria-label="text('第一页', 'First page')" :title="text('第一页', 'First page')" @click="firstPage"><ChevronsLeft :size="17" aria-hidden="true" /></button>
        <button :disabled="loading || cursorIndex === 0" :aria-label="text('上一页', 'Previous page')" :title="text('上一页', 'Previous page')" @click="load(cursors[cursorIndex - 1], 'previous')"><ChevronLeft :size="17" aria-hidden="true" /></button>
        <button :disabled="loading || !!error || !page?.has_more" :aria-label="text('下一页', 'Next page')" :title="text('下一页', 'Next page')" @click="load(page!.next_cursor, 'next')"><ChevronRight :size="17" aria-hidden="true" /></button>
      </div>
    </footer>
  </section>
</template>

<style scoped>
.holders-panel { min-width: 0; padding: 26px; border: 1px solid #252d46; border-radius: 18px; background: linear-gradient(135deg,#10152a,#080d19); color: #cbd5e1; }
.holders-heading,.holders-title-row,.holders-toolbar,.holders-footer,.holders-pager { display: flex; align-items: center; gap: 16px; }
.holders-heading,.holders-toolbar,.holders-footer { justify-content: space-between; }
.holders-heading { align-items: flex-start; }
.holders-title-row { align-items: flex-start; min-width: 0; }
.holders-orb { display: grid; place-items: center; color: #a78bfa; background: #221a3e; border: 1px solid #44336c; border-radius: 13px; width: 48px; height: 48px; flex-shrink: 0; }
h2 { margin: 0; color: #f1f5f9; font-size: 1.25rem; overflow-wrap: anywhere; }
p { margin: 7px 0 0; font-size: .8rem; color: #94a3b8; line-height: 1.6; }
.holders-asset-id { display: flex; align-items: baseline; gap: 10px; margin-top: 22px; padding: 12px 15px; border-radius: 10px; background: #080c17; }
.holders-asset-id span { font-size: .7rem; color: #64748b; flex-shrink: 0; }
.holders-asset-id code { overflow-wrap: anywhere; min-width: 0; color: #c4b5fd; }
button,select { background: #141b2e; color: #cbd5e1; border: 1px solid #334155; border-radius: 9px; padding: 8px 11px; cursor: pointer; }
button { display: inline-flex; align-items: center; justify-content: center; }
button:hover:not(:disabled),select:hover:not(:disabled) { border-color: #8b5cf6; color: #fff; }
button:disabled,select:disabled { opacity: .45; cursor: default; }
.holders-icon { width: 42px; height: 42px; flex-shrink: 0; color: #a5b4fc; }
.holders-toolbar { margin: 22px 0 13px; font-size: .78rem; color: #94a3b8; }
.holders-toolbar label { display: flex; align-items: center; gap: 8px; }
.holders-table-scroll { overflow-x: auto; max-width: 100%; border: 1px solid #20283b; border-radius: 12px; }
table { width: 100%; border-collapse: collapse; text-align: left; font-size: .8rem; }
th { white-space: nowrap; background: #101829; color: #94a3b8; padding: 13px 15px; font-size: .72rem; }
td { padding: 16px 15px; border-top: 1px solid #20283b; vertical-align: top; }
.holder-address { min-width: 200px; max-width: 310px; }
.holder-address code { overflow-wrap: anywhere; font-size: .76rem; }
.holder-address a { color: #a5b4fc; text-decoration: none; }
.holder-address a:hover { text-decoration: underline; }
.protocol-label { display: block; color: #94a3b8; font-size: .66rem; margin-top: 6px; }
.holder-amount { font-family: monospace; min-width: 100px; max-width: 230px; overflow-wrap: anywhere; }
.holder-total { color: #6ee7b7; font-weight: 700; }
summary { cursor: pointer; }
dl { margin: 10px 0 0; font-family: inherit; font-size: .68rem; line-height: 1.6; }
dt { color: #64748b; } dd { margin: 0 0 5px; }
.holders-state { padding: 32px 10px; color: #94a3b8; font-size: .85rem; line-height: 1.7; }
.holders-error { color: #fca5a5; overflow-wrap: anywhere; }.holders-error button { margin-left: 10px; }
.holders-footer { margin-top: 18px; align-items: flex-start; }.holders-footer p { font-size: .72rem; }
.holders-coverage { overflow-wrap: anywhere; }.holders-pager { gap: 7px; flex-shrink: 0; }
.holders-note { color: #fbbf24; }
.spinning { animation: holder-spin 1s linear infinite; } @keyframes holder-spin { to { transform: rotate(360deg); } }
@media (max-width: 760px) { .holders-panel { padding: 16px; }.holders-footer { flex-direction: column; }.holders-title-row { gap: 10px; }.holders-orb { width: 38px; height: 38px; }h2 { font-size: 1.05rem; } }
@media (prefers-reduced-motion: reduce) { .spinning { animation-duration: 2s; } }
</style>
