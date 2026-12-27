<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { subscribe, unsubscribe } from '../useWebSocket'
import { explorerStore } from '../explorerStore'
import { detailRouteHref } from '../detailRoutes'
import { fetchMinerDistribution, fetchMinerLifecycle, type MinerDistribution, type MinerLifecycleStatus } from '../minerLifecycle'
import MinerDistributionMap from './MinerDistributionMap.vue'
import type { PublicNodeSummary } from '../types'

const props = defineProps<{ nodes: string[]; loading?: boolean }>()
const { locale } = useI18n()
const en = computed(() => locale.value === 'en')
const pageSize = 6
const page = ref(0)
const pageCount = computed(() => Math.max(1, Math.ceil(props.nodes.length / pageSize)))
const visibleNodes = computed(() => props.nodes.slice(page.value * pageSize, (page.value + 1) * pageSize))
const summaries = ref<Record<string, PublicNodeSummary>>({})
const receivedAt = ref('')
const status = ref<MinerLifecycleStatus | null>(null)
const error = ref('')
const visible = ref(document.visibilityState !== 'hidden')
let generation = 0
let controller: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined
let disposed = false
const trusted = computed(() => status.value?.consistent && !status.value.error && status.value?.network
  && status.value.network.processed_height === status.value.observed_height)
const accepted = computed(() => status.value?.consistent && !status.value.error ? status.value.observed_height : '—')

                                                                                             
const distribution = shallowRef<MinerDistribution | null>(null)
const distributionLoading = ref(false)
let distributionDue = 0
watch([() => explorerStore.current, () => props.nodes[0], visible], ([base, node, shown], [lastBase, lastNode], onCleanup) => {
  if (base !== lastBase || node !== lastNode) {
    distribution.value = null
    distributionDue = 0
  }
  distributionLoading.value = false
  if (!node || !shown) return
  const request = new AbortController()
  let next: ReturnType<typeof setTimeout> | undefined
  onCleanup(() => {
    request.abort()
    clearTimeout(next)
  })
  async function refreshDistribution() {
    distributionLoading.value = true
    const result = await fetchMinerDistribution(node, { signal: request.signal }).catch(() => null)
    if (request.signal.aborted) return
    distribution.value = result
    distributionLoading.value = false
    const delay = result ? 180_000 : 30_000
    distributionDue = Date.now() + delay
    next = setTimeout(refreshDistribution, delay)
  }
  const remaining = distributionDue - Date.now()
  if (remaining > 0) next = setTimeout(refreshDistribution, remaining)
  else void refreshDistribution()
}, { immediate: true, flush: 'sync' })

function onSummary(data: { nodes?: PublicNodeSummary[] } | undefined) {
  if (!visible.value || disposed) return
  const allowed = new Set(visibleNodes.value)
  const next: Record<string, PublicNodeSummary> = {}
  for (const node of data?.nodes || []) if (allowed.has(node.address)) next[node.address] = node
  summaries.value = next
  receivedAt.value = new Date().toLocaleTimeString()
}
function connectPage(reset = true) {
  unsubscribe('summary', onSummary)
  if (reset) {
    summaries.value = {}
    receivedAt.value = ''
  }
  if (visible.value && visibleNodes.value.length) subscribe('summary', { nodes: visibleNodes.value, include_block: false, include_frost: false }, onSummary)
}
function cancelStatus() {
  generation++
  controller?.abort()
  if (timer) clearTimeout(timer)
  timer = undefined
}
async function refreshStatus() {
  cancelStatus()
  const current = generation
  const node = props.nodes[0]
  error.value = ''
  if (!node || disposed || !visible.value) return
  controller = new AbortController()
  try {
    const next = await fetchMinerLifecycle(node, '', { signal: controller.signal })
    if (current !== generation || disposed) return
    status.value = next
    if (next.error) error.value = next.error
    else if (!next.consistent) error.value = en.value ? 'Finalized state is changing; waiting for a consistent observation.' : '最终化状态正在变化，等待一致的查询结果。'
  } catch (e) {
    if (current !== generation || disposed) return
    status.value = null
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    if (current === generation && !disposed && visible.value) timer = setTimeout(refreshStatus, 5000)
  }
}
function rowState(node: PublicNodeSummary | undefined) {
  if (!node) return en.value ? 'Waiting' : '等待数据'
  if (node.error) return en.value ? 'Unavailable' : '暂不可达'
  if (node.is_syncing || node.is_snapshot_sync) return en.value ? 'Syncing' : '同步中'
  return en.value ? 'Responding' : '已响应'
}
function minerState(node: PublicNodeSummary | undefined) {
  if (!node || node.error) return '—'
  if (node.liveness_state === 2) return en.value ? 'Frozen' : '冻结 / 退出中'
  if (!node.is_miner) return en.value ? 'Not mining' : '未挖矿'
  if (node.liveness_state === 0) return en.value ? 'Probation' : '考察期'
  if (node.liveness_state === 1) return en.value ? 'Active' : 'Active 正式矿工'
  return en.value ? 'Unknown' : '状态未知'
}
function height(node: PublicNodeSummary | undefined) { return node?.last_accepted_height ?? '—' }
function short(value?: string) { return value ? `${value.slice(0, 10)}…${value.slice(-6)}` : '—' }

