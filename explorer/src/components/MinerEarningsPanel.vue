<script setup lang="ts">
import HistoryNotice from './HistoryNotice.vue'
import { historySyncNotice } from '../historySyncUi'
import { computed, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { baseHttp } from '../explorerStore'
import { detailRouteHref } from '../detailRoutes'
import { formatMinerFB, isMinerAddress } from '../minerLifecycle'
import { fetchMinerEarnings, formatMinerEarningAmount, minerEarningAssetLabel, MinerEarningsRequestError, type MinerEarningAsset, type MinerEarningsPage, type MinerProducedBlock, type MinerReward, type MinerRewardKind } from '../minerEarnings'

const props = defineProps<{ address: string; refreshToken: number; visible?: boolean }>()
const { locale } = useI18n()
const text = (zh: string, en: string) => locale.value === 'en' ? en : zh
const summary = shallowRef<MinerEarningsPage<MinerEarningAsset>>()
const records = shallowRef<MinerEarningsPage<MinerProducedBlock | MinerReward>>()
const details = shallowRef<MinerEarningsPage<MinerReward>>()
const tab = ref<'blocks' | 'rewards'>('blocks')
const summaryCursor = ref(''), recordCursor = ref(''), detailCursor = ref(''), detailHeight = ref('')
const loading = ref(false), detailLoading = ref(false), error = ref(''), detailError = ref('')
let epoch = 0, detailEpoch = 0, disposed = false
let controller: AbortController | undefined, detailController: AbortController | undefined
let timeout: ReturnType<typeof setTimeout> | undefined, detailTimeout: ReturnType<typeof setTimeout> | undefined
const blockRows = computed(() => tab.value === 'blocks' ? (records.value?.items || []) as MinerProducedBlock[] : [])
const rewardRows = computed(() => tab.value === 'rewards' ? (records.value?.items || []) as MinerReward[] : [])
const active = () => !disposed && props.visible !== false && document.visibilityState !== 'hidden' && isMinerAddress(props.address)
const scope = (page: MinerEarningsPage<unknown>) => `${page.generation}\n${page.source_node}`
const amount = (raw: string, asset: string) => formatMinerEarningAmount(raw, asset)
const short = (address: string) => `${address.slice(0, 8)}…${address.slice(-6)}`
function kindLabel(kind: MinerRewardKind) {
  return kind === 'BLOCK_PROPOSER' ? text('出块奖励', 'Proposer reward') : kind === 'BLOCK_ACTIVE' ? text('活跃分红', 'Active miner reward') : text('现货手续费', 'Spot trading fee')
}
function clearDetail() {
  detailEpoch++; detailController?.abort(); detailController = undefined
  if (detailTimeout !== undefined) clearTimeout(detailTimeout)
  detailTimeout = undefined; details.value = undefined; detailHeight.value = ''; detailCursor.value = ''; detailError.value = ''; detailLoading.value = false
}
function clearPages() { summaryCursor.value = ''; recordCursor.value = ''; records.value = undefined; clearDetail() }
function abortMain() {
  epoch++; controller?.abort(); controller = undefined
  if (timeout !== undefined) clearTimeout(timeout)
  timeout = undefined; loading.value = false
}
function errorText(cause: unknown, aborted: boolean) {
  if (cause instanceof MinerEarningsRequestError && cause.status === 503) return text('收益统计尚未就绪，请稍后刷新。', 'Earnings statistics are not ready. Refresh shortly.')
  if (cause instanceof MinerEarningsRequestError && cause.status === 409) return text('记录范围已更新，请返回第一页。', 'The record range changed. Return to the first page.')
  if (aborted) return text('查询超时，请重试。', 'Request timed out. Please retry.')
  return cause instanceof Error ? cause.message : String(cause)
}
async function load(retryCursor = true) {
  abortMain()
  if (!active()) return
  const sequence = epoch, address = props.address, request = new AbortController()
  controller = request; loading.value = true; error.value = ''
  timeout = setTimeout(() => request.abort(), 15_000)
  try {
    let result = await fetchMinerEarnings(address, 'summary', { cursor: summaryCursor.value, signal: request.signal })
    if (sequence !== epoch || request.signal.aborted || !active()) return
    if (summary.value && scope(summary.value) !== scope(result)) {
      const wasPaged = !!summaryCursor.value
      summary.value = undefined
      clearPages()
                                                                          
      if (wasPaged) result = await fetchMinerEarnings(address, 'summary', { signal: request.signal })
      if (sequence !== epoch || request.signal.aborted || !active()) return
    }
    summary.value = result
    const current = await fetchMinerEarnings(address, tab.value, { cursor: recordCursor.value, signal: request.signal })
    if (sequence !== epoch || request.signal.aborted || !active()) return
    if (scope(current) !== scope(result)) {
      summary.value = undefined; clearPages()
      if (retryCursor) { void load(false); return }
      throw new Error(text('索引来源正在切换，请稍后刷新。', 'The index source is changing. Refresh shortly.'))
    }
    records.value = current
  } catch (cause) {
    if (sequence !== epoch || !active()) return
    if (retryCursor && cause instanceof MinerEarningsRequestError && cause.status === 409) {
      clearPages(); summary.value = undefined; void load(false); return
    }
                                                                          
    summary.value = undefined; clearPages()
    error.value = errorText(cause, request.signal.aborted)
  } finally {
    if (sequence === epoch) { if (timeout !== undefined) clearTimeout(timeout); timeout = undefined; loading.value = false }
  }
}
function reset() {
  abortMain(); summary.value = undefined; error.value = ''; clearPages()
  if (active()) void load()
}
function selectTab(value: 'blocks' | 'rewards') {
  if (tab.value === value) return
  tab.value = value; recordCursor.value = ''; records.value = undefined; clearDetail(); void load()
}
function nextSummary() { if (!summary.value?.has_more) return; summaryCursor.value = summary.value.next_cursor; void load() }
function firstSummary() { summaryCursor.value = ''; void load() }
function nextRecords() { if (!records.value?.has_more) return; recordCursor.value = records.value.next_cursor; clearDetail(); void load() }
function firstRecords() { recordCursor.value = ''; clearDetail(); void load() }
async function loadDetail(height: string, cursor = '') {
  detailEpoch++; detailController?.abort()
  if (detailTimeout !== undefined) clearTimeout(detailTimeout)
  if (!active() || !summary.value) return
  const sequence = detailEpoch, expectedScope = scope(summary.value), request = new AbortController()
  detailController = request; detailHeight.value = height; detailCursor.value = cursor; details.value = undefined; detailLoading.value = true; detailError.value = ''
  detailTimeout = setTimeout(() => request.abort(), 15_000)
  try {
    const page = await fetchMinerEarnings(props.address, 'rewards', { height, cursor, signal: request.signal })
    if (sequence !== detailEpoch || request.signal.aborted || !active()) return
    if (scope(page) !== expectedScope || !summary.value || scope(summary.value) !== expectedScope) { reset(); return }
    details.value = page
  } catch (cause) {
    if (sequence !== detailEpoch || !active()) return
    if (cause instanceof MinerEarningsRequestError && cause.status === 503) {
      abortMain(); summary.value = undefined; clearPages(); error.value = errorText(cause, false); return
    }
    detailError.value = errorText(cause, request.signal.aborted)
  } finally {
    if (sequence === detailEpoch) { if (detailTimeout !== undefined) clearTimeout(detailTimeout); detailTimeout = undefined; detailLoading.value = false }
  }
}
watch(() => [props.address, baseHttp(), props.visible, props.refreshToken] as const, (current, previous) => {
  if (!previous || current.slice(0, 3).some((value, index) => value !== previous[index])) reset()
                                                                         
  else if (active() && !loading.value) void load()
}, { immediate: true })
onUnmounted(() => { disposed = true; abortMain(); clearDetail() })
</script>

<template>
  <section class="earnings-panel" data-testid="miner-earnings">
    <header class="earnings-heading"><div><span class="eyebrow">{{ text('收益与出块', 'EARNINGS & BLOCKS') }}</span><h2>{{ text('矿工收益', 'Miner earnings') }} <HistoryNotice :notice="historySyncNotice(summary?.history_sync, locale)" /></h2><p>{{ text('按当前矿工身份统计已最终化收益，共用收款地址也分别记账。', 'Finalized earnings attributed to this miner, including when a payout address is shared.') }}</p></div><button :disabled="loading" data-testid="earnings-refresh" @click="reset">{{ loading ? text('查询中…', 'Loading…') : text('刷新', 'Refresh') }}</button></header>
    <p v-if="error" class="notice warning" role="alert" data-testid="earnings-error">{{ error }}</p>
    <p v-else-if="!summary" class="empty" role="status">{{ text('正在读取收益统计…', 'Reading earnings statistics…') }}</p>
    <template v-if="summary">
      <div class="earnings-overview">
        <div class="metric"><span>{{ text('成功出块数', 'Finalized blocks produced') }}</span><strong data-testid="miner-produced-count">{{ summary.produced_blocks }}</strong><small>{{ text('仅计算已最终化的出块', 'Finalized proposals only') }}</small></div>
        <div class="metric"><span>{{ text('出块奖励', 'Proposer rewards') }}</span><strong data-testid="miner-proposer-income">{{ summary.fb ? formatMinerFB(summary.fb.block_proposer) : '—' }} <small>FB</small></strong><small>{{ text('统计范围内累计', 'Total in the indexed range') }}</small></div>
        <div class="metric"><span>{{ text('活跃分红', 'Active miner rewards') }}</span><strong data-testid="miner-active-income">{{ summary.fb ? formatMinerFB(summary.fb.block_active) : '—' }} <small>FB</small></strong><small>{{ text('统计范围内累计', 'Total in the indexed range') }}</small></div>
      </div>
      <div class="coverage" data-testid="earnings-coverage"><p>{{ text('统计范围', 'Indexed range') }} <strong>#{{ summary.first_height }}–#{{ summary.indexed_height }}</strong> · {{ text('收益索引来源', 'Earnings index source') }} <code>{{ summary.source_node }}</code></p><p v-if="summary.partial" class="warning">{{ text('当前为部分历史统计，不代表全部历史收益。', 'This is partial history, not all-time earnings.') }}<template v-if="summary.missing_blocks !== '0'"> {{ text('未覆盖区块', 'Uncovered blocks') }} {{ summary.missing_blocks }}。</template></p></div>
      <div class="section-title"><h3>{{ text('按资产汇总', 'Totals by asset') }}</h3><div class="pager"><button :disabled="loading || !summaryCursor" data-testid="asset-first" @click="firstSummary">{{ text('首组资产', 'First assets') }}</button><button :disabled="loading || !summary.has_more" data-testid="asset-next" @click="nextSummary">{{ text('更多资产', 'More assets') }}</button></div></div>
      <div v-if="summary.items.length" class="table-scroll"><table class="me-table"><thead><tr><th>{{ text('资产', 'Asset') }}</th><th>{{ text('出块奖励', 'Proposer rewards') }}</th><th>{{ text('活跃分红', 'Active rewards') }}</th><th>{{ text('现货手续费', 'Spot fees') }}</th><th>{{ text('合计', 'Total') }}</th></tr></thead><tbody><tr v-for="row in summary.items" :key="row.asset_id" data-testid="earnings-asset-row"><td class="asset me-head-cell" :data-label="text('资产', 'Asset')"><a :href="detailRouteHref('asset', row.asset_id, summary.source_node)" :title="row.asset_id">{{ minerEarningAssetLabel(row.asset_id) }}</a></td><td v-for="field in (['block_proposer','block_active','spot_fee','total'] as const)" :key="field" class="amount" :data-label="field === 'block_proposer' ? text('出块奖励', 'Proposer rewards') : field === 'block_active' ? text('活跃分红', 'Active rewards') : field === 'spot_fee' ? text('现货手续费', 'Spot fees') : text('合计', 'Total')" :title="row[field]">{{ amount(row[field], row.asset_id).value }}<small v-if="amount(row[field], row.asset_id).raw">{{ text('最小单位', 'raw units') }}</small></td></tr></tbody></table></div>
      <p v-else class="empty" data-testid="earnings-empty">{{ text('统计范围内尚无该矿工的收益记录。', 'No earnings recorded for this miner in the indexed range.') }}</p>
      <p class="footnote">{{ text('FB 区块奖励已包含运行手续费；现货手续费按实际资产另列。转账、充值和质押退还不计为收益。', 'FB block rewards include runtime fees. Spot fees are listed in their actual assets. Transfers, deposits and stake returns are excluded.') }}</p>

      <div class="section-title history-toolbar"><div class="tabs" role="tablist" :aria-label="text('矿工记录','Miner records')"><button role="tab" :aria-selected="tab === 'blocks'" :class="{ active: tab === 'blocks' }" data-testid="earnings-tab-blocks" @click="selectTab('blocks')">{{ text('出块记录', 'Produced blocks') }}</button><button role="tab" :aria-selected="tab === 'rewards'" :class="{ active: tab === 'rewards' }" data-testid="earnings-tab-rewards" @click="selectTab('rewards')">{{ text('收益流水', 'Reward entries') }}</button></div><span class="limit-note">{{ text('每页 20 条', '20 per page') }}<span v-if="records" data-testid="records-indexed-height"> · {{ text('列表已索引至', 'List indexed through') }} #{{ records.indexed_height }}</span></span></div>
      <p v-if="!records" class="empty">{{ loading ? text('正在读取记录…', 'Reading records…') : text('暂无可用记录。', 'No records available.') }}</p>
      <div v-else-if="records.items.length" class="table-scroll" :aria-busy="loading"><table v-if="tab === 'blocks'" class="me-table"><thead><tr><th>{{ text('区块', 'Block') }}</th><th>{{ text('本人收到的区块奖励', 'This miner’s block reward') }}</th><th>{{ text('现货手续费', 'Spot fees') }}</th><th>{{ text('收款地址', 'Payout address') }}</th><th></th></tr></thead><tbody><tr v-for="row in blockRows" :key="row.block_id" data-testid="miner-block-row"><td class="me-head-cell" :data-label="text('区块', 'Block')"><a :href="detailRouteHref('block', row.block_id, records.source_node)">#{{ row.height }}</a></td><td class="amount" :data-label="text('本人收到的区块奖励', 'This miner’s block reward')">{{ formatMinerFB(row.fb_reward) }} FB</td><td :data-label="text('现货手续费', 'Spot fees')">{{ row.spot_fee_asset_count }} {{ text('种资产', 'assets') }}</td><td :data-label="text('收款地址', 'Payout address')"><a v-if="row.reward_address" :href="detailRouteHref('address', row.reward_address, records.source_node)" :title="row.reward_address"><code>{{ short(row.reward_address) }}</code></a><span v-else>{{ text('无奖励', 'No reward') }}</span></td><td class="me-action-cell"><button data-testid="block-rewards-open" @click="loadDetail(row.height)">{{ text('奖励明细', 'Reward details') }}</button></td></tr></tbody></table>
        <table v-else class="me-table"><thead><tr><th>{{ text('区块', 'Block') }}</th><th>{{ text('收益类型', 'Reward type') }}</th><th>{{ text('资产', 'Asset') }}</th><th>{{ text('实收金额', 'Amount received') }}</th><th>{{ text('收款地址', 'Payout address') }}</th></tr></thead><tbody><tr v-for="row in rewardRows" :key="[row.height,row.kind,row.asset_id,row.reward_address].join('/')" data-testid="miner-reward-row"><td class="me-head-cell" :data-label="text('区块', 'Block')"><a :href="detailRouteHref('block', row.block_id, records.source_node)">#{{ row.height }}</a></td><td :data-label="text('收益类型', 'Reward type')">{{ kindLabel(row.kind) }}</td><td class="asset" :data-label="text('资产', 'Asset')" :title="row.asset_id">{{ minerEarningAssetLabel(row.asset_id) }}</td><td class="amount" :data-label="text('实收金额', 'Amount received')">{{ amount(row.amount,row.asset_id).value }}<small v-if="amount(row.amount,row.asset_id).raw">{{ text('最小单位', 'raw units') }}</small></td><td :data-label="text('收款地址', 'Payout address')"><a :href="detailRouteHref('address', row.reward_address, records.source_node)" :title="row.reward_address"><code>{{ short(row.reward_address) }}</code></a></td></tr></tbody></table></div>
      <p v-else class="empty">{{ text('当前保留范围内暂无记录。', 'No entries in the retained range.') }}</p>
      <footer class="history-footer"><p>{{ text('每个矿工分别保留最近 1,000 条出块和收益明细，累计统计不随明细裁剪减少。', 'The latest 1,000 blocks and reward entries are retained per miner. Pruning details does not reduce accumulated totals.') }}<span v-if="records?.detail_pruned" class="warning" data-testid="earnings-pruned"> {{ text('较早明细已裁剪。', 'Earlier details were pruned.') }}<template v-if="records.retained_from_height !== '0'"> {{ text('保留范围起于', 'Retained from') }} #{{ records.retained_from_height }}。</template></span></p><div class="pager"><button :disabled="loading || !recordCursor" data-testid="earnings-first" @click="firstRecords">{{ text('最新记录', 'Latest entries') }}</button><button :disabled="loading || !records?.has_more" data-testid="earnings-next" @click="nextRecords">{{ text('下一页', 'Next page') }}</button></div></footer>

      <section v-if="detailHeight" class="block-details" data-testid="block-reward-details"><div class="section-title"><h3>#{{ detailHeight }} · {{ text('本矿工奖励明细', 'This miner’s rewards') }}</h3><button data-testid="block-rewards-close" @click="clearDetail">{{ text('关闭', 'Close') }}</button></div><p v-if="detailError" role="alert" class="warning">{{ detailError }}</p><p v-else-if="detailLoading">{{ text('正在读取明细…', 'Reading reward details…') }}</p><template v-else-if="details"><p v-if="details.detail_pruned || !details.detail_available" class="warning" data-testid="block-rewards-partial">{{ text('该区块的明细已部分或全部裁剪，以下列表不能代表完整奖励构成。', 'Some or all details for this block were pruned. The list may not show every reward.') }}</p><div v-if="details.items.length" class="table-scroll"><table class="me-table"><thead><tr><th>{{ text('类型', 'Type') }}</th><th>{{ text('资产', 'Asset') }}</th><th>{{ text('实收金额', 'Amount received') }}</th><th>{{ text('收款地址', 'Payout address') }}</th></tr></thead><tbody><tr v-for="row in details.items" :key="[row.kind,row.asset_id,row.reward_address].join('/')" data-testid="block-reward-row"><td :data-label="text('类型', 'Type')">{{ kindLabel(row.kind) }}</td><td class="asset" :data-label="text('资产', 'Asset')" :title="row.asset_id">{{ minerEarningAssetLabel(row.asset_id) }}</td><td class="amount" :data-label="text('实收金额', 'Amount received')">{{ amount(row.amount,row.asset_id).value }}<small v-if="amount(row.amount,row.asset_id).raw">{{ text('最小单位', 'raw units') }}</small></td><td class="me-head-cell" :data-label="text('收款地址', 'Payout address')"><code class="full-address">{{ row.reward_address }}</code></td></tr></tbody></table></div><p v-else-if="details.detail_available">{{ text('该区块未记录正数奖励。', 'No positive reward was recorded for this block.') }}</p><div class="pager detail-pager"><button :disabled="detailLoading || !detailCursor" @click="loadDetail(detailHeight)">{{ text('首条明细', 'First details') }}</button><button :disabled="detailLoading || !details.has_more" data-testid="block-rewards-next" @click="loadDetail(detailHeight, details.next_cursor)">{{ text('更多明细', 'More details') }}</button></div></template></section>
    </template>
  </section>
</template>

<style scoped>
.earnings-panel{padding:28px;border:1px solid #1e293b;border-radius:18px;background:#0b1020;color:#e2e8f0;min-width:0}.earnings-heading,.section-title,.history-footer{display:flex;justify-content:space-between;gap:18px;align-items:center}.earnings-heading{align-items:flex-start}.eyebrow{font-size:11px;color:#94a3b8;letter-spacing:.08em}h2{margin:9px 0;font-size:23px;font-weight:550}h3{font-size:15px;font-weight:500;margin:0}p{font-size:12px;line-height:1.7;color:#94a3b8;margin:8px 0}.earnings-heading>button{flex-shrink:0}button{font:inherit;font-size:12px;color:#c7d2fe;border:1px solid #334155;border-radius:8px;background:#151e31;padding:8px 12px;cursor:pointer}button:disabled{opacity:.4;cursor:default}button:hover:not(:disabled){border-color:#818cf8}.earnings-overview{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:18px;margin:24px 0 18px}.metric{padding:20px;border:1px solid #26324a;border-radius:12px;display:flex;flex-direction:column;gap:11px;min-width:0;background:#0d1528}.metric>span{font-size:12px;color:#94a3b8}.metric>strong{font-weight:550;font-size:25px;font-variant-numeric:tabular-nums;overflow-wrap:anywhere}.metric small{font-size:11px;color:#94a3b8;font-weight:400}.metric strong small{font-size:12px}.coverage{padding:0 0 18px}.coverage strong{color:#cbd5e1;font-weight:400}.coverage code{overflow-wrap:anywhere}.section-title{margin:14px 0}.pager{display:flex;gap:8px;flex-shrink:0}.table-scroll{overflow-x:auto}table{border-collapse:collapse;width:100%;font-size:12px}th{font-weight:400;color:#94a3b8;text-align:left}th,td{padding:13px 10px;border-bottom:1px solid #ffffff0b;vertical-align:middle}.amount{font-variant-numeric:tabular-nums;overflow-wrap:anywhere;min-width:110px}.amount small{display:block;color:#94a3b8;margin-top:3px;font-size:10px}.asset{min-width:100px;max-width:270px;overflow-wrap:anywhere}.full-address{overflow-wrap:anywhere}.empty{padding:22px 0;text-align:center}.warning{color:#fbbf24}.notice{padding:16px;border:1px solid #f59e0b44;border-radius:10px}.footnote{margin:12px 0 28px}.history-toolbar{padding-top:18px;border-top:1px solid #26324a}.tabs{display:flex;gap:5px}.tabs button{color:#94a3b8;background:transparent;border-color:transparent}.tabs button.active{background:#6366f122;color:#c7d2fe;border-color:#6366f155}.limit-note{font-size:11px;color:#94a3b8}.history-footer{align-items:flex-start;margin-top:14px}.history-footer p{margin:0;max-width:750px}.block-details{margin-top:20px;border:1px solid #334155;border-radius:12px;background:#0d1528;padding:18px}.block-details .section-title{margin-top:0}.detail-pager{justify-content:flex-end;margin-top:15px}a{color:#a5b4fc;text-decoration:none}a:hover{text-decoration:underline}code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace}@media(max-width:850px){.earnings-overview{grid-template-columns:1fr}.history-footer{flex-direction:column}.history-footer .pager{align-self:flex-end}.earnings-panel{padding:18px}.metric>strong{font-size:23px}.history-toolbar{align-items:flex-start}.limit-note{padding-top:10px;text-align:right}}
@media (max-width: 768px) {
  .earnings-panel { padding: 10px 11px; border-radius: 12px; }
  .earnings-heading { gap: 8px; }
  .eyebrow, .earnings-heading p { display: none; }
  h2 { margin: 0; font-size: 1rem; }
  h3 { font-size: 0.88rem; }
  button { padding: 5px 10px; font-size: 11px; }
  .earnings-overview {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 1px;
    background: #26324a;
    border: 1px solid #26324a;
    border-radius: 9px;
    overflow: hidden;
    margin: 10px 0 8px;
  }
  .metric { border: 0; border-radius: 0; padding: 7px 9px; gap: 2px; background: #0d1528; }
  .metric:first-child { grid-column: 1 / -1; flex-direction: row; align-items: baseline; justify-content: space-between; }
  .metric > span { font-size: 10px; }
  .metric > strong { font-size: 16px; }
  .metric > small { display: none; }
  .coverage { padding: 0 0 8px; }
  .coverage p { margin: 4px 0; font-size: 11px; line-height: 1.45; }
  .section-title { margin: 8px 0; gap: 8px; flex-wrap: wrap; }
  .footnote { margin: 8px 0 12px; font-size: 11px; line-height: 1.45; }
  .history-toolbar { padding-top: 10px; gap: 6px; }
  .limit-note { padding-top: 0; text-align: left; }
  .table-scroll { overflow-x: visible; }
  .me-table, .me-table tbody { display: block; width: 100%; }
  .me-table thead {
    position: absolute;
    width: 1px;
    height: 1px;
    padding: 0;
    margin: -1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
    border: 0;
  }
  .me-table tbody { display: flex; flex-direction: column; gap: 6px; }
  .me-table tr {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 5px 8px;
    padding: 8px 10px;
    border: 1px solid #26324a;
    border-radius: 9px;
    background: #0d1528;
  }
  .me-table td {
    display: flex;
    flex-direction: column;
    gap: 1px;
    padding: 0;
    border: 0;
    min-width: 0;
    font-size: 11px;
  }
  .me-table td[data-label]::before {
    content: attr(data-label);
    font-size: 9px;
    font-weight: 700;
    color: #64748b;
  }
  .me-table .amount { min-width: 0; }
  .me-table .asset { min-width: 0; max-width: none; }
  .me-table .me-head-cell { grid-column: 1 / -1; padding-bottom: 4px; border-bottom: 1px solid rgba(255, 255, 255, 0.05); font-weight: 600; }
  .me-table .me-action-cell { grid-column: 1 / -1; padding-top: 4px; border-top: 1px solid rgba(255, 255, 255, 0.05); }
  .me-table .me-action-cell button { width: 100%; }
  .history-footer { margin-top: 8px; gap: 8px; }
  .block-details { margin-top: 10px; padding: 10px; border-radius: 10px; }
}
</style>
