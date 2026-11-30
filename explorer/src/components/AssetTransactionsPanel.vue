<script setup lang="ts">
import HistoryNotice from './HistoryNotice.vue'
import { historySyncNotice } from '../historySyncUi'
import { ref, shallowRef, watch, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronLeft, ChevronRight, ChevronsLeft, RefreshCw, History } from 'lucide-vue-next'
import { APIRequestError, fetchAssetTransactions, fetchToken } from '../api'
import type { AssetTransactionsPage } from '../assetTransactions'
import { baseHttp } from '../explorerStore'
import { detailRouteHref } from '../detailRoutes'
import { fmtAmt } from '../utils'
const props = defineProps<{ node: string; assetId: string }>()
const { locale } = useI18n()
const text = (zh: string, en: string) => locale.value === 'en' ? en : zh
const page = shallowRef<AssetTransactionsPage>()
const metadata = shallowRef<{ symbol?: string; decimals?: number }>()
const loading = ref(false), error = ref(''), expired = ref(false), limit = ref(50), pageIndex = ref(0)
const cursors = ref([''])
let controller: AbortController | undefined
let generation = 0
function amount(raw?: string) { return raw === undefined ? '—' : metadata.value?.decimals === undefined ? `${raw} raw` : fmtAmt(raw, metadata.value.decimals) }
function short(value: string) { return value.length > 25 ? `${value.slice(0, 12)}…${value.slice(-10)}` : value }
async function load(index = pageIndex.value, cursor = cursors.value[index] || '') {
  controller?.abort(); const request = new AbortController(); controller = request
  const sequence = ++generation
  loading.value = true; error.value = ''; expired.value = false
  const timeout = setTimeout(() => request.abort(), 20_000)
  try {
    const result = await fetchAssetTransactions(props.assetId, { cursor, limit: limit.value, signal: request.signal })
    if (sequence !== generation || request.signal.aborted) return
    page.value = result; pageIndex.value = index
    cursors.value = [...cursors.value.slice(0, index), cursor]
  } catch (cause) {
    if (sequence !== generation) return
    expired.value = cause instanceof APIRequestError && cause.status === 409
    error.value = expired.value ? text('交易窗口已更新，请刷新第一页。', 'The transaction window changed. Refresh the first page.')
      : request.signal.aborted ? text('查询超时，请重试。', 'Request timed out. Please retry.')
      : cause instanceof APIRequestError && cause.status === 503 ? text('最近交易缓存正在准备，请稍后刷新。', 'The transaction cache is preparing. Refresh shortly.')
      : cause instanceof Error ? cause.message : String(cause)
  } finally { clearTimeout(timeout); if (sequence === generation) loading.value = false }
}
function first() { page.value = undefined; pageIndex.value = 0; cursors.value = ['']; void load(0, '') }
watch(() => [props.node, props.assetId, baseHttp()] as const, ([node, asset], _old, cleanup) => {
  generation++; controller?.abort(); metadata.value = undefined; first()
  const request = new AbortController(), timeout = setTimeout(() => request.abort(), 15_000)
  cleanup(() => { request.abort(); clearTimeout(timeout) })
  void fetchToken(node, asset, { signal: request.signal }).then(result => {
    if (request.signal.aborted || result?.token?.address !== asset) return
    const token = result.token
    metadata.value = { symbol: typeof token.symbol === 'string' ? token.symbol : undefined,
      decimals: Number.isInteger(token.decimals) && token.decimals >= 0 && token.decimals <= 255 ? token.decimals : undefined }
  }).catch(() => {}).finally(() => clearTimeout(timeout))
}, { immediate: true, flush: 'sync' })
watch(limit, first)
onUnmounted(() => { generation++; controller?.abort() })
</script>
<template>
  <section class="recent-panel" data-testid="asset-transactions">
    <header><div><h2><History :size="23" />{{ metadata?.symbol || text('资产', 'Asset') }} · {{ text('最近交易', 'Recent transactions') }} <HistoryNotice :notice="historySyncNotice(page?.history_sync, locale)" /></h2>
      <p>{{ text('每个资产保留最近 1,000 笔交易摘要，按区块高度与块内顺序倒序排列。', 'The latest 1,000 summaries per asset, newest block and transaction first.') }}</p></div>
      <button class="icon" :disabled="loading" :aria-busy="loading" :title="text('刷新最近交易', 'Refresh recent transactions')" :aria-label="text('刷新最近交易', 'Refresh recent transactions')" @click="first"><RefreshCw :size="19" :class="{ spinning: loading }" /></button>
    </header>
    <p class="identity"><span>AssetID</span><code>{{ assetId }}</code></p>
    <div class="toolbar"><label>{{ text('每页', 'Per page') }} <select v-model.number="limit" :disabled="loading" :aria-label="text('每页交易数', 'Transactions per page')"><option v-for="n in [25,50,100,200]" :key="n" :value="n">{{ n }}</option></select></label>
      <span>{{ text(`第 ${pageIndex + 1} 页`, `Page ${pageIndex + 1}`) }}<template v-if="page"> · {{ text(`当前缓存 ${page.retained_count} 笔`, `${page.retained_count} cached`) }}</template></span>
    </div>
    <p v-if="loading" role="status" class="state">{{ text('正在查询最近交易…', 'Loading transactions…') }}</p>
    <div v-else-if="error" class="state error" role="alert">{{ error }} <button @click="expired ? first() : load()">{{ text('重试', 'Retry') }}</button></div>
    <div v-else-if="page?.items.length" class="table-scroll"><table><thead><tr><th>{{ text('交易', 'Transaction') }}</th><th>{{ text('类型 / 状态', 'Type / status') }}</th><th>{{ text('发起方 → 接收方', 'Sender → recipient') }}</th><th>{{ text('申报数量', 'Declared amount') }}</th><th>{{ text('区块', 'Block') }}</th></tr></thead>
      <tbody><tr v-for="tx in page.items" :key="tx.tx_id" data-testid="asset-transaction-row">
        <td><a :href="detailRouteHref('tx',tx.tx_id,node)" :title="tx.tx_id"><code>{{ short(tx.tx_id) }}</code></a></td>
        <td>{{ tx.tx_type }}<small :class="tx.status === 'SUCCEED' ? 'success' : 'failure'">{{ tx.status === 'SUCCEED' ? text('成功','Succeeded') : tx.status === 'FAILED' ? text('失败','Failed') : tx.status }}</small></td>
        <td class="addresses"><template v-for="(address,i) in [tx.from_address, tx.to_address]" :key="i"><template v-if="address"><span v-if="i"> → </span><a v-if="/^0x[0-9a-f]{40}$/i.test(address)" :href="detailRouteHref('address',address,node)" :title="address"><code>{{ short(address) }}</code></a><code v-else :title="address">{{ short(address) }}</code></template></template></td>
        <td class="amount" :title="tx.amount">{{ amount(tx.amount) }}</td><td><a :href="detailRouteHref('block',String(tx.height),node)">#{{ tx.height }}</a></td>
      </tr></tbody></table></div>
    <p v-else-if="page" class="state" role="status">{{ text('当前缓存范围内暂无此资产的交易。', 'No transactions for this asset in the cached range.') }}</p>
    <footer><div class="coverage">
      <p>{{ text('摘要中的数量是交易申报值，失败交易不代表到账；挂单及多资产操作不推算成交金额。', 'Amounts are declared by the transaction; failed transactions do not imply settlement. Order execution amounts are not inferred.') }}</p>
      <p v-if="page">{{ text('历史覆盖', 'History coverage') }} #{{ page.first_height }}–#{{ page.indexed_height }}<span v-if="page.indexed_height < page.sync_height"> · {{ text(`补录中，目标 #${page.sync_height}`, `Backfilling to #${page.sync_height}`) }}</span> · {{ text('来源', 'Source') }} {{ page.source_node }}</p>
      <p v-if="page && page.first_height > 1">{{ text('更早的历史未纳入本缓存；已有区块可能已被裁剪。', 'Earlier history is outside this cache; original blocks may have been pruned.') }}</p>
      <p v-if="page?.coverage_gaps">{{ text(`历史存在 ${page.coverage_gaps} 段缺口，最近一段为 #${page.last_gap_start}–#${page.last_gap_end}；此前已缓存的摘要仍保留。`, `History has ${page.coverage_gaps} gaps, most recently #${page.last_gap_start}–#${page.last_gap_end}. Previously cached summaries are retained.`) }}</p>
      <p>{{ text('收录交易中明确指定的资产及可从执行记录确认的关联。自动租金、资金费等系统事件不作为独立交易列出。', 'Includes explicit AssetIDs and associations confirmed by execution records. Automatic rent and funding events are not separate transactions.') }}</p>
      <p v-if="page?.unresolved_transactions">{{ text(`覆盖区间内有 ${page.unresolved_transactions} 笔引用型交易缺少资产关联上下文，未分配到资产列表。`, `${page.unresolved_transactions} reference-only transactions in this range lack asset context and are not assigned to asset lists.`) }}</p>
    </div><div class="pager">
      <button :disabled="loading || pageIndex === 0" :title="text('第一页','First page')" :aria-label="text('第一页','First page')" @click="first"><ChevronsLeft :size="18" /></button>
      <button :disabled="loading || pageIndex === 0" :title="text('上一页','Previous page')" :aria-label="text('上一页','Previous page')" @click="load(pageIndex-1)"><ChevronLeft :size="18" /></button>
      <button :disabled="loading || !!error || !page?.has_more" :title="text('下一页','Next page')" :aria-label="text('下一页','Next page')" @click="load(pageIndex+1,page!.next_cursor)"><ChevronRight :size="18" /></button>
    </div></footer>
  </section>