watch(() => [explorerStore.current, props.nodes.join('|')], () => {
  page.value = 0
  status.value = null
  connectPage(true)
  void refreshStatus()
}, { immediate: true })
watch(page, () => connectPage(true))
function onVisibilityChange() {
  visible.value = document.visibilityState !== 'hidden'
  connectPage(false)
  if (visible.value) void refreshStatus()
  else cancelStatus()
}
onMounted(() => document.addEventListener('visibilitychange', onVisibilityChange))
onUnmounted(() => { disposed = true; cancelStatus(); unsubscribe('summary', onSummary); document.removeEventListener('visibilitychange', onVisibilityChange) })
</script>

<template>
  <div class="network-status" data-testid="network-status">
    <header class="network-heading">
      <div><div class="eyebrow">FROSTBIT · {{ en ? 'PUBLIC NETWORK' : '公开网络信息' }}</div><h1>{{ en ? 'Network status' : '网络状态' }}</h1><p>{{ en ? 'Finalized chain state and the data sources observed by this Explorer.' : '查看链上最终化状态，以及本 Explorer 连接的数据源。' }}</p></div>
      <a href="/miner_status" class="console-link">{{ en ? 'View miners' : '查看矿工列表' }} <span aria-hidden="true">↗</span></a>
    </header>

    <section class="network-metrics" :aria-label="en ? 'Finalized network metrics' : '最终化网络指标'">
      <article class="metric main-metric"><span>{{ en ? 'Finalized height' : '已确认区块高度' }}</span><strong data-testid="network-height">{{ accepted }}</strong><small>{{ en ? 'Reference node' : '参考节点' }} · {{ props.nodes[0] || '—' }}</small></article>
      <article class="metric"><span>{{ en ? 'Active miners' : 'Active 正式矿工' }}</span><strong data-testid="network-active">{{ trusted ? status?.network?.active_count : '—' }}</strong><small>{{ en ? 'On-chain count' : '链上人数' }}</small></article>
      <article class="metric"><span>{{ en ? 'Probation miners' : '考察期矿工' }}</span><strong>{{ trusted ? status?.network?.probation_count : '—' }}</strong><small>{{ en ? 'On-chain count' : '链上人数' }}</small></article>
      <article class="metric"><span>{{ en ? 'Exiting miners' : '退出中矿工' }}</span><strong data-testid="network-exiting">{{ trusted ? (status?.network?.exiting_count ?? '—') : '—' }}</strong><small>{{ en ? 'Unfinished exits, including removed miners' : '退出流程尚未完成，含被移出矿工' }}</small></article>
    </section>
    <p v-if="error" class="network-notice" role="status">{{ en ? 'Chain metrics unavailable: ' : '链上指标暂不可确认：' }}{{ error }}</p>
    <p v-else-if="status && !trusted" class="network-notice">{{ en ? 'The reference node has not returned matching on-chain miner counts.' : '参考节点尚未返回与观察高度一致的链上矿工人数。' }}</p>

    <MinerDistributionMap class="network-distribution" :distribution="distribution" :loading="distributionLoading || !!(props.loading && !props.nodes.length)" />

    <section class="sources-panel">
      <header class="sources-heading"><div><h2>{{ en ? 'Observed nodes' : '观测节点' }}</h2><p>{{ en ? 'These are configured query endpoints, not a directory of every miner. A running process may already have exited mining.' : '这里列出配置的查询节点，并非全网矿工名册。进程仍在运行，也可能已经退出挖矿。' }}</p></div><span class="refresh-note">{{ receivedAt ? `${en ? 'Updated' : '更新于'} ${receivedAt}` : (props.loading ? (en ? 'Loading sources…' : '加载数据源…') : (en ? 'Waiting for observations' : '等待观测数据')) }}</span></header>
      <div class="table-scroll">
        <table><thead><tr><th>{{ en ? 'Data source' : '数据源' }}</th><th>{{ en ? 'Response' : '响应状态' }}</th><th>{{ en ? 'Finalized height' : '确认高度' }}</th><th>{{ en ? 'Mining status' : '挖矿身份' }}</th><th>{{ en ? 'Miner address' : '矿工地址' }}</th></tr></thead>
          <tbody><tr v-for="node in visibleNodes" :key="node" data-testid="network-node-row"><td class="endpoint ns-c-source">{{ node }}</td><td class="ns-c-resp"><span :class="['response-state', { unavailable: !!summaries[node]?.error, responding: !!summaries[node] && !summaries[node]?.error }]">{{ rowState(summaries[node]) }}</span><small v-if="summaries[node]?.error" class="row-error">{{ summaries[node]?.error }}</small></td><td class="ns-c-height" :data-label="en ? 'Finalized height' : '确认高度'"><a v-if="summaries[node]?.last_accepted_height != null" :href="detailRouteHref('block', String(summaries[node]!.last_accepted_height), node)">{{ height(summaries[node]) }}</a><span v-else>—</span></td><td class="ns-c-miner" :data-label="en ? 'Mining status' : '挖矿身份'">{{ minerState(summaries[node]) }}</td><td class="ns-c-addr" :data-label="en ? 'Miner address' : '矿工地址'"><a v-if="summaries[node]?.miner_address" :href="detailRouteHref('address', summaries[node]!.miner_address!, node)" :title="summaries[node]?.miner_address" class="endpoint">{{ short(summaries[node]?.miner_address) }}</a><span v-else>—</span></td></tr></tbody>
        </table>
      </div>
      <div v-if="!props.nodes.length" class="empty-sources">{{ props.loading ? (en ? 'Loading configured data sources…' : '正在加载配置的数据源…') : (en ? 'This Explorer has no configured data sources.' : '此 Explorer 尚未配置查询节点。') }}</div>
      <footer class="source-pagination"><span>{{ en ? 'At most 6 sources are observed per page.' : '每页最多观测 6 个数据源。' }}</span><div><button type="button" :disabled="page === 0" @click="page--" data-testid="network-prev">{{ en ? 'Previous' : '上一页' }}</button><span>{{ page + 1 }} / {{ pageCount }}</span><button type="button" :disabled="page + 1 >= pageCount" @click="page++" data-testid="network-next">{{ en ? 'Next' : '下一页' }}</button></div></footer>
    </section>

    <footer class="network-footer"><span>{{ en ? 'Miner exit, principal release and custody duties are separate states.' : '矿工退出、本金退还和金库职责是不同的状态。' }}</span><a href="/dkg">{{ en ? 'Vaults and signing' : '查看金库与签名状态' }} →</a></footer>
  </div>
