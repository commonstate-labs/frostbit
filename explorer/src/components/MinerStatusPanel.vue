<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { baseHttp } from '../explorerStore'
import { currentRoutePath, navigateTo, onRouteChange } from '../route'
import MinerEarningsPanel from './MinerEarningsPanel.vue'
import {
  fetchMinerLifecycle, fetchMinerList, formatMinerFB, formatMinerVersion, isMinerAddress, isMinerTxID, resolveProbationDeadline,
  type MinerLifecycleDuty, type MinerLifecycleStatus, type MinerListItem, type MinerListResponse, type MinerListState, type MinerProbationDeadline,
} from '../minerLifecycle'

const props = defineProps<{ nodes: string[] }>()
const { locale } = useI18n()
const en = computed(() => locale.value === 'en')
const words = (english: string, chinese: string) => en.value ? english : chinese

interface MinerRoute { mode: 'list' | 'detail' | 'invalid'; address: string; txID: string }
function parseMinerHash(raw: string): MinerRoute {
  const clean = raw.replace(/^(?:\/#|#|\/)/, '')
  const [pathPart, queryPart = ''] = clean.split('?')
  const segs = pathPart.split('/')
  if (segs[0] !== 'miner_status' || segs.length < 2 || !segs[1]) return { mode: 'list', address: '', txID: '' }
  const addr = decodeURIComponent(segs[1]).trim()
  if (!isMinerAddress(addr)) return { mode: 'invalid', address: addr, txID: '' }
  const rawTx = new URLSearchParams(queryPart).get('tx_id')?.trim() || ''
  return { mode: 'detail', address: addr, txID: isMinerTxID(rawTx) ? rawTx : '' }
}

const route = ref<MinerRoute>(parseMinerHash(currentRoutePath()))
const selectedNode = ref('')
const visible = ref(document.visibilityState !== 'hidden')

                  
const listState = ref<MinerListState>('all')
const cursorStack = ref<string[]>([''])
const listResult = shallowRef<MinerListResponse | null>(null)
const listLoading = ref(false)
const listError = ref('')
const searchInput = ref('')
const searchError = ref('')
let listEpoch = 0
let listController: AbortController | undefined

                    
const txInput = ref(route.value.txID)
const status = shallowRef<MinerLifecycleStatus | null>(null)
const detailLoading = ref(false)
const detailError = ref('')
const earningsRefresh = ref(0)
let detailEpoch = 0
let detailController: AbortController | undefined
let detailTimer: ReturnType<typeof setTimeout> | undefined
let disposed = false

const currentCursor = computed(() => cursorStack.value[cursorStack.value.length - 1] || '')
const listTrusted = computed(() => !!listResult.value && listResult.value.consistent && !listResult.value.error
  && !!listResult.value.network && listResult.value.network.processed_height === listResult.value.observed_height)
const listEarnings = computed(() => listTrusted.value && listResult.value?.earnings?.available ? listResult.value.earnings : null)
const listEarningsLagging = computed(() => !!(listEarnings.value && listResult.value?.observed_height
  && BigInt(listEarnings.value.indexed_height) < BigInt(listResult.value.observed_height)))
function itemSettledEarnings(addr: string) {
  const earnings = listEarnings.value
  if (!earnings || !Object.prototype.hasOwnProperty.call(earnings.totals, addr)) return '—'
  return `${formatMinerFB(earnings.totals[addr]!)} FB`
}
const validTxInput = computed(() => !txInput.value.trim() || isMinerTxID(txInput.value.trim()))
const detailKnown = computed(() => !!status.value && status.value.consistent && status.value.custody.complete
  && status.value.exit.phase !== 'unknown' && !status.value.error && !detailError.value)
const listProbationDeadlines = computed<Record<string, MinerProbationDeadline>>(() => {
  const res = listResult.value
  if (!res || !res.consistent) return {}
  const map: Record<string, MinerProbationDeadline> = {}
  for (const item of res.items) {
    if (item.state !== 'probation') continue
    const deadline = resolveProbationDeadline({
      chainId: res.chain_id, joinHeight: item.join_height, observedHeight: res.observed_height, network: res.network,
    })
    if (deadline) map[item.address] = deadline
  }
  return map
})
const detailProbationDeadline = computed<MinerProbationDeadline | null>(() => {
  const s = status.value
  if (!detailKnown.value || !s || !s.account.is_miner || s.liveness?.state !== 'probation') return null
  return resolveProbationDeadline({
    chainId: s.chain_id, joinHeight: s.liveness.join_height, observedHeight: s.observed_height, network: s.network,
  })
})

const stage = computed(() => {
  const state = status.value
  if (!detailKnown.value || !state) return words('State not confirmed', '状态暂不可确认')
  if (state.account.is_miner) {
    if (state.liveness?.state === 'probation') return words('Probation', '考察期')
    if (state.liveness?.state === 'frozen') return words('Registration frozen', '矿工资格已冻结')
    return words('Mining', '正在挖矿')
  }
  if (state.exit.phase === 'exit_pending') return words('Mining exit confirmed', '已退出挖矿')
  if (state.exit.phase === 'not_registered') return words('Not registered', '未注册矿工')
  return words('Not mining', '当前不挖矿')
})

const filterTabs: Array<{ id: MinerListState; en: string; zh: string }> = [
  { id: 'all', en: 'All', zh: '全部' },
  { id: 'active', en: 'Active', zh: 'Active 正式矿工' },
  { id: 'probation', en: 'Probation', zh: '考察期' },
  { id: 'exiting', en: 'Exiting', zh: '退出中' },
]

function abortList() {
  listEpoch++
  listController?.abort()
  listController = undefined
  listLoading.value = false
}
function abortDetail() {
  detailEpoch++
  detailController?.abort()
  detailController = undefined
  if (detailTimer !== undefined) clearTimeout(detailTimer)
  detailTimer = undefined
  detailLoading.value = false
}

async function loadList() {
  abortList()
  if (disposed || route.value.mode !== 'list' || !selectedNode.value) return
  const epoch = listEpoch
  const req = new AbortController()
  listController = req
  listLoading.value = true
  listError.value = ''
  try {
    const res = await fetchMinerList(selectedNode.value, { state: listState.value, limit: 25, cursor: currentCursor.value || undefined, signal: req.signal })
    if (disposed || epoch !== listEpoch) return
    listResult.value = res
    listError.value = res.error || (res.consistent ? '' : words('Finalized state is changing; refresh to retry.', '最终化状态正在变化，请刷新重试。'))
  } catch (cause) {
    if (disposed || epoch !== listEpoch || req.signal.aborted) return
    listError.value = cause instanceof Error ? cause.message : String(cause)
  } finally {
    if (!disposed && epoch === listEpoch) listLoading.value = false
  }
}

function resetDetail() {
  abortDetail()
  status.value = null
  detailError.value = ''
  if (!disposed && visible.value && route.value.mode === 'detail' && selectedNode.value && validTxInput.value) void loadDetail(detailEpoch)
}

async function loadDetail(epoch: number) {
  if (disposed || !visible.value || epoch !== detailEpoch || route.value.mode !== 'detail' || !selectedNode.value || !validTxInput.value) return
  const req = new AbortController()
  detailController = req
  detailLoading.value = true
  try {
    const res = await fetchMinerLifecycle(selectedNode.value, route.value.address, { signal: req.signal, txID: txInput.value.trim() || undefined })
    if (disposed || epoch !== detailEpoch) return
    status.value = res
    detailError.value = res.error || ''
    earningsRefresh.value++
  } catch (cause) {
    if (disposed || epoch !== detailEpoch || req.signal.aborted) return
    detailError.value = cause instanceof Error ? cause.message : String(cause)
  } finally {
    if (!disposed && visible.value && epoch === detailEpoch) {
      detailLoading.value = false
      detailTimer = setTimeout(() => void loadDetail(epoch), 5000)
    }
  }
}

function openMiner(addr: string) {
  navigateTo(`/miner_status/${addr}`)
}
function backToList() {
  navigateTo('/miner_status')
}
function submitAddressLookup() {
  const addr = searchInput.value.trim()
  if (!isMinerAddress(addr)) {
    searchError.value = words('Enter a valid lowercase 0x miner address (42 chars).', '请输入有效的小写 0x 矿工热地址（42 位）。')
    return
  }
  searchError.value = ''
  openMiner(addr)
}
function selectFilter(state: MinerListState) {
  if (listState.value === state) return
  listState.value = state
  cursorStack.value = ['']
  listResult.value = null
  void loadList()
}
function nextPage() {
  const next = listResult.value?.next_cursor
  if (!listResult.value?.has_more || !next) return
  cursorStack.value = [...cursorStack.value, next]
  void loadList()
}
function prevPage() {
  if (cursorStack.value.length <= 1) return
  cursorStack.value = cursorStack.value.slice(0, -1)
  void loadList()
}
function firstPage() {
  if (cursorStack.value.length <= 1) return
  cursorStack.value = ['']
  void loadList()
}

function onHashChange() {
  const next = parseMinerHash(currentRoutePath())
  if (next.mode === route.value.mode && next.address === route.value.address && next.txID === route.value.txID) return
  route.value = next
  if (next.mode === 'detail') txInput.value = next.txID
}
function onVisibilityChange() {
  visible.value = document.visibilityState !== 'hidden'
  if (route.value.mode === 'detail') resetDetail()
}

watch(() => props.nodes.join('\n'), () => {
  if (!props.nodes.includes(selectedNode.value)) selectedNode.value = props.nodes[0] || ''
}, { immediate: true })

watch([() => route.value.mode, () => route.value.address, selectedNode, () => baseHttp()], () => {
  if (route.value.mode === 'list') {
    abortDetail()
    cursorStack.value = ['']
    listResult.value = null
    void loadList()
  } else if (route.value.mode === 'detail') {
    abortList()
    resetDetail()
  } else {
    abortList()
    abortDetail()
  }
}, { immediate: true, flush: 'sync' })

watch(txInput, () => {
  if (route.value.mode === 'detail') resetDetail()
})

let stopRouteWatch: (() => void) | undefined
onMounted(() => {
  stopRouteWatch = onRouteChange(onHashChange)
  document.addEventListener('visibilitychange', onVisibilityChange)
})
onUnmounted(() => {
  disposed = true
  abortList()
  abortDetail()
  stopRouteWatch?.()
  document.removeEventListener('visibilitychange', onVisibilityChange)
})

function shortAddr(addr: string) { return `${addr.slice(0, 10)}…${addr.slice(-6)}` }
function itemStateLabel(item: MinerListItem) {
  if (item.state === 'active') return words('Active', 'Active 正式')
  if (item.state === 'probation') return words('Probation', '考察期')
  return item.kicked ? words('Exiting (removed)', '退出中 · 离线移出') : words('Exiting', '退出中')
}
function probationDeadlineNote(d: MinerProbationDeadline) {
  if (d.reached === false) return words(`Probation end #${d.endHeight} (${d.remainingBlocks} left)`, `考察截止 #${d.endHeight}（剩 ${d.remainingBlocks} 块）`)
  if (d.reached === true) return words(`Eligible #${d.endHeight} · awaiting checks/quota`, `考察期满 #${d.endHeight} · 待采样/配额转正`)
  return words(`Probation end #${d.endHeight}`, `考察截止 #${d.endHeight}`)
}
function dutyLabel(duty: MinerLifecycleDuty) {
  if (duty.kind === 'current_committee') return words('Serving committee', '现役委员会')
  if (duty.kind === 'old_handover') return words('Outgoing handover', '旧组交接中')
  if (duty.kind === 'new_dkg') return words('Incoming key generation', '新组密钥生成')
  return duty.kind
}
function blockerLabel(code: string, fallback: string) {
  if (code === 'freeze') return words('Minimum freeze period has not elapsed.', '最短冻结期尚未结束。')
  if (code === 'custody') return words('Serving custody or an unfinished handover protects this stake.', '仍有金库职责或未完成交接，本金继续锁定。')
  return fallback
}
</script>

<template>
  <section class="miner-status" data-testid="miner-status">
                          
    <template v-if="route.mode === 'invalid'">
      <header class="mc-heading">
        <div>
          <span class="mc-eyebrow">{{ words('MINERS', '矿工列表') }}</span>
          <h1>{{ words('Invalid miner address', '无效的矿工地址') }}</h1>
          <p>{{ words('Miner addresses must be 42-character lowercase 0x hex strings.', '矿工热地址必须为 42 位小写 0x 十六进制地址。') }}</p>
        </div>
        <button type="button" class="mc-btn" data-testid="back-to-list" @click="backToList">← {{ words('Back to miners', '返回矿工列表') }}</button>
      </header>
      <div class="mc-notice warning" role="alert"><strong>{{ words('Address format error', '地址格式错误') }}</strong><code>{{ route.address }}</code></div>
    </template>

                      
    <template v-else-if="route.mode === 'list'">
      <header class="mc-heading mc-heading-list">
        <div>
          <span class="mc-eyebrow">{{ words('FROSTBIT · VALIDATORS', 'FROSTBIT · 全网验证者') }}</span>
          <h1>{{ words('Miners', '矿工列表') }}</h1>
          <p>{{ words('On-chain active, probation, and exiting miners. Click any miner for stake, earnings, and custody details.', '查看链上 Active、考察期及退出中的全网矿工。点击任意矿工查看质押、收益与金库职责详情。') }}</p>
        </div>
        <div class="mc-head-actions">
          <a href="/docs_center/node-mining-deploy-join" class="mc-doc-link" data-testid="become-miner-link">{{ words('Become a miner / CLI guide', '成为矿工 / 运维指南') }} <span aria-hidden="true">↗</span></a>
          <select v-if="nodes.length > 1" v-model="selectedNode" class="mc-node-select" data-testid="miner-node" :aria-label="words('Query node', '查询节点')">
            <option v-for="node in nodes" :key="node" :value="node">{{ node }}</option>
          </select>
          <button type="button" class="mc-btn" data-testid="miner-list-refresh" :disabled="!selectedNode || listLoading" @click="loadList">{{ listLoading ? words('Reading…', '加载中…') : words('Refresh', '刷新') }}</button>
        </div>
      </header>

      <section class="mc-metrics" :aria-label="words('Network miner summary', '全网矿工概览')">
        <article class="mc-metric mc-metric-main"><span>{{ words('Finalized height', '已确认区块高度') }}</span><strong data-testid="miners-height">{{ listTrusted ? listResult?.observed_height : '—' }}</strong></article>
        <article class="mc-metric"><span>{{ words('Active miners', 'Active 正式矿工') }}</span><strong data-testid="miners-active">{{ listTrusted ? listResult?.network?.active_count : '—' }}</strong></article>
        <article class="mc-metric"><span>{{ words('Probation miners', '考察期矿工') }}</span><strong data-testid="miners-probation">{{ listTrusted ? listResult?.network?.probation_count : '—' }}</strong></article>
        <article class="mc-metric"><span>{{ words('Exiting miners', '退出中矿工') }}</span><strong data-testid="miners-exiting">{{ listTrusted ? (listResult?.network?.exiting_count ?? '—') : '—' }}</strong></article>
      </section>

      <div class="mc-toolbar mc-panel">
        <div class="mc-tabs" role="tablist">
          <button v-for="tab in filterTabs" :key="tab.id" type="button" role="tab" :aria-selected="listState === tab.id" :data-testid="`filter-${tab.id}`" :class="['mc-tab', { active: listState === tab.id }]" @click="selectFilter(tab.id)">{{ words(tab.en, tab.zh) }}</button>
        </div>
        <form class="mc-search" @submit.prevent="submitAddressLookup">
          <input v-model="searchInput" data-testid="miner-address" spellcheck="false" autocomplete="off" :placeholder="words('Look up any 0x miner address…', '输入任意 0x 矿工热地址直查…')" @input="searchError = ''" />
          <button type="submit" class="mc-btn" data-testid="miner-search-submit">{{ words('Inspect', '查询') }}</button>
        </form>
        <p v-if="searchError" class="mc-error">{{ searchError }}</p>
      </div>

      <div v-if="!nodes.length" class="mc-empty">{{ words('No configured query nodes.', '尚未配置查询节点。') }}</div>
      <div v-else-if="listError" class="mc-notice warning" role="alert"><strong>{{ words('Miner list unavailable', '矿工列表暂不可用') }}</strong><span>{{ listError }}</span></div>
      <div v-else-if="listLoading && !listResult" class="mc-empty">{{ words('Reading finalized miner directory…', '正在读取全网矿工列表…') }}</div>

      <article v-else-if="listResult" class="mc-panel mc-list-panel">
        <div v-if="listResult.items.length" class="mc-table-wrap">
          <table>
            <thead>
              <tr>
                <th>{{ words('Miner hot address', '矿工热地址') }}</th>
                <th>{{ words('Status', '状态') }}</th>
                <th>{{ words('Locked stake', '锁定本金') }}</th>
                <th>{{ words('Settled earnings (FB)', '已落账收益 (FB)') }}</th>
                <th>{{ words('Join / Exit height', '加入 / 退出高度') }}</th>
                <th>{{ words('Endpoint', '登记端点') }}</th>
                <th>{{ words('Version', '版本') }}</th>
                <th>{{ words('Custody', '金库职责') }}</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in listResult.items" :key="item.address" data-testid="miner-list-row" class="mc-row-link" @click="openMiner(item.address)">
                <td class="mc-c-addr"><a :href="`/miner_status/${item.address}`" class="mc-mono" :title="item.address" @click.stop>{{ shortAddr(item.address) }}</a></td>
                <td class="mc-c-status"><span :class="['mc-badge', `mc-badge-${item.state}`]">{{ itemStateLabel(item) }}</span></td>
                <td class="mc-mono mc-c-stake" :data-label="words('Locked stake', '锁定本金')">{{ formatMinerFB(item.miner_locked) }} FB</td>
                <td class="mc-mono mc-c-earn" :data-label="words('Settled earnings', '已落账收益')" data-testid="miner-settled-earnings">{{ itemSettledEarnings(item.address) }}</td>
                <td class="mc-mono mc-c-height" :data-label="words('Join / Exit', '加入 / 退出')">
                  <template v-if="item.state === 'exiting'">{{ words('Exit', '退出') }} #{{ item.exit_height }}</template>
                  <template v-else>#{{ item.join_height }}<small v-if="listProbationDeadlines[item.address]" class="mc-probation-deadline" data-testid="probation-deadline">{{ probationDeadlineNote(listProbationDeadlines[item.address]!) }}</small></template>
                </td>
                <td class="mc-mono mc-break mc-c-endpoint" :data-label="words('Endpoint', '端点')">{{ item.endpoint || '—' }}</td>
                <td class="mc-mono mc-c-ver" :data-label="words('Version', '版本')" data-testid="miner-version" :title="item.dex_version && item.build_commit ? `${item.dex_version} (${item.build_commit.slice(0, 7)})` : item.dex_version">{{ formatMinerVersion(item.dex_version, item.build_commit) }}</td>
                <td class="mc-c-custody" :data-label="words('Custody', '金库')">
                  <span v-if="item.has_custody_duty" class="mc-duty-pill">{{ words(`${item.custody_duty_count} vault(s)`, `${item.custody_duty_count} 项职责`) }}</span>
                  <span v-else class="mc-muted">—</span>
                </td>
                <td class="mc-action-col mc-c-action"><a :href="`/miner_status/${item.address}`" @click.stop>{{ words('Details →', '详情 →') }}</a></td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else class="mc-empty">{{ words('No miners matched this filter in the current scan window.', '当前筛选条件下暂无矿工记录。') }}</div>

        <p v-if="listResult.scan_truncated" class="mc-warning mc-scan-note" data-testid="scan-truncated-note">{{ words('Scan window limit reached; click Next to continue scanning.', '已达单次扫描窗口上限，点击下一页继续扫描。') }}</p>
        <div v-if="listEarnings" class="mc-earnings-note" data-testid="miners-earnings-note">
          <span>{{ words(`Settled FB earnings indexed through #${listEarnings.indexed_height} (block proposer, active rewards & FB spot fees; see details for other assets; source ${listEarnings.source_node}).`, `已落账 FB 收益索引至 #${listEarnings.indexed_height}（含出块奖励、活跃分红与 FB 现货手续费；其他资产手续费见详情；索引来源 ${listEarnings.source_node}）。`) }}</span>
          <span v-if="listEarningsLagging" class="mc-earnings-lag" data-testid="miners-earnings-lag">{{ words(`Index lags finalized height #${listResult.observed_height}.`, `索引略滞后于当前确认高度 #${listResult.observed_height}。`) }}</span>
          <span v-if="listEarnings.partial" class="mc-warning" data-testid="miners-earnings-partial">{{ words(`Partial history (#${listEarnings.first_height}–#${listEarnings.indexed_height}, ${listEarnings.missing_blocks} uncovered blocks); not all-time earnings.`, `部分历史统计（#${listEarnings.first_height}–#${listEarnings.indexed_height}，未覆盖区块 ${listEarnings.missing_blocks}），不代表全历史收益。`) }}</span>
        </div>
        <p v-else-if="listTrusted && listResult.earnings && !listResult.earnings.available" class="mc-earnings-note mc-muted" data-testid="miners-earnings-unavailable">{{ words('Earnings index is temporarily unavailable; displaying —.', '收益索引暂不可用，当前显示 —。') }}</p>

        <footer class="mc-pager">
          <span class="mc-muted">{{ words(`Page ${cursorStack.length}`, `第 ${cursorStack.length} 页`) }}</span>
          <div class="mc-pager-btns">
            <button type="button" class="mc-btn-sub" data-testid="miner-first" :disabled="cursorStack.length <= 1 || listLoading" @click="firstPage">{{ words('First', '首页') }}</button>
            <button type="button" class="mc-btn-sub" data-testid="miner-prev" :disabled="cursorStack.length <= 1 || listLoading" @click="prevPage">{{ words('Previous', '上一页') }}</button>
            <button type="button" class="mc-btn-sub" data-testid="miner-next" :disabled="!listResult.has_more || !listResult.next_cursor || listLoading" @click="nextPage">{{ words('Next', '下一页') }}</button>
          </div>
        </footer>
      </article>
    </template>

                        
    <template v-else>
      <header class="mc-heading">
        <div>
          <button type="button" class="mc-back-link" data-testid="back-to-list" @click="backToList">← {{ words('Back to miners', '返回矿工列表') }}</button>
          <h1>{{ words('Miner details', '矿工详情') }}</h1>
          <p>{{ words('Read-only finalized status, earnings, stake release, and vault custody duties.', '只读查询最终化挖矿资格、收益统计、质押释放进度与金库职责。') }}</p>
        </div>
        <span class="mc-refresh-note">{{ words('Refreshes every 5 seconds while visible', '页面可见时每 5 秒更新') }}</span>
      </header>

      <form class="mc-query mc-panel" @submit.prevent="resetDetail">
        <label>{{ words('Query node', '查询节点') }}<select v-model="selectedNode" data-testid="miner-node"><option v-for="node in nodes" :key="node" :value="node">{{ node }}</option></select></label>
        <label>{{ words('Exit transaction ID (optional)', '退出交易 ID（可选）') }}<input v-model="txInput" data-testid="miner-tx" spellcheck="false" autocomplete="off" placeholder="0x…" /></label>
        <button type="submit" class="mc-btn" :disabled="!selectedNode || !validTxInput || detailLoading">{{ detailLoading ? words('Reading…', '查询中…') : words('Refresh', '刷新') }}</button>
        <p v-if="!validTxInput" class="mc-error">{{ words('Enter a complete 66-character 0x transaction ID.', '请输入完整的 66 位 0x 交易 ID。') }}</p>
      </form>

      <div v-if="!nodes.length" class="mc-empty">{{ words('No configured query nodes.', '尚未配置查询节点。') }}</div>
      <div v-else-if="detailError" class="mc-notice warning" role="alert"><strong>{{ words('State not confirmed', '状态暂不可确认') }}</strong><span>{{ detailError }}</span></div>
      <div v-else-if="!status" class="mc-empty">{{ words('Reading finalized state…', '正在读取最终化状态…') }}</div>

      <template v-if="status">
        <div class="mc-identity mc-panel">
          <div><span class="mc-label">{{ words('Miner identity', '矿工身份') }}</span><code>{{ status.address }}</code></div>
          <div><span class="mc-label">{{ words('Chain', '链 ID') }}</span><strong>{{ status.chain_id }}</strong></div>
          <div><span class="mc-label">{{ words('Finalized height', '最终化高度') }}</span><strong>{{ status.observed_height || '—' }}</strong></div>
        </div>
        <div class="mc-grid">
          <article class="mc-panel mc-state"><span class="mc-label">{{ words('Mining participation', '挖矿资格') }}</span><h2 data-testid="miner-stage">{{ stage }}</h2>
            <dl><template v-if="status.liveness"><dt>{{ words('Liveness state', '活性状态') }}</dt><dd>{{ ({ active: words('Active', '活跃'), probation: words('Probation', '考察期'), frozen: words('Frozen', '已冻结') } as Record<string, string>)[status.liveness.state] || status.liveness.state }}</dd></template>
              <template v-if="detailKnown && status.account.is_miner && status.liveness?.state === 'probation'">
                <template v-if="status.liveness.join_height"><dt>{{ words('Join height', '加入高度') }}</dt><dd data-testid="detail-join-height">#{{ status.liveness.join_height }}</dd></template>
                <template v-if="detailProbationDeadline"><dt>{{ words('Earliest promotion height', '考察截止高度') }}</dt><dd data-testid="detail-probation-deadline">#{{ detailProbationDeadline.endHeight }}<span v-if="detailProbationDeadline.reached !== null" class="mc-muted-inline">{{ detailProbationDeadline.reached === false ? words(`(${detailProbationDeadline.remainingBlocks} blocks left)`, `（剩余 ${detailProbationDeadline.remainingBlocks} 块）`) : words('(elapsed · awaiting liveness/key/quota)', '（已满 · 待采样/密钥/配额转正）') }}</span></dd></template>
              </template>
              <template v-if="status.exit.exit_height"><dt>{{ words('Exit height', '退出高度') }}</dt><dd>{{ status.exit.exit_height }}</dd></template>
              <dt>{{ words('Endpoint', '登记端点') }}</dt><dd class="mc-break">{{ status.account.endpoint || '—' }}</dd>
              <dt>{{ words('Dex version', '节点版本') }}</dt><dd data-testid="detail-dex-version" :title="status.dex_version && status.build_commit ? `${status.dex_version} (${status.build_commit.slice(0, 7)})` : status.dex_version">{{ formatMinerVersion(status.dex_version, status.build_commit) }}</dd></dl>
            <p v-if="detailProbationDeadline" class="mc-probation-note">{{ words('This height is the earliest eligible promotion height; activation still requires passing liveness sampling, key readiness, and the epoch quota.', '该高度为最早可转正高度，实际转正仍需满足活性采样、密钥就绪与当期配额条件。') }}</p>
            <p>{{ words('Exit confirmation ends mining participation. Custody and principal release are checked separately.', '退出确认表示停止挖矿。金库职责和本金退还分别检查。') }}</p>
          </article>
          <article class="mc-panel mc-state"><span class="mc-label">{{ words('Locked principal', '锁定本金') }}</span><h2 data-testid="miner-locked">{{ detailKnown ? formatMinerFB(status.account.miner_locked) : '—' }} <small>FB</small></h2>
            <dl><template v-if="status.exit.earliest_release_height"><dt>{{ words('Earliest release height', '最早释放高度') }}</dt><dd>{{ status.exit.earliest_release_height }}</dd><dt>{{ words('Freeze blocks remaining', '剩余冻结块数') }}</dt><dd>{{ status.exit.remaining_freeze_blocks || '0' }}</dd></template>
              <dt>{{ words('Fixed payout address', '固定收益地址') }}</dt><dd class="mc-break">{{ status.account.reward_address || '—' }}</dd></dl>
            <ul v-if="status.exit.blockers.length"><li v-for="(blocker, index) in status.exit.blockers" :key="index">{{ blockerLabel(blocker.code, blocker.message) }} <span v-if="blocker.chain">{{ blocker.chain.toUpperCase() }} / {{ blocker.vault_id }}</span></li></ul>
            <p v-else>{{ words('The protocol returns the remaining stake automatically when release conditions are met. Zero locked stake alone is not proof of a historical refund.', '满足条件后由协议自动退还剩余质押，无需领取交易。当前锁仓为零不单独证明历史退款。') }}</p>
          </article>
        </div>

        <MinerEarningsPanel :address="status.address" :refresh-token="earningsRefresh" :visible="visible" />

        <article class="mc-panel mc-duties"><div class="mc-section-head"><div><span class="mc-label">{{ words('Custody responsibilities', '金库职责') }}</span><h2>{{ detailKnown ? (status.custody.duties.length ? words('Keep serving the vaults', '仍需履行金库职责') : words('No current custody duty', '当前无金库职责')) : words('Custody state not confirmed', '金库状态暂不可确认') }}</h2></div><span v-if="detailKnown" class="mc-count">{{ status.custody.duties.length }}</span></div>
          <div v-if="detailKnown && status.custody.duties.length" class="mc-table-wrap"><table><thead><tr><th>{{ words('Vault', '金库') }}</th><th>{{ words('Duty', '职责') }}</th><th>{{ words('Epoch', '届次') }}</th><th>{{ words('Next review height', '下次评估高度') }}</th><th>{{ words('Stake', '质押') }}</th></tr></thead><tbody><tr v-for="(duty, index) in status.custody.duties" :key="index"><td class="mc-d-vault"><a :href="`/dkg/${encodeURIComponent(duty.chain.toLowerCase())}/${encodeURIComponent(duty.vault_id)}`">{{ duty.chain.toUpperCase() }} / {{ duty.vault_id }}</a></td><td class="mc-d-duty" :data-label="words('Duty', '职责')">{{ dutyLabel(duty) }}<small v-if="duty.blocks_exit">{{ words('Exit application blocked', '暂不能申请退出') }}</small></td><td class="mc-d-epoch" :data-label="words('Epoch', '届次')">{{ duty.epoch_id }}</td><td class="mc-d-review" :data-label="words('Next review', '下次评估')">{{ duty.review_height || '—' }}</td><td class="mc-d-stake">{{ duty.protects_stake ? words('Protected', '继续锁定') : '—' }}</td></tr></tbody></table></div>
          <p v-if="!detailKnown" class="mc-warning">{{ words('Complete duties could not be verified. Do not infer that the node can stop.', '尚未核实完整职责，不能据此判断可以停机。') }}</p>
          <p v-else-if="status.custody.duties.length">{{ words('Keep the node online through the actual handover. A review date, an empty vault, or a confirmed mining exit does not end custody.', '请保持节点运行直到实际交接完成。评估高度到期、金库清空或挖矿退出确认都不等于职责结束。') }}</p>
          <p v-else-if="status.mining_and_custody_clear" data-testid="mining-custody-clear">{{ words('Mining and custody duties are clear. Guardian, witness and other services were not checked. The exit command does not stop the process.', '挖矿和金库职责均已清除。Guardian、见证等其他服务需另行核对。退出命令不会停止进程。') }}</p>
          <p v-else-if="status.account.is_miner">{{ words('Miner registration remains in effect. Complete the on-chain exit before considering shutdown.', '矿工注册仍然有效，考虑停机前需先完成链上退出。') }}</p>
          <p v-else>{{ words('No registered miner duties were found for this address. Other service roles were not checked.', '未查到该地址的已注册矿工职责，其他服务角色未在此核对。') }}</p>
        </article>

        <article v-if="status.receipt" class="mc-panel mc-receipt" :class="{ 'mc-warning': status.receipt.status === 'FAILED' }" data-testid="miner-receipt"><span class="mc-label">{{ words('Exit receipt', '退出收据') }}</span><strong>{{ status.receipt.state === 'finalized' ? (status.receipt.status === 'SUCCEED' ? words('Finalized successfully', '已最终化成功') : words('Finalized with failure', '已最终化失败')) : words('Outcome not confirmed', '结果尚未确认') }}</strong><code>{{ status.receipt.tx_id }}</code><span v-if="status.receipt.block_height">{{ words('Height', '高度') }} {{ status.receipt.block_height }}</span><p v-if="status.receipt.error">{{ status.receipt.error }}</p></article>
      </template>

      <footer class="mc-doc-footer" data-testid="miner-doc-footer">
        <span>{{ words('Join, exit, and shutdown operations run on the miner host CLI.', '加入、退出挖矿与停机操作请在矿机命令行执行。') }}</span>
        <div>
          <a href="/docs_center/node-mining-deploy-join">{{ words('Deployment & registration guide', '部署与注册指南') }} ↗</a>
          <span aria-hidden="true"> · </span>
          <a href="/docs_center/node-mining-exit-incident">{{ words('Exit & shutdown guidance', '退出与停机说明') }} ↗</a>
        </div>
      </footer>
    </template>
  </section>
</template>

<style scoped>
.miner-status{display:flex;flex-direction:column;gap:20px;width:100%;max-width:1320px;margin:0 auto;color:#e2e8f0}.mc-heading{display:flex;justify-content:space-between;gap:24px;align-items:flex-start;flex-wrap:wrap}.mc-eyebrow,.mc-label{font-size:11px;letter-spacing:.1em;text-transform:uppercase;color:#94a3b8}.mc-eyebrow{color:#a5b4fc}.mc-heading h1{font-size:28px;font-weight:650;letter-spacing:-.025em;margin:8px 0}.mc-heading p,.mc-panel p{font-size:13px;line-height:1.7;color:#94a3b8;max-width:820px;margin:0}.mc-head-actions{display:flex;align-items:center;gap:10px;flex-wrap:wrap;padding-top:6px}.mc-doc-link{display:inline-flex;align-items:center;gap:6px;height:38px;padding:0 14px;border:1px solid #334155;border-radius:9px;background:#101a2c;color:#c7d2fe;font-size:12px;font-weight:600;text-decoration:none;white-space:nowrap}.mc-doc-link:hover{border-color:#6366f1;text-decoration:none}.mc-node-select{height:38px;border:1px solid rgba(148,163,184,.22);border-radius:8px;background:#111827;color:#e2e8f0;padding:0 10px;font-family:monospace;font-size:12px}.mc-btn{height:38px;padding:0 16px;border-radius:8px;border:1px solid #6366f1;color:#c7d2fe;background:#6366f11a;cursor:pointer;font-size:12px;white-space:nowrap}.mc-btn:disabled{opacity:.5;cursor:default}.mc-btn-sub{height:30px;padding:0 12px;border-radius:6px;border:1px solid #334155;background:#0f1a2c;color:#cbd5e1;font-size:12px;cursor:pointer}.mc-btn-sub:disabled{opacity:.4;cursor:default}.mc-back-link{background:none;border:none;color:#a5b4fc;padding:0;font-size:12px;cursor:pointer;margin-bottom:4px}.mc-back-link:hover{text-decoration:underline}.mc-refresh-note{font-size:12px;color:#94a3b8;white-space:nowrap;padding-top:12px}.mc-metrics{display:grid;grid-template-columns:1.3fr 1fr 1fr 1fr;gap:14px}.mc-metric{display:flex;flex-direction:column;gap:10px;padding:20px 22px;background:#0f1a2c;border:1px solid #243246;border-radius:14px}.mc-metric>span{font-size:12px;color:#94a3b8;font-weight:600}.mc-metric strong{font-size:30px;font-weight:650;letter-spacing:-.03em;color:#f1f5f9;font-family:monospace;overflow-wrap:anywhere}.mc-metric-main{background:#111f36;border-color:#284160}.mc-metric-main strong{color:#93c5fd}.mc-panel{background:rgba(15,23,42,.45);border:1px solid rgba(148,163,184,.14);border-radius:16px;padding:22px}.mc-toolbar{display:flex;justify-content:space-between;align-items:center;gap:16px;flex-wrap:wrap;padding:16px 20px}.mc-tabs{display:flex;gap:8px;flex-wrap:wrap}.mc-tab{height:34px;padding:0 14px;border-radius:8px;border:1px solid #243246;background:#0f1a2c;color:#94a3b8;font-size:12px;cursor:pointer}.mc-tab.active{border-color:#6366f1;background:#6366f124;color:#e0e7ff;font-weight:600}.mc-search{display:flex;gap:10px;flex:1;min-width:260px;max-width:460px}.mc-search input,.mc-query input,.mc-query select{height:38px;border:1px solid rgba(148,163,184,.22);border-radius:8px;background:#111827;color:#e2e8f0;padding:0 12px;font-family:monospace;font-size:12px;width:100%;min-width:0}.mc-query{display:grid;grid-template-columns:minmax(180px,1fr) minmax(260px,2fr) auto;gap:16px;align-items:end}.mc-query label{display:flex;flex-direction:column;gap:8px;color:#aebbd0;font-size:12px}.mc-error,.mc-warning{color:#fbbf24!important;font-size:12px}.mc-error{width:100%;margin:0}.mc-empty{padding:36px;text-align:center;color:#94a3b8;border:1px dashed #334155;border-radius:12px;font-size:13px}.mc-notice{padding:18px 22px;border:1px solid #f59e0b55;background:#f59e0b0d;border-radius:12px;display:flex;flex-direction:column;gap:8px;overflow-wrap:anywhere}.mc-notice span{font-size:13px;color:#cbd5e1}.mc-list-panel{padding:0;overflow:hidden}.mc-table-wrap{overflow:auto}table{width:100%;border-collapse:collapse;text-align:left;font-size:12px}th{font-weight:500;color:#94a3b8;padding:14px 16px;border-bottom:1px solid #223047;background:#0b1525}td{padding:14px 16px;border-bottom:1px solid #ffffff0a;vertical-align:middle}td small{display:block;color:#fbbf24;margin-top:4px}td small.mc-probation-deadline{color:#93c5fd;font-size:11px}.mc-muted-inline{color:#94a3b8;font-size:11px;margin-left:6px}.mc-probation-note{margin-bottom:8px!important;color:#93c5fd!important}.mc-row-link{cursor:pointer}.mc-row-link:hover{background:#ffffff06}.mc-mono{font-family:ui-monospace,SFMono-Regular,Menlo,monospace}.mc-muted{color:#64748b}.mc-action-col{text-align:right;white-space:nowrap}.mc-badge{display:inline-flex;align-items:center;padding:3px 9px;border-radius:999px;font-size:11px;font-weight:600;white-space:nowrap}.mc-badge-active{background:#10b98120;color:#6ee7b7;border:1px solid #10b98144}.mc-badge-probation{background:#3b82f620;color:#93c5fd;border:1px solid #3b82f644}.mc-badge-exiting{background:#f59e0b20;color:#fcd34d;border:1px solid #f59e0b44}.mc-duty-pill{display:inline-flex;padding:2px 8px;border-radius:6px;background:#6366f120;color:#c7d2fe;font-size:11px;white-space:nowrap}.mc-scan-note{padding:12px 18px 0;margin:0}.mc-earnings-note{display:flex;flex-wrap:wrap;gap:6px 12px;padding:12px 18px;font-size:12px;line-height:1.6;color:#94a3b8;border-top:1px solid #ffffff0a}.mc-earnings-lag{color:#93c5fd}.mc-pager{display:flex;justify-content:space-between;align-items:center;padding:14px 18px;border-top:1px solid #223047;font-size:12px}.mc-pager-btns{display:flex;gap:8px}.mc-identity{display:flex;gap:32px;justify-content:space-between;flex-wrap:wrap}.mc-identity>div{display:flex;flex-direction:column;gap:8px}.mc-identity code{font-size:13px;overflow-wrap:anywhere}.mc-identity strong{font-weight:500;font-family:monospace}.mc-grid{display:grid;grid-template-columns:1fr 1fr;gap:20px}.mc-state h2{font-size:25px;margin:12px 0 20px;font-weight:550;letter-spacing:-.02em;overflow-wrap:anywhere}.mc-state h2 small{font-size:14px;color:#94a3b8;font-weight:400}dl{display:grid;grid-template-columns:auto 1fr;gap:12px 18px;font-size:12px;margin:0 0 14px}dt{color:#94a3b8}dd{text-align:right;margin:0;font-family:monospace}.mc-break{overflow-wrap:anywhere;min-width:0}.mc-state ul{padding-left:17px;color:#fbbf24;font-size:12px;line-height:1.8}.mc-state li span{font-family:monospace}.mc-section-head{display:flex;justify-content:space-between;align-items:center;margin-bottom:16px}.mc-section-head h2{font-size:19px;margin:8px 0 0;font-weight:550}.mc-count{font-family:monospace;font-size:24px;color:#a5b4fc}.mc-receipt{display:flex;flex-direction:column;gap:10px;font-size:13px}.mc-receipt code{overflow-wrap:anywhere}.mc-doc-footer{display:flex;justify-content:space-between;align-items:center;gap:16px;flex-wrap:wrap;padding:14px 4px;font-size:12px;color:#94a3b8;border-top:1px solid #1e293b}a{color:#a5b4fc;text-decoration:none}a:hover{text-decoration:underline}code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace}@media(max-width:960px){.mc-metrics{grid-template-columns:repeat(2,1fr)}}
@media(max-width:768px){
  .miner-status{gap:8px}
  .mc-heading{gap:8px}
  .mc-heading-list{align-items:center}
  .mc-heading-list .mc-eyebrow,.mc-heading-list p{display:none}
  .mc-heading h1{font-size:18px;margin:0;line-height:1.2}
  .mc-heading p{font-size:11.5px;line-height:1.45}
  .mc-head-actions{gap:6px;padding-top:0;margin-left:auto}
  .mc-doc-link{height:30px;padding:0 9px;font-size:11px;border-radius:7px}
  .mc-node-select{height:34px;padding:0 8px;border-radius:7px;max-width:170px}
  .mc-btn{height:32px;padding:0 11px;font-size:11.5px;border-radius:7px}
  .mc-refresh-note{padding-top:0;font-size:11px}

                                                                  
  .mc-metrics{grid-template-columns:repeat(2,minmax(0,1fr));gap:1px;background:#243246;border:1px solid #243246;border-radius:10px;overflow:hidden}
  .mc-metric{flex-direction:row;justify-content:space-between;align-items:baseline;gap:6px;padding:7px 10px;border:0;border-radius:0;min-width:0}
  .mc-metric>span{font-size:11px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  .mc-metric strong{font-size:15px;line-height:1.2;font-variant-numeric:tabular-nums;white-space:nowrap}

                                        
  .mc-panel{padding:12px;border-radius:12px}
  .mc-toolbar{padding:7px 8px;gap:6px;border-radius:10px}
  .mc-tabs{width:100%;flex-wrap:nowrap;overflow-x:auto;gap:5px;scrollbar-width:none}
  .mc-tabs::-webkit-scrollbar{display:none}
  .mc-tab{flex:0 0 auto;height:30px;padding:0 10px;font-size:11.5px;border-radius:7px;white-space:nowrap}
  .mc-search{max-width:none;min-width:0;width:100%;gap:6px}
  .mc-search input,.mc-query input,.mc-query select{height:36px;padding:0 10px}
  .mc-search .mc-btn,.mc-query .mc-btn{height:36px}

                                                          
  .mc-list-panel{padding:0;background:transparent;border:0;border-radius:0;overflow:visible}
  .mc-table-wrap{overflow:visible}
  .mc-list-panel table,.mc-list-panel tbody,.mc-duties table,.mc-duties tbody{display:block;width:100%}
  .mc-list-panel thead,.mc-duties thead{position:absolute;width:1px;height:1px;padding:0;margin:-1px;overflow:hidden;clip:rect(0,0,0,0);white-space:nowrap;border:0}
  .mc-list-panel tbody,.mc-duties tbody{display:flex;flex-direction:column;gap:8px}
  .mc-list-panel tr.mc-row-link{
    display:grid;grid-template-columns:repeat(2,minmax(0,1fr));row-gap:5px;column-gap:0;
    padding:8px 11px;background:#0f1a2c;border:1px solid #243246;border-radius:11px;
  }
  .mc-list-panel tr.mc-row-link:active{border-color:#6366f1;background:#132038}
  .mc-list-panel td,.mc-duties td{display:block;padding:0;border:0;min-width:0;overflow-wrap:anywhere;font-size:12px}
  .mc-list-panel td[data-label]::before,.mc-duties td[data-label]::before{
    content:attr(data-label);display:block;font-family:var(--font-main,sans-serif);
    font-size:10px;line-height:1.2;color:#64748b;margin-bottom:1px;
  }
  .mc-c-addr{order:1;padding-right:6px;padding-bottom:6px;border-bottom:1px solid rgba(148,163,184,.12);align-self:center;font-size:12.5px;font-weight:600}
  .mc-c-status{order:2;padding-left:6px;padding-bottom:6px;border-bottom:1px solid rgba(148,163,184,.12);text-align:right;align-self:center}
  .mc-c-stake{order:3;padding-right:6px}
  .mc-c-earn{order:4;padding-left:6px}
  .mc-c-height{order:5;padding-right:6px}
  .mc-c-ver{order:6;padding-left:6px}
  .mc-c-endpoint{order:7;grid-column:1 / -1;display:flex!important;justify-content:space-between;align-items:baseline;gap:8px;font-size:11.5px;color:#cbd5e1}
  .mc-c-endpoint::before{display:inline!important;margin-bottom:0!important;flex-shrink:0}
  .mc-c-custody{order:8;padding-right:6px;padding-top:5px;border-top:1px solid rgba(148,163,184,.08);display:flex!important;align-items:center;gap:6px}
  .mc-c-custody::before{display:inline!important;margin-bottom:0!important;flex-shrink:0}
  .mc-c-action{order:9;padding-left:6px;padding-top:5px;border-top:1px solid rgba(148,163,184,.08);text-align:right;align-self:center;font-size:11.5px;font-weight:600}
  td small.mc-probation-deadline{font-size:10.5px;margin-top:2px;line-height:1.3}
  .mc-earnings-note,.mc-pager{margin-top:8px;padding:8px 10px;background:#0f1a2c;border:1px solid #243246;border-radius:10px;font-size:11px}
  .mc-scan-note{padding:8px 2px 0}

                                                                  
  .mc-grid,.mc-query{grid-template-columns:1fr;gap:10px}
  .mc-query{padding:10px 12px;gap:8px}
  .mc-query label{gap:4px;font-size:11px}
  .mc-identity{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px 12px}
  .mc-identity>div{gap:2px}
  .mc-identity>div:first-child{grid-column:1 / -1}
  .mc-state h2{font-size:19px;margin:4px 0 10px}
  dl{gap:6px 10px;margin-bottom:8px;font-size:11.5px}
  .mc-section-head{margin-bottom:10px}
  .mc-section-head h2{font-size:16px;margin-top:3px}
  .mc-count{font-size:19px}
  .mc-duties tbody tr{
    display:grid;grid-template-columns:repeat(2,minmax(0,1fr));row-gap:6px;column-gap:0;
    padding:9px 11px;background:#0b1525;border:1px solid #243246;border-radius:10px;
  }
  .mc-d-vault{order:1;padding-right:6px;padding-bottom:5px;border-bottom:1px solid rgba(148,163,184,.12);font-weight:600}
  .mc-d-stake{order:2;padding-left:6px;padding-bottom:5px;border-bottom:1px solid rgba(148,163,184,.12);text-align:right;font-size:11.5px;color:#cbd5e1}
  .mc-d-duty{order:3;grid-column:1 / -1}
  .mc-d-epoch{order:4;padding-right:6px}
  .mc-d-review{order:5;padding-left:6px}
  .mc-doc-footer{gap:8px;padding:10px 2px;font-size:11px}
}
</style>