</template>
<style scoped>
.recent-panel{padding:24px;border:1px solid var(--border-color,#26324a);border-radius:22px;background:var(--bg-card,#0c1120);color:var(--text-primary,#e2e8f0)}header{display:flex;justify-content:space-between;gap:16px}h2{display:flex;align-items:center;gap:12px;font-size:21px;margin:0 0 10px}p{color:var(--text-secondary,#94a3b8);line-height:1.65;margin:5px 0;font-size:13px}button,select{font:inherit;color:inherit;border:1px solid var(--border-color,#26324a);border-radius:10px;background:var(--bg-secondary,#141b2d);padding:8px;cursor:pointer}button:disabled{opacity:.4;cursor:default}.icon,.pager button{display:inline-flex;align-items:center;justify-content:center;width:40px;height:40px;flex-shrink:0}.identity{display:flex;gap:12px;flex-wrap:wrap;padding:14px 0}.identity code{overflow-wrap:anywhere;color:var(--text-primary,#cbd5e1)}.toolbar{display:flex;justify-content:space-between;align-items:center;gap:16px;margin:12px 0;font-size:13px;color:var(--text-secondary,#94a3b8)}.table-scroll{overflow-x:auto}table{width:100%;border-collapse:collapse;font-size:13px}th{text-align:left;color:var(--text-secondary,#94a3b8);font-weight:500}td,th{padding:15px 10px;border-bottom:1px solid var(--border-color,#202b40)}td{white-space:nowrap}a{color:#a5b4fc;text-decoration:none}a:hover{text-decoration:underline}small{display:block;margin-top:5px}.success{color:#34d399}.failure,.error{color:#fb7185}.amount{font-variant-numeric:tabular-nums}.state{padding:40px 0;text-align:center}footer{display:flex;justify-content:space-between;align-items:flex-end;gap:18px;margin-top:20px}.coverage{max-width:850px}.pager{display:flex;gap:7px}.spinning{animation:spin 1s linear infinite}@keyframes spin{to{transform:rotate(360deg)}}@media(max-width:700px){.recent-panel{padding:16px}footer{flex-direction:column;align-items:stretch}.pager{justify-content:flex-end}}@media(prefers-reduced-motion:reduce){.spinning{animation:none}}
</style>