</template>

<style scoped>
.network-distribution{margin:26px 0}
.network-status{max-width:1440px;margin:0 auto;padding:30px 32px 38px;color:#e2e8f0}.network-heading,.sources-heading,.source-pagination,.network-footer{display:flex;justify-content:space-between;align-items:center;gap:24px}.eyebrow{font-size:11px;letter-spacing:.15em;font-weight:700;color:#94a3b8}.network-heading h1{font-size:30px;letter-spacing:-.04em;margin:10px 0 8px}.network-heading p,.sources-heading p{color:#94a3b8;font-size:13px;line-height:1.7;margin:0}.console-link{display:flex;gap:24px;align-items:center;border:1px solid #334155;border-radius:10px;padding:11px 16px;font-size:13px;font-weight:650;white-space:nowrap;color:#c7d2fe;background:#101a2c}.network-metrics{display:grid;grid-template-columns:1.35fr 1fr 1fr 1.25fr;gap:14px;margin:26px 0}.metric{min-width:0;display:flex;flex-direction:column;gap:12px;padding:24px;background:#0f1a2c;border:1px solid #243246;border-radius:14px}.metric>span{font-size:12px;color:#94a3b8;font-weight:600}.metric strong{font-size:34px;font-weight:650;letter-spacing:-.04em;color:#f1f5f9;overflow-wrap:anywhere;line-height:1.2}.metric small{font-size:11px;color:#94a3b8;overflow-wrap:anywhere}.main-metric{background:#111f36;border-color:#284160}.main-metric strong{color:#93c5fd}.sources-panel{background:#0f1a2c;border:1px solid #243246;border-radius:16px;overflow:hidden}.sources-heading{padding:22px 24px;border-bottom:1px solid #223047}.sources-heading h2{font-size:17px;margin:0 0 7px;font-weight:650}.sources-heading p{font-size:12px;max-width:740px}.refresh-note{font-size:11px;color:#94a3b8;white-space:nowrap}.table-scroll{overflow-x:auto}table{width:100%;border-collapse:collapse;text-align:left;font-size:13px;white-space:nowrap}th{font-size:11px;letter-spacing:.02em;font-weight:600;color:#94a3b8;background:#0b1525;padding:14px 24px}td{padding:22px 24px;border-top:1px solid #1f2d42}.endpoint{font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-size:12px}a{color:#a5b4fc;text-decoration:none}a:hover{text-decoration:underline}.response-state{display:inline-flex;align-items:center;gap:7px;color:#94a3b8;font-size:12px}.response-state:before{content:'';width:6px;height:6px;border-radius:100%;background:#a9b5c5}.responding{color:#7cc5aa}.responding:before{background:#53a78b}.unavailable{color:#deb475}.unavailable:before{background:#cf995d}.row-error{display:block;font-size:10px;white-space:normal;max-width:210px;color:#deb475;margin-top:6px}.source-pagination{padding:16px 24px;border-top:1px solid #223047;color:#94a3b8;font-size:11px}.source-pagination>div{display:flex;align-items:center;gap:16px}.source-pagination button{border:1px solid #334155;background:#0f1a2c;padding:6px 11px;border-radius:6px;color:#cbd5e1;font-size:12px;cursor:pointer}.source-pagination button:disabled{opacity:.4;cursor:default}.empty-sources{padding:50px 24px;text-align:center;color:#7e8b9e}.network-notice{padding:12px 16px;border:1px solid #76552f;background:#251e16;border-radius:10px;font-size:12px;color:#e6c48c}.network-footer{font-size:12px;padding:20px 3px;color:#94a3b8}.network-footer a{white-space:nowrap}@media(max-width:1000px){.network-metrics{grid-template-columns:repeat(2,1fr)}.sources-heading{align-items:flex-start}.refresh-note{display:none}}
@media(max-width:768px){
  .network-status{padding:10px 10px 14px;box-sizing:border-box}
  .network-distribution{margin:10px 0}
  .network-heading{align-items:center;gap:8px}
  .network-heading .eyebrow,.network-heading p{display:none}
  .network-heading h1{font-size:18px;margin:0;line-height:1.2}
  .console-link{font-size:11px;padding:6px 10px;gap:6px;border-radius:7px}

                                       
  .network-metrics{grid-template-columns:repeat(2,minmax(0,1fr));gap:1px;margin:8px 0 10px;background:#243246;border:1px solid #243246;border-radius:10px;overflow:hidden}
  .metric{flex-direction:row;flex-wrap:wrap;justify-content:space-between;align-items:baseline;gap:2px 6px;padding:7px 9px;border:0;border-radius:0}
  .metric>span{font-size:10.5px}
  .metric strong{font-size:14.5px;line-height:1.2;font-variant-numeric:tabular-nums}
  .metric small{flex-basis:100%;font-size:10px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}

                                       
  .sources-panel{border-radius:12px;background:transparent;border:0;overflow:visible}
  .sources-heading{padding:8px 10px;margin-bottom:8px;background:#0f1a2c;border:1px solid #243246;border-radius:10px}
  .sources-heading h2{font-size:14px;margin:0 0 3px}
  .sources-heading p{font-size:11px;line-height:1.4}
  .table-scroll{overflow:visible}
  table,tbody{display:block;width:100%;white-space:normal}
  thead{position:absolute;width:1px;height:1px;padding:0;margin:-1px;overflow:hidden;clip:rect(0,0,0,0);white-space:nowrap;border:0}
  tbody{display:flex;flex-direction:column;gap:8px}
  tbody tr{
    display:grid;grid-template-columns:repeat(2,minmax(0,1fr));row-gap:5px;column-gap:0;
    padding:8px 11px;background:#0f1a2c;border:1px solid #243246;border-radius:11px;
  }
  td{display:block;padding:0;border:0;min-width:0;overflow-wrap:anywhere;font-size:12px}
  td[data-label]::before{content:attr(data-label);display:block;font-size:10px;line-height:1.2;color:#64748b;margin-bottom:1px}
  .ns-c-source{padding-right:6px;padding-bottom:5px;border-bottom:1px solid rgba(148,163,184,.12);font-weight:600}
  .ns-c-resp{padding-left:6px;padding-bottom:5px;border-bottom:1px solid rgba(148,163,184,.12);text-align:right}
  .row-error{max-width:none;text-align:right}
  .ns-c-height{padding-right:6px}
  .ns-c-miner{padding-left:6px}
  .ns-c-addr{grid-column:1 / -1;padding-top:5px;border-top:1px solid rgba(148,163,184,.08);display:flex!important;justify-content:space-between;align-items:baseline;gap:8px}
  .ns-c-addr::before{display:inline!important;margin-bottom:0!important;flex-shrink:0}
  .source-pagination{margin-top:8px;padding:8px 10px;background:#0f1a2c;border:1px solid #243246;border-radius:10px;align-items:center}
  .source-pagination>span{max-width:140px;line-height:1.4}
  .source-pagination>div{gap:8px}
  .network-footer{flex-direction:column;align-items:flex-start;gap:6px;padding:10px 2px;font-size:11px}
}
</style>
